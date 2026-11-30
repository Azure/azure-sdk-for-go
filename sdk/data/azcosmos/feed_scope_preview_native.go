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

func setNativeFeedPartitionKey(request *C.cosmos_operation_request_t, _ *C.cosmos_container_ref_t, key PartitionKey) (func(), C.cosmos_status_code_t) {
	components, freeComponents := key.toNative()
	request.partition_key_components = components
	request.partition_key_len = key.partitionKeyLen()
	return freeComponents, 0
}
