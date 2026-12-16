// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"context"
	"errors"
	"sync"
)

// NewChangeFeedPager reads changes for an explicit scope and initial position, decoding each
// change's item images as T with encoding/json. Use json.RawMessage as T to keep raw JSON.
// Construction performs no I/O; NextPage reports argument errors. Nil options use LatestVersion.
// Use a complete partition key, a full-container scope, or a discovered feed range through
// NewFeedScopeForFeedRange. Hierarchical partition key prefixes
// have not been verified against the live service for change-feed reads.
// Defer Close. Empty and HTTP 304 pages remain usable; callers choose when to poll again.
func (c *ContainerClient) NewChangeFeedPager[T any](scope FeedScope, startFrom ChangeFeedStartFrom, options *ChangeFeedOptions) *ChangeFeedPager[T] {
	req, err := newChangeFeedRequest(scope, startFrom, options)
	req.databaseID, req.containerID = c.database.id, c.id
	return &ChangeFeedPager[T]{client: c.database.client, req: req, validationErr: err}
}

// ChangeFeedPager owns a retained native change-feed plan.
// Iteration and checkpoint calls must not be concurrent. Close waits for native fetching,
// but not model conversion; an already-fetched page can still be returned after Close.
// Context abandonment terminates the pager without cancelling admitted native execution.
type ChangeFeedPager[T any] struct {
	mu            sync.Mutex
	client        *Client
	req           changeFeedRequest
	validationErr error
	cursor        changeFeedCursor
	done          bool
	converting    bool
}

type changeFeedCursor interface {
	next(context.Context) (changeFeedPage, error)
	checkpoint(context.Context) (string, error)
	close()
}

// More reports whether the pager is open, not whether changes currently exist.
func (p *ChangeFeedPager[T]) More() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.done
}

// NextPage advances one native page. Empty and HTTP 304 pages never mark permanent exhaustion.
// Failures after execution starts terminate the pager; retries belong to the Rust driver.
// The context bounds the Go wait. Client.Close can wait for native work after cancellation.
// Decoding failures return a zero page and stop iteration, retaining the cursor for checkpointing.
// A subsequent checkpoint skips the entire failed page. Call Close to release the cursor.
func (p *ChangeFeedPager[T]) NextPage(ctx context.Context) (ChangeFeedResponse[T], error) {
	var observation pageObservation
	page, err := p.nextPage(ctx, &observation)
	if observation.observed {
		p.client.reportDiagnosticsAfter(ctx, "ReadChangeFeed", p.req.databaseID, p.req.containerID, []*Diagnostics{observation.setup}, page.ActivityID, page.Diagnostics, err)
	}
	return page, err
}

func (p *ChangeFeedPager[T]) nextPage(ctx context.Context, observation *pageObservation) (ChangeFeedResponse[T], error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.validationErr != nil {
		return ChangeFeedResponse[T]{}, p.validationErr
	}
	if ctx == nil {
		return ChangeFeedResponse[T]{}, errors.New("azcosmos: context must not be nil")
	}
	release, err := p.client.acquire()
	if err != nil {
		return ChangeFeedResponse[T]{}, err
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	if p.converting {
		return ChangeFeedResponse[T]{}, &Error{Code: CodeClientError, Message: "azcosmos: change feed page conversion is in progress"}
	}
	if p.done {
		return ChangeFeedResponse[T]{}, &Error{Code: CodeClientError, Message: "azcosmos: change feed pager is closed"}
	}
	observation.observed = true
	if err := ctx.Err(); err != nil {
		return ChangeFeedResponse[T]{}, err
	}
	ctx, cancel, err := p.client.queryContext(ctx, p.req.options.Operation)
	if err != nil {
		return ChangeFeedResponse[T]{}, err
	}
	defer cancel()
	var setup Response
	if p.cursor == nil {
		p.cursor, setup, err = p.client.openChangeFeed(ctx, &p.req)
		observation.setup = setup.Diagnostics
		if err != nil {
			p.finish()
			return ChangeFeedResponse[T]{}, addSetupCharge(err, setup, "fetching change feed page")
		}
	}
	page, err := p.cursor.next(ctx)
	if err != nil {
		p.finish()
		return ChangeFeedResponse[T]{}, addSetupCharge(err, setup, "fetching change feed page")
	}
	page.RequestCharge += setup.RequestCharge
	if page.ActivityID == "" && setup.RequestCharge != 0 {
		page.ActivityID = setup.ActivityID
	}
	p.converting = true
	defer func() { p.converting = false }()
	release()
	release = nil
	decoded, err := func() (ChangeFeedResponse[T], error) {
		p.mu.Unlock()
		defer p.mu.Lock()
		return decodeChangeFeedItems[T](ctx, page)
	}()
	if err != nil {
		p.done = true
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			p.finish()
		}
		return ChangeFeedResponse[T]{}, err
	}
	return decoded, nil
}

// ContinuationToken snapshots progress delivered to Go without advancing the feed.
// Call after a successful NextPage, including an idle page, and before Close.
// Resume using the same container, scope, mode and explicit start position as the original pager.
// The token is opaque and does not restore or validate the caller's scope.
// The checkpoint does not acknowledge application processing or guarantee exactly-once delivery.
func (p *ChangeFeedPager[T]) ContinuationToken(ctx context.Context) (string, error) {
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
		return "", &Error{Code: CodeClientError, Message: "azcosmos: change feed page conversion is in progress"}
	}
	if p.cursor == nil {
		return "", &Error{Code: CodeClientError, Message: "azcosmos: checkpoint requires an open change feed pager"}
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
		p.finish()
	}
	return token, err
}

// Close releases the retained plan. It is idempotent and safe alongside Client.Close.
func (p *ChangeFeedPager[T]) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.finish()
	return nil
}

func (p *ChangeFeedPager[T]) finish() {
	p.done = true
	if p.cursor != nil {
		p.cursor.close()
		p.cursor = nil
	}
}
