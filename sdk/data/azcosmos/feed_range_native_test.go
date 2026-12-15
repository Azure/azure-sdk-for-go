// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

package azcosmos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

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

func TestNativeFeedRangeAllocationFailure(t *testing.T) {
	allocate := allocateNativeFeedRangeBounds
	allocateNativeFeedRangeBounds = func() unsafe.Pointer { return nil }
	t.Cleanup(func() { allocateNativeFeedRangeBounds = allocate })

	feedRange, err := newFeedRange("20", "40")
	require.NoError(t, err)
	req, err := newQueryRequest(NewQuery("SELECT * FROM c"), NewFeedScopeForFeedRange(feedRange), nil)
	require.NoError(t, err)

	_, err = inspectNativePartitionScopedQuery(&req)
	require.ErrorContains(t, err, "allocating native feed range bounds failed")
	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeClientError, cosmosErr.Code)

	changeFeed, err := newChangeFeedRequest(NewFeedScopeForFeedRange(feedRange), NewChangeFeedStartFromBeginning(), nil)
	require.NoError(t, err)
	_, err = inspectNativePartitionScopedChangeFeed(&changeFeed)
	require.ErrorContains(t, err, "allocating native feed range bounds failed")
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeClientError, cosmosErr.Code)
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

func TestNativeFeedRangeQueryAndChangeFeedScopeBindings(t *testing.T) {
	for _, bounds := range [][2]string{{"", "40"}, {"20", "40"}, {"40", "40"}} {
		value, err := newFeedRange(bounds[0], bounds[1])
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

func TestNativeFeedRangeScopeIsExclusiveWithPartitionKey(t *testing.T) {
	value, err := newFeedRange("20", "40")
	require.NoError(t, err)
	afterKey, afterBounds, boundsKept := inspectNativeFeedRangeConflicts(NewPartitionKeyString("tenant").AppendString("item"), value)
	for _, err := range []error{afterKey, afterBounds} {
		var cosmosErr *Error
		require.ErrorAs(t, err, &cosmosErr, "the driver rejects bounds together with a partition key, so Go must not build both")
		require.Equal(t, http.StatusBadRequest, cosmosErr.StatusCode)
		require.Equal(t, 20353, cosmosErr.SubStatus)
	}
	require.True(t, boundsKept, "a refused scope must leave the request's bounds untouched")
}

func scopedItemID(t *testing.T, item []byte) string {
	t.Helper()
	var envelope struct {
		Current struct {
			ID string `json:"id"`
		} `json:"current"`
	}
	require.NoError(t, json.Unmarshal(item, &envelope))
	return envelope.Current.ID
}

type scopedDocument struct {
	ID string `json:"id"`
}

func scopedChangeID(t *testing.T, item ChangeFeedItem[scopedDocument]) string {
	t.Helper()
	require.NotNil(t, item.Current)
	return item.Current.ID
}

// readScopedChangeFeed reads from the beginning until the scope reports no further changes.
func readScopedChangeFeed(t *testing.T, container *ContainerClient, scope FeedScope) []string {
	t.Helper()
	pager := container.NewChangeFeedPager[scopedDocument](scope, NewChangeFeedStartFromBeginning(), nil)
	defer func() { require.NoError(t, pager.Close()) }()
	var ids []string
	for range 8 {
		page, err := pager.NextPage(t.Context())
		require.NoError(t, err)
		if page.StatusCode == http.StatusNotModified {
			return ids
		}
		for _, item := range page.Items {
			ids = append(ids, scopedChangeID(t, item))
		}
	}
	t.Fatal("the scoped change feed never became idle")
	return nil
}

func readScopedQuery(t *testing.T, container *ContainerClient, scope FeedScope) []string {
	t.Helper()
	pager := container.NewQueryItemsPager[json.RawMessage](NewQuery("SELECT * FROM c"), scope, nil)
	defer func() { require.NoError(t, pager.Close()) }()
	var ids []string
	for range 8 {
		if !pager.More() {
			return ids
		}
		page, err := pager.NextPage(t.Context())
		require.NoError(t, err)
		for _, item := range page.Items {
			ids = append(ids, scopedItemID(t, item))
		}
	}
	t.Fatal("the scoped query never finished")
	return nil
}

// scopedWire is the physical-range targeting one scoped /docs request carried.
type scopedWire struct{ rangeID, startEPK, endEPK string }

func scopedWireSince(service *changeFeedContractService, before int) []scopedWire {
	var wire []scopedWire
	for _, header := range service.observed()[before:] {
		if header.Get("x-ms-documentdb-partitionkey") != "" {
			wire = append(wire, scopedWire{rangeID: "partition-key-header"})
			continue
		}
		wire = append(wire, scopedWire{
			rangeID:  changeFeedContractRangeID(header),
			startEPK: header.Get("x-ms-start-epk"),
			endEPK:   header.Get("x-ms-end-epk"),
		})
	}
	return wire
}

func TestNativeScopedReadsTargetOnlyTheDiscoveredRange(t *testing.T) {
	reads := map[string]func(*testing.T, *ContainerClient, FeedScope) []string{
		"change-feed": readScopedChangeFeed,
		"query":       readScopedQuery,
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			service := newChangeFeedContractService(t, 2, false)
			service.rangeItems = true
			container := service.container(t, "items")
			discovered, err := container.GetFeedRanges(t.Context(), nil)
			require.NoError(t, err)
			require.Len(t, discovered.FeedRanges, 2)
			for i, value := range discovered.FeedRanges {
				before := len(service.observed())
				require.Equal(t, []string{fmt.Sprintf("range-%d", i)}, read(t, container, NewFeedScopeForFeedRange(value)))
				wire := scopedWireSince(service, before)
				require.NotEmpty(t, wire)
				for _, request := range wire {
					require.Equal(t, scopedWire{rangeID: fmt.Sprint(i)}, request,
						"an exact physical range selects only its id: no partition key, no EPK clipping, no other range")
				}
			}
		})
	}
}

func TestNativeScopedReadsClipToTheRequestedInterval(t *testing.T) {
	for name, read := range map[string]func(*testing.T, *ContainerClient, FeedScope) []string{
		"change-feed": readScopedChangeFeed,
		"query":       readScopedQuery,
	} {
		t.Run(name, func(t *testing.T) {
			service := newChangeFeedContractService(t, 2, false)
			service.rangeItems = true
			container := service.container(t, "items")
			_, err := container.GetFeedRanges(t.Context(), nil)
			require.NoError(t, err)

			inside, err := newFeedRange("20", "60")
			require.NoError(t, err)
			before := len(service.observed())
			require.Equal(t, []string{"range-0"}, read(t, container, NewFeedScopeForFeedRange(inside)))
			for _, request := range scopedWireSince(service, before) {
				require.Equal(t, scopedWire{rangeID: "0", startEPK: "20", endEPK: "60"}, request)
			}

			spanning, err := newFeedRange("40", "C0")
			require.NoError(t, err)
			before = len(service.observed())
			require.ElementsMatch(t, []string{"range-0", "range-1"}, read(t, container, NewFeedScopeForFeedRange(spanning)))
			clipped := make(map[string]scopedWire)
			for _, request := range scopedWireSince(service, before) {
				clipped[request.rangeID] = request
			}
			require.Equal(t, map[string]scopedWire{
				"0": {rangeID: "0", startEPK: "40", endEPK: "80"},
				"1": {rangeID: "1", startEPK: "80", endEPK: "C0"},
			}, clipped, "a range spanning two physical ranges is clipped to each one's boundary")
		})
	}
}

func TestNativeScopedReadsUsePartitionKeyPrefixRange(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	service.rangeItems = true
	container := service.container(t, "hierarchical")
	prefix, err := container.GetFeedRangeForPartitionKey(t.Context(), NewPartitionKeyString("synthetic"), nil)
	require.NoError(t, err)
	require.NotEqual(t, prefix.FeedRange.minInclusive, prefix.FeedRange.maxExclusive)
	before := len(service.observed())
	require.Equal(t, []string{"range-0"}, readScopedChangeFeed(t, container, NewFeedScopeForFeedRange(prefix.FeedRange)))
	for _, request := range scopedWireSince(service, before) {
		require.Equal(t, scopedWire{rangeID: "0", startEPK: prefix.FeedRange.minInclusive, endEPK: prefix.FeedRange.maxExclusive}, request,
			"a prefix range reads its EPK interval; logical key identity is not sent")
	}
}

func TestNativeScopedReadsRejectEPKPointRange(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	container := service.container(t, "hierarchical")
	point, err := container.GetFeedRangeForPartitionKey(t.Context(), NewPartitionKeyString("synthetic").AppendString("category").AppendString("item"), nil)
	require.NoError(t, err)
	require.Equal(t, point.FeedRange.minInclusive, point.FeedRange.maxExclusive)
	scope := NewFeedScopeForFeedRange(point.FeedRange)

	feed := container.NewChangeFeedPager[scopedDocument](scope, NewChangeFeedStartFromBeginning(), nil)
	defer func() { require.NoError(t, feed.Close()) }()
	_, err = feed.NextPage(t.Context())
	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr, "the driver does not read an empty EPK point as a scope")

	query := container.NewQueryItemsPager[json.RawMessage](NewQuery("SELECT * FROM c"), scope, nil)
	defer func() { require.NoError(t, query.Close()) }()
	_, err = query.NextPage(t.Context())
	require.ErrorAs(t, err, &cosmosErr)
	require.Empty(t, service.observed(), "a rejected point range must not widen into a data read")
}

func TestNativeScopedChangeFeedResumesWithTheSameRange(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	service.rangeItems = true
	container := service.container(t, "items")
	discovered, err := container.GetFeedRanges(t.Context(), nil)
	require.NoError(t, err)
	scope := NewFeedScopeForFeedRange(discovered.FeedRanges[1])

	pager := container.NewChangeFeedPager[scopedDocument](scope, NewChangeFeedStartFromBeginning(), nil)
	page, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	require.Equal(t, []string{"range-1"}, []string{scopedChangeID(t, page.Items[0])})
	token, err := pager.ContinuationToken(t.Context())
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(token, "c2."))
	require.NoError(t, pager.Close())
	require.NoError(t, container.database.client.Close())

	before := len(service.observed())
	fresh := service.container(t, "items")
	resumed := fresh.NewChangeFeedPager[scopedDocument](scope, NewChangeFeedStartFromBeginning(), &ChangeFeedOptions{Feed: FeedOptions{ContinuationToken: token}})
	defer func() { require.NoError(t, resumed.Close()) }()
	page, err = resumed.NextPage(t.Context())
	require.NoError(t, err)
	require.Equal(t, http.StatusNotModified, page.StatusCode, "the resumed scope must not replay the item it already delivered")
	require.Empty(t, page.Items)
	for _, header := range service.observed()[before:] {
		require.Equal(t, "1", changeFeedContractRangeID(header), "resume must stay on the checkpointed range")
		require.Equal(t, "position-1", header.Get("If-None-Match"))
	}
}

func TestNativeScopedChangeFeedSurvivesPhysicalRangeSplit(t *testing.T) {
	service := newChangeFeedContractService(t, 1, false)
	service.splitChildren = true
	service.rangeItems = true
	container := service.container(t, "items")
	discovered, err := container.GetFeedRanges(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, discovered.FeedRanges, 1)
	pager := container.NewChangeFeedPager[scopedDocument](NewFeedScopeForFeedRange(discovered.FeedRanges[0]), NewChangeFeedStartFromBeginning(), nil)
	defer func() { require.NoError(t, pager.Close()) }()
	page, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	require.Equal(t, "range-parent", scopedChangeID(t, page.Items[0]))

	service.setPhysicalRanges(2)
	var ids []string
	for range 6 {
		page, err = pager.NextPage(t.Context())
		require.NoError(t, err, "a split under a feed-range scope is handled by the native cursor")
		for _, item := range page.Items {
			ids = append(ids, scopedChangeID(t, item))
		}
		if len(ids) == 2 {
			break
		}
	}
	require.ElementsMatch(t, []string{"range-left", "range-right"}, ids, "the discovered range keeps covering both children")
	for _, header := range service.observed() {
		require.Empty(t, header.Get("x-ms-documentdb-partitionkey"))
	}
}

func TestNativeScopedChangeFeedCancellationPreservesCleanup(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	service.rangeItems = true
	container := service.container(t, "items")
	discovered, err := container.GetFeedRanges(t.Context(), nil)
	require.NoError(t, err)
	pager := container.NewChangeFeedPager[scopedDocument](NewFeedScopeForFeedRange(discovered.FeedRanges[0]), NewChangeFeedStartFromBeginning(), nil)
	defer func() { require.NoError(t, pager.Close()) }()
	_, err = pager.NextPage(t.Context())
	require.NoError(t, err)
	_, err = pager.NextPage(t.Context())
	require.NoError(t, err)

	cursor, ok := pager.cursor.(*nativeChangeFeedCursor)
	require.True(t, ok)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	delivered := false
	cursor.beforeCompletionWait = func(waiter chan cursorDelivery) {
		select {
		case completion := <-waiter:
			waiter <- completion
			delivered = true
			cancel()
		case <-ctx.Done():
		}
	}
	page, err := pager.NextPage(ctx)
	require.True(t, delivered, "completion and cancellation must both be ready")
	require.Zero(t, page)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, pager.More())
	require.Nil(t, cursor.handle)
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
