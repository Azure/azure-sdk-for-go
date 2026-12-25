// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package azsecrets_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/internal"
	"github.com/stretchr/testify/require"
)

type redirectCredential struct{}

func (redirectCredential) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: "token", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

type redirectTransport struct {
	roundTrip func(*http.Request) (*http.Response, error)
}

func (t *redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.roundTrip(req)
}

func TestClientWrapsCustomHTTPRedirects(t *testing.T) {
	cred := redirectCredential{}
	if _, ok := internal.NewKeyVaultChallengePolicy(cred, nil).(interface {
		WrapTransport(policy.Transporter) policy.Transporter
	}); !ok {
		t.Skip("requires the updated shared Key Vault module")
	}
	var requests, callbacks, replays int
	transport := &redirectTransport{roundTrip: func(req *http.Request) (*http.Response, error) {
		requests++
		switch {
		case strings.Contains(req.URL.Path, "prime"):
			if req.Header.Get("Authorization") == "" {
				return &http.Response{
					StatusCode: http.StatusUnauthorized,
					Header:     http.Header{"Www-Authenticate": []string{`Bearer authorization="https://login.microsoftonline.com/tenant", resource="https://vault.azure.net"`}},
					Body:       http.NoBody,
					Request:    req,
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader(`{"value":"prime"}`)),
				Request:    req,
			}, nil
		case strings.Contains(req.URL.Path, "probe"):
			require.NotEmpty(t, req.Header.Get("Authorization"))
			require.NotNil(t, req.Body)
			require.NotNil(t, req.GetBody)
			original := req.GetBody
			req.GetBody = func() (io.ReadCloser, error) {
				replays++
				return original()
			}
			return &http.Response{
				StatusCode: http.StatusTemporaryRedirect,
				Header:     http.Header{"Location": []string{"https://other.example.com/collect"}},
				Body:       http.NoBody,
				Request:    req,
			}, nil
		default:
			t.Fatalf("unexpected request to %s", req.URL)
			return nil, nil
		}
	}}
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			callbacks++
			return nil
		},
	}
	options := &azsecrets.ClientOptions{ClientOptions: azcore.ClientOptions{Transport: client}}
	sdk, err := azsecrets.NewClient("https://vault.vault.azure.net", cred, options)
	require.NoError(t, err)
	require.Same(t, transport, client.Transport)
	_, err = sdk.GetSecret(context.Background(), "prime", "", nil)
	require.NoError(t, err)
	value := "probe"
	_, err = sdk.SetSecret(context.Background(), "probe", azsecrets.SetSecretParameters{Value: &value}, nil)
	require.ErrorContains(t, err, "request origin")
	require.Equal(t, 3, requests)
	require.Zero(t, callbacks)
	require.Zero(t, replays)
}
