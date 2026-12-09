// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func boundTestClient(t *testing.T, server *httptest.Server) *http.Client {
	t.Helper()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	client := &http.Client{Transport: runtime.NewTokenBindingTransport(&runtime.TokenBindingTransportOptions{
		TLSClientConfig: &tls.Config{RootCAs: roots},
	})}
	t.Cleanup(client.CloseIdleConnections)
	return client
}

func assertBoundRequest(t *testing.T, r *http.Request, token azcore.AccessToken) {
	t.Helper()
	assert.True(t, r.Header.Get("Authorization") == "mtls_pop "+token.Token, "expected bound authorization")
	if assert.Equal(t, 1, len(r.TLS.PeerCertificates)) {
		assert.True(t, bytes.Equal(token.BindingCertificate.Certificate[0], r.TLS.PeerCertificates[0].Raw), "expected token's certificate")
	}
}

func testToken(t *testing.T) azcore.AccessToken {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	hash := sha256.Sum256(der)
	payload, err := json.Marshal(map[string]any{
		"cnf": map[string]string{"x5t#S256": base64.RawURLEncoding.EncodeToString(hash[:])},
	})
	require.NoError(t, err)
	return azcore.AccessToken{
		Token:     "e30." + base64.RawURLEncoding.EncodeToString(payload) + ".test-signature",
		ExpiresOn: time.Now().Add(time.Hour),
		BindingCertificate: &tls.Certificate{
			Certificate: [][]byte{der},
			PrivateKey:  private,
			Leaf:        leaf,
		},
	}
}

func TestConfiguration(t *testing.T) {
	base := configuration{vaultURL: "https://example.vault.azure.net", secretName: "test-secret", timeout: time.Minute}
	require.NoError(t, base.validate())
	assert.Nil(t, base.identity())
	for _, tc := range []struct {
		name string
		edit func(*configuration)
	}{
		{"missing vault", func(c *configuration) { c.vaultURL = "" }},
		{"http", func(c *configuration) { c.vaultURL = "http://example.vault.azure.net" }},
		{"userinfo", func(c *configuration) { c.vaultURL = "https://user@example.vault.azure.net" }},
		{"path", func(c *configuration) { c.vaultURL += "/secrets" }},
		{"query", func(c *configuration) { c.vaultURL += "?a=b" }},
		{"fragment", func(c *configuration) { c.vaultURL += "#fragment" }},
		{"empty secret", func(c *configuration) { c.secretName = "" }},
		{"secret path", func(c *configuration) { c.secretName = "a/b" }},
		{"timeout", func(c *configuration) { c.timeout = 0 }},
		{"multiple identities", func(c *configuration) { c.clientID, c.objectID = "client", "object" }},
		{"negative concurrency", func(c *configuration) { c.concurrency = -1 }},
		{"no concurrency", func(c *configuration) { c.concurrency = 1 }},
		{"unbounded concurrency", func(c *configuration) { c.concurrency = 9 }},
		{"DAC object ID", func(c *configuration) { c.dac, c.objectID = true, "object" }},
		{"DAC resource ID", func(c *configuration) { c.dac, c.resourceID = true, "resource" }},
		{"DAC isolation", func(c *configuration) { c.dac, c.isolationClientID = true, "client" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			tc.edit(&cfg)
			require.Error(t, cfg.validate())
		})
	}
	for _, tc := range []struct {
		cfg configuration
		id  azidentity.ManagedIDKind
	}{
		{configuration{clientID: "client"}, azidentity.ClientID("client")},
		{configuration{objectID: "object"}, azidentity.ObjectID("object")},
		{configuration{resourceID: "resource"}, azidentity.ResourceID("resource")},
	} {
		assert.Equal(t, tc.id, tc.cfg.identity())
	}
}

func TestCommandRedactsArguments(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"-timeout", "private-driver-output"}, 2, "invalid command-line arguments; use -help"},
		{[]string{"-private-cert-id"}, 2, "invalid command-line arguments; use -help"},
		{[]string{"-vault-url", "https://fixture.invalid/%XX"}, 1, "vault-url must be an HTTPS origin without credentials, path, query, or fragment"},
	} {
		var stderr strings.Builder
		require.Equal(t, tc.code, command(tc.args, &stderr))
		require.Equal(t, "FAIL: "+tc.want+"\n", stderr.String())
	}
}

func TestCredentialFailureDiagnostics(t *testing.T) {
	const private = "secret-driver-message\nhttps://fixture.invalid/private/token"
	resp := &http.Response{StatusCode: 401, Status: private, Body: io.NopCloser(strings.NewReader(private))}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%s: %w", private, &azidentity.AuthenticationFailedError{RawResponse: resp}), "authentication failed: HTTP 401"},
		{&azcore.ResponseError{StatusCode: 403, ErrorCode: private, RawResponse: resp}, "HTTP 403"},
		{errors.New(private), "details omitted"},
		{&url.Error{Op: private, URL: private, Err: errors.New(private)}, "HTTP request failed"},
		{fmt.Errorf("%s: %w", private, context.DeadlineExceeded), "deadline exceeded"},
	} {
		cred := tokenCredentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
			return azcore.AccessToken{}, tc.err
		})
		err := verifyBearerControl(t.Context(), configuration{}, cred, nil)
		require.EqualError(t, err, "direct control acquisition: "+tc.want)
		err = verifyIdentityIsolation(t.Context(), configuration{}, [2]azcore.TokenCredential{cred, nil}, nil)
		require.EqualError(t, err, "identity #1 baseline: "+tc.want)
	}
}

func TestDACEnvironment(t *testing.T) {
	for _, name := range []string{
		"AZURE_TENANT_ID", "AZURE_CLIENT_SECRET", "AZURE_CLIENT_CERTIFICATE_PATH",
		"AZURE_USERNAME", "AZURE_PASSWORD", "AZURE_FEDERATED_TOKEN_FILE", "AZURE_CLIENT_ID",
	} {
		t.Setenv(name, "")
	}
	t.Setenv("AZURE_TOKEN_CREDENTIALS", "prod")
	require.NoError(t, os.Unsetenv("AZURE_CLIENT_ID"))
	for _, tc := range []struct {
		name, variable, value, clientID, wantErr string
	}{
		{name: "system assigned"},
		{name: "user assigned", variable: "AZURE_CLIENT_ID", value: "CLIENT", clientID: "client"},
		{name: "missing UAMI environment", clientID: "client", wantErr: "must match"},
		{name: "wrong UAMI", variable: "AZURE_CLIENT_ID", value: "other", clientID: "client", wantErr: "must match"},
		{name: "implicit UAMI", variable: "AZURE_CLIENT_ID", value: "client", wantErr: "unset"},
		{name: "empty client ID is not unset", variable: "AZURE_CLIENT_ID", wantErr: "unset"},
		{name: "probe disabled", variable: "AZURE_TOKEN_CREDENTIALS", value: "ManagedIdentityCredential", wantErr: "=prod"},
		{name: "developer fallback", variable: "AZURE_TOKEN_CREDENTIALS", value: "dev", wantErr: "=prod"},
		{name: "configured environment", variable: "AZURE_TENANT_ID", value: "tenant", wantErr: "unconfigured"},
		{name: "configured workload", variable: "AZURE_FEDERATED_TOKEN_FILE", value: "file", wantErr: "unconfigured"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.variable != "" {
				t.Setenv(tc.variable, tc.value)
			}
			cfg := configuration{dac: true, clientID: tc.clientID}
			credential, err := newSmokeCredential(cfg)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.Nil(t, credential)
				return
			}
			require.NoError(t, err)
			assert.IsType(t, &azidentity.DefaultAzureCredential{}, credential)
			assert.Equal(t, "prod", os.Getenv("AZURE_TOKEN_CREDENTIALS"), "the smoke must not mutate chain configuration")
		})
	}
}

func TestValidateBound(t *testing.T) {
	token := testToken(t)
	require.NoError(t, validateBound(token, time.Now()))

	for _, tc := range []struct {
		name    string
		edit    func(*azcore.AccessToken)
		message string
	}{
		{"empty", func(tk *azcore.AccessToken) { tk.Token = "" }, "nonempty"},
		{"expired", func(tk *azcore.AccessToken) { tk.ExpiresOn = time.Now().Add(-time.Minute) }, "unexpired"},
		{"no certificate", func(tk *azcore.AccessToken) { tk.BindingCertificate = nil }, "binding certificate"},
		{"no DER", func(tk *azcore.AccessToken) { tk.BindingCertificate.Certificate = nil }, "binding certificate"},
		{"bad DER", func(tk *azcore.AccessToken) { tk.BindingCertificate.Certificate[0] = []byte("bad") }, "parsing"},
		{"no key", func(tk *azcore.AccessToken) { tk.BindingCertificate.PrivateKey = nil }, "private key"},
		{"not signer", func(tk *azcore.AccessToken) { tk.BindingCertificate.PrivateKey = "bad" }, "crypto.Signer"},
		{"wrong key", func(tk *azcore.AccessToken) { tk.BindingCertificate.PrivateKey = token.BindingCertificate.PrivateKey }, "doesn't match"},
		{"not JWT", func(tk *azcore.AccessToken) { tk.Token = "opaque" }, "three-part JWT"},
		{"bad base64", func(tk *azcore.AccessToken) { tk.Token = "e30.!.signature" }, "payload"},
		{"bad JSON", func(tk *azcore.AccessToken) {
			tk.Token = "e30." + base64.RawURLEncoding.EncodeToString([]byte("{")) + ".sig"
		}, "claims"},
		{"missing cnf", func(tk *azcore.AccessToken) { tk.Token = "e30.e30.signature" }, "cnf.x5t#S256"},
		{"wrong cnf", func(tk *azcore.AccessToken) { tk.Token = token.Token }, "doesn't match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tk := testToken(t)
			tc.edit(&tk)
			err := validateBound(tk, time.Now())
			require.ErrorContains(t, err, tc.message)
		})
	}
	err := validateBound(token, token.BindingCertificate.Leaf.NotBefore.Add(-time.Second))
	require.ErrorContains(t, err, "isn't currently valid")
	token.ExpiresOn = token.BindingCertificate.Leaf.NotAfter.Add(time.Hour)
	err = validateBound(token, token.BindingCertificate.Leaf.NotAfter)
	require.ErrorContains(t, err, "isn't currently valid")
	// Parsing DER, rather than trusting a potentially absent Leaf, also supports callers constructing certificates.
	token.BindingCertificate.Leaf = nil
	require.NoError(t, validateBound(token, time.Now()))
}

func TestValidateBearer(t *testing.T) {
	require.NoError(t, validateBearer(azcore.AccessToken{Token: "bearer", ExpiresOn: time.Now().Add(time.Hour)}))
	require.Error(t, validateBearer(azcore.AccessToken{}))
	require.Error(t, validateBearer(azcore.AccessToken{Token: "expired", ExpiresOn: time.Now().Add(-time.Hour)}))
	require.Error(t, validateBearer(testToken(t)))
}

func TestValidateRejection(t *testing.T) {
	body := []byte(`{"error":{"code":"MissingClientCertificate"}}`)
	require.NoError(t, validateRejection(http.StatusUnauthorized, body))
	require.NoError(t, validateRejection(http.StatusForbidden, body))
	for _, status := range []int{200, 302, 500, 503} {
		require.Error(t, validateRejection(status, body))
	}
	require.Error(t, validateRejection(http.StatusForbidden, []byte(`{"error":{"code":"Forbidden"}}`)))
}

func TestDirectResourceRedaction(t *testing.T) {
	for _, negative := range []bool{false, true} {
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if negative && len(r.TLS.PeerCertificates) != 0 {
				return // require the separate missing-certificate request to fail
			}
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprintf(w, `{"error":{"message":%q,"code":%q,"innererror":{"code":%q}}}`, r.Header.Get("Authorization"), r.Host, r.URL.Path)
		}))
		server.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
		server.StartTLS()
		t.Cleanup(server.Close)
		roots := x509.NewCertPool()
		roots.AddCert(server.Certificate())
		err := verifyResource(t.Context(), server.URL+"/private-secret-name", testToken(t), roots)
		if negative {
			require.EqualError(t, err, "missing-certificate request: HTTP 403 without the required 4xx/MissingClientCertificate rejection")
		} else {
			require.EqualError(t, err, "direct bound resource request: HTTP 403, want 200; check vault opt-in, RBAC, network access, and secret name")
		}
	}
}

func TestResourceGET(t *testing.T) {
	token := testToken(t)
	var requests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.True(t, r.Header.Get("Authorization") == "mtls_pop "+token.Token)
		assert.Equal(t, "true", r.Header.Get("x-ms-tokenboundauth"))
		assert.Equal(t, uint16(tls.VersionTLS12), r.TLS.Version)
		if len(r.TLS.PeerCertificates) == 0 {
			w.WriteHeader(http.StatusUnauthorized)
			_, err := w.Write([]byte(`{"error":{"code":"MissingClientCertificate"}}`))
			assert.NoError(t, err)
			return
		}
		assertBoundRequest(t, r, token)
		_, err := w.Write([]byte(`{"value":"not-logged"}`))
		assert.NoError(t, err)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ClientAuth: tls.RequestClientCert}
	server.StartTLS()
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	for _, present := range []bool{true, false} {
		cert := token.BindingCertificate
		if !present {
			cert = nil
		}
		client := newResourceClient(cert, roots)
		t.Cleanup(client.CloseIdleConnections)
		status, body, err := resourceGET(context.Background(), client, server.URL, token.Token)
		require.NoError(t, err)
		if present {
			assert.Equal(t, http.StatusOK, status)
		} else {
			require.NoError(t, validateRejection(status, body))
		}
	}
	assert.Equal(t, int32(2), requests.Load())
}

func TestResourceGETFailures(t *testing.T) {
	var redirected atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/destination", http.StatusFound)
		case "/destination":
			redirected.Add(1)
		case "/large":
			_, err := w.Write([]byte(strings.Repeat("x", (1<<20)+1)))
			assert.NoError(t, err)
		}
	}))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	client := newResourceClient(nil, roots)
	defer client.CloseIdleConnections()
	_, _, err := resourceGET(context.Background(), client, server.URL+"/redirect", "token")
	require.ErrorContains(t, err, "redirects aren't permitted")
	assert.Zero(t, redirected.Load())
	_, _, err = resourceGET(context.Background(), client, server.URL+"/large", "token")
	require.ErrorContains(t, err, "exceeds 1 MiB")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = resourceGET(ctx, client, server.URL, "token")
	require.EqualError(t, err, "sending resource request: canceled")
}

type tokenCredentialFunc func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error)

func (f tokenCredentialFunc) GetToken(ctx context.Context, options policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return f(ctx, options)
}

func TestCheckedCredential(t *testing.T) {
	token := testToken(t)
	called := false
	credential := &checkedCredential{credential: tokenCredentialFunc(func(_ context.Context, options policy.TokenRequestOptions) (azcore.AccessToken, error) {
		called = true
		assert.True(t, options.EnableMTLSPoP)
		assert.Equal(t, []string{vaultScope}, options.Scopes)
		return token, nil
	})}
	_, err := credential.GetToken(context.Background(), policy.TokenRequestOptions{})
	require.ErrorContains(t, err, "didn't propagate")
	assert.False(t, called)
	_, err = credential.GetToken(context.Background(), policy.TokenRequestOptions{Scopes: []string{vaultScope}, EnableMTLSPoP: true})
	require.NoError(t, err)
	assert.Equal(t, int32(1), credential.calls.Load())
	payload, err := tokenPayload(token.Token)
	require.NoError(t, err)
	var claims map[string]any
	require.NoError(t, json.Unmarshal(payload, &claims))
	claims["appid"], claims["oid"], claims["tid"] = "client", "object", "tenant"
	payload, err = json.Marshal(claims)
	require.NoError(t, err)
	token.Token = "e30." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
	credential.clientID = "CLIENT"
	_, err = credential.GetToken(context.Background(), policy.TokenRequestOptions{Scopes: []string{vaultScope}, EnableMTLSPoP: true})
	require.NoError(t, err)
	credential.clientID = "other"
	_, err = credential.GetToken(context.Background(), policy.TokenRequestOptions{Scopes: []string{vaultScope}, EnableMTLSPoP: true})
	require.ErrorContains(t, err, "different managed identity client ID")
	credential.clientID = ""
	credential.credential = tokenCredentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
		return azcore.AccessToken{Token: "unbound", ExpiresOn: time.Now().Add(time.Hour)}, nil
	})
	_, err = credential.GetToken(context.Background(), policy.TokenRequestOptions{EnableMTLSPoP: true})
	require.ErrorContains(t, err, "binding certificate")
	failure := errors.New("acquisition failed")
	credential.credential = tokenCredentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
		return azcore.AccessToken{}, failure
	})
	_, err = credential.GetToken(context.Background(), policy.TokenRequestOptions{EnableMTLSPoP: true})
	require.ErrorIs(t, err, failure)
}

func TestAutomaticPipeline(t *testing.T) {
	token := testToken(t)
	var requests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assertBoundRequest(t, r, token)
		assert.Empty(t, r.Header.Get("x-ms-tokenboundauth"), "Key Vault's policy, not azcore, sets this service-specific header")
		assert.Equal(t, uint16(tls.VersionTLS12), r.TLS.Version)
		w.WriteHeader(http.StatusOK)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ClientAuth: tls.RequireAnyClientCert}
	server.StartTLS()
	defer server.Close()
	credential := &checkedCredential{credential: tokenCredentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
		return token, nil
	})}
	pipeline := runtime.NewPipeline("mtls-pop-smoke", "v0.0.0", runtime.PipelineOptions{
		PerRetry: []policy.Policy{runtime.NewBearerTokenPolicy(credential, []string{vaultScope}, &policy.BearerTokenOptions{
			AuthorizationHandler: policy.AuthorizationHandler{
				OnRequest: func(_ *policy.Request, authNZ func(policy.TokenRequestOptions) error) error {
					return authNZ(policy.TokenRequestOptions{Scopes: []string{vaultScope}, EnableMTLSPoP: true})
				},
			},
		})},
	}, &policy.ClientOptions{Transport: boundTestClient(t, server)})
	for range 2 {
		req, err := runtime.NewRequest(context.Background(), http.MethodGet, server.URL)
		require.NoError(t, err)
		resp, err := pipeline.Do(req)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	}
	assert.Equal(t, int32(2), requests.Load())
	assert.Equal(t, int32(1), credential.calls.Load(), "the automatic pipeline should reuse its cached token")
}

func TestKeyVaultSDKColdChallenge(t *testing.T) {
	token := testToken(t)
	var trace sdkTrace
	var requests, challenges atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, "/secrets/test-secret/", r.URL.Path)
		if r.Header.Get("Authorization") == "" {
			challenges.Add(1)
			assert.Empty(t, r.TLS.PeerCertificates)
			assert.Empty(t, r.Header.Get("x-ms-tokenboundauth"))
			w.Header().Set("WWW-Authenticate",
				`Bearer authorization="https://login.microsoftonline.com/tenant" resource="https://vault.azure.net"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		assert.Equal(t, uint16(tls.VersionTLS12), r.TLS.Version)
		assertBoundRequest(t, r, token)
		assert.Equal(t, "true", r.Header.Get("x-ms-tokenboundauth"))
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(`{"value":"test-value"}`))
		assert.NoError(t, err)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ClientAuth: tls.RequestClientCert}
	server.StartTLS()
	defer server.Close()
	credential := &checkedCredential{credential: tokenCredentialFunc(func(_ context.Context, options policy.TokenRequestOptions) (azcore.AccessToken, error) {
		assert.Equal(t, []string{vaultScope}, options.Scopes)
		assert.Equal(t, "tenant", options.TenantID)
		return token, nil
	})}
	client, err := azsecrets.NewClient(server.URL, credential, &azsecrets.ClientOptions{
		ClientOptions: azcore.ClientOptions{
			Transport:        boundTestClient(t, server),
			Retry:            policy.RetryOptions{MaxRetries: -1},
			PerRetryPolicies: []policy.Policy{&trace},
		},
		// The loopback server doesn't have a vault.azure.net hostname.
		DisableChallengeResourceVerification: true,
	})
	require.NoError(t, err)
	for range 2 {
		response, err := client.GetSecret(context.Background(), "test-secret", "", nil)
		require.NoError(t, err)
		require.NotNil(t, response.Value)
		assert.Equal(t, "test-value", *response.Value)
	}
	assert.Equal(t, int32(1), challenges.Load())
	assert.Equal(t, int32(3), requests.Load())
	assert.Equal(t, int32(1), credential.calls.Load())
	path := filepath.Join(t.TempDir(), "trace.json")
	require.NoError(t, trace.write(path, "GetSecret"))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, `{"version":1,"operation":"GetSecret","exchanges":[{"auth":"anonymous","status":401},{"auth":"mtls_pop","status":200},{"auth":"mtls_pop","status":200}]}`, string(got))
	require.EqualError(t, recordTrace(trace, path, "GetSecret"), "recording SDK trace: file already exists")
}

func TestSDKTraceRequiresSuccessfulBoundReads(t *testing.T) {
	cfg := configuration{vaultURL: "https://example.vault.azure.net", secretName: "test-secret", timeout: time.Minute, recordSDK: "trace.json"}
	if attestationImported {
		require.NoError(t, cfg.validate())
	} else {
		require.ErrorContains(t, cfg.validate(), "positive PoP mode")
	}
	cfg.disableMTLSPoP = true
	require.ErrorContains(t, cfg.validate(), "positive PoP mode")

	path := filepath.Join(t.TempDir(), "trace.json")
	for _, trace := range []sdkTrace{
		nil,
		{{"anonymous", 401}, {"mtls_pop", 200}},
		{{"anonymous", 401}, {"mtls_pop", 200}, {"mtls_pop", 403}},
		{{"anonymous", 401}, {"mtls_pop", 200}, {"bearer", 200}},
	} {
		require.Error(t, trace.write(path, "GetSecret"))
		require.NoFileExists(t, path)
	}
}

func TestBearerControl(t *testing.T) {
	for _, bound := range []bool{false, true} {
		name := "bearer"
		if bound {
			name = "reject bound result"
		}
		t.Run(name, func(t *testing.T) {
			var acquisitions int
			credential := tokenCredentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
				acquisitions++
				if bound {
					return testToken(t), nil
				}
				return azcore.AccessToken{Token: "bearer-control", ExpiresOn: time.Now().Add(time.Hour)}, nil
			})
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Empty(t, r.TLS.PeerCertificates)
				assert.Empty(t, r.Header.Get("x-ms-tokenboundauth"))
				if r.Header.Get("Authorization") == "" {
					w.Header().Set("WWW-Authenticate",
						`Bearer authorization="https://login.microsoftonline.com/tenant" resource="https://vault.azure.net"`)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				assert.Equal(t, "Bearer bearer-control", r.Header.Get("Authorization"))
				_, err := w.Write([]byte(`{"value":"not-logged"}`))
				assert.NoError(t, err)
			}))
			server.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
			server.StartTLS()
			defer server.Close()
			// Exercise the credential opt-out, not bearer selection by an incapable transport.
			options := &azsecrets.ClientOptions{
				ClientOptions:                        azcore.ClientOptions{Transport: boundTestClient(t, server)},
				DisableChallengeResourceVerification: true,
			}
			err := verifyBearerControl(context.Background(), configuration{vaultURL: server.URL, secretName: "test-secret"}, credential, options)
			if bound {
				require.ErrorContains(t, err, "without a binding certificate")
			} else {
				require.NoError(t, err)
				assert.Equal(t, 3, acquisitions, "ordinary, PoP-requested, and one cached SDK acquisition")
				assert.Empty(t, options.PerRetryPolicies, "control observers must not mutate caller options")
				options.Transport = server.Client() // nonbindable: the SDK doesn't request PoP
				err = verifyBearerControl(t.Context(), configuration{vaultURL: server.URL, secretName: "test-secret"}, credential, options)
				require.ErrorContains(t, err, "SDK didn't propagate EnableMTLSPoP")
			}
		})
	}
}

func TestVerifyBuild(t *testing.T) {
	info := &debug.BuildInfo{}
	require.ErrorContains(t, verifyBuild(info), "azcore")
	localCore := &debug.Module{Path: "github.com/Azure/azure-sdk-for-go/sdk/azcore", Replace: &debug.Module{Path: "../../../azcore"}}
	localIdentity := &debug.Module{Path: "github.com/Azure/azure-sdk-for-go/sdk/azidentity", Replace: &debug.Module{Path: "../.."}}
	info.Deps = []*debug.Module{localCore}
	require.ErrorContains(t, verifyBuild(info), "azidentity")
	info.Deps = append(info.Deps, localIdentity)
	require.ErrorContains(t, verifyBuild(info), "internal")
	info.Deps = append(info.Deps, &debug.Module{
		Path: "github.com/Azure/azure-sdk-for-go/sdk/internal", Replace: &debug.Module{Path: "../../../internal"},
	})
	require.ErrorContains(t, verifyBuild(info), "azsecrets")
	info.Deps = append(info.Deps, &debug.Module{
		Path: "github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets", Replace: &debug.Module{Path: "../../../security/keyvault/azsecrets"},
	})
	require.ErrorContains(t, verifyBuild(info), "keyvault internal")
	info.Deps = append(info.Deps, &debug.Module{
		Path: "github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/internal", Replace: &debug.Module{Path: "../../../security/keyvault/internal"},
	})
	require.NoError(t, verifyBuild(info))
	localCore.Replace.Version = "(devel)"
	localIdentity.Replace.Version = "(devel)"
	require.NoError(t, verifyBuild(info))
	localIdentity.Replace = &debug.Module{Path: localIdentity.Path, Version: "v1.15.0"}
	require.ErrorContains(t, verifyBuild(info), "azidentity")
}

func TestSDKConcurrency(t *testing.T) {
	token := testToken(t)
	var reads atomic.Int32
	var fail atomic.Bool
	waves := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", `Bearer authorization="https://login.microsoftonline.com/tenant" resource="https://vault.azure.net"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		assertBoundRequest(t, r, token)
		assert.Equal(t, "true", r.Header.Get("x-ms-tokenboundauth"))
		n := int(reads.Add(1)) - 1
		if fail.Load() && n > 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, err := w.Write([]byte(`{"error":{"code":"not-logged","message":"not-logged"}}`))
			assert.NoError(t, err)
			return
		}
		if n%5 != 0 {
			wave := waves[n/5]
			if n%5 == 4 {
				close(wave)
			}
			select {
			case <-wave:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(`{"value":"not-logged"}`))
		assert.NoError(t, err)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ClientAuth: tls.RequestClientCert}
	server.StartTLS()
	defer server.Close()
	options := &azsecrets.ClientOptions{
		ClientOptions:                        azcore.ClientOptions{Transport: boundTestClient(t, server)},
		DisableChallengeResourceVerification: true,
	}
	credential := tokenCredentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
		return token, nil
	})
	cfg := configuration{vaultURL: server.URL, secretName: "test-secret", concurrency: 4}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, verifySDKConcurrency(ctx, cfg, credential, options))
	assert.Equal(t, int32(10), reads.Load(), "two baselines and two four-way concurrent waves")
	assert.Zero(t, options.Retry.MaxRetries, "the caller's retry options must not be modified")
	reads.Store(0)
	fail.Store(true)
	err := verifySDKConcurrency(ctx, cfg, credential, options)
	require.ErrorContains(t, err, "HTTP 403")
	assert.NotContains(t, err.Error(), "not-logged")
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	require.EqualError(t, verifySDKConcurrency(cancelled, cfg, credential, options), "1-client baseline: canceled")
}

func TestReadTokenIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, claims string
		wantErr      string
	}{
		{"v1", `{"appid":"CLIENT","oid":"OBJECT","tid":"TENANT"}`, ""},
		{"v2", `{"azp":"CLIENT","oid":"OBJECT","tid":"TENANT"}`, ""},
		{"missing principal", `{"appid":"CLIENT","tid":"TENANT"}`, "requires"},
		{"conflicting clients", `{"appid":"CLIENT","azp":"OTHER","oid":"OBJECT","tid":"TENANT"}`, "disagree"},
		{"wrong type", `{"appid":42,"oid":"OBJECT","tid":"TENANT"}`, "decoding"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token := "e30." + base64.RawURLEncoding.EncodeToString([]byte(tc.claims)) + ".sig"
			got, err := readTokenIdentity(token)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tokenIdentity{"client", "object", "tenant"}, got)
		})
	}
}

func TestIdentityIsolation(t *testing.T) {
	identities := [2]tokenIdentity{{"system", "system-object", "tenant"}, {"user", "user-object", "tenant"}}
	var tokens [2]azcore.AccessToken
	for i, id := range identities {
		tokens[i] = testToken(t)
		payload, err := tokenPayload(tokens[i].Token)
		require.NoError(t, err)
		var claims map[string]any
		require.NoError(t, json.Unmarshal(payload, &claims))
		claims["appid"], claims["oid"], claims["tid"] = id.clientID, id.objectID, id.tenantID
		payload, err = json.Marshal(claims)
		require.NoError(t, err)
		tokens[i].Token = "e30." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
	}
	var reads atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", `Bearer authorization="https://login.microsoftonline.com/tenant" resource="https://vault.azure.net"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		i := int(reads.Add(1)-1) % 2
		assertBoundRequest(t, r, tokens[i])
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(`{"value":"not-logged"}`))
		assert.NoError(t, err)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ClientAuth: tls.RequestClientCert}
	server.StartTLS()
	defer server.Close()
	options := &azsecrets.ClientOptions{
		ClientOptions:                        azcore.ClientOptions{Transport: boundTestClient(t, server)},
		DisableChallengeResourceVerification: true,
	}
	for _, tc := range []struct {
		name, wantErr string
		requestedID   string
		wrongBaseline bool
		switchLater   bool
	}{
		{name: "distinct identities"},
		{name: "wrong UAMI", wrongBaseline: true, wantErr: "doesn't match"},
		{name: "same principal", requestedID: "system", wrongBaseline: true, wantErr: "different principals"},
		{name: "cache crossed identities", switchLater: true, wantErr: "different identity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads.Store(0)
			var credentials [2]azcore.TokenCredential
			for i := range credentials {
				calls := 0
				credentials[i] = tokenCredentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
					calls++
					if i == 1 && (tc.wrongBaseline || tc.switchLater && calls > 1) {
						return tokens[0], nil
					}
					return tokens[i], nil
				})
			}
			requestedID := tc.requestedID
			if requestedID == "" {
				requestedID = "user"
			}
			err := verifyIdentityIsolation(context.Background(), configuration{
				vaultURL: server.URL, secretName: "test-secret", isolationClientID: requestedID,
			}, credentials, options)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, int32(4), reads.Load())
		})
	}
}
