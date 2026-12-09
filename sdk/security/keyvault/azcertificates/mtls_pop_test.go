// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcertificates_test

import (
	"context"
	"crypto/tls"
	"net/http"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/mock"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azcertificates"
	"github.com/stretchr/testify/require"
)

type popCredential struct{ t *testing.T }

func (c popCredential) GetToken(_ context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
	require.True(c.t, tro.EnableMTLSPoP, "Key Vault must signal PoP without a client enable flag")
	return azcore.AccessToken{Token: "bearer", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

func TestClientSignalsMTLSPoP(t *testing.T) {
	srv, close := mock.NewTLSServer()
	defer close()
	srv.AppendResponse(mock.WithStatusCode(http.StatusUnauthorized),
		mock.WithHeader("WWW-Authenticate", `Bearer authorization="https://login.microsoftonline.com/tenant", resource="https://vault.azure.net"`))
	srv.AppendResponse(mock.WithBody([]byte(`{}`)))
	client, err := azcertificates.NewClient(srv.URL(), popCredential{t}, &azcertificates.ClientOptions{
		// the client signals PoP only through a transport that can present a client certificate
		ClientOptions: azcore.ClientOptions{Transport: &http.Client{Transport: runtime.NewTokenBindingTransport(&runtime.TokenBindingTransportOptions{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		})}},
		DisableChallengeResourceVerification: true,
	})
	require.NoError(t, err)
	_, err = client.GetCertificate(context.Background(), "certificate", "", nil)
	require.NoError(t, err)
}
