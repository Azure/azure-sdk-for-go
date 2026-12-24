// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package azsecrets_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/fake"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/mock"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets"
	"github.com/stretchr/testify/require"
)

func TestNewClientVaultURL(t *testing.T) {
	for _, endpoint := range []string{"", "https://", "https://[", "http://vault.example", "https://user@vault.example"} {
		client, err := azsecrets.NewClient(endpoint, &fake.TokenCredential{}, nil)
		require.ErrorContains(t, err, "vaultURL")
		require.Nil(t, client)
	}
}

func TestPagerOrigin(t *testing.T) {
	const vault = "https://one.vault.example"
	for _, tt := range []struct {
		name, endpoint, nextLink string
		allow                    bool
	}{
		{"relative", vault, "/secrets?page=2", true},
		{"absolute", vault, vault + "/secrets?page=2", true},
		{"default port", vault, "https://ONE.vault.example:443/secrets?page=2", true},
		{"padded default port", vault, vault + ":0443/secrets?page=2", true},
		{"custom port", vault + ":8443", vault + ":8443/secrets?page=2", true},
		{"padded custom port", vault + ":08443", vault + ":8443/secrets?page=2", true},
		{"equivalent IPv6", "https://[2001:db8::1]", "https://[2001:db8:0:0:0:0:0:1]/secrets?page=2", true},
		{"different IPv6", "https://[2001:db8::1]", "https://[2001:db8::2]/secrets", false},
		{"different host", vault, "https://two.vault.example/secrets", false},
		{"different port", vault, vault + ":8443/secrets", false},
		{"zero port", vault, vault + ":000/secrets", false},
		{"missing port", vault + ":8443", vault + "/secrets", false},
		{"different scheme", vault, "http://one.vault.example/secrets", false},
		{"user information", vault, "https://user@one.vault.example/secrets", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, close := mock.NewServer(mock.WithTransformAllRequestsToTestServerUrl())
			defer close()
			for _, disable := range []bool{false, true} {
				client, err := azsecrets.NewClient(tt.endpoint, &fake.TokenCredential{}, &azsecrets.ClientOptions{
					ClientOptions:                        azcore.ClientOptions{Transport: srv},
					DisableChallengeResourceVerification: disable,
				})
				require.NoError(t, err)
				checkPagerOrigin(t, srv, client.NewListSecretPropertiesPager(nil), tt.nextLink, tt.allow)
				// Exercise the same policy with a challenge cached by this client.
				if tt.endpoint == vault {
					srv.AppendResponse(mock.WithStatusCode(http.StatusUnauthorized),
						mock.WithHeader("WWW-Authenticate", `Bearer authorization="https://login.microsoftonline.com/tenant", resource="https://vault.example"`))
				}
				checkPagerOrigin(t, srv, client.NewListDeletedSecretPropertiesPager(nil), tt.nextLink, tt.allow)
				checkPagerOrigin(t, srv, client.NewListSecretPropertiesVersionsPager("name", nil), tt.nextLink, tt.allow)
			}
		})
	}
}

func checkPagerOrigin[T any](t *testing.T, srv *mock.Server, pager *runtime.Pager[T], nextLink string, allow bool) {
	t.Helper()
	srv.AppendResponse(mock.WithBody([]byte(fmt.Sprintf(`{"value":[],"nextLink":%q}`, nextLink))))
	if allow {
		srv.AppendResponse(mock.WithBody([]byte(`{"value":[]}`)))
	}
	_, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	require.True(t, pager.More())
	before := srv.Requests()
	_, err = pager.NextPage(t.Context())
	if allow {
		require.NoError(t, err)
		require.Equal(t, before+1, srv.Requests())
		require.False(t, pager.More())
	} else {
		require.ErrorContains(t, err, "configured vault origin")
		var nonRetriable errorinfo.NonRetriable
		require.ErrorAs(t, err, &nonRetriable)
		require.Equal(t, before, srv.Requests())
	}
}
