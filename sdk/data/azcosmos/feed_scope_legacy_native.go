// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build !azcosmos_native_preview && cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

package azcosmos

/*
#include <stdlib.h>
#define cosmos_feed_range_for_partition_key cosmos_feed_range_for_partition_key_preview
#include "azurecosmosdriver.h"
#undef cosmos_feed_range_for_partition_key
cosmos_status_code_t cosmos_feed_range_for_partition_key(const cosmos_container_ref_t *, const cosmos_partition_key_t *, cosmos_feed_range_t **);
void cosmos_feed_range_free(cosmos_feed_range_t *);
*/
import "C"

func setNativeFeedPartitionKey(request *C.cosmos_operation_request_t, container *C.cosmos_container_ref_t, key PartitionKey) (func(), C.cosmos_status_code_t) {
	components, freeComponents := key.toNative()
	var pk *C.cosmos_partition_key_t
	status := C.cosmos_partition_key_create(components, key.partitionKeyLen(), &pk)
	if status != 0 {
		return freeComponents, status
	}
	var feedRange *C.cosmos_feed_range_t
	status = C.cosmos_feed_range_for_partition_key(container, pk, &feedRange)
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

func setNativeFeedRange(_ *C.cosmos_operation_request_t, _ FeedRange) (func(), C.cosmos_status_code_t) {
	return func() {}, C.cosmos_status_code_t((400 << 16) | C.COSMOS_SUB_STATUS_CLIENT_FFI_INVALID_OPTION_VALUE)
}

func inspectNativeFeedRange(request *C.cosmos_operation_request_t) (bool, string, string, error) {
	return request.feed_range != nil, "", "", nil
}
