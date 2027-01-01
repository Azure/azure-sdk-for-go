// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azsecrets_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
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

type tokenCredentialFunc func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error)

func (c tokenCredentialFunc) GetToken(ctx context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return c(ctx, tro)
}

func bindingClient(server *httptest.Server) *http.Client {
	return &http.Client{Transport: runtime.NewTokenBindingTransport(&runtime.TokenBindingTransportOptions{
		TLSClientConfig: server.Client().Transport.(*http.Transport).TLSClientConfig,
	})}
}

func TestClientMTLSPoPCAE(t *testing.T) {
	type acquisition struct {
		claims string
		pop    bool
	}
	const claims = "testing1"
	var certs [2]tls.Certificate
	for i := range certs {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		leaf := &x509.Certificate{
			SerialNumber: big.NewInt(int64(i + 1)), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}
		der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
		require.NoError(t, err)
		certs[i] = tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	}
	for _, tc := range []struct {
		name, initial, onClaims string
		want                    []acquisition
	}{
		{"bound throughout", "bound", "bound", []acquisition{{"", true}, {claims, true}}},
		{"credential returns bound on claims", "bearer", "bound", []acquisition{{"", true}, {claims, true}}},
		{"credential returns bearer on claims", "bound", "bearer", []acquisition{{"", true}, {claims, true}}},
		{"tenant denied on claims", "bound", "denied", []acquisition{{"", true}, {claims, true}, {claims, false}}},
		{"remembered bearer", "denied", "bearer", []acquisition{{"", true}, {"", false}, {claims, false}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := requests.Add(1)
				if n == 1 {
					assert.Empty(t, r.Header.Values("Authorization"))
					assert.Empty(t, r.Header.Values("x-ms-tokenboundauth"))
					assert.Empty(t, r.TLS.PeerCertificates)
					w.Header().Set("WWW-Authenticate", `Bearer authorization="https://login.microsoftonline.com/tenant", resource="https://vault.azure.net"`)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if !assert.LessOrEqual(t, n, int32(3)) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				token := "initial"
				mode := tc.initial
				if n == 3 {
					token, mode = "renewed", tc.onClaims
				}
				if mode == "bound" {
					assert.Equal(t, "mtls_pop "+token, r.Header.Get("Authorization"))
					assert.Equal(t, []string{"true"}, r.Header.Values("x-ms-tokenboundauth"))
					if assert.Len(t, r.TLS.PeerCertificates, 1) {
						assert.Equal(t, certs[n-2].Certificate[0], r.TLS.PeerCertificates[0].Raw)
					}
				} else {
					assert.Equal(t, "Bearer "+token, r.Header.Get("Authorization"))
					assert.Empty(t, r.Header.Values("x-ms-tokenboundauth"))
					assert.Empty(t, r.TLS.PeerCertificates)
				}
				if n == 2 {
					w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_claims", claims="dGVzdGluZzE="`)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, err := io.WriteString(w, `{"value":"test value"}`)
				assert.NoError(t, err)
			}))
			server.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
			server.StartTLS()
			defer server.Close()

			var got []acquisition
			cred := tokenCredentialFunc(func(_ context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
				got = append(got, acquisition{tro.Claims, tro.EnableMTLSPoP})
				assert.True(t, tro.EnableCAE)
				assert.Equal(t, []string{"https://vault.azure.net/.default"}, tro.Scopes)
				assert.Equal(t, "tenant", tro.TenantID)
				mode, value := tc.initial, "initial"
				if tro.Claims != "" {
					mode, value = tc.onClaims, "renewed"
				}
				if mode == "denied" && tro.EnableMTLSPoP {
					return azcore.AccessToken{}, &azidentity.AuthenticationFailedError{RawResponse: &http.Response{
						StatusCode: http.StatusBadRequest,
						Body:       io.NopCloser(strings.NewReader(`{"error":"invalid_request","error_description":"AADSTS3921996: tenant not eligible"}`)),
					}}
				}
				token := azcore.AccessToken{Token: value, ExpiresOn: time.Now().Add(time.Hour)}
				if mode == "bound" {
					token.BindingCertificate = &certs[0]
					if tro.Claims != "" {
						token.BindingCertificate = &certs[1]
					}
				}
				return token, nil
			})
			client, err := azsecrets.NewClient(server.URL, cred, &azsecrets.ClientOptions{
				ClientOptions:                        azcore.ClientOptions{Transport: bindingClient(server)},
				DisableChallengeResourceVerification: true, // loopback TLS server
			})
			require.NoError(t, err)
			res, err := client.GetSecret(context.Background(), "test", "", nil)
			require.NoError(t, err)
			require.NotNil(t, res.Value)
			assert.Equal(t, "test value", *res.Value)
			assert.Equal(t, int32(3), requests.Load())
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestClientMTLSPoP(t *testing.T) {
	for _, mode := range []string{"bound", "bearer", "tenant fallback", "tenant transition"} {
		t.Run(mode, func(t *testing.T) {
			var boundRequests atomic.Int32
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "" {
					assert.Empty(t, r.TLS.PeerCertificates)
					// This host is a custom gateway; the absolute Key Vault resource must win even
					// though the gateway advertises its own relative scope first.
					w.Header().Add("WWW-Authenticate", `Bearer authorization_uri="https://login.example/gateway", scope="read"`)
					w.Header().Add("WWW-Authenticate", `Bearer authorization="https://login.microsoftonline.com/tenant", resource="https://vault.azure.net"`)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if mode == "bound" || (mode == "tenant transition" && r.Header.Get("Authorization") == "mtls_pop bound") {
					assert.Equal(t, "mtls_pop bound", r.Header.Get("Authorization"))
					assert.Equal(t, "true", r.Header.Get("x-ms-tokenboundauth"))
					assert.Len(t, r.TLS.PeerCertificates, 1)
					if mode == "tenant transition" && boundRequests.Add(1)%2 == 0 {
						w.Header().Set("WWW-Authenticate", `Bearer authorization="https://login.microsoftonline.com/tenant2", resource="https://vault.azure.net"`)
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
				} else {
					assert.Equal(t, "Bearer bearer", r.Header.Get("Authorization"))
					assert.Empty(t, r.Header.Get("x-ms-tokenboundauth"))
					assert.Empty(t, r.TLS.PeerCertificates)
				}
				w.Header().Set("Content-Type", "application/json")
				_, err := io.WriteString(w, `{"value":"test value"}`)
				assert.NoError(t, err)
			}))
			server.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
			server.StartTLS()
			defer server.Close()
			var modes []bool
			leaf := tokenCredentialFunc(func(_ context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
				modes = append(modes, tro.EnableMTLSPoP)
				if mode != "tenant transition" {
					require.Equal(t, "tenant", tro.TenantID)
				}
				require.Equal(t, []string{"https://vault.azure.net/.default"}, tro.Scopes)
				if (mode == "tenant fallback" || (mode == "tenant transition" && tro.TenantID == "tenant2")) && tro.EnableMTLSPoP {
					return azcore.AccessToken{}, &azidentity.AuthenticationFailedError{RawResponse: &http.Response{
						StatusCode: http.StatusBadRequest,
						Body:       io.NopCloser(strings.NewReader(`{"error":"invalid_request","error_description":"AADSTS3921996: tenant not eligible"}`)),
					}}
				}
				tk := azcore.AccessToken{Token: "bearer", ExpiresOn: time.Now().Add(time.Hour)}
				if mode == "bound" || (mode == "tenant transition" && tro.TenantID == "tenant") {
					require.True(t, tro.EnableMTLSPoP)
					tk.Token, tk.BindingCertificate = "bound", &server.TLS.Certificates[0]
				}
				return tk, nil
			})
			chain, err := azidentity.NewChainedTokenCredential([]azcore.TokenCredential{
				tokenCredentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
					return azcore.AccessToken{}, azidentity.NewCredentialUnavailableError("not configured")
				}), leaf,
			}, nil)
			require.NoError(t, err)
			transport := bindingClient(server)
			for clientIndex := range 2 {
				client, err := azsecrets.NewClient(server.URL, chain, &azsecrets.ClientOptions{
					ClientOptions:                        azcore.ClientOptions{Transport: transport},
					DisableChallengeResourceVerification: true,
				})
				require.NoError(t, err)
				reads := 2 - clientIndex
				if mode == "tenant transition" {
					reads++
				}
				for range reads {
					res, err := client.GetSecret(context.Background(), "test", "", nil)
					require.NoError(t, err)
					require.NotNil(t, res.Value)
					require.Equal(t, "test value", *res.Value)
				}
			}
			switch mode {
			case "tenant transition":
				require.Equal(t, []bool{true, true, false, true, true, false}, modes,
					"a tenant change must replace the old token and cache the successful fallback")
			case "tenant fallback":
				require.Equal(t, []bool{true, false, true, false}, modes,
					"the next read must reuse the fallback token, but another client must acquire its own")
			default:
				require.Equal(t, []bool{true, true}, modes, "each client must signal PoP automatically and cache the actual returned token")
			}
		})
	}
}
