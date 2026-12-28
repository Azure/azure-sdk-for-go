// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// NewQueryItemsPager queries the supplied scope, decoding each result as T with encoding/json.
// Construction performs no network I/O; argument errors are reported by NextPage.
//
// Defer Close when stopping before exhaustion. Empty pages do not imply exhaustion.
// Use ContinuationToken to snapshot progress explicitly; not every query supports snapshots.
func (c *ContainerClient) NewQueryItemsPager[T any](query Query, scope FeedScope, options *QueryOptions) *QueryItemsPager[T] {
	req, err := newQueryRequest(query, scope, options)
	req.databaseID = c.database.id
	req.containerID = c.id
	return &QueryItemsPager[T]{client: c.database.client, req: req, validationErr: err}
}

// QueryItemsPager owns a retained query plan. Close releases it when iteration stops early.
// Iteration and checkpoint calls must not be concurrent. Close waits for native fetching,
// but not model conversion; an already-fetched page can still be returned after Close.
// An empty token is not an exhaustion signal. Use More instead.
type QueryItemsPager[T any] struct {
	mu            sync.Mutex
	client        *Client
	req           queryRequest
	validationErr error
	cursor        queryCursor
	done          bool
	converting    bool
}

type queryCursor interface {
	next(context.Context) (queryPage, bool, error)
	checkpoint(context.Context) (string, error)
	close()
}

// More reports whether another page may be fetched. It does not perform I/O.
func (p *QueryItemsPager[T]) More() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.done
}

// NextPage fetches one page. A final empty page can signal exhaustion through More.
// Failures after execution starts terminate this pager; retries belong to the native driver.
// The context bounds the Go wait, not admitted native execution. Client.Close may wait
// for native work to finish after this method returns a context error.
// Decoding failures return a zero page and stop iteration, retaining the cursor for checkpointing.
// A subsequent checkpoint skips the entire failed page. Call Close to release the cursor.
func (p *QueryItemsPager[T]) NextPage(ctx context.Context) (QueryItemsResponse[T], error) {
	var observation pageObservation
	page, err := p.nextPage(ctx, &observation)
	if observation.observed {
		p.client.reportDiagnosticsAfter(ctx, "QueryItems", p.req.databaseID, p.req.containerID, []*Diagnostics{observation.setup}, page.Diagnostics, err)
	}
	return page, err
}

func (p *QueryItemsPager[T]) nextPage(ctx context.Context, observation *pageObservation) (QueryItemsResponse[T], error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.validationErr != nil {
		return QueryItemsResponse[T]{}, p.validationErr
	}
	if ctx == nil {
		return QueryItemsResponse[T]{}, errors.New("azcosmos: context must not be nil")
	}
	release, err := p.client.acquire()
	if err != nil {
		return QueryItemsResponse[T]{}, err
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	if p.converting {
		return QueryItemsResponse[T]{}, &Error{Code: CodeClientError, Message: "azcosmos: query page conversion is in progress"}
	}
	if p.done {
		return QueryItemsResponse[T]{}, &Error{Code: CodeClientError, Message: "azcosmos: query pager is closed or exhausted"}
	}
	observation.observed = true
	if err := ctx.Err(); err != nil {
		return QueryItemsResponse[T]{}, err
	}
	ctx, cancel, err := p.client.queryContext(ctx, p.req.options.Operation)
	if err != nil {
		return QueryItemsResponse[T]{}, err
	}
	defer cancel()
	var setup Response
	if p.cursor == nil {
		p.cursor, setup, err = p.client.openQuery(ctx, &p.req)
		observation.setup = setup.Diagnostics
		if err != nil {
			p.finish()
			return QueryItemsResponse[T]{}, addQuerySetupCharge(err, setup)
		}
	}
	page, end, err := p.cursor.next(ctx)
	if err != nil {
		p.finish()
		return QueryItemsResponse[T]{}, addQuerySetupCharge(err, setup)
	}
	page.RequestCharge += setup.RequestCharge
	if page.ActivityID == "" && setup.RequestCharge != 0 {
		page.ActivityID = setup.ActivityID
	}
	p.converting = true
	defer func() { p.converting = false }()
	release()
	release = nil
	decoded, err := func() (QueryItemsResponse[T], error) {
		p.mu.Unlock()
		defer p.mu.Lock()
		return decodeModels[T](ctx, page)
	}()
	if err != nil {
		p.done = true
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			p.finish()
		}
		return QueryItemsResponse[T]{}, err
	}
	if end {
		p.finish()
	}
	return decoded, nil
}

func decodeModels[T any](ctx context.Context, page queryPage) (QueryItemsResponse[T], error) {
	result := QueryItemsResponse[T]{
		Response: page.Response, SessionToken: page.SessionToken,
		IndexMetrics: page.IndexMetrics, QueryMetrics: page.QueryMetrics,
	}
	if page.Items != nil {
		result.Items = make([]T, len(page.Items))
	}
	for i, body := range page.Items {
		if err := ctx.Err(); err != nil {
			failure := queryResponseError(page.Response, page.SessionToken, err)
			failure.Code = CodeOperationCancelled
			return QueryItemsResponse[T]{}, failure
		}
		model, err := unmarshalModel[T](body)
		if err != nil {
			failure := queryResponseError(page.Response, page.SessionToken, err)
			failure.Message = fmt.Sprintf("decoding query item at index %d", i)
			return QueryItemsResponse[T]{}, failure
		}
		result.Items[i] = model
	}
	if err := ctx.Err(); err != nil {
		failure := queryResponseError(page.Response, page.SessionToken, err)
		failure.Code = CodeOperationCancelled
		return QueryItemsResponse[T]{}, failure
	}
	return result, nil
}

// ContinuationToken snapshots fetched progress without advancing the query.
// Call after a successful NextPage and before exhaustion or Close. Unsupported snapshots
// return an [Error] with [CodeCheckpointUnsupported] and allow further paging.
// Resume with the same query and scope.
// After a model-decoding failure, a supported checkpoint skips the entire undelivered page.
// Capture it before Close, then use a new pager to resume.
// The context bounds the Go wait; it does not cancel admitted native checkpoint work.
func (p *QueryItemsPager[T]) ContinuationToken(ctx context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.validationErr != nil {
		return "", p.validationErr
	}
	if ctx == nil {
		return "", errors.New("azcosmos: context must not be nil")
	}
	release, err := p.client.acquire()
	if err != nil {
		return "", err
	}
	defer release()
	if p.converting {
		return "", &Error{Code: CodeClientError, Message: "azcosmos: query page conversion is in progress"}
	}
	if p.cursor == nil {
		return "", &Error{Code: CodeClientError, Message: "azcosmos: checkpoint requires an open query pager"}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	ctx, cancel, err := p.client.queryContext(ctx, p.req.options.Operation)
	if err != nil {
		return "", err
	}
	defer cancel()
	token, err := p.cursor.checkpoint(ctx)
	if err != nil {
		if failure := unsupportedQueryCheckpoint(err); failure != nil {
			failure.Code = CodeCheckpointUnsupported
		} else {
			p.finish()
		}
	}
	return token, err
}

func unsupportedQueryCheckpoint(err error) *Error {
	var cosmosErr *Error
	if errors.As(err, &cosmosErr) && !cosmosErr.FromWire &&
		cosmosErr.StatusCode == 400 &&
		(cosmosErr.SubStatus == subStatusBufferedQueryContinuationUnsupported ||
			cosmosErr.SubStatus == subStatusContinuationTokenNonQueryOperation) {
		return cosmosErr
	}
	return nil
}

// Close releases the retained query plan. It is idempotent and safe alongside Client.Close.
func (p *QueryItemsPager[T]) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.finish()
	return nil
}

func (p *QueryItemsPager[T]) finish() {
	p.done = true
	if p.cursor != nil {
		p.cursor.close()
		p.cursor = nil
	}
}

type queryRequest struct {
	databaseID    string
	containerID   string
	body          []byte
	partitionKey  PartitionKey
	fullContainer bool
	feedRange     FeedRange
	rangeScope    bool
	options       QueryOptions
}

func newQueryRequest(query Query, scope FeedScope, options *QueryOptions) (queryRequest, error) {
	req := queryRequest{
		partitionKey: scope.partitionKey, fullContainer: scope.fullContainer,
		feedRange: scope.feedRange, rangeScope: scope.rangeScope,
	}
	var err error
	req.body, err = query.body()
	if err != nil {
		return req, err
	}
	if err := scope.validate(); err != nil {
		return req, err
	}
	if options != nil {
		req.options = *options
		req.options.Operation = options.Operation.clone()
		if value := options.PopulateIndexMetrics; value != nil {
			copied := *value
			req.options.PopulateIndexMetrics = &copied
		}
		if value := options.PopulateQueryMetrics; value != nil {
			copied := *value
			req.options.PopulateQueryMetrics = &copied
		}
	}
	switch req.options.QueryPlanMode {
	case "", QueryPlanModeLocalPreferred, QueryPlanModeGatewayOnly:
	default:
		return req, errors.New("azcosmos: invalid query plan mode")
	}
	if err := req.options.Operation.validate(); err != nil {
		return req, err
	}
	if err := req.options.SessionToken.validate(); err != nil {
		return req, err
	}
	if req.options.Feed.PageSizeHint < 0 {
		return req, errors.New("azcosmos: page size hint must not be negative")
	}
	if strings.IndexByte(req.options.Feed.ContinuationToken, 0) >= 0 {
		return req, errors.New("azcosmos: continuation token must not contain a NUL byte")
	}
	return req, nil
}

func decodeQueryPage(body []byte, response Response, sessionToken SessionToken, continuation string, exhausted bool) (queryPage, error) {
	page := queryPage{Response: response, SessionToken: sessionToken}
	if exhausted {
		if len(body) != 0 || continuation != "" {
			return queryPage{}, queryResponseError(response, sessionToken, errors.New("inconsistent exhausted query completion"))
		}
		return page, nil
	}
	items, err := decodeFeedItems(body)
	if err != nil {
		return queryPage{}, queryResponseError(response, sessionToken, err)
	}
	page.Items = items
	return page, nil
}

func decodeFeedItems(body []byte) ([][]byte, error) {
	var envelope struct {
		Documents []json.RawMessage `json:"Documents"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, err
	}
	if envelope.Documents == nil {
		return nil, errors.New("feed response has no Documents array")
	}
	items := make([][]byte, len(envelope.Documents))
	for i, item := range envelope.Documents {
		items[i] = item
	}
	return items, nil
}

func queryResponseError(response Response, sessionToken SessionToken, cause error) *Error {
	return &Error{
		Code: CodeSerializationFailed, Message: "decoding query response",
		Diagnostics:   response.Diagnostics,
		StatusCode:    response.StatusCode,
		SubStatus:     response.SubStatus,
		AttemptCount:  response.AttemptCount,
		RequestCharge: response.RequestCharge,
		ActivityID:    response.ActivityID,
		SessionToken:  sessionToken,
		cause:         cause,
	}
}

func validateQueryPartitionKey(body []byte, partitionKey PartitionKey) error {
	return validateFeedPartitionKey(body, partitionKey, "query scope")
}

func validateFeedPartitionKey(body []byte, partitionKey PartitionKey, operation string) error {
	count, err := partitionKeyPathCount(body, operation)
	if err != nil {
		return err
	}
	if partitionKey.Len() == 0 || partitionKey.Len() > count {
		return &Error{Code: CodeBadRequest, Message: fmt.Sprintf(
			"%s requires between 1 and %d partition key components; got %d",
			operation, count, partitionKey.Len())}
	}
	return nil
}

func addQuerySetupCharge(err error, setup Response) error {
	return addSetupCharge(err, setup, "fetching query page")
}

func addSetupCharge(err error, setup Response, message string) error {
	// RequestCharge alone is not a reliable "no setup" sentinel: a successful setup completion can
	// carry diagnostics/status/attempt metadata even when the charge header is absent or zero.
	// Only treat the zero Response itself as "nothing to add".
	if setup == (Response{}) {
		return err
	}
	return setupChargeError(err, setup, message)
}

func setupChargeError(err error, setup Response, message string) *Error {
	var cosmosErr *Error
	if errors.As(err, &cosmosErr) {
		copied := *cosmosErr
		copied.RequestCharge += setup.RequestCharge
		if copied.ActivityID == "" {
			copied.ActivityID = setup.ActivityID
		}
		// err may be derived from the setup fetch itself, such as validateQueryPartitionKey's,
		// which has no response to copy diagnostics from and so carries none of its own. Backfill
		// them from setup rather than leaving them zero. A query-completion error already carries
		// its own non-zero values here, so this never overwrites them.
		if copied.Diagnostics == nil {
			copied.Diagnostics = setup.Diagnostics
		}
		if copied.StatusCode == 0 {
			copied.StatusCode = setup.StatusCode
		}
		if copied.SubStatus == 0 {
			copied.SubStatus = setup.SubStatus
		}
		if copied.AttemptCount == 0 {
			copied.AttemptCount = setup.AttemptCount
		}
		return &copied
	}
	code := CodeClientError
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		code = CodeOperationCancelled
	}
	// err here is a raw cause rather than an *Error, such as context.DeadlineExceeded from the
	// setup fetch itself: there is no existing *Error to backfill non-zero fields onto, so the
	// setup fetch's diagnostics/status/attempt metadata is copied in directly, the same metadata
	// the *Error branch above backfills.
	return &Error{
		Code:          code,
		Message:       message,
		RequestCharge: setup.RequestCharge,
		ActivityID:    setup.ActivityID,
		Diagnostics:   setup.Diagnostics,
		StatusCode:    setup.StatusCode,
		SubStatus:     setup.SubStatus,
		AttemptCount:  setup.AttemptCount,
		cause:         err,
	}
}
