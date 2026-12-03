// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build azcosmos_native_preview && cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

package azcosmos

/*
#include <stdlib.h>
#include "azurecosmosdriver.h"
*/
import "C"

import (
	"context"
	"errors"
	"unsafe"
)

func (c *ContainerClient) getFeedRanges(ctx context.Context, forceRefresh bool) (GetFeedRangesResponse, error) {
	client := c.database.client
	ctx, release, err := client.queryContext(ctx, OperationOptions{})
	if err != nil {
		return GetFeedRangesResponse{}, err
	}
	defer release()
	driver, container, _, err := client.resolveFeedScope(ctx, c.database.id, c.id, PartitionKey{}, true, OperationOptions{})
	if err != nil {
		return GetFeedRangesResponse{}, err
	}
	defer C.cosmos_container_ref_free(container)
	var refresh C.uint8_t
	if forceRefresh {
		refresh = 1
	}
	result, err := client.driver.awaitCompletion(ctx, "discovering feed ranges",
		func(queue *C.cosmos_completion_queue_t, cookie C.intptr_t, status *C.cosmos_status_code_t) *C.cosmos_operation_handle_t {
			return C.cosmos_container_read_feed_ranges_submit(driver, container, refresh, queue, cookie, status)
		})
	if err != nil {
		return GetFeedRangesResponse{}, err
	}
	if result.err != nil {
		return GetFeedRangesResponse{}, result.err
	}
	if result.feedRanges == nil {
		return GetFeedRangesResponse{}, setupChargeError(errors.New("azcosmos: discovery completion has no feed range list"), result.response.Response, "discovering feed ranges")
	}
	return GetFeedRangesResponse{Response: result.response.Response, FeedRanges: result.feedRanges}, nil
}

func (c *ContainerClient) getFeedRangeForPartitionKey(ctx context.Context, partitionKey PartitionKey) (FeedRangeResponse, error) {
	_, container, setup, err := c.database.client.resolveFeedScope(ctx, c.database.id, c.id, partitionKey, false, OperationOptions{})
	if err != nil {
		return FeedRangeResponse{}, addSetupCharge(err, setup, "constructing partition key feed range")
	}
	defer C.cosmos_container_ref_free(container)
	components, freeComponents := partitionKey.toNative()
	defer freeComponents()
	var pk *C.cosmos_partition_key_t
	if status := C.cosmos_partition_key_create(components, partitionKey.partitionKeyLen(), &pk); status != 0 {
		return FeedRangeResponse{}, addSetupCharge(statusError(status, nil, "constructing partition key"), setup, "constructing partition key feed range")
	}
	defer C.cosmos_partition_key_free(pk)
	var owned C.cosmos_feed_range_owned_t
	if status := C.cosmos_feed_range_for_partition_key(container, pk, &owned); status != 0 {
		return FeedRangeResponse{}, addSetupCharge(statusError(status, nil, "constructing partition key feed range"), setup, "constructing partition key feed range")
	}
	defer C.cosmos_bytes_free(owned.storage)
	result, err := copyNativeFeedRange(&owned._range)
	if err != nil {
		return FeedRangeResponse{}, addSetupCharge(err, setup, "copying partition key feed range")
	}
	return FeedRangeResponse{Response: setup, FeedRange: result}, nil
}

func copyFeedRangeEntries(count uintptr, read func(int) (FeedRange, error)) ([]FeedRange, error) {
	maxInt := uint64(int(^uint(0) >> 1))
	if uint64(count) > maxInt/uint64(unsafe.Sizeof(FeedRange{})) {
		return nil, errors.New("azcosmos: invalid native feed range count")
	}
	ranges := make([]FeedRange, int(count))
	for i := range ranges {
		value, err := read(i)
		if err != nil {
			return nil, err
		}
		ranges[i] = value
	}
	return ranges, nil
}

func copyNativeFeedRange(value *C.cosmos_feed_range_t) (FeedRange, error) {
	if value == nil {
		return FeedRange{}, errors.New("azcosmos: native completion has no feed range")
	}
	minInclusive, err := copyNativeFeedRangeBound(&value.min_inclusive)
	if err != nil {
		return FeedRange{}, err
	}
	maxExclusive, err := copyNativeFeedRangeBound(&value.max_exclusive)
	if err != nil {
		return FeedRange{}, err
	}
	return NewFeedRange(minInclusive, maxExclusive)
}

// copyNativeFeedRangeBound reads the view through native memory. An empty bound's data is
// non-NULL but may be dangling, so it must never be held in a Go pointer, which the runtime can
// reject as invalid while copying a goroutine stack.
func copyNativeFeedRangeBound(view *C.cosmos_string_view_t) (string, error) {
	if uintptr(unsafe.Pointer(view.data)) == 0 || uint64(view.len) > uint64(int(^uint(0)>>1)) {
		return "", errors.New("azcosmos: invalid native feed range bound")
	}
	if view.len == 0 {
		return "", nil
	}
	return string(unsafe.Slice((*byte)(unsafe.Pointer(view.data)), int(view.len))), nil
}

// copyNativeFeedRangeList copies a borrowed discovery list. An empty list is a successful,
// non-nil result.
func copyNativeFeedRangeList(list *C.cosmos_feed_range_list_t) ([]FeedRange, error) {
	count := list.count
	maxInt := uint64(int(^uint(0) >> 1))
	if uint64(count) > maxInt/uint64(unsafe.Sizeof(C.cosmos_feed_range_t{})) {
		return nil, errors.New("azcosmos: invalid native feed range count")
	}
	length := int(count)
	if length > 0 && list.ranges == nil {
		return nil, errors.New("azcosmos: native feed range list has a nil array")
	}
	var entries []C.cosmos_feed_range_t
	if length > 0 {
		entries = unsafe.Slice(list.ranges, length)
	}
	return copyFeedRangeEntries(uintptr(count), func(i int) (FeedRange, error) {
		return copyNativeFeedRange(&entries[i])
	})
}

func translateFeedRanges(completion *C.cosmos_completion_t, result *completionResult) {
	list := C.cosmos_completion_feed_ranges(completion)
	if list == nil {
		return
	}
	if result.err != nil {
		return
	}
	// List entries and bounds are borrowed until the owning completion is freed.
	ranges, err := copyNativeFeedRangeList(list)
	if err != nil {
		result.err = setupChargeError(err, result.response.Response, "copying feed ranges")
		return
	}
	result.feedRanges = ranges
}

// inspectNativeFeedRangeList copies a list laid out in native memory exactly as the driver lends
// it, without the routing service, which always reports at least one range. count must equal
// len(bounds) unless nilArray describes a list with no entry array.
func inspectNativeFeedRangeList(bounds [][2]string, count uintptr, nilArray bool) ([]FeedRange, error) {
	if !nilArray && count != uintptr(len(bounds)) {
		return nil, errors.New("azcosmos: inspected feed range count must match its entries")
	}
	var text []unsafe.Pointer
	defer func() {
		for _, memory := range text {
			C.free(memory)
		}
	}()
	view := func(value string) C.cosmos_string_view_t {
		// Allocate at least one byte so an empty bound has a non-NULL pointer, as the driver's does.
		memory := C.malloc(C.size_t(max(1, len(value))))
		text = append(text, memory)
		copy(unsafe.Slice((*byte)(memory), len(value)), value)
		return C.cosmos_string_view_t{data: (*C.uint8_t)(memory), len: C.uintptr_t(len(value))}
	}
	var list C.cosmos_feed_range_list_t
	list.count = C.uintptr_t(count)
	if !nilArray && len(bounds) > 0 {
		memory := C.malloc(C.size_t(len(bounds)) * C.size_t(unsafe.Sizeof(C.cosmos_feed_range_t{})))
		text = append(text, memory)
		entries := unsafe.Slice((*C.cosmos_feed_range_t)(memory), len(bounds))
		for i, bound := range bounds {
			entries[i] = C.cosmos_feed_range_t{min_inclusive: view(bound[0]), max_exclusive: view(bound[1])}
		}
		list.ranges = &entries[0]
	}
	return copyNativeFeedRangeList(&list)
}
