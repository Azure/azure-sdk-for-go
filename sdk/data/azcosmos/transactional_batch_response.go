// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
)

// TransactionalBatchResponse contains native completion metadata and ordered operation results.
type TransactionalBatchResponse struct {
	Response

	// Success reports whether the batch committed. It is true when every operation result has a
	// 2xx status or HTTP 304 (a not-modified conditional read, which does not abort the batch).
	// Do not use StatusCode as the verdict: the service reports HTTP 207 for a committed batch
	// that contains a 304 read. When Success is false, the batch was rolled back; the first
	// result whose status is not HTTP 424 (failed dependency) is the operation that caused it.
	Success bool

	// SessionToken is the session token reported for the batch.
	SessionToken SessionToken

	// ETag is the batch-level ETag, when supplied. Use OperationResults for item ETags.
	ETag azcore.ETag

	// RetryAfter is the batch-level retry delay, when supplied.
	RetryAfter time.Duration

	// Body is an owned copy of the native JSON result envelope.
	Body []byte

	// OperationResults has exactly one result per submitted operation, in the same order.
	// A received response can contain non-2xx operation statuses, including HTTP 304.
	// Use Success for the commitment verdict.
	OperationResults []TransactionalBatchResult
}

// TransactionalBatchResult describes one operation's outcome.
type TransactionalBatchResult struct {
	// StatusCode is the operation's raw HTTP status. HTTP 304 reports a not-modified read;
	// HTTP 424 reports a dependency failure rather than an independently successful operation.
	StatusCode int

	// SubStatus is the operation's substatus, or zero when absent.
	SubStatus int

	// RequestCharge is the operation's request-unit charge, or zero when absent.
	RequestCharge float64

	// ResourceBody is owned raw JSON returned for this operation. It is nil when absent.
	// With native driver v0.2.0, explicit or inherited disabled write content can also suppress
	// HTTP 200 read bodies. Explicitly enable TransactionalBatchOptions.Operation.EnableContentResponseOnWrite
	// when read bodies are required.
	ResourceBody []byte

	// ETag is the item ETag reported for this operation, when supplied.
	ETag azcore.ETag

	// RetryAfter is the operation's reported retry delay, or zero when absent.
	RetryAfter time.Duration
}

type transactionalBatchResultJSON struct {
	StatusCode             *int            `json:"statusCode"`
	SubStatus              *int            `json:"substatusCode"`
	RequestCharge          float64         `json:"requestCharge"`
	ResourceBody           json.RawMessage `json:"resourceBody"`
	ETag                   azcore.ETag     `json:"eTag"`
	RetryAfterMilliseconds uint64          `json:"retryAfterMilliseconds"`
}

func decodeTransactionalBatchResponse(response ItemResponse, body []byte, retryAfter time.Duration, fromWire bool, operationCount int) (TransactionalBatchResponse, error) {
	fail := func(cause error) (TransactionalBatchResponse, error) {
		return TransactionalBatchResponse{}, &Error{
			Code: CodeSerializationFailed, Message: "decoding transactional batch response",
			StatusCode: response.StatusCode, SubStatus: response.SubStatus,
			Diagnostics: response.Diagnostics, AttemptCount: response.AttemptCount,
			RequestCharge: response.RequestCharge, ActivityID: response.ActivityID,
			SessionToken: response.SessionToken, ETag: response.ETag, RetryAfter: retryAfter,
			Body: append([]byte(nil), body...), FromWire: fromWire, cause: cause,
		}
	}
	if !utf8.Valid(body) {
		return fail(errors.New("batch result envelope must contain valid UTF-8"))
	}
	var encoded []transactionalBatchResultJSON
	if err := json.Unmarshal(body, &encoded); err != nil {
		return fail(err)
	}
	if operationCount == 0 || len(encoded) != operationCount {
		return fail(fmt.Errorf("expected %d operation results; received %d", operationCount, len(encoded)))
	}
	result := TransactionalBatchResponse{
		Response: response.Response, SessionToken: response.SessionToken, ETag: response.ETag,
		RetryAfter: retryAfter, Body: append([]byte(nil), body...),
		OperationResults: make([]TransactionalBatchResult, len(encoded)), Success: true,
	}
	for i, operation := range encoded {
		if operation.StatusCode == nil || *operation.StatusCode <= 0 || *operation.StatusCode > math.MaxUint16 {
			return fail(fmt.Errorf("operation %d has no valid statusCode", i))
		}
		subStatus := 0
		if operation.SubStatus != nil {
			subStatus = *operation.SubStatus
			if subStatus < 0 || uint64(subStatus) > math.MaxUint32 {
				return fail(fmt.Errorf("operation %d has an invalid substatusCode", i))
			}
		}
		if operation.RequestCharge < 0 || operation.RetryAfterMilliseconds > uint64(math.MaxInt64/int64(time.Millisecond)) {
			return fail(fmt.Errorf("operation %d has invalid charge or retry metadata", i))
		}
		result.OperationResults[i] = TransactionalBatchResult{
			StatusCode: *operation.StatusCode, SubStatus: subStatus, RequestCharge: operation.RequestCharge,
			ResourceBody: append([]byte(nil), operation.ResourceBody...), ETag: operation.ETag,
			RetryAfter: time.Duration(operation.RetryAfterMilliseconds) * time.Millisecond,
		}
		if status := *operation.StatusCode; (status < 200 || status >= 300) && status != http.StatusNotModified {
			result.Success = false
		}
	}
	return result, nil
}
