// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/stretchr/testify/require"
)

func TestResponseError_ErrorCodeFromCosmosJSONBody(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/" {
			_, _ = io.WriteString(w, `{"writableLocations":[],"readableLocations":[]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"code":"NotFound","message":"Entity with the specified id does not exist in the system."}`)
	}))
	t.Cleanup(srv.Close)

	cred, err := NewKeyCredential("a2V5")
	require.NoError(t, err)

	client, err := NewClientWithKey(srv.URL, cred, &ClientOptions{
		ClientOptions: azcore.ClientOptions{
			Retry: policy.RetryOptions{MaxRetries: -1},
		},
	})
	require.NoError(t, err)

	db, err := client.NewDatabase("db1")
	require.NoError(t, err)

	_, err = db.Read(context.Background(), nil)
	require.Error(t, err)

	var responseErr *azcore.ResponseError
	require.True(t, errors.As(err, &responseErr))
	require.Equal(t, "NotFound", responseErr.ErrorCode)
	require.Equal(t, http.StatusNotFound, responseErr.StatusCode)
}
