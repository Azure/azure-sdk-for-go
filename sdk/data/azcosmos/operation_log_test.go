// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	azlog "github.com/Azure/azure-sdk-for-go/sdk/azcore/log"
	"github.com/stretchr/testify/require"
)

type sampledLogRecorder struct {
	mu      sync.Mutex
	entries []string
}

func (r *sampledLogRecorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	entries := r.entries
	r.entries = nil
	return entries
}

// listenForSampledOperations installs a global azcore/log listener for the given events; an
// empty list means every event, as AZURE_SDK_GO_LOGGING=all does.
func listenForSampledOperations(t *testing.T, events ...azlog.Event) *sampledLogRecorder {
	t.Helper()
	recorder := &sampledLogRecorder{}
	azlog.SetEvents(events...)
	azlog.SetListener(func(event azlog.Event, message string) {
		if event != EventOperationSampled {
			return
		}
		recorder.mu.Lock()
		defer recorder.mu.Unlock()
		recorder.entries = append(recorder.entries, message)
	})
	t.Cleanup(func() {
		azlog.SetListener(nil)
		azlog.SetEvents()
	})
	return recorder
}

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

func TestSampledOperationLogIsOffWithoutListener(t *testing.T) {
	logger := newOperationLogger(nil, time.Now)
	require.False(t, logger.enabled())
	var nilLogger *operationLogger
	require.False(t, nilLogger.enabled(), "clients built without a logger write nothing")

	recorder := listenForSampledOperations(t, EventDiagnostics)
	require.False(t, logger.enabled(), "a listener filtering other events disables sampling")
	logger.record(operationRecord{operation: "ReadItem", err: errors.New("boom")})
	require.Empty(t, recorder.take())
}

func TestSampledOperationClassification(t *testing.T) {
	logger := newOperationLogger(nil, time.Now)
	for _, tt := range []struct {
		name string
		r    operationRecord
		want operationReason
	}{
		{"returned error", operationRecord{operation: "ReadItem", err: context.Canceled}, reasonFailure},
		{"failed diagnostics", operationRecord{operation: "ReadItem", diagnostics: &Diagnostics{Failed: true}}, reasonFailure},
		{"nil diagnostics success", operationRecord{operation: "ReadItem"}, reasonOK},
		{"fast point", operationRecord{operation: "ReadItem", diagnostics: &Diagnostics{Elapsed: time.Second}}, reasonOK},
		{"slow point", operationRecord{operation: "ReadItem", diagnostics: &Diagnostics{Elapsed: time.Second + 1}}, reasonPointLatency},
		{"query page under non-point bound", operationRecord{operation: "QueryItems", diagnostics: &Diagnostics{Elapsed: 2 * time.Second}}, reasonOK},
		{"slow query page", operationRecord{operation: "QueryItems", diagnostics: &Diagnostics{Elapsed: 3*time.Second + 1}}, reasonNonPointLatency},
		{"slow batch", operationRecord{operation: "ExecuteTransactionalBatch", diagnostics: &Diagnostics{Elapsed: 4 * time.Second}}, reasonNonPointLatency},
		{"slow throughput poll is point", operationRecord{operation: "PollThroughput", diagnostics: &Diagnostics{Elapsed: 2 * time.Second}}, reasonPointLatency},
		{"expensive", operationRecord{operation: "QueryItems", diagnostics: &Diagnostics{TotalRequestCharge: 1000.5}}, reasonRequestCharge},
		{"latency before charge", operationRecord{operation: "ReadItem", diagnostics: &Diagnostics{Elapsed: 2 * time.Second, TotalRequestCharge: 5000}}, reasonPointLatency},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, logger.classify(tt.r))
		})
	}
}

func TestDiagnosticsThresholdsDefaultsAndValidation(t *testing.T) {
	custom := newOperationLogger(&DiagnosticsThresholds{PointOperationLatency: 50 * time.Millisecond, SampledEntriesPerMinute: 3}, time.Now)
	require.Equal(t, 50*time.Millisecond, custom.pointLatency)
	require.Equal(t, defaultNonPointOperationLatency, custom.nonPointLatency, "zero fields keep their defaults")
	require.EqualValues(t, defaultRequestChargeThreshold, custom.requestCharge)
	require.Equal(t, 3, custom.limiter.perWindow)

	for _, thresholds := range []*DiagnosticsThresholds{
		{PointOperationLatency: -1},
		{NonPointOperationLatency: -1},
		{RequestCharge: -1},
		{SampledEntriesPerMinute: -1},
	} {
		_, err := newClient("https://myaccount.documents.azure.com", testAccountKey, nil, &ClientOptions{DiagnosticsThresholds: thresholds})
		require.ErrorContains(t, err, "DiagnosticsThresholds")
	}
}

func TestSampledOperationRateLimit(t *testing.T) {
	recorder := listenForSampledOperations(t)
	clock := &fakeClock{now: time.Unix(1000, 0)}
	logger := newOperationLogger(&DiagnosticsThresholds{SampledEntriesPerMinute: 2}, clock.Now)
	slow := operationRecord{operation: "ReadItem", diagnostics: &Diagnostics{Elapsed: 2 * time.Second}}
	failed := operationRecord{operation: "ReadItem", err: context.DeadlineExceeded}

	for range 3 {
		logger.record(slow)
	}
	for range sampledFailureReserve + 2 {
		logger.record(failed)
	}
	entries := recorder.take()
	require.Len(t, entries, 2+sampledFailureReserve, "the budget, then only failures from the reserve")
	require.True(t, strings.HasPrefix(entries[0], "reason=point_latency "))
	require.True(t, strings.HasPrefix(entries[len(entries)-1], "reason=failure "))

	clock.now = clock.now.Add(sampledWindow - time.Nanosecond)
	logger.record(failed)
	require.Empty(t, recorder.take(), "the window and reserve are still spent")

	clock.now = clock.now.Add(time.Nanosecond)
	logger.record(slow)
	entries = recorder.take()
	require.Equal(t, []string{"reason=suppressed dropped=4"}, entries[:1])
	require.Len(t, entries, 2, "the suppressed notice does not use the new window's budget")
	logger.record(slow)
	require.Len(t, recorder.take(), 1)
}

func TestSampledOperationEntryFormat(t *testing.T) {
	recorder := listenForSampledOperations(t, EventOperationSampled)
	client := newDiagnosticsTestClient(t, nil)

	secret := "partition key pk-secret and id item-secret"
	failure := &Error{
		Code: CodeThrottled, StatusCode: 429, SubStatus: 3200, RequestCharge: 2.5, AttemptCount: 3,
		ActivityID: "error-activity", Message: secret,
	}
	client.reportDiagnostics(t.Context(), "ReadItem", "orders db", "items", "response-activity", nil, failure)
	entries := recorder.take()
	require.Len(t, entries, 1)
	require.Equal(t, `reason=failure operation=ReadItem database="orders db" container=items status=429 subStatus=3200 requestCharge=2.5 attempts=3 activityId=error-activity error=Throttled`, entries[0])
	require.NotContains(t, entries[0], "secret")

	diagnostics := &Diagnostics{StatusCode: 200, Elapsed: 1500 * time.Millisecond, TotalRequestCharge: 4, AttemptCount: 2, RegionsContacted: []string{"West US", "East US"}, Completed: true}
	client.reportDiagnosticsAfter(t.Context(), "QueryItems", "db", "items", []*Diagnostics{{TotalRequestCharge: 1000}}, "page-activity", diagnostics, nil)
	entries = recorder.take()
	require.Len(t, entries, 1)
	require.True(t, strings.HasPrefix(entries[0], `reason=request_charge operation=QueryItems database=db container=items status=200 elapsed=1.5s requestCharge=1004 attempts=2 regions="West US,East US" activityId=page-activity diagnostics={`), entries[0])

	client.reportDiagnostics(t.Context(), "ReadItem", "db", "items", "ok", &Diagnostics{StatusCode: 200}, nil)
	require.Empty(t, recorder.take(), "ok operations are not sampled")

	require.Equal(t, "*errors.errorString", errorKind(errors.New(secret)))
	require.Equal(t, "Unknown", errorKind(&Error{}))
}

func TestSampledOperationLogRunsBeforeHandler(t *testing.T) {
	var order []string
	azlog.SetEvents(EventOperationSampled)
	azlog.SetListener(func(azlog.Event, string) { order = append(order, "log") })
	t.Cleanup(func() {
		azlog.SetListener(nil)
		azlog.SetEvents()
	})
	client := newDiagnosticsTestClient(t, func(context.Context, OperationDiagnostic) { order = append(order, "handler") })
	client.reportDiagnostics(t.Context(), "ReadItem", "db", "items", "", nil, context.Canceled)
	require.Equal(t, []string{"log", "handler"}, order)
}
