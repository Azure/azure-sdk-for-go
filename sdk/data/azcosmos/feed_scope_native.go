// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && ((darwin && !ios && arm64) || (linux && !android && (amd64 || arm64)))

package azcosmos

/*
#include <stdlib.h>
#include "azurecosmosdriver.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

// setNativeFeedPartitionKey scopes request to key. Native 0.4.0 carries a logical or hierarchical
// prefix scope by the partition key itself and requires feed_range to stay NULL: a range of
// effective-partition-key bounds would drop the logical identity. The key components are
// validated by the driver at submit time and must stay allocated until the returned release
// function runs. Callers validate that key is non-empty first, because an empty key would
// otherwise read as the full range.
func setNativeFeedPartitionKey(request *C.cosmos_operation_request_t, _ *C.cosmos_container_ref_t, key PartitionKey) (func(), C.cosmos_status_code_t) {
	components, freeComponents := key.toNative()
	request.partition_key_components = components
	request.partition_key_len = key.partitionKeyLen()
	return freeComponents, 0
}

var allocateNativeFeedRangeBounds = func() unsafe.Pointer {
	return C.calloc(1, C.size_t(C.sizeof_cosmos_feed_range_t))
}

// setNativeFeedRange scopes request to the bounds of feedRange. The driver rejects a request that
// carries both bounds and a partition key, so this refuses to run on one that already has either.
// The bounds live in C memory as counted views, with a non-NULL pointer even for the empty minimum.
// The driver copies them before submit returns, so the returned release function only has to run
// after submission, even when the status is non-zero.
func setNativeFeedRange(request *C.cosmos_operation_request_t, feedRange FeedRange) (func(), C.cosmos_status_code_t, error) {
	if request.feed_range != nil || request.partition_key != nil ||
		request.partition_key_components != nil || request.partition_key_len != 0 {
		return func() {}, C.cosmos_status_code_t((400 << 16) | C.COSMOS_SUB_STATUS_CLIENT_FFI_INVALID_OPTION_VALUE), nil
	}
	minInclusive, freeMin := toNativeString(feedRange.minInclusive)
	maxExclusive, freeMax := toNativeString(feedRange.maxExclusive)
	bounds := (*C.cosmos_feed_range_t)(allocateNativeFeedRangeBounds())
	if bounds == nil {
		C.free(freeMin)
		C.free(freeMax)
		return func() {}, 0, &Error{
			Code:    CodeClientError,
			Message: "azcosmos: allocating native feed range bounds failed",
		}
	}
	bounds.min_inclusive, bounds.max_exclusive = minInclusive, maxExclusive
	request.feed_range = bounds
	return func() {
		C.free(unsafe.Pointer(bounds))
		C.free(freeMin)
		C.free(freeMax)
	}, 0, nil
}

// inspectNativeFeedRange copies the feed-range bounds a built request carries.
func inspectNativeFeedRange(request *C.cosmos_operation_request_t) (bool, string, string, error) {
	if request.feed_range == nil {
		return false, "", "", nil
	}
	minInclusive, err := copyNativeFeedRangeBound(&request.feed_range.min_inclusive)
	if err != nil {
		return false, "", "", err
	}
	maxExclusive, err := copyNativeFeedRangeBound(&request.feed_range.max_exclusive)
	if err != nil {
		return false, "", "", err
	}
	return true, minInclusive, maxExclusive, nil
}

// inspectNativeFeedRangeConflicts applies feedRange to a request that already carries key and to
// one that already carries bounds, and reports how each attempt ended. A refused attempt must
// leave the request exactly as it was.
func inspectNativeFeedRangeConflicts(key PartitionKey, feedRange FeedRange) (afterKey, afterBounds error, boundsKept bool) {
	var keyed C.cosmos_operation_request_t
	releaseKey, status := setNativeFeedPartitionKey(&keyed, nil, key)
	defer releaseKey()
	if status != 0 {
		return statusError(status, nil, "scoping key"), nil, false
	}
	releaseConflict, status, err := setNativeFeedRange(&keyed, feedRange)
	defer releaseConflict()
	if err != nil {
		afterKey = err
	} else {
		afterKey = statusError(status, nil, "scoping feed range after key")
	}
	if keyed.feed_range != nil {
		afterKey = errors.Join(afterKey, errors.New("feed range attached to a keyed request"))
	}

	var bounded C.cosmos_operation_request_t
	releaseBounds, status, err := setNativeFeedRange(&bounded, feedRange)
	defer releaseBounds()
	if err != nil {
		return afterKey, err, false
	}
	if status != 0 {
		return afterKey, statusError(status, nil, "scoping feed range"), false
	}
	first := bounded.feed_range
	releaseRepeat, status, err := setNativeFeedRange(&bounded, feedRange)
	defer releaseRepeat()
	if err != nil {
		return afterKey, err, false
	}
	return afterKey, statusError(status, nil, "scoping feed range twice"), bounded.feed_range == first
}

// nativePartitionScope is the scope a built feed request carries, in Go types.
type nativePartitionScope struct {
	components   []nativePartitionKeyComponent
	hasHandle    bool
	hasFeedRange bool
}

func inspectNativeScope(request *C.cosmos_operation_request_t) nativePartitionScope {
	return nativePartitionScope{
		components:   readNativePartitionKey(request.partition_key_components, int(request.partition_key_len)),
		hasHandle:    request.partition_key != nil,
		hasFeedRange: request.feed_range != nil,
	}
}

func inspectNativePartitionScopedQuery(req *queryRequest) (nativePartitionScope, error) {
	request, release, status, err := buildNativeQueryRequest(req, req.options.Operation, nil)
	defer release()
	if err != nil {
		return nativePartitionScope{}, err
	}
	if status != 0 {
		return nativePartitionScope{}, statusError(status, nil, "inspecting query scope")
	}
	return inspectNativeScope(&request), nil
}

func inspectNativePartitionScopedChangeFeed(req *changeFeedRequest) (nativePartitionScope, error) {
	request, release, status, err := buildNativeChangeFeedRequest(req, nil)
	defer release()
	if err != nil {
		return nativePartitionScope{}, err
	}
	if status != 0 {
		return nativePartitionScope{}, statusError(status, nil, "inspecting change feed scope")
	}
	return inspectNativeScope(&request.operation), nil
}

// nativeCursorRequestABI is what the linked driver stamps on a freshly initialized cursor request.
type nativeCursorRequestABI struct {
	abiVersion, structSize, goSize uint32
}

func inspectNativeCursorRequestABI() nativeCursorRequestABI {
	var request C.cosmos_cursor_request_t
	C.cosmos_cursor_request_init(&request) //nolint:gocritic // dupSubExpr targets cgo-generated code.
	return nativeCursorRequestABI{
		abiVersion: uint32(request.abi_version), structSize: uint32(request.struct_size_bytes),
		goSize: uint32(unsafe.Sizeof(request)),
	}
}
