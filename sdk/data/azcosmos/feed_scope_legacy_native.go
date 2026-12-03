// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build !azcosmos_native_preview && cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

package azcosmos

/*
#include "azurecosmosdriver.h"
*/
import "C"

// setNativeFeedPartitionKey scopes request to key through an opaque native feed-range handle.
// The returned release function frees everything the request borrows and must run after the
// request is submitted, even when the status is non-zero.
func setNativeFeedPartitionKey(request *C.cosmos_operation_request_t, container *C.cosmos_container_ref_t, key PartitionKey) (func(), C.cosmos_status_code_t) {
	components, freeComponents := key.toNative()
	var pk *C.cosmos_partition_key_t
	if status := C.cosmos_partition_key_create(components, key.partitionKeyLen(), &pk); status != 0 { //nolint:gocritic // dupSubExpr targets cgo-generated code.
		return freeComponents, status
	}
	var feedRange *C.cosmos_feed_range_t
	status := C.cosmos_feed_range_for_partition_key(container, pk, &feedRange) //nolint:gocritic // dupSubExpr targets cgo-generated code.
	release := func() {
		C.cosmos_feed_range_free(feedRange)
		C.cosmos_partition_key_free(pk)
		freeComponents()
	}
	if status == 0 {
		request.feed_range = feedRange
	}
	return release, status
}

// nativeFeedRangeScopeSupport rejects raw feed-range scopes before any native round trip:
// native v0.3.0 has no ABI for them.
func nativeFeedRangeScopeSupport() error { return feedRangeSupportError() }

// setNativeFeedRange never submits a raw range here. Callers that skip the support check still
// fail with a client error instead of silently reading the full container.
func setNativeFeedRange(_ *C.cosmos_operation_request_t, _ FeedRange) (func(), C.cosmos_status_code_t) {
	return func() {}, C.cosmos_status_code_t((400 << 16) | C.COSMOS_SUB_STATUS_CLIENT_FFI_INVALID_OPTION_VALUE)
}

// inspectNativeFeedRange reports whether request carries a feed-range handle, which is how this
// build scopes a partition key. It never carries raw bounds.
func inspectNativeFeedRange(request *C.cosmos_operation_request_t) (bool, string, string, error) {
	return request.feed_range != nil, "", "", nil
}
