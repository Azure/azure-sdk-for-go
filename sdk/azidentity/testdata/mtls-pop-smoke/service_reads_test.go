// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package main

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azadmin/settings"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azkeys"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLiveServiceBoundReads is opt-in and read-only. Never substitute a bearer
// credential or a recording proxy for a direct connection from the approved VM.
func TestLiveServiceBoundReads(t *testing.T) {
	op := os.Getenv("AZURE_POP_LIVE_OPERATION")
	if op == "" {
		t.Skip("set AZURE_POP_LIVE_OPERATION on an approved test VM")
	}
	require.True(t, attestationImported, "live bound reads require the default attestation build")
	require.NoError(t, checkIMDSEnvironment())
	suffix := map[string]string{"GetKey": ".vault.azure.net", "GetSettings": ".managedhsm.azure.net"}[op]
	require.NotEmpty(t, suffix, "select GetKey or GetSettings")
	u, err := url.Parse(os.Getenv("AZURE_POP_LIVE_ENDPOINT"))
	require.NoError(t, err)
	require.True(t, u.Scheme == "https" && u.User == nil && u.Port() == "" && u.RawQuery == "" &&
		!u.ForceQuery && u.Fragment == "" && (u.Path == "" || u.Path == "/") &&
		strings.HasSuffix(strings.ToLower(u.Hostname()), suffix), "expected a public Azure service origin")
	key := os.Getenv("AZURE_POP_LIVE_KEY")
	if op == "GetKey" {
		require.NotEmpty(t, key, "set AZURE_POP_LIVE_KEY to an existing test key name")
	}
	file := os.Getenv("AZURE_POP_LIVE_RECORDING")
	require.NotEmpty(t, file, "set AZURE_POP_LIVE_RECORDING to a new local file name")
	cred, err := azidentity.NewManagedIdentityCredential(nil)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	checkServiceReads(t, ctx, op, u.String(), key, file, cred, nil)
}

func TestServiceBoundReads(t *testing.T) {
	for _, tc := range []struct{ op, resource, path string }{
		{"GetKey", "https://vault.azure.net", "/keys/test/"},
		{"GetSettings", "https://managedhsm.azure.net", "/settings"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			token := testToken(t)
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, tc.path, r.URL.Path)
				if r.Header.Get("Authorization") == "" {
					assert.Empty(t, r.TLS.PeerCertificates)
					w.Header().Set("WWW-Authenticate", `Bearer authorization="https://login.example/tenant", resource="`+tc.resource+`"`)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				assert.Equal(t, "mtls_pop "+token.Token, r.Header.Get("Authorization"))
				if assert.Len(t, r.TLS.PeerCertificates, 1) {
					assert.Equal(t, token.BindingCertificate.Certificate[0], r.TLS.PeerCertificates[0].Raw)
				}
				w.Header().Set("Content-Type", "application/json")
				_, err := io.WriteString(w, `{}`)
				assert.NoError(t, err)
			}))
			srv.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
			srv.StartTLS()
			defer srv.Close()
			cred := tokenCredentialFunc(func(_ context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
				assert.Equal(t, []string{tc.resource + "/.default"}, tro.Scopes)
				return token, nil
			})
			file := filepath.Join(t.TempDir(), "reads.json")
			checkServiceReads(t, t.Context(), tc.op, srv.URL, "test", file, cred, srv.Client())
			got, err := os.ReadFile(file)
			require.NoError(t, err)
			assert.JSONEq(t, `{"version":1,"operation":"`+tc.op+`","exchanges":[{"auth":"anonymous","status":401},{"auth":"mtls_pop","status":200},{"auth":"mtls_pop","status":200}]}`, string(got))
		})
	}
}

func checkServiceReads(t *testing.T, ctx context.Context, op, endpoint, key, path string, credential azcore.TokenCredential, loopback *http.Client) {
	t.Helper()
	var trace sdkTrace
	opts := azcore.ClientOptions{PerRetryPolicies: []policy.Policy{&trace}, Retry: policy.RetryOptions{MaxRetries: -1}}
	if loopback != nil {
		opts.Transport = loopback
	}
	checked := &checkedCredential{credential: credential}
	var read func(context.Context) error
	switch op {
	case "GetKey":
		c, err := azkeys.NewClient(endpoint, checked, &azkeys.ClientOptions{ClientOptions: opts, DisableChallengeResourceVerification: loopback != nil})
		require.NoError(t, err)
		read = func(ctx context.Context) error { _, err := c.GetKey(ctx, key, "", nil); return err }
	case "GetSettings":
		c, err := settings.NewClient(endpoint, checked, &settings.ClientOptions{ClientOptions: opts, DisableChallengeResourceVerification: loopback != nil})
		require.NoError(t, err)
		read = func(ctx context.Context) error { _, err := c.GetSettings(ctx, nil); return err }
	default:
		t.Fatal("unknown read operation")
	}
	for range 2 {
		if err := read(ctx); err != nil {
			// Service and credential errors may include fixture identifiers or body content.
			t.Fatalf("%s failed (%T); no trace written", op, err)
		}
	}
	require.NotZero(t, checked.calls.Load())
	require.NoError(t, trace.write(path, op))
}
