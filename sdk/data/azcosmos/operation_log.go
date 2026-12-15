// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Azure/azure-sdk-for-go/sdk/internal/log"
)

// EventOperationSampled entries describe problem operations: calls, and pager pages, that failed
// or crossed a [DiagnosticsThresholds] bound. Entries are rate limited per client. Nothing is
// written unless an azcore/log listener is set, for example with log.SetListener or
// AZURE_SDK_GO_LOGGING=all, and the listener's event filter, if any, includes this event.
//
// A call is a failure when it returned an error or its diagnostics report [Diagnostics.Failed].
// That includes client-side errors such as cancellation and decoding failures. Successful calls
// are compared with the point- or non-point-operation latency threshold and the request-charge
// threshold; pagers are judged one page at a time.
//
// Each entry is one line of key=value fields, starting with reason, followed by the operation's
// [Diagnostics.JSON] at the client's [ClientOptions.DiagnosticsVerbosity]. The reason is one of
// failure, point_latency, non_point_latency or request_charge. When entries were dropped by the
// rate limit, the next window's first entry is preceded by a reason=suppressed entry carrying the
// dropped count. Entries include database and container names but never item IDs, partition-key
// values, query text, document bodies or error messages.
//
// The line is diagnostic text rather than a stable contract: fields and reasons may be added, and
// which outcomes count as failures may be refined, without being considered a breaking change.
//
// Declared outside the platform-tagged files so it compiles on every platform, as
// [EventDiagnostics] does.
const EventOperationSampled log.Event = "CosmosOperationSampled"

// DiagnosticsThresholds selects which successful operations [EventOperationSampled] reports, and
// caps how many entries a client writes. Failures are reported whatever the thresholds. A zero
// field uses its default, so fields added later keep their defaults in existing code.
type DiagnosticsThresholds struct {
	// PointOperationLatency is the elapsed time above which a single-resource operation, such as
	// an item or management call, is reported. Zero means 1 second.
	PointOperationLatency time.Duration
	// NonPointOperationLatency is the elapsed time above which a batch, or a page of a query,
	// read-many, change-feed or management pager, is reported. Zero means 3 seconds.
	NonPointOperationLatency time.Duration
	// RequestCharge is the request charge above which any operation or page is reported. Zero
	// means 1000 request units.
	RequestCharge float64
	// SampledEntriesPerMinute caps entries for any reason in each fixed 60-second window. Up to
	// 10 more failures are written from a reserve after the cap. Zero means 100.
	SampledEntriesPerMinute int
}

const (
	defaultPointOperationLatency    = time.Second
	defaultNonPointOperationLatency = 3 * time.Second
	defaultRequestChargeThreshold   = 1000
	defaultSampledEntriesPerMinute  = 100
	sampledFailureReserve           = 10
	sampledWindow                   = time.Minute
)

func (t *DiagnosticsThresholds) clone() *DiagnosticsThresholds {
	if t == nil {
		return nil
	}
	copied := *t
	return &copied
}

func (t *DiagnosticsThresholds) validate() error {
	if t == nil {
		return nil
	}
	switch {
	case t.PointOperationLatency < 0:
		return errors.New("azcosmos: ClientOptions.DiagnosticsThresholds.PointOperationLatency must not be negative")
	case t.NonPointOperationLatency < 0:
		return errors.New("azcosmos: ClientOptions.DiagnosticsThresholds.NonPointOperationLatency must not be negative")
	case t.RequestCharge < 0 || math.IsNaN(t.RequestCharge):
		return errors.New("azcosmos: ClientOptions.DiagnosticsThresholds.RequestCharge must be a non-negative number")
	case t.SampledEntriesPerMinute < 0:
		return errors.New("azcosmos: ClientOptions.DiagnosticsThresholds.SampledEntriesPerMinute must not be negative")
	}
	return nil
}

// operationReason classifies a completed operation. reasonOK calls are not sampled.
type operationReason string

const (
	reasonOK              operationReason = "ok"
	reasonFailure         operationReason = "failure"
	reasonPointLatency    operationReason = "point_latency"
	reasonNonPointLatency operationReason = "non_point_latency"
	reasonRequestCharge   operationReason = "request_charge"
	reasonSuppressed      operationReason = "suppressed"
)

// operationRecord is one completed operation or page, as reported to the DiagnosticsHandler.
type operationRecord struct {
	operation   string
	databaseID  string
	containerID string
	activityID  string
	diagnostics *Diagnostics
	err         error
}

// operationLogger selects and writes EventOperationSampled entries for one client. The selection
// rule, rate limit and line format are kept separate so other destinations can reuse them.
type operationLogger struct {
	pointLatency    time.Duration
	nonPointLatency time.Duration
	requestCharge   float64
	limiter         sampledRateLimiter
	write           func(log.Event, string)
}

func newOperationLogger(thresholds *DiagnosticsThresholds, now func() time.Time) *operationLogger {
	l := &operationLogger{
		pointLatency:    defaultPointOperationLatency,
		nonPointLatency: defaultNonPointOperationLatency,
		requestCharge:   defaultRequestChargeThreshold,
		limiter:         sampledRateLimiter{perWindow: defaultSampledEntriesPerMinute, now: now},
		write:           log.Write,
	}
	if thresholds != nil {
		if thresholds.PointOperationLatency > 0 {
			l.pointLatency = thresholds.PointOperationLatency
		}
		if thresholds.NonPointOperationLatency > 0 {
			l.nonPointLatency = thresholds.NonPointOperationLatency
		}
		if thresholds.RequestCharge > 0 {
			l.requestCharge = thresholds.RequestCharge
		}
		if thresholds.SampledEntriesPerMinute > 0 {
			l.limiter.perWindow = thresholds.SampledEntriesPerMinute
		}
	}
	return l
}

// enabled reports whether any operation could be written, so callers can skip building records.
func (l *operationLogger) enabled() bool {
	return l != nil && log.Should(EventOperationSampled)
}

func (l *operationLogger) record(r operationRecord) {
	if !l.enabled() {
		return
	}
	reason := l.classify(r)
	if reason == reasonOK {
		return
	}
	admitted, dropped := l.limiter.admit(reason == reasonFailure)
	if dropped > 0 {
		l.write(EventOperationSampled, "reason="+string(reasonSuppressed)+" dropped="+strconv.Itoa(dropped))
	}
	if admitted {
		l.write(EventOperationSampled, formatOperationEntry(reason, r))
	}
}

// classify applies the selection rule, in order: failure, latency, then request charge.
func (l *operationLogger) classify(r operationRecord) operationReason {
	d := r.diagnostics
	if r.err != nil || (d != nil && d.Failed) {
		return reasonFailure
	}
	if d == nil {
		return reasonOK
	}
	if isPointOperation(r.operation) {
		if d.Elapsed > l.pointLatency {
			return reasonPointLatency
		}
	} else if d.Elapsed > l.nonPointLatency {
		return reasonNonPointLatency
	}
	if d.TotalRequestCharge > l.requestCharge {
		return reasonRequestCharge
	}
	return reasonOK
}

// isPointOperation reports whether an operation addresses a single resource. Batches and pager
// pages can fan out across partitions or resources and use the non-point latency threshold.
func isPointOperation(operation string) bool {
	switch operation {
	case "ExecuteTransactionalBatch", "QueryItems", "ReadManyItems", "ReadChangeFeed",
		"QueryDatabases", "QueryContainers":
		return false
	default:
		return true
	}
}

// sampledRateLimiter admits up to perWindow entries in each fixed window, then up to
// sampledFailureReserve further failures, and counts the rest as dropped.
type sampledRateLimiter struct {
	perWindow int
	now       func() time.Time

	mu           sync.Mutex
	windowStart  time.Time
	admitted     int
	reserveSpent int
	dropped      int
}

// admit reports whether an entry may be written, and the count dropped in the previous window when
// this call starts a new one.
func (r *sampledRateLimiter) admit(failure bool) (admitted bool, previouslyDropped int) {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.windowStart.IsZero() || now.Sub(r.windowStart) >= sampledWindow || now.Before(r.windowStart) {
		previouslyDropped = r.dropped
		r.windowStart, r.admitted, r.reserveSpent, r.dropped = now, 0, 0, 0
	}
	switch {
	case r.admitted < r.perWindow:
		r.admitted++
	case failure && r.reserveSpent < sampledFailureReserve:
		r.reserveSpent++
	default:
		r.dropped++
		return false, previouslyDropped
	}
	return true, previouslyDropped
}

func formatOperationEntry(reason operationReason, r operationRecord) string {
	var b strings.Builder
	b.Grow(256)
	appendLogField(&b, "reason", string(reason))
	appendLogField(&b, "operation", r.operation)
	if r.databaseID != "" {
		appendLogField(&b, "database", r.databaseID)
	}
	if r.containerID != "" {
		appendLogField(&b, "container", r.containerID)
	}
	var cosmosErr *Error
	errors.As(r.err, &cosmosErr)
	d := r.diagnostics
	status, subStatus := 0, 0
	switch {
	case d != nil:
		status, subStatus = d.StatusCode, d.SubStatus
	case cosmosErr != nil:
		status, subStatus = cosmosErr.StatusCode, cosmosErr.SubStatus
	}
	if status != 0 {
		appendLogField(&b, "status", strconv.Itoa(status))
	}
	if subStatus != 0 {
		appendLogField(&b, "subStatus", strconv.Itoa(subStatus))
	}
	switch {
	case d != nil:
		appendLogField(&b, "elapsed", d.Elapsed.Round(time.Microsecond).String())
		appendLogField(&b, "requestCharge", strconv.FormatFloat(d.TotalRequestCharge, 'f', -1, 64))
		appendLogField(&b, "attempts", strconv.FormatUint(uint64(d.AttemptCount), 10))
		if len(d.RegionsContacted) > 0 {
			appendLogField(&b, "regions", strings.Join(d.RegionsContacted, ","))
		}
	case cosmosErr != nil:
		appendLogField(&b, "requestCharge", strconv.FormatFloat(cosmosErr.RequestCharge, 'f', -1, 64))
		appendLogField(&b, "attempts", strconv.FormatUint(uint64(cosmosErr.AttemptCount), 10))
	}
	if r.activityID != "" {
		appendLogField(&b, "activityId", r.activityID)
	}
	if r.err != nil {
		appendLogField(&b, "error", errorKind(r.err))
	}
	if d != nil {
		if rendered, err := d.JSON(); err == nil && rendered != "" {
			b.WriteString(" diagnostics=")
			b.WriteString(rendered)
		}
	}
	return b.String()
}

// errorKind names an error without its message, which can echo request content.
func errorKind(err error) string {
	var cosmosErr *Error
	switch {
	case errors.As(err, &cosmosErr):
		if cosmosErr.Code == CodeUnknown {
			return "Unknown"
		}
		return string(cosmosErr.Code)
	case errors.Is(err, context.Canceled):
		return "Canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "DeadlineExceeded"
	default:
		return fmt.Sprintf("%T", err)
	}
}

func appendLogField(b *strings.Builder, key, value string) {
	if b.Len() > 0 {
		b.WriteByte(' ')
	}
	b.WriteString(key)
	b.WriteByte('=')
	if needsLogQuoting(value) {
		b.WriteString(strconv.Quote(value))
		return
	}
	b.WriteString(value)
}

func needsLogQuoting(value string) bool {
	if value == "" {
		return true
	}
	for _, r := range value {
		if r == '"' || r == '=' || r == '\\' || unicode.IsSpace(r) || !unicode.IsPrint(r) {
			return true
		}
	}
	return false
}
