// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build azcosmos_native_preview && cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

package azcosmos

/*
#cgo CFLAGS: -DAZCOSMOS_NATIVE_PREVIEW
#include <stdlib.h>
#include "azurecosmosdriver.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

func setNativeFeedPartitionKey(request *C.cosmos_operation_request_t, _ *C.cosmos_container_ref_t, key PartitionKey) (func(), C.cosmos_status_code_t) {
	components, freeComponents := key.toNative()
	request.partition_key_components = components
	request.partition_key_len = key.partitionKeyLen()
	return freeComponents, 0
}

func setNativeFeedRange(request *C.cosmos_operation_request_t, feedRange FeedRange) (func(), C.cosmos_status_code_t) {
	min := C.CString(feedRange.MinInclusive())
	max := C.CString(feedRange.MaxExclusive())
	nativeRange := (*C.cosmos_feed_range_t)(C.malloc(C.size_t(C.sizeof_cosmos_feed_range_t)))
	if min == nil || max == nil || nativeRange == nil {
		C.free(unsafe.Pointer(min))
		C.free(unsafe.Pointer(max))
		C.free(unsafe.Pointer(nativeRange))
		return func() {}, C.cosmos_status_code_t(500 << 16)
	}
	nativeRange.min_inclusive = C.cosmos_string_view_t{
		data: (*C.uint8_t)(unsafe.Pointer(min)), len: C.uintptr_t(len(feedRange.MinInclusive())),
	}
	nativeRange.max_exclusive = C.cosmos_string_view_t{
		data: (*C.uint8_t)(unsafe.Pointer(max)), len: C.uintptr_t(len(feedRange.MaxExclusive())),
	}
	request.feed_range = nativeRange
	return func() {
		C.free(unsafe.Pointer(nativeRange))
		C.free(unsafe.Pointer(min))
		C.free(unsafe.Pointer(max))
	}, 0
}

func inspectNativeFeedRange(request *C.cosmos_operation_request_t) (bool, string, string, error) {
	if request.feed_range == nil {
		return false, "", "", nil
	}
	copyBound := func(view C.cosmos_string_view_t) (string, error) {
		if view.data == nil || uint64(view.len) > uint64(int(^uint(0)>>1)) {
			return "", errors.New("azcosmos: invalid native feed range bound")
		}
		return string(unsafe.Slice((*byte)(unsafe.Pointer(view.data)), int(view.len))), nil
	}
	min, err := copyBound(request.feed_range.min_inclusive)
	if err != nil {
		return false, "", "", err
	}
	max, err := copyBound(request.feed_range.max_exclusive)
	if err != nil {
		return false, "", "", err
	}
	return true, min, max, nil
}
