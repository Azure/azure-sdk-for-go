// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build azcosmos_native_preview && cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

package azcosmos

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNativeFeedRangeDiscoveryAndPartitionKeyOwnership(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	container := service.container(t, "hierarchical")
	discovered, err := container.GetFeedRanges(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, discovered.FeedRanges, 2)
	require.Equal(t, "", discovered.FeedRanges[0].MinInclusive())
	require.Equal(t, "80", discovered.FeedRanges[0].MaxExclusive())
	require.Equal(t, "80", discovered.FeedRanges[1].MinInclusive())
	require.Equal(t, "FF", discovered.FeedRanges[1].MaxExclusive())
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
	logical, err := container.GetFeedRangeForPartitionKey(t.Context(), key)
	require.NoError(t, err)
	require.Equal(t, 3.5, logical.RequestCharge)
	parsed, err := ParseFeedRange(logical.FeedRange.String())
	require.NoError(t, err)
	require.Equal(t, logical.FeedRange, parsed)
	require.Equal(t, logical.FeedRange.MinInclusive(), logical.FeedRange.MaxExclusive())
	prefix, err := container.GetFeedRangeForPartitionKey(t.Context(), NewPartitionKeyString("synthetic"))
	require.NoError(t, err)
	require.NotEqual(t, prefix.FeedRange.MinInclusive(), prefix.FeedRange.MaxExclusive())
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

func TestNativeFeedRangeQueryAndChangeFeedScopeBindings(t *testing.T) {
	for _, bounds := range [][2]string{{"", "40"}, {"20", "40"}} {
		value, err := NewFeedRange(bounds[0], bounds[1])
		require.NoError(t, err)
		scope := NewFeedScopeForFeedRange(value)

		query, err := newQueryRequest(NewQuery("SELECT * FROM c"), scope, nil)
		require.NoError(t, err)
		queryNative, err := inspectNativeFullQuery(&query)
		require.NoError(t, err)
		require.False(t, queryNative.full)
		require.True(t, queryNative.hasRange)
		require.Zero(t, queryNative.partitionKeys)
		require.Equal(t, bounds[0], queryNative.minInclusive)
		require.Equal(t, bounds[1], queryNative.maxExclusive)

		feed, err := newChangeFeedRequest(scope, NewChangeFeedStartFromBeginning(), nil)
		require.NoError(t, err)
		feedNative, err := inspectNativeFullChangeFeed(&feed)
		require.NoError(t, err)
		require.False(t, feedNative.full)
		require.True(t, feedNative.hasRange)
		require.Zero(t, feedNative.partitionKeys)
		require.Equal(t, bounds[0], feedNative.minInclusive)
		require.Equal(t, bounds[1], feedNative.maxExclusive)
	}

	keyScope := NewFeedScopeForPartitionKey(NewPartitionKeyString("tenant").AppendString("item"))
	query, err := newQueryRequest(NewQuery("SELECT * FROM c"), keyScope, nil)
	require.NoError(t, err)
	queryNative, err := inspectNativeFullQuery(&query)
	require.NoError(t, err)
	require.False(t, queryNative.full)
	require.False(t, queryNative.hasRange)
	require.Equal(t, 2, queryNative.partitionKeys)

	feed, err := newChangeFeedRequest(keyScope, NewChangeFeedStartFromBeginning(), nil)
	require.NoError(t, err)
	feedNative, err := inspectNativeFullChangeFeed(&feed)
	require.NoError(t, err)
	require.False(t, feedNative.full)
	require.False(t, feedNative.hasRange)
	require.Equal(t, 2, feedNative.partitionKeys)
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
		require.ErrorIs(t, err, context.DeadlineExceeded)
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
				require.Len(t, result.FeedRanges, 2)
			} else {
				var cosmosErr *Error
				require.ErrorAs(t, err, &cosmosErr)
				require.Equal(t, CodeClientClosed, cosmosErr.Code)
				require.Zero(t, result)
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
