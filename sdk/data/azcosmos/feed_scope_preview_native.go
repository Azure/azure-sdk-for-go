// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build azcosmos_native_preview && cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

package azcosmos

/*
#include "azurecosmosdriver.h"
*/
import "C"

import "unsafe"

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
	request, release, status := buildNativeQueryRequest(req, req.options.Operation, nil)
	defer release()
	if status != 0 {
		return nativePartitionScope{}, statusError(status, nil, "inspecting query scope")
	}
	return inspectNativeScope(&request), nil
}

func inspectNativePartitionScopedChangeFeed(req *changeFeedRequest) (nativePartitionScope, error) {
	request, release, status := buildNativeChangeFeedRequest(req, nil)
	defer release()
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
