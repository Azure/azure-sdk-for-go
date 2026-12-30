// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azwebpubsub_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/streaming"
	"github.com/Azure/azure-sdk-for-go/sdk/messaging/azwebpubsub"
	"github.com/stretchr/testify/require"
)

type pathParameterTransport struct {
	requests []*http.Request
}

func (transport *pathParameterTransport) Do(request *http.Request) (*http.Response, error) {
	transport.requests = append(transport.requests, request)
	return &http.Response{StatusCode: http.StatusAccepted, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
}

func TestPathParametersRejectDotSegments(t *testing.T) {
	for _, value := range []string{".", ".."} {
		t.Run(value, func(t *testing.T) {
			transport := &pathParameterTransport{}
			client, err := azwebpubsub.NewClientFromConnectionString("Endpoint=https://example.test;AccessKey=local-test-key;", &azwebpubsub.ClientOptions{ClientOptions: azcore.ClientOptions{Transport: transport}})
			require.NoError(t, err)
			ctx := context.Background()
			_, err = client.GenerateClientAccessURL(ctx, value, nil)
			require.ErrorContains(t, err, "cannot be '.' or '..'")

			_, err = client.AddUserToGroup(ctx, "hub", "group", value, nil)
			require.ErrorContains(t, err, "cannot be '.' or '..'")
			_, err = client.RemoveUserFromGroup(ctx, "hub", "group", value, nil)
			require.ErrorContains(t, err, "cannot be '.' or '..'")
			_, err = client.AddUserToGroup(ctx, "hub", value, "user", nil)
			require.ErrorContains(t, err, "cannot be '.' or '..'")
			_, err = client.AddUserToGroup(ctx, value, "group", "user", nil)
			require.ErrorContains(t, err, "cannot be '.' or '..'")
			_, err = client.CloseUserConnections(ctx, "hub", value, nil)
			require.ErrorContains(t, err, "cannot be '.' or '..'")
			_, err = client.CloseConnection(ctx, "hub", value, nil)
			require.ErrorContains(t, err, "cannot be '.' or '..'")
			_, err = client.CloseGroupConnections(ctx, "hub", value, nil)
			require.ErrorContains(t, err, "cannot be '.' or '..'")
			_, err = client.SendToUser(ctx, "hub", value, azwebpubsub.ContentTypeTextPlain, streaming.NopCloser(strings.NewReader("message")), nil)
			require.ErrorContains(t, err, "cannot be '.' or '..'")
			_, err = client.GrantPermission(ctx, "hub", azwebpubsub.Permission(value), "connection", nil)
			require.ErrorContains(t, err, "cannot be '.' or '..'")
			require.Empty(t, transport.requests)
		})
	}
}

func TestPathParametersPreserveOrdinaryIDs(t *testing.T) {
	for _, value := range []string{"alice.smith", "a..b", "...", "%2e%2e"} {
		t.Run(value, func(t *testing.T) {
			transport := &pathParameterTransport{}
			client, err := azwebpubsub.NewClientFromConnectionString("Endpoint=https://example.test;AccessKey=local-test-key;", &azwebpubsub.ClientOptions{ClientOptions: azcore.ClientOptions{Transport: transport}})
			require.NoError(t, err)
			_, err = client.SendToUser(context.Background(), "hub", value, azwebpubsub.ContentTypeTextPlain, streaming.NopCloser(strings.NewReader("message")), nil)
			require.NoError(t, err)
			require.Len(t, transport.requests, 1)
			require.Equal(t, "/api/hubs/hub/users/"+url.PathEscape(value)+"/:send", transport.requests[0].URL.EscapedPath())
		})
	}
}
