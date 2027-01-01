// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azidentity

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/log"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/mock"
	"github.com/AzureAD/microsoft-authentication-library-for-go/apps/managedidentity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type userAgentValidatingPolicy struct {
	t     *testing.T
	appID string
}

func (p userAgentValidatingPolicy) Do(req *policy.Request) (*http.Response, error) {
	expected := "azsdk-go-" + component + "/" + version
	if p.appID != "" {
		expected = p.appID + " " + expected
	}
	if ua := req.Raw().Header.Get("User-Agent"); !strings.HasPrefix(ua, expected) {
		p.t.Fatalf("unexpected User-Agent %s", ua)
	}
	return req.Next()
}

func TestManagedIdentityCredential_UserAgent(t *testing.T) {
	for _, appID := range []string{"", "customvalue"} {
		options := ManagedIdentityCredentialOptions{
			ClientOptions: azcore.ClientOptions{
				Transport: &mockSTS{}, PerCallPolicies: []policy.Policy{userAgentValidatingPolicy{t: t, appID: appID}},
			},
		}

		c, err := NewManagedIdentityCredential(&options)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.GetToken(context.Background(), policy.TokenRequestOptions{Scopes: []string{t.Name()}})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestManagedIdentityCredential_MTLSPoP(t *testing.T) {
	c, err := NewManagedIdentityCredential(nil)
	require.NoError(t, err)
	c.mic.msalClient = fakeManagedIdentityClient{
		capabilities: func(context.Context) (managedidentity.Capabilities, error) {
			t.Fatal("an application without the optional import must not discover PoP capabilities")
			return managedidentity.Capabilities{}, nil
		},
		acquireToken: func(_ context.Context, resource string, opts ...managedidentity.AcquireTokenOption) (managedidentity.AuthResult, error) {
			assert.Equal(t, "https://vault.azure.net", resource)
			var got, want managedidentity.AcquireTokenOptions
			for _, opt := range opts {
				opt(&got)
			}
			managedidentity.WithClaims("")(&want)
			assert.Equal(t, want, got, "PoP support without the import must still acquire an ordinary token")
			return managedidentity.AuthResult{AccessToken: tokenValue}, nil
		},
	}
	token, err := c.GetToken(context.Background(), policy.TokenRequestOptions{
		Scopes: []string{"https://vault.azure.net/.default"}, EnableMTLSPoP: true,
	})
	require.NoError(t, err)
	assert.Equal(t, tokenValue, token.Token)
	assert.Nil(t, token.BindingCertificate)
}

func TestManagedIdentityCredential_MTLSPoPIdentitySelection(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("MSAL supports IMDSv2 mTLS PoP only on Windows")
	}
	setEnvironmentVariables(t, map[string]string{
		identityEndpoint: "", identityHeader: "", identityServerThumbprint: "",
		msiEndpoint: "", msiSecret: "", arcIMDSEndpoint: "",
		"MSAL_MI_DISABLE_IMDS_V2": "",
	})
	for _, tc := range []struct {
		name, parameter string
		id              ManagedIDKind
	}{
		{name: "system assigned"},
		{name: "client ID", parameter: "client_id", id: ClientID("11111111-2222-3333-4444-555555555555")},
		{name: "object ID", parameter: "object_id", id: ObjectID("22222222-3333-4444-5555-666666666666")},
		{name: "resource ID", parameter: "mi_res_id", id: ResourceID("/subscriptions/test/resourceGroups/test/providers/Microsoft.ManagedIdentity/userAssignedIdentities/test")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, close := mock.NewServer(mock.WithTransformAllRequestsToTestServerUrl())
			defer close()
			// Stop at metadata discovery, before any native key or certificate-store operation.
			srv.SetResponse(mock.WithStatusCode(http.StatusBadRequest), mock.WithHeader("Server", "IMDS"),
				mock.WithBody([]byte(`{"error":"invalid_request","error_description":"offline metadata rejection"}`)))
			wantQuery := url.Values{"cred-api-version": {"2.0"}}
			if tc.id != nil {
				wantQuery.Set(tc.parameter, tc.id.String())
			}
			c, err := NewManagedIdentityCredential(&ManagedIdentityCredentialOptions{
				ID: tc.id,
				ClientOptions: azcore.ClientOptions{
					Transport: srv,
					Retry:     policy.RetryOptions{MaxRetries: -1},
					PerCallPolicies: []policy.Policy{managedIdentityTestPolicy{do: func(req *policy.Request) {
						raw := req.Raw()
						assert.Equal(t, http.MethodGet, raw.Method)
						assert.Equal(t, "169.254.169.254", raw.URL.Host)
						assert.Equal(t, "/metadata/identity/getplatformmetadata", raw.URL.Path)
						assert.Equal(t, wantQuery, raw.URL.Query())
						assert.Equal(t, "true", raw.Header.Get("Metadata"))
						assert.NotEmpty(t, raw.Header.Get("x-ms-client-request-id"))
						assert.Contains(t, raw.Header.Get("User-Agent"), "azsdk-go-azidentity/")
					}}},
				},
			})
			require.NoError(t, err)
			// Exercise the SDK-created MSAL client's identity mapping directly. Eligibility
			// selection is covered separately without relying on native host capabilities.
			_, err = c.mic.msalClient.AcquireToken(context.Background(), t.Name(),
				managedidentity.WithMtlsProofOfPossession(), managedidentity.WithAttestationSupport())
			require.ErrorContains(t, err, "offline metadata rejection")
			assert.Equal(t, 1, srv.Requests(), "a failed mTLS request must not fall back to IMDSv1")
		})
	}
}

func TestManagedIdentityCredential_Attestation(t *testing.T) {
	setEnvironmentVariables(t, map[string]string{
		identityEndpoint: "", identityHeader: "", identityServerThumbprint: "",
		msiEndpoint: "", msiSecret: "", arcIMDSEndpoint: "",
	})
	for _, tc := range []struct {
		name                             string
		registered, requestPoP, disabled bool
		strength                         managedidentity.MtlsBindingStrength
		reason                           string
		tokenErr                         error
		transport                        policy.Transporter
	}{
		{name: "not imported", requestPoP: true, strength: managedidentity.MtlsBindingStrengthKeyGuard},
		{name: "ordinary bearer", registered: true, strength: managedidentity.MtlsBindingStrengthKeyGuard},
		{name: "opt out", registered: true, requestPoP: true, disabled: true, strength: managedidentity.MtlsBindingStrengthKeyGuard},
		{name: "unbindable transport", registered: true, requestPoP: true, strength: managedidentity.MtlsBindingStrengthKeyGuard, transport: &mockSTS{}},
		{name: "unsupported host", registered: true, requestPoP: true, reason: "host doesn't support KeyGuard"},
		{name: "software binding", registered: true, requestPoP: true, strength: managedidentity.MtlsBindingStrengthSoftware},
		{name: "attested PoP", registered: true, requestPoP: true, strength: managedidentity.MtlsBindingStrengthKeyGuard},
		{
			name: "attestation unavailable", registered: true, requestPoP: true, strength: managedidentity.MtlsBindingStrengthKeyGuard,
			tokenErr: managedidentity.ErrAttestationUnavailable,
		},
		{
			name: "KeyGuard unavailable after selection", registered: true, requestPoP: true, strength: managedidentity.MtlsBindingStrengthKeyGuard,
			tokenErr: managedidentity.ErrCredentialGuardNotAvailable,
		},
		{
			name: "IMDS rejects attestation", registered: true, requestPoP: true, strength: managedidentity.MtlsBindingStrengthKeyGuard,
			tokenErr: newAuthenticationFailedError(credNameManagedIdentity, "attestation rejected", &http.Response{
				StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader("attestation rejected")),
			}),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := ManagedIdentityCredentialOptions{DisableMTLSPoP: tc.disabled}
			options.Transport = tc.transport
			c, err := NewManagedIdentityCredential(&options)
			require.NoError(t, err)
			c.mic.keyGuardPlatform = true
			assert.False(t, c.mic.attestationAvailable(), "the parent module's test binary must not import the integration")
			if tc.registered {
				c.mic.attestationAvailable = func() bool { return true }
			}
			options.DisableMTLSPoP = !tc.disabled
			const claims = `{"access_token":{"test":"claim"}}`
			var want managedidentity.AcquireTokenOptions
			managedidentity.WithClaims(claims)(&want)
			discover := tc.registered && tc.requestPoP && !tc.disabled && tc.transport == nil
			selected := discover && tc.strength >= managedidentity.MtlsBindingStrengthKeyGuard
			if selected {
				managedidentity.WithMtlsProofOfPossession()(&want)
				managedidentity.WithAttestationSupport()(&want)
				managedidentity.WithMtlsPoPMinStrength(managedidentity.MtlsBindingStrengthKeyGuard)(&want)
			}
			calls, probes := 0, 0
			refresh := time.Now().UTC().Add(time.Hour)
			c.mic.msalClient = fakeManagedIdentityClient{
				capabilities: func(ctx context.Context) (managedidentity.Capabilities, error) {
					probes++
					assert.Equal(t, true, ctx.Value(imdsPoPContextKey{}))
					return managedidentity.Capabilities{
						Source: managedidentity.DefaultToIMDS, MaxSupportedBindingStrength: tc.strength, ErrorReason: tc.reason,
					}, nil
				},
				acquireToken: func(ctx context.Context, resource string, opts ...managedidentity.AcquireTokenOption) (managedidentity.AuthResult, error) {
					calls++
					assert.Equal(t, selected, ctx.Value(imdsPoPContextKey{}) == true)
					assert.Equal(t, "https://vault.azure.net", resource)
					var got managedidentity.AcquireTokenOptions
					for _, opt := range opts {
						opt(&got)
					}
					assert.Equal(t, want, got)
					if tc.tokenErr != nil {
						return managedidentity.AuthResult{}, tc.tokenErr
					}
					ar := managedidentity.AuthResult{AccessToken: tokenValue}
					ar.Metadata.RefreshOn = refresh
					return ar, nil
				},
			}
			var transportLogs int
			log.SetListener(func(e log.Event, msg string) {
				if e == EventAuthentication && strings.Contains(msg, "can't present a binding certificate") {
					transportLogs++
				}
			})
			defer log.SetListener(nil)
			var cred azcore.TokenCredential = c
			next := NewFakeCredential()
			if tc.tokenErr != nil {
				next.SetResponse(azcore.AccessToken{Token: "weaker"}, nil)
				cred, err = NewChainedTokenCredential([]azcore.TokenCredential{c, next}, nil)
				require.NoError(t, err)
			}
			earliestRecheck := time.Now().Add(bindingRecheckInterval)
			token, err := cred.GetToken(context.Background(), policy.TokenRequestOptions{
				Scopes: []string{"https://vault.azure.net/.default"}, Claims: claims, EnableMTLSPoP: tc.requestPoP,
			})
			assert.Equal(t, 1, calls, "attestation failure must not trigger an unattested fallback")
			if tc.transport != nil {
				assert.Equal(t, 1, transportLogs, "the credential should explain why it didn't request PoP")
			} else {
				assert.Zero(t, transportLogs)
			}
			if discover {
				assert.Equal(t, 1, probes)
			} else {
				assert.Zero(t, probes, "bearer, unimported, opted-out, and unbindable requests must not discover PoP capabilities")
			}
			if tc.tokenErr != nil {
				var authErr *AuthenticationFailedError
				require.ErrorAs(t, err, &authErr)
				assert.Equal(t, azcore.AccessToken{}, token)
				assert.Zero(t, next.getTokenCalls, "the chain must stop after selected attestation fails")
			} else {
				require.NoError(t, err)
				assert.Equal(t, tokenValue, token.Token)
				if discover && !selected {
					assert.WithinRange(t, token.RefreshOn, earliestRecheck, time.Now().Add(bindingRecheckInterval))
				} else {
					assert.Equal(t, refresh, token.RefreshOn)
				}
			}
		})
	}
}

func TestManagedIdentityCredential_BindingCertificate(t *testing.T) {
	c, err := NewManagedIdentityCredential(nil)
	require.NoError(t, err)
	cert := &tls.Certificate{}
	now := time.Now()
	for _, bound := range []bool{false, true} {
		ar := managedidentity.AuthResult{AccessToken: tokenValue, ExpiresOn: now}
		ar.Metadata.RefreshOn = now.Add(-time.Minute)
		if bound {
			ar.BindingCertificate = cert
		}
		c.mic.msalClient = fakeManagedIdentityClient{ar: ar}
		token, err := c.GetToken(context.Background(), policy.TokenRequestOptions{Scopes: []string{t.Name()}, EnableMTLSPoP: bound})
		require.NoError(t, err)
		assert.Equal(t, tokenValue, token.Token)
		assert.Equal(t, now.UTC(), token.ExpiresOn)
		assert.Equal(t, ar.Metadata.RefreshOn.UTC(), token.RefreshOn)
		assert.Same(t, ar.BindingCertificate, token.BindingCertificate)
	}
}

func TestManagedIdentityCredential_BindingRecheck(t *testing.T) {
	setManagedIdentityTestIMDS(t)
	for _, tc := range []struct {
		name, reason string
		refreshAfter time.Duration
	}{
		{"Windows VBS unavailable", managedidentity.ErrCredentialGuardNotAvailable.Error(), time.Hour},
		{"binding key repeatedly replaced by another process", "binding key kept being replaced", 0},
		{"valid v1 after temporary v2 loss", "", time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Reproduce the pinned MSAL's public result without touching the machine's key store.
			c, err := NewManagedIdentityCredential(&ManagedIdentityCredentialOptions{dac: true})
			require.NoError(t, err)
			c.mic.keyGuardPlatform = true
			c.mic.attestationAvailable = func() bool { return true }
			probes, acquisitions := 0, 0
			expiry := time.Now().UTC().Add(2 * time.Hour)
			var refresh time.Time
			if tc.refreshAfter != 0 {
				refresh = time.Now().UTC().Add(tc.refreshAfter)
			}
			c.mic.msalClient = fakeManagedIdentityClient{
				capabilities: func(context.Context) (managedidentity.Capabilities, error) {
					probes++
					caps := managedidentity.Capabilities{Source: managedidentity.DefaultToIMDS}
					if probes == 1 {
						caps.MaxSupportedBindingStrength = managedidentity.MtlsBindingStrengthSoftware
						caps.ErrorReason = tc.reason
					} else {
						caps.MaxSupportedBindingStrength = managedidentity.MtlsBindingStrengthKeyGuard
					}
					return caps, nil
				},
				acquireToken: func(_ context.Context, _ string, opts ...managedidentity.AcquireTokenOption) (managedidentity.AuthResult, error) {
					acquisitions++
					var got, want managedidentity.AcquireTokenOptions
					for _, opt := range opts {
						opt(&got)
					}
					managedidentity.WithClaims("")(&want)
					ar := managedidentity.AuthResult{AccessToken: tokenValue, ExpiresOn: expiry}
					ar.Metadata.RefreshOn = refresh
					if acquisitions == 2 {
						managedidentity.WithMtlsProofOfPossession()(&want)
						managedidentity.WithAttestationSupport()(&want)
						managedidentity.WithMtlsPoPMinStrength(managedidentity.MtlsBindingStrengthKeyGuard)(&want)
						ar.BindingCertificate = &tls.Certificate{}
					}
					assert.Equal(t, want, got)
					return ar, nil
				},
			}
			tro := policy.TokenRequestOptions{Scopes: []string{t.Name()}, EnableMTLSPoP: true}
			earliestRecheck := time.Now().Add(bindingRecheckInterval)
			tk, err := c.GetToken(t.Context(), tro)
			require.NoError(t, err)
			assert.Nil(t, tk.BindingCertificate)
			assert.Equal(t, expiry, tk.ExpiresOn)
			if tc.refreshAfter > 0 && tc.refreshAfter < bindingRecheckInterval {
				assert.Equal(t, refresh, tk.RefreshOn)
			} else {
				assert.WithinRange(t, tk.RefreshOn, earliestRecheck, time.Now().Add(bindingRecheckInterval))
			}
			tk, err = c.GetToken(t.Context(), tro)
			require.NoError(t, err)
			assert.NotNil(t, tk.BindingCertificate)
			assert.Equal(t, refresh, tk.RefreshOn)
			assert.Equal(t, 2, probes)
			assert.Equal(t, 2, acquisitions)
		})
	}
}

func setManagedIdentityTestIMDS(t *testing.T) {
	t.Helper()
	setEnvironmentVariables(t, map[string]string{
		identityEndpoint: "", identityHeader: "", identityServerThumbprint: "",
		msiEndpoint: "", msiSecret: "", arcIMDSEndpoint: "",
		"AZURE_POD_IDENTITY_AUTHORITY_HOST": "", "MSAL_MI_DISABLE_IMDS_V2": "",
	})
}

func TestManagedIdentityCredential_IMDSv1Discovery(t *testing.T) {
	setManagedIdentityTestIMDS(t)
	for _, tc := range []struct {
		name          string
		v2, compute   int
		shouldReprobe bool
	}{
		{"v1 only", http.StatusNotFound, http.StatusOK, false},
		{"v1 only with unavailable compute document", http.StatusNotFound, http.StatusServiceUnavailable, true},
		{"temporary v2 loss with valid v1 software strength and no reason", http.StatusServiceUnavailable, http.StatusOK, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var v2, v1, compute, tokens int
				c, err := NewManagedIdentityCredential(&ManagedIdentityCredentialOptions{ClientOptions: azcore.ClientOptions{
					// Leave the IMDS retry policy at its defaults. Intercept every attempt before the wire.
					PerRetryPolicies: []policy.Policy{policyFunc(func(req *policy.Request) (*http.Response, error) {
						r := req.Raw()
						res := &http.Response{Request: r, StatusCode: http.StatusOK, Header: make(http.Header), Body: http.NoBody}
						switch r.URL.Path {
						case "/metadata/identity/getplatformmetadata":
							v2++
							res.StatusCode = tc.v2
						case "/metadata/instance/compute":
							compute++
							res.StatusCode = tc.compute
							res.Body = io.NopCloser(strings.NewReader(`{"securityProfile":{"securityType":"TrustedLaunch"}}`))
						case "/metadata/identity/oauth2/token":
							if r.Header.Get(headerMetadata) == "" {
								v1++
								res.StatusCode = http.StatusBadRequest
							} else {
								tokens++
								if tokens == 1 {
									res.StatusCode = http.StatusNotFound
									res.Header.Set("x-ms-retry-after-ms", "1")
								} else {
									res.Body = io.NopCloser(strings.NewReader(string(accessTokenRespSuccess)))
								}
							}
						default:
							t.Fatalf("unexpected request: %s", r.URL.Path)
						}
						return res, nil
					})},
				}})
				require.NoError(t, err)
				c.mic.keyGuardPlatform = true
				c.mic.attestationAvailable = func() bool { return true }
				tro := policy.TokenRequestOptions{Scopes: []string{rand.Text()}, EnableMTLSPoP: true}
				tk, err := c.GetToken(t.Context(), tro)
				require.NoError(t, err)
				assert.Equal(t, tokenValue, tk.Token)
				assert.Nil(t, tk.BindingCertificate)
				assert.Equal(t, time.Now().UTC().Add(bindingRecheckInterval), tk.RefreshOn)
				assert.Equal(t, 2, tokens, "a real token request still retries 404")
				assert.Equal(t, 1, v2, "a capability probe never uses token-acquisition retries")
				assert.Equal(t, 1, v1)
				assert.Equal(t, 1, compute)
				// Reuse the same credential and MSAL client past the SDK's refresh hint. MSAL alone
				// knows whether its discovery answer is definitive; a temporary answer must expire.
				time.Sleep(time.Until(tk.RefreshOn))
				_, err = c.GetToken(t.Context(), tro)
				require.NoError(t, err)
				if tc.shouldReprobe {
					assert.Equal(t, 2, v2)
				} else {
					assert.Equal(t, 1, v2)
				}
			})
		})
	}
}

func TestManagedIdentityCredential_DiscoveryCancellation(t *testing.T) {
	setManagedIdentityTestIMDS(t)
	for _, dac := range []bool{false, true} {
		t.Run(fmt.Sprintf("DAC probe=%t", dac), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			attempts := 0
			c, err := NewManagedIdentityCredential(&ManagedIdentityCredentialOptions{dac: dac, ClientOptions: azcore.ClientOptions{
				PerRetryPolicies: []policy.Policy{policyFunc(func(req *policy.Request) (*http.Response, error) {
					attempts++
					require.Equal(t, "/metadata/identity/getplatformmetadata", req.Raw().URL.Path)
					cancel()
					require.ErrorIs(t, req.Raw().Context().Err(), context.Canceled)
					return nil, req.Raw().Context().Err()
				})},
			}})
			require.NoError(t, err)
			c.mic.keyGuardPlatform = true
			c.mic.attestationAvailable = func() bool { return true }
			tk, err := c.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{rand.Text()}, EnableMTLSPoP: true})
			require.ErrorIs(t, err, context.Canceled)
			assert.Zero(t, tk)
			assert.Equal(t, 1, attempts)
			assert.Equal(t, dac, c.mic.probeIMDS)
		})
	}
	t.Run("success racing cancellation", func(t *testing.T) {
		for _, stage := range []string{"discovery", "bearer acquisition", "selected acquisition"} {
			t.Run(stage, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				c, err := NewManagedIdentityCredential(nil)
				require.NoError(t, err)
				c.mic.keyGuardPlatform = true
				c.mic.attestationAvailable = func() bool { return true }
				c.mic.msalClient = fakeManagedIdentityClient{
					capabilities: func(context.Context) (managedidentity.Capabilities, error) {
						caps := managedidentity.Capabilities{Source: managedidentity.DefaultToIMDS}
						switch stage {
						case "discovery":
							cancel()
						case "selected acquisition":
							caps.MaxSupportedBindingStrength = managedidentity.MtlsBindingStrengthKeyGuard
						}
						return caps, nil
					},
					acquireToken: func(context.Context, string, ...managedidentity.AcquireTokenOption) (managedidentity.AuthResult, error) {
						require.NotEqual(t, "discovery", stage, "a canceled capability result must not select bearer")
						cancel()
						return managedidentity.AuthResult{AccessToken: tokenValue}, nil
					},
				}
				tk, err := c.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{t.Name()}, EnableMTLSPoP: true})
				require.ErrorIs(t, err, context.Canceled)
				assert.Zero(t, tk)
			})
		}
	})
}

func TestManagedIdentityCredential_BearerTransportDeadline(t *testing.T) {
	// App Service has no IMDS per-try timeout, so the deadline seen by the transport comes from
	// MSAL or the caller. A caller's shorter deadline and cancellation must reach the wire.
	setEnvironmentVariables(t, map[string]string{
		identityEndpoint: "http://localhost/identity", identityHeader: "test", identityServerThumbprint: "",
		msiEndpoint: "", msiSecret: "", arcIMDSEndpoint: "",
	})
	for _, timeout := range []time.Duration{5 * time.Second, 3 * time.Minute} {
		t.Run(timeout.String(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			want, _ := ctx.Deadline()
			attempts := 0
			c, err := NewManagedIdentityCredential(&ManagedIdentityCredentialOptions{ClientOptions: azcore.ClientOptions{
				PerRetryPolicies: []policy.Policy{policyFunc(func(req *policy.Request) (*http.Response, error) {
					attempts++
					got, ok := req.Raw().Context().Deadline()
					require.True(t, ok)
					assert.False(t, got.After(want), "the caller's deadline must never be extended")
					if timeout == 5*time.Second {
						assert.Equal(t, want, got)
					} else {
						t.Logf("MSAL bearer transport deadline with %s caller budget: %s", timeout, time.Until(got).Round(time.Second))
					}
					cancel()
					require.ErrorIs(t, req.Raw().Context().Err(), context.Canceled)
					return nil, req.Raw().Context().Err()
				})},
			}})
			require.NoError(t, err)
			tk, err := c.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{rand.Text()}})
			require.Error(t, err)
			assert.Zero(t, tk)
			assert.Equal(t, 1, attempts)
		})
	}
}

func TestManagedIdentityCredential_CapabilityFailure(t *testing.T) {
	for _, chained := range []bool{false, true} {
		for _, expected := range []error{errors.New("discovery failed"), context.Canceled, context.DeadlineExceeded, nil} {
			name := "no detected source"
			if expected != nil {
				name = expected.Error()
			}
			t.Run(fmt.Sprintf("%s/chained=%t", name, chained), func(t *testing.T) {
				c, err := NewManagedIdentityCredential(nil)
				require.NoError(t, err)
				c.mic.attestationAvailable = func() bool { return true }
				c.mic.chained = chained
				c.mic.keyGuardPlatform = true
				c.mic.msalClient = fakeManagedIdentityClient{
					capabilities: func(context.Context) (managedidentity.Capabilities, error) {
						return managedidentity.Capabilities{ErrorReason: "no source"}, expected
					},
					acquireToken: func(context.Context, string, ...managedidentity.AcquireTokenOption) (managedidentity.AuthResult, error) {
						t.Fatal("discovery failure must not trigger bearer acquisition")
						return managedidentity.AuthResult{}, nil
					},
				}
				_, err = c.GetToken(context.Background(), policy.TokenRequestOptions{Scopes: []string{t.Name()}, EnableMTLSPoP: true})
				if errors.Is(expected, context.Canceled) || errors.Is(expected, context.DeadlineExceeded) {
					require.ErrorIs(t, err, expected)
				} else if chained {
					var unavailable credentialUnavailable
					require.ErrorAs(t, err, &unavailable)
				} else {
					var authenticationFailed *AuthenticationFailedError
					require.ErrorAs(t, err, &authenticationFailed)
				}
			})
		}
	}
}

func TestManagedIdentityClient_MTLSFactory(t *testing.T) {
	setEnvironmentVariables(t, map[string]string{
		identityEndpoint: "", identityHeader: "", identityServerThumbprint: "",
		msiEndpoint: "", msiSecret: "", arcIMDSEndpoint: "",
	})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.Header.Get("User-Agent"), "azsdk-go-azidentity/")
		assert.Equal(t, "present", r.Header.Get("Test-Policy"))
		_, err := io.WriteString(w, "{}")
		assert.NoError(t, err)
	}))
	defer server.Close()
	base := server.Client()
	var redirectCalls int
	base.CheckRedirect = func(*http.Request, []*http.Request) error {
		redirectCalls++
		return nil
	}
	var policyCalls int
	opts := &ManagedIdentityCredentialOptions{ClientOptions: azcore.ClientOptions{
		Transport: base,
		PerCallPolicies: []policy.Policy{managedIdentityTestPolicy{do: func(req *policy.Request) {
			policyCalls++
			req.Raw().Header.Set("Test-Policy", "present")
		}}},
	}}
	c, err := newManagedIdentityClient(opts)
	require.NoError(t, err)
	// modifying the caller's options after construction must not affect pipelines built later
	opts.PerCallPolicies[0] = managedIdentityTestPolicy{do: func(req *policy.Request) {
		req.Raw().Header.Set("Test-Policy", "replaced")
	}}
	first, err := c.NewMtlsClient()
	require.NoError(t, err)
	second, err := c.NewMtlsClient()
	require.NoError(t, err)
	assert.NotSame(t, first, second)
	var configured *http.Client
	augment := func(got *http.Client) (*http.Client, error) {
		assert.NotSame(t, base, got)
		assert.Same(t, base.Transport, got.Transport)
		require.NotNil(t, got.CheckRedirect)
		assert.ErrorIs(t, got.CheckRedirect(nil, nil), http.ErrUseLastResponse)
		assert.Zero(t, redirectCalls)
		copy := *got
		configured = &copy
		return configured, nil
	}
	require.NoError(t, first.ConfigureClient(augment))
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	resp, err := first.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, 1, policyCalls)
	require.Nil(t, c.configurableClient.client, "the shared pipeline must not be reconfigured")
	first.CloseIdleConnections()
	c.CloseIdleConnections()
	require.NoError(t, base.CheckRedirect(nil, nil), "the caller's policy must not be modified")
	require.Equal(t, 1, redirectCalls)
	expectedErr := errors.New("augmentation failed")
	require.ErrorIs(t, second.ConfigureClient(func(*http.Client) (*http.Client, error) { return nil, expectedErr }), expectedErr)
}

type managedIdentityTestPolicy struct {
	do func(*policy.Request)
}

func (p managedIdentityTestPolicy) Do(req *policy.Request) (*http.Response, error) {
	p.do(req)
	return req.Next()
}

func TestManagedIdentityClient_MTLSFactoryCustomTransport(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()
	c := &managedIdentityClient{clientOptions: azcore.ClientOptions{Transport: srv}}
	_, err := c.NewMtlsClient()
	require.ErrorContains(t, err, "*http.Client")
}

func TestManagedIdentityClient_DiscoveryRedirectPolicy(t *testing.T) {
	setEnvironmentVariables(t, map[string]string{
		identityEndpoint: "", identityHeader: "", identityServerThumbprint: "",
		msiEndpoint: "", msiSecret: "", arcIMDSEndpoint: "",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "/")
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()
	base := srv.Client()
	callbacks := 0
	base.CheckRedirect = func(*http.Request, []*http.Request) error {
		callbacks++
		return http.ErrUseLastResponse
	}
	c, err := newManagedIdentityClient(&ManagedIdentityCredentialOptions{
		ClientOptions: azcore.ClientOptions{Transport: base},
	})
	require.NoError(t, err)
	for _, marked := range []bool{false, true, false} {
		ctx := t.Context()
		if marked {
			ctx = context.WithValue(ctx, imdsPoPContextKey{}, true)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
		require.NoError(t, err)
		before := callbacks
		res, err := c.Do(req)
		require.NoError(t, err)
		require.Equal(t, http.StatusFound, res.StatusCode)
		require.NoError(t, res.Body.Close())
		if marked {
			require.Equal(t, before, callbacks)
		} else {
			require.Equal(t, before+1, callbacks)
		}
	}
}

func TestMTLSTransportSupported(t *testing.T) {
	for _, tc := range []struct {
		name      string
		transport policy.Transporter
		want      bool
	}{
		{name: "default", want: true},
		{name: "default transport", transport: &http.Client{}, want: true},
		{name: "TLS 1.3", transport: &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}}}, want: true},
		{name: "custom transporter", transport: &mockSTS{}},
		{name: "custom round tripper", transport: &http.Client{Transport: &managedIdentityIdleTransport{}}},
		{name: "TLS dialer", transport: &http.Client{Transport: &http.Transport{
			DialTLSContext: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("unexpected call") },
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, mtlsTransportSupported(tc.transport))
		})
	}
}

func TestManagedIdentityClient_MTLSFactoryCleanup(t *testing.T) {
	baseTransport := &managedIdentityIdleTransport{}
	base := &http.Client{Transport: baseTransport}
	c := &managedIdentityClient{clientOptions: azcore.ClientOptions{Transport: base}}
	child, err := c.NewMtlsClient()
	require.NoError(t, err)
	child.CloseIdleConnections()
	assert.Zero(t, baseTransport.closed, "an unconfigured child must not close the caller's pool")
	childTransport := &managedIdentityIdleTransport{}
	require.NoError(t, child.ConfigureClient(func(got *http.Client) (*http.Client, error) {
		require.Same(t, base.Transport, got.Transport)
		return &http.Client{Transport: childTransport}, nil
	}))
	child.CloseIdleConnections()
	c.CloseIdleConnections()
	assert.Equal(t, 1, childTransport.closed)
	assert.Zero(t, baseTransport.closed, "MSAL cleanup must never close the caller's pool")

	unchanged, err := c.NewMtlsClient()
	require.NoError(t, err)
	require.NoError(t, unchanged.ConfigureClient(func(got *http.Client) (*http.Client, error) { return got, nil }))
	unchanged.CloseIdleConnections()
	assert.Zero(t, baseTransport.closed, "an augmentation returning the base unchanged must not make it closable")
}

type managedIdentityIdleTransport struct {
	closed int
}

func (*managedIdentityIdleTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("unexpected request")
}

func (t *managedIdentityIdleTransport) CloseIdleConnections() {
	t.closed++
}
