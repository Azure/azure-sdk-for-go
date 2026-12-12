// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && ((darwin && !ios && arm64) || (linux && !android && (amd64 || arm64)))

package azcosmos

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNativeFeedRangeForPartitionKeyUsesCachedDefinition(t *testing.T) {
	for _, tt := range []struct {
		name, containerID string
		key               PartitionKey
		wantError         bool
	}{
		{"single key", "items", NewPartitionKeyString("synthetic"), false},
		{"hierarchical key", "hierarchical", NewPartitionKeyString("synthetic").AppendString("category").AppendString("item"), false},
		{"hierarchical prefix", "hierarchical", NewPartitionKeyString("synthetic"), false},
		{"too many components", "items", NewPartitionKeyString("synthetic").AppendString("extra"), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service := newChangeFeedContractService(t, 2, false)
			container := service.container(t, tt.containerID)
			reads := service.containerReads.Load()
			require.Greater(t, reads, int64(0), "container resolution must warm the native cache")

			var expected FeedRangeResponse
			for _, options := range []*GetFeedRangeForPartitionKeyOptions{nil, {}} {
				response, err := container.GetFeedRangeForPartitionKey(t.Context(), tt.key, options)
				if tt.wantError {
					var cosmosErr *Error
					require.ErrorAs(t, err, &cosmosErr)
					require.False(t, cosmosErr.FromWire)
					require.Zero(t, response)
				} else {
					require.NoError(t, err)
					require.NotEmpty(t, response.FeedRange.String())
					require.Zero(t, response.Response)
				}
				if options == nil {
					expected = response
				} else {
					require.Equal(t, expected, response, "nil options must select the defaults")
				}
				require.Equal(t, reads, service.containerReads.Load(), "key conversion must not issue another container metadata read")
			}
		})
	}
}

func TestNativeFeedRangeDiscoveryAndPartitionKeyOwnership(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	container := service.container(t, "hierarchical")
	discovered, err := container.GetFeedRanges(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, discovered.FeedRanges, 2)
	require.Equal(t, "", discovered.FeedRanges[0].minInclusive)
	require.Equal(t, "80", discovered.FeedRanges[0].maxExclusive)
	require.Equal(t, "80", discovered.FeedRanges[1].minInclusive)
	require.Equal(t, "FF", discovered.FeedRanges[1].maxExclusive)
	refreshed, err := container.GetFeedRanges(t.Context(), &GetFeedRangesOptions{ForceRefresh: true})
	require.NoError(t, err)
	require.Equal(t, discovered.FeedRanges, refreshed.FeedRanges)
	reads := service.routingReads.Load()
	_, err = container.GetFeedRanges(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, reads, service.routingReads.Load(), "cached discovery must not force a routing-map request")
	_, err = container.GetFeedRanges(t.Context(), &GetFeedRangesOptions{ForceRefresh: true})
	require.NoError(t, err)
	require.Greater(t, service.routingReads.Load(), reads, "force refresh must reach native routing-map discovery")

	key := NewPartitionKeyString("synthetic").AppendString("category").AppendString("item")
	logical, err := container.GetFeedRangeForPartitionKey(t.Context(), key, nil)
	require.NoError(t, err)
	require.Zero(t, logical.Response)
	parsed, err := ParseFeedRange(logical.FeedRange.String())
	require.NoError(t, err)
	require.Equal(t, logical.FeedRange, parsed)
	require.Equal(t, logical.FeedRange.minInclusive, logical.FeedRange.maxExclusive)
	prefix, err := container.GetFeedRangeForPartitionKey(t.Context(), NewPartitionKeyString("synthetic"), nil)
	require.NoError(t, err)
	require.NotEqual(t, prefix.FeedRange.minInclusive, prefix.FeedRange.maxExclusive)
	parsedPrefix, err := ParseFeedRange(prefix.FeedRange.String())
	require.NoError(t, err)
	require.Equal(t, prefix.FeedRange, parsedPrefix)
	require.NoError(t, container.database.client.Close())
	for _, value := range append(discovered.FeedRanges, logical.FeedRange, prefix.FeedRange) {
		parsed, err := ParseFeedRange(value.String())
		require.NoError(t, err, "values must outlive the discovery client")
		require.Equal(t, value, parsed)
	}
}

func TestNativeFeedRangeListCopyEmpty(t *testing.T) {
	discovered, err := copyFeedRangeEntries(0, nil)
	require.NoError(t, err)
	require.NotNil(t, discovered)
	require.Empty(t, discovered)
	discovered, err = copyFeedRangeEntries(^uintptr(0), nil)
	require.Nil(t, discovered)
	require.ErrorContains(t, err, "invalid native feed range count")
	value, err := copyNativeFeedRange(nil)
	require.Zero(t, value)
	require.Error(t, err)

	// The routing service always reports at least one range, so lay out the borrowed native list.
	discovered, err = inspectNativeFeedRangeList(nil, 0, true)
	require.NoError(t, err, "a native empty list is a successful discovery")
	require.NotNil(t, discovered)
	require.Empty(t, discovered)
	discovered, err = inspectNativeFeedRangeList(nil, 1, true)
	require.Nil(t, discovered)
	require.ErrorContains(t, err, "nil array")
	discovered, err = inspectNativeFeedRangeList([][2]string{{"", "3f"}, {"3F", "FF"}}, 2, false)
	require.NoError(t, err)
	require.Len(t, discovered, 2)
	require.Equal(t, "", discovered[0].minInclusive)
	require.Equal(t, "3F", discovered[0].maxExclusive)
	discovered, err = inspectNativeFeedRangeList([][2]string{{"FF", "00"}}, 1, false)
	require.Nil(t, discovered)
	require.ErrorContains(t, err, "minimum exceeds maximum")
}

func TestNativeFeedRangeDiscoveryCancellationDrainsLateList(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	container := service.container(t, "items")
	entered, proceed := make(chan struct{}), make(chan struct{})
	var enteredOnce, proceedOnce sync.Once
	unblock := func() { proceedOnce.Do(func() { close(proceed) }) }
	defer unblock()
	service.setRoutingHook(func(http.ResponseWriter, *http.Request) bool {
		enteredOnce.Do(func() { close(entered) })
		<-proceed
		return false
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		response, err := container.GetFeedRanges(ctx, &GetFeedRangesOptions{ForceRefresh: true})
		if response.Response != (Response{}) || response.FeedRanges != nil {
			finished <- fmt.Errorf("canceled discovery returned ranges")
			return
		}
		finished <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("discovery did not reach native routing request")
	}
	cancel()
	select {
	case err := <-finished:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("discovery did not abandon its Go wait")
	}
	waiting := make(chan struct{})
	container.database.client.driver.beforePendingWait = func() { close(waiting) }
	closed := make(chan error, 1)
	go func() { closed <- container.database.client.Close() }()
	select {
	case <-waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("client did not reach pending discovery cleanup")
	}
	select {
	case err := <-closed:
		t.Fatalf("client freed native resources before discovery delivery: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	unblock()
	select {
	case err := <-closed:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("late discovery list was not drained")
	}
}

func TestNativeFeedRangeDiscoveryHonorsClientTimeout(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	timeout := time.Second
	credential, err := NewKeyCredential(emulatorKey)
	require.NoError(t, err)
	client, err := NewClientWithKey(t.Context(), service.url, credential,
		&ClientOptions{Operation: OperationOptions{EndToEndTimeout: &timeout}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	container, err := client.NewContainer(t.Context(), "db", "items")
	require.NoError(t, err)

	entered, proceed := make(chan struct{}), make(chan struct{})
	var enteredOnce, proceedOnce sync.Once
	unblock := func() { proceedOnce.Do(func() { close(proceed) }) }
	defer unblock()
	service.setRoutingHook(func(http.ResponseWriter, *http.Request) bool {
		enteredOnce.Do(func() { close(entered) })
		<-proceed
		return false
	})
	finished := make(chan error, 1)
	go func() {
		_, err := container.GetFeedRanges(t.Context(), &GetFeedRangesOptions{ForceRefresh: true})
		finished <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("discovery did not reach native routing request")
	}
	select {
	case err := <-finished:
		// The Go context and the driver share one budget; a delivered native timeout is kept.
		if !errors.Is(err, context.DeadlineExceeded) {
			var cosmosErr *Error
			require.ErrorAs(t, err, &cosmosErr)
			require.Equal(t, CodeClientOperationTimeout, cosmosErr.Code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("discovery did not honor the client timeout")
	}
}

func TestNativeFeedRangeDiscoveryFailedRefreshUsesCachedRanges(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	container := service.container(t, "items")
	cached, err := container.GetFeedRanges(t.Context(), nil)
	require.NoError(t, err)
	reads := service.routingReads.Load()
	service.setRoutingHook(func(w http.ResponseWriter, _ *http.Request) bool {
		w.Header().Set("x-ms-substatus", "1001")
		w.Header().Set("x-ms-retry-after-ms", "25")
		w.Header().Set("ETag", "routing-failure")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"code":"BadRequest","message":"synthetic routing failure"}`)
		return true
	})
	response, err := container.GetFeedRanges(t.Context(), &GetFeedRangesOptions{ForceRefresh: true})
	require.NoError(t, err, "native cached-success limitation: https://github.com/Azure/azure-sdk-for-rust/issues/5637")
	require.Greater(t, service.routingReads.Load(), reads)
	require.Equal(t, cached.FeedRanges, response.FeedRanges)
}

func TestNativeFeedRangeColdTopologyFailure(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	service.setRoutingHook(func(w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"code":"BadRequest","message":"synthetic cold routing failure"}`)
		return true
	})
	credential, err := NewKeyCredential(emulatorKey)
	require.NoError(t, err)
	client, err := NewClientWithKey(t.Context(), service.url, credential, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	container, err := client.NewContainer(t.Context(), "db", "items")
	require.Nil(t, container)
	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeClientError, cosmosErr.Code)
	require.Equal(t, http.StatusServiceUnavailable, cosmosErr.StatusCode)
	require.Equal(t, 20305, cosmosErr.SubStatus)
	require.Greater(t, service.routingReads.Load(), int64(0))
}

func TestNativeFeedRangeDiscoveryConcurrentClose(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	container := service.container(t, "items")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := container.GetFeedRanges(t.Context(), &GetFeedRangesOptions{ForceRefresh: true})
			if err == nil {
				assert.Len(t, result.FeedRanges, 2)
			} else {
				var cosmosErr *Error
				if assert.ErrorAs(t, err, &cosmosErr) {
					assert.Equal(t, CodeClientClosed, cosmosErr.Code)
				}
				assert.Zero(t, result)
			}
		}()
	}
	require.NoError(t, container.database.client.Close())
	wg.Wait()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	result, err := container.GetFeedRanges(canceled, nil)
	require.Zero(t, result)
	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeClientClosed, cosmosErr.Code)
}
