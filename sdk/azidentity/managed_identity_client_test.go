// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azidentity

import (
	"context"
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
			c.mic.msalClient = fakeManagedIdentityClient{
				capabilities: func(context.Context) (managedidentity.Capabilities, error) {
					probes++
					return managedidentity.Capabilities{
						Source: managedidentity.DefaultToIMDS, MaxSupportedBindingStrength: tc.strength, ErrorReason: tc.reason,
					}, nil
				},
				acquireToken: func(_ context.Context, resource string, opts ...managedidentity.AcquireTokenOption) (managedidentity.AuthResult, error) {
					calls++
					assert.Equal(t, "https://vault.azure.net", resource)
					var got managedidentity.AcquireTokenOptions
					for _, opt := range opts {
						opt(&got)
					}
					assert.Equal(t, want, got)
					if tc.tokenErr != nil {
						return managedidentity.AuthResult{}, tc.tokenErr
					}
					return managedidentity.AuthResult{AccessToken: tokenValue}, nil
				},
			}
			var transportLogs int
			log.SetListener(func(e log.Event, msg string) {
				if e == EventAuthentication && strings.Contains(msg, "can't present a binding certificate") {
					transportLogs++
				}
			})
			defer log.SetListener(nil)
			token, err := c.GetToken(context.Background(), policy.TokenRequestOptions{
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
			} else {
				require.NoError(t, err)
				assert.Equal(t, tokenValue, token.Token)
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
	before := keyGuardOS
	defer func() { keyGuardOS = before }()
	now := time.Now()
	for _, tc := range []struct {
		name                           string
		keyGuardOS, requestPoP, capped bool
		strength                       managedidentity.MtlsBindingStrength
		reason                         string
		refreshOn                      time.Time
	}{
		{name: "possibly transient failure", keyGuardOS: true, requestPoP: true, strength: managedidentity.MtlsBindingStrengthSoftware, reason: "key provider failed", refreshOn: now.Add(time.Hour), capped: true},
		{name: "no RefreshOn", keyGuardOS: true, requestPoP: true, strength: managedidentity.MtlsBindingStrengthSoftware, reason: "key provider failed", capped: true},
		{name: "earlier RefreshOn", keyGuardOS: true, requestPoP: true, strength: managedidentity.MtlsBindingStrengthSoftware, reason: "key provider failed", refreshOn: now.Add(time.Minute)},
		{name: "no ErrorReason", keyGuardOS: true, requestPoP: true, strength: managedidentity.MtlsBindingStrengthSoftware, refreshOn: now.Add(time.Hour)},
		{name: "not Windows", requestPoP: true, strength: managedidentity.MtlsBindingStrengthSoftware, reason: "key provider failed", refreshOn: now.Add(time.Hour)},
		{name: "PoP not requested", keyGuardOS: true, strength: managedidentity.MtlsBindingStrengthSoftware, reason: "key provider failed", refreshOn: now.Add(time.Hour)},
		{name: "KeyGuard", keyGuardOS: true, requestPoP: true, strength: managedidentity.MtlsBindingStrengthKeyGuard, reason: "unrelated", refreshOn: now.Add(time.Hour)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keyGuardOS = tc.keyGuardOS
			c, err := NewManagedIdentityCredential(nil)
			require.NoError(t, err)
			c.mic.attestationAvailable = func() bool { return true }
			ar := managedidentity.AuthResult{AccessToken: tokenValue, ExpiresOn: now.Add(2 * time.Hour)}
			ar.Metadata.RefreshOn = tc.refreshOn
			c.mic.msalClient = fakeManagedIdentityClient{
				ar: ar,
				capabilities: func(context.Context) (managedidentity.Capabilities, error) {
					return managedidentity.Capabilities{
						Source: managedidentity.DefaultToIMDS, MaxSupportedBindingStrength: tc.strength, ErrorReason: tc.reason,
					}, nil
				},
			}
			token, err := c.GetToken(context.Background(), policy.TokenRequestOptions{Scopes: []string{t.Name()}, EnableMTLSPoP: tc.requestPoP})
			require.NoError(t, err)
			if tc.capped {
				assert.WithinDuration(t, time.Now().Add(bindingRecheckInterval), token.RefreshOn, 5*time.Second)
			} else {
				assert.Equal(t, tc.refreshOn.UTC(), token.RefreshOn)
			}
			assert.Equal(t, ar.ExpiresOn.UTC(), token.ExpiresOn, "the cap mustn't change the token's expiration")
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
		assert.Same(t, base, got)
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
		require.Same(t, base, got)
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
