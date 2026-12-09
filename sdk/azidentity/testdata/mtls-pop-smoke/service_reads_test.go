// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	if err := liveServiceReads(ctx, op); err != nil {
		t.Fatal(safeDetail(err))
	}
}

func liveServiceReads(ctx context.Context, op string) error {
	if !attestationImported {
		return smokeError("live bound reads require the default attestation build")
	}
	suffix := map[string]string{"GetKey": ".vault.azure.net", "GetSettings": ".managedhsm.azure.net"}[op]
	if suffix == "" {
		return smokeError("select GetKey or GetSettings")
	}
	u, err := url.Parse(os.Getenv("AZURE_POP_LIVE_ENDPOINT"))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") ||
		!strings.HasSuffix(strings.ToLower(u.Hostname()), suffix) {
		return smokeError("live endpoint validation: expected a public Azure service origin")
	}
	key := os.Getenv("AZURE_POP_LIVE_KEY")
	if op == "GetKey" && key == "" {
		return smokeError("set AZURE_POP_LIVE_KEY to an existing test key name")
	}
	file := os.Getenv("AZURE_POP_LIVE_RECORDING")
	if file == "" {
		return smokeError("set AZURE_POP_LIVE_RECORDING to a new local file name")
	}
	if err := checkIMDSEnvironment(); err != nil {
		return err
	}
	cred, err := azidentity.NewManagedIdentityCredential(nil)
	if err != nil {
		return stageError("creating live credential", err)
	}
	return checkServiceReads(ctx, op, u.String(), key, file, cred, nil)
}

func TestLiveInputRedaction(t *testing.T) {
	t.Setenv("AZURE_POP_LIVE_ENDPOINT", "https://private.vault.azure.net/%XX")
	for _, op := range []string{"private operation", "GetKey", "GetSettings"} {
		want := "live endpoint validation: expected a public Azure service origin"
		if !attestationImported {
			want = "live bound reads require the default attestation build"
		} else if op == "private operation" {
			want = "select GetKey or GetSettings"
		}
		require.EqualError(t, liveServiceReads(t.Context(), op), want)
	}
}

func TestServiceBoundReads(t *testing.T) {
	for _, tc := range []struct{ op, resource, path string }{
		{"GetKey", "https://vault.azure.net", "/keys/test/"},
		{"GetSettings", "https://managedhsm.azure.net", "/settings"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			token := testToken(t)
			var deny atomic.Bool
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.True(t, r.URL.Path == tc.path, "unexpected operation path")
				if r.Header.Get("Authorization") == "" {
					assert.Zero(t, len(r.TLS.PeerCertificates))
					w.Header().Set("WWW-Authenticate", `Bearer authorization="https://login.example/tenant", resource="`+tc.resource+`"`)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				assertBoundRequest(t, r, token)
				w.Header().Set("Content-Type", "application/json")
				if deny.Load() {
					w.WriteHeader(http.StatusForbidden)
					fmt.Fprintf(w, `{"error":{"code":%q,"message":%q}}`, r.URL.Path, r.Header.Get("Authorization"))
					return
				}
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
			client := boundTestClient(t, srv)
			require.NoError(t, checkServiceReads(t.Context(), tc.op, srv.URL, "test", file, cred, client))
			got, err := os.ReadFile(file)
			require.NoError(t, err)
			assert.JSONEq(t, `{"version":1,"operation":"`+tc.op+`","exchanges":[{"auth":"anonymous","status":401},{"auth":"mtls_pop","status":200},{"auth":"mtls_pop","status":200}]}`, string(got))

			// No trace on service or credential failure; expose only the operation,
			// read number, and safe diagnostic, not the driver's text or error code.
			deny.Store(true)
			file = filepath.Join(t.TempDir(), "private-recording.json")
			err = checkServiceReads(t.Context(), tc.op, srv.URL, "test", file, cred, client)
			require.EqualError(t, err, tc.op+" #1: HTTP 403")
			failedCred := tokenCredentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
				return azcore.AccessToken{}, errors.New("private driver text: " + token.Token)
			})
			err = checkServiceReads(t.Context(), tc.op, srv.URL, "test", file, failedCred, client)
			require.EqualError(t, err, tc.op+" #1: details omitted")
			require.NoFileExists(t, file)
		})
	}
}

func checkServiceReads(ctx context.Context, op, endpoint, key, path string, credential azcore.TokenCredential, loopback *http.Client) error {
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
		if err != nil {
			return stageError("creating Keys client", err)
		}
		read = func(ctx context.Context) error { _, err := c.GetKey(ctx, key, "", nil); return err }
	case "GetSettings":
		c, err := settings.NewClient(endpoint, checked, &settings.ClientOptions{ClientOptions: opts, DisableChallengeResourceVerification: loopback != nil})
		if err != nil {
			return stageError("creating HSM settings client", err)
		}
		read = func(ctx context.Context) error { _, err := c.GetSettings(ctx, nil); return err }
	default:
		return smokeError("unknown read operation")
	}
	for i := range 2 {
		if err := read(ctx); err != nil {
			return stageError(fmt.Sprintf("%s #%d", op, i+1), err)
		}
	}
	if checked.calls.Load() == 0 {
		return smokeError("SDK reads never requested a bound token")
	}
	return recordTrace(trace, path, op)
}
