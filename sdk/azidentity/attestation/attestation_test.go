// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package attestation_test

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	azruntime "github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	_ "github.com/Azure/azure-sdk-for-go/sdk/azidentity/attestation"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/mock"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImportedAttestation(t *testing.T) {
	clearManagedIdentityEnvironment(t)
	for _, tc := range []struct {
		name                            string
		requestPoP, disable, unbindable bool
	}{
		{name: "discover unsupported host", requestPoP: true},
		{name: "opt out", requestPoP: true, disable: true},
		{name: "ordinary bearer"},
		{name: "transport can't bind", requestPoP: true, unbindable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, close := mock.NewServer(mock.WithTransformAllRequestsToTestServerUrl())
			defer close()
			wantPaths := []string{"/metadata/identity/oauth2/token"}
			if runtime.GOOS == "windows" && runtime.GOARCH == "amd64" && tc.requestPoP && !tc.disable && !tc.unbindable {
				// A definitive v2 absence and Standard VM metadata avoid native operations on every platform.
				srv.AppendResponse(mock.WithStatusCode(http.StatusNotFound))
				srv.AppendResponse(mock.WithStatusCode(http.StatusBadRequest))
				srv.AppendResponse(mock.WithBody([]byte(`{"securityProfile":{"securityType":"Standard"}}`)))
				wantPaths = []string{
					"/metadata/identity/getplatformmetadata", "/metadata/identity/oauth2/token",
					"/metadata/instance/compute", "/metadata/identity/oauth2/token",
				}
			}
			srv.AppendResponse(mock.WithBody([]byte(`{"access_token":"bearer-token","expires_in":3600,"token_type":"Bearer"}`)))
			var transport policy.Transporter = redirectClient(t, srv)
			if tc.unbindable {
				transport = srv
			}
			var paths []string
			cred, err := azidentity.NewManagedIdentityCredential(&azidentity.ManagedIdentityCredentialOptions{
				DisableMTLSPoP: tc.disable,
				ClientOptions: azcore.ClientOptions{
					Transport: transport,
					Retry:     policy.RetryOptions{MaxRetries: -1},
					PerCallPolicies: []policy.Policy{policyFunc(func(req *policy.Request) (*http.Response, error) {
						paths = append(paths, req.Raw().URL.Path)
						return req.Next()
					})},
				},
			})
			require.NoError(t, err)
			assert.Empty(t, paths, "constructing an activated credential must not perform discovery")
			tk, err := cred.GetToken(context.Background(), policy.TokenRequestOptions{
				Scopes: []string{"https://example.com/" + rand.Text()}, EnableMTLSPoP: tc.requestPoP,
			})
			require.NoError(t, err)
			assert.Equal(t, "bearer-token", tk.Token)
			assert.Nil(t, tk.BindingCertificate)
			assert.Equal(t, wantPaths, paths, "the blank import must activate capability discovery only for eligible requests")
		})
	}
}

// Environment-configured sources are authoritative: even a PoP-signaled request with
// the import and a bindable transport must go directly to the configured endpoint.
func TestImportedAttestationEnvironmentSources(t *testing.T) {
	clearManagedIdentityEnvironment(t)
	const endpoint = "https://identity.invalid/token"
	for _, tc := range []struct {
		name, method string
		env          map[string]string
	}{
		{"Cloud Shell", http.MethodPost, map[string]string{"MSI_ENDPOINT": endpoint}},
		{"Azure ML", http.MethodGet, map[string]string{"MSI_ENDPOINT": endpoint, "MSI_SECRET": "test"}},
		{"App Service", http.MethodGet, map[string]string{"IDENTITY_ENDPOINT": endpoint, "IDENTITY_HEADER": "test"}},
		{"Service Fabric", http.MethodGet, map[string]string{
			"IDENTITY_ENDPOINT": endpoint, "IDENTITY_HEADER": "test", "IDENTITY_SERVER_THUMBPRINT": strings.Repeat("00", 20),
		}},
		{"Azure Arc", http.MethodGet, map[string]string{"IDENTITY_ENDPOINT": endpoint, "IMDS_ENDPOINT": endpoint}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			calls := 0
			cred, err := azidentity.NewManagedIdentityCredential(&azidentity.ManagedIdentityCredentialOptions{ClientOptions: azcore.ClientOptions{
				Retry: policy.RetryOptions{MaxRetries: -1},
				PerRetryPolicies: []policy.Policy{policyFunc(func(req *policy.Request) (*http.Response, error) {
					r := req.Raw()
					calls++
					require.Equal(t, tc.method, r.Method)
					require.Equal(t, endpoint, r.URL.Scheme+"://"+r.URL.Host+r.URL.Path)
					if tc.name == "Azure Arc" {
						// Stop at the initial challenge; no Arc key file is required.
						return &http.Response{Request: r, StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
					}
					return &http.Response{Request: r, StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
						`{"access_token":"sample","expires_in":900,"token_type":"Bearer"}`))}, nil
				})},
			}})
			require.NoError(t, err)
			tk, err := cred.GetToken(t.Context(), policy.TokenRequestOptions{Scopes: []string{rand.Text()}, EnableMTLSPoP: true})
			require.Equal(t, 1, calls)
			if tc.name == "Azure Arc" {
				require.ErrorContains(t, err, "503")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "sample", tk.Token)
			assert.Nil(t, tk.BindingCertificate)
			assert.True(t, tk.RefreshOn.IsZero(), "non-IMDS sources must not get a KeyGuard retry hint")
		})
	}
}

func TestImportedAttestationWithKeyVault(t *testing.T) {
	clearManagedIdentityEnvironment(t)
	t.Setenv("AZURE_TOKEN_CREDENTIALS", "ManagedIdentityCredential")
	t.Setenv("AZURE_CLIENT_ID", "")
	require.NoError(t, os.Unsetenv("AZURE_CLIENT_ID"))
	for _, tc := range []struct {
		name                             string
		dac, disable, unbindableKeyVault bool
	}{
		{name: "managed identity"},
		{name: "default credential", dac: true},
		{name: "managed identity opt out", disable: true},
		{name: "Key Vault transport can't bind", unbindableKeyVault: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			identity, close := mock.NewServer()
			defer close()
			wantPaths := []string{"/metadata/identity/oauth2/token"}
			if runtime.GOOS == "windows" && runtime.GOARCH == "amd64" && !tc.disable && !tc.unbindableKeyVault {
				identity.AppendResponse(mock.WithStatusCode(http.StatusNotFound))
				identity.AppendResponse(mock.WithStatusCode(http.StatusBadRequest))
				identity.AppendResponse(mock.WithBody([]byte(`{"securityProfile":{"securityType":"Standard"}}`)))
				wantPaths = []string{
					"/metadata/identity/getplatformmetadata", "/metadata/identity/oauth2/token",
					"/metadata/instance/compute", "/metadata/identity/oauth2/token",
				}
			}
			identity.AppendResponse(mock.WithBody([]byte(`{"access_token":"bearer-token","expires_in":3600,"token_type":"Bearer"}`)))
			var paths []string
			options := azcore.ClientOptions{
				Transport: redirectClient(t, identity),
				Retry:     policy.RetryOptions{MaxRetries: -1},
				PerCallPolicies: []policy.Policy{policyFunc(func(req *policy.Request) (*http.Response, error) {
					paths = append(paths, req.Raw().URL.Path)
					return req.Next()
				})},
			}
			var cred azcore.TokenCredential
			var err error
			if tc.dac {
				cred, err = azidentity.NewDefaultAzureCredential(&azidentity.DefaultAzureCredentialOptions{ClientOptions: options})
			} else {
				cred, err = azidentity.NewManagedIdentityCredential(&azidentity.ManagedIdentityCredentialOptions{
					ClientOptions: options, DisableMTLSPoP: tc.disable,
				})
			}
			require.NoError(t, err)
			assert.Empty(t, paths, "construction must not discover capabilities or load native dependencies")

			challenge := `Bearer authorization="https://login.microsoftonline.com/tenant" resource="https://vault.azure.net/` + rand.Text() + `"`
			resource := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Header.Get("Authorization") == "" {
					w.Header().Set("WWW-Authenticate", challenge)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_, _ = io.WriteString(w, `{"value":"test-value"}`)
			}))
			defer resource.Close()
			roots := x509.NewCertPool()
			roots.AddCert(resource.Certificate())
			resourceTransport := &http.Client{Transport: azruntime.NewTokenBindingTransport(&azruntime.TokenBindingTransportOptions{
				TLSClientConfig: &tls.Config{RootCAs: roots},
			})}
			if tc.unbindableKeyVault {
				resourceTransport = resource.Client()
			}
			client, err := azsecrets.NewClient(resource.URL, cred, &azsecrets.ClientOptions{
				ClientOptions:                        azcore.ClientOptions{Transport: resourceTransport},
				DisableChallengeResourceVerification: true,
			})
			require.NoError(t, err)
			response, err := client.GetSecret(context.Background(), "test-secret", "", nil)
			require.NoError(t, err)
			require.NotNil(t, response.Value)
			assert.Equal(t, "test-value", *response.Value)
			assert.Equal(t, wantPaths, paths, "default SDK signaling must select discovery, unless explicitly opted out")
		})
	}
}

func clearManagedIdentityEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"IDENTITY_ENDPOINT", "IDENTITY_HEADER", "IDENTITY_SERVER_THUMBPRINT", "IMDS_ENDPOINT",
		"MSI_ENDPOINT", "MSI_SECRET", "AZURE_POD_IDENTITY_AUTHORITY_HOST", "MSAL_MI_DISABLE_IMDS_V2",
	} {
		t.Setenv(name, "")
	}
}

// redirectClient sends all IMDS requests to srv using a transport that MSAL can configure for PoP.
func redirectClient(t *testing.T, srv *mock.Server) *http.Client {
	u, err := url.Parse(srv.URL())
	require.NoError(t, err)
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, u.Host)
		},
	}}
}

type policyFunc func(*policy.Request) (*http.Response, error)

func (f policyFunc) Do(req *policy.Request) (*http.Response, error) {
	return f(req)
}
