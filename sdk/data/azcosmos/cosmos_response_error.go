// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"net/http"

	azruntime "github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
)

// newCosmosResponseError creates an *azcore.ResponseError from a failing Cosmos HTTP response.
// The service "code" field is read from the JSON response body when present; when the body is
// absent or not JSON, ErrorCode is left empty per azcore conventions.
func newCosmosResponseError(resp *http.Response) error {
	return azruntime.NewResponseError(resp)
}
