// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package internal

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/streaming"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/mock"
	"github.com/stretchr/testify/require"
)

const (
	challengedToken = "needs more claims"
	claimsToken     = "all the claims"
	kvChallenge1    = `Bearer authorization="https://login.microsoftonline.com/tenant", resource="https://vault.azure.net"`
	kvChallenge2    = `Bearer authorization="https://login.microsoftonline.com/tenant2", resource="https://vault.azure.net"`
	caeChallenge1   = `Bearer realm="", authorization_uri="https://login.microsoftonline.com/common/oauth2/authorize", error="insufficient_claims", claims="dGVzdGluZzE="`
	caeChallenge2   = `Bearer realm="", authorization_uri="https://login.microsoftonline.com/common/oauth2/authorize", error="insufficient_claims", claims="dGVzdGluZzI="`
)

// requireToken is a mock.Response predicate that checks a request for the expected token
var requireToken = func(t *testing.T, want string) func(req *http.Request) bool {
	return func(r *http.Request) bool {
		_, actual, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		require.Equal(t, want, actual)
		return true
	}
}

type credentialFunc func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error)

func (cf credentialFunc) GetToken(ctx context.Context, options policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return cf(ctx, options)
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func (f roundTripperFunc) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestChallengePolicy_WrapTransportMarker(t *testing.T) {
	cred := credentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
		return azcore.AccessToken{}, nil
	})
	for _, test := range []struct {
		cred azcore.TokenCredential
		want bool
	}{
		{cred, true},
		{nil, false},
	} {
		p := NewKeyVaultChallengePolicy(test.cred, nil)
		marker, ok := p.(interface {
			WrapTransport(policy.Transporter) policy.Transporter
		})
		require.True(t, ok)
		client := &http.Client{}
		wrapped := marker.WrapTransport(client)
		if test.want {
			require.NotSame(t, client, wrapped)
		} else {
			require.Same(t, client, wrapped)
		}
	}
}

func TestChallengePolicy(t *testing.T) {
	accessToken := "***"
	resource := "https://vault.azure.net"
	scope := "https://vault.azure.net/.default"
	challengeResource := `Bearer authorization="https://login.microsoftonline.com/{tenant}", resource="{resource}"`
	challengeScope := `Bearer authorization="https://login.microsoftonline.com/{tenant}", scope="{resource}"`

	for _, test := range []struct {
		expectedScope, format, resource string
		disableVerify, err              bool
	}{
		// happy path: resource matches requested vault's host (vault.azure.net)
		{format: challengeResource, resource: resource, expectedScope: scope},
		{format: challengeResource, resource: resource, disableVerify: true, expectedScope: scope},
		{format: challengeScope, resource: scope, expectedScope: scope},
		{format: challengeScope, resource: scope, disableVerify: true, expectedScope: scope},
		{format: challengeResource, resource: "https://VAULT.AZURE.NET", expectedScope: "https://VAULT.AZURE.NET/.default"},
		// the policy should prefer scope to resource when a challenge specifies both
		{format: fmt.Sprintf(`%s scope="%s"`, challengeResource, scope), resource: resource, expectedScope: scope},
		{format: challengeScope + ` resource="ignore me"`, resource: scope, expectedScope: scope},

		// error cases: resource/scope doesn't match the requested vault's host (vault.azure.net)
		{format: challengeResource, resource: "https://vault.azure.cn", err: true},
		{format: challengeResource, resource: "https://myvault.azure.net", err: true},
		{format: challengeScope, resource: "https://vault.azure.cn/.default", err: true},
		{format: challengeScope, resource: "https://myvault.azure.net/.default", err: true},

		// the policy shouldn't return errors for the above cases when verification is disabled
		{format: challengeResource, resource: "https://vault.azure.cn", disableVerify: true, expectedScope: "https://vault.azure.cn/.default"},
		{format: challengeResource, resource: "https://myvault.azure.net", disableVerify: true, expectedScope: "https://myvault.azure.net/.default"},
		{format: challengeScope, resource: "https://vault.azure.cn/.default", disableVerify: true, expectedScope: "https://vault.azure.cn/.default"},
		{format: challengeScope, resource: "https://myvault.azure.net/.default", disableVerify: true, expectedScope: "https://myvault.azure.net/.default"},
	} {
		t.Run("", func(t *testing.T) {
			srv, close := mock.NewServer(mock.WithTransformAllRequestsToTestServerUrl())
			defer close()
			srv.AppendResponse(
				mock.WithHeader("WWW-Authenticate", strings.ReplaceAll(test.format, "{resource}", test.resource)),
				mock.WithStatusCode(401),
			)
			srv.AppendResponse(mock.WithPredicate(func(r *http.Request) bool {
				if authz := r.Header.Values("Authorization"); len(authz) != 1 || authz[0] != "Bearer "+accessToken {
					t.Errorf(`unexpected Authorization "%s"`, authz)
				}
				return true
			}))
			srv.AppendResponse()
			authenticated := false
			cred := credentialFunc(func(ctx context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
				authenticated = true
				require.Equal(t, []string{test.expectedScope}, tro.Scopes)
				require.Equal(t, "{tenant}", tro.TenantID)
				return azcore.AccessToken{Token: accessToken, ExpiresOn: time.Now().Add(time.Hour)}, nil
			})
			p := NewKeyVaultChallengePolicy(cred, &KeyVaultChallengePolicyOptions{DisableChallengeResourceVerification: test.disableVerify})
			pl := runtime.NewPipeline("", "",
				runtime.PipelineOptions{PerRetry: []policy.Policy{p}},
				&policy.ClientOptions{Transport: srv},
			)
			req, err := runtime.NewRequest(context.Background(), "GET", "https://42.vault.azure.net")
			require.NoError(t, err)
			_, err = pl.Do(req)
			if test.err {
				expected := fmt.Sprintf(challengeMatchError, test.resource)
				require.EqualError(t, err, expected)
				var nre errorinfo.NonRetriable
				require.ErrorAs(t, err, &nre)
			} else {
				require.True(t, authenticated, "policy should have authenticated")
			}
		})
	}
}

func TestChallengePolicy_Origin(t *testing.T) {
	for _, verify := range []bool{true, false} {
		t.Run(fmt.Sprintf("verify=%t", verify), func(t *testing.T) {
			k := keyVaultAuthorizer{verifyChallengeResource: verify}
			request := func(endpoint string) *policy.Request {
				req, err := runtime.NewRequest(context.Background(), http.MethodGet, endpoint)
				require.NoError(t, err)
				return req
			}
			res := &http.Response{Header: http.Header{}}
			res.Header.Set("WWW-Authenticate", kvChallenge1)
			calls := 0
			authorize := func(tro policy.TokenRequestOptions) error {
				calls++
				require.Equal(t, "tenant", tro.TenantID)
				return nil
			}
			first := request("https://one.vault.azure.net")
			other := request("https://two.vault.azure.net")
			require.NoError(t, k.authorize(first, authorize))
			require.NoError(t, k.authorize(other, authorize))
			require.Zero(t, calls)
			require.NoError(t, k.authorizeOnChallenge(first, res, authorize))

			// A second in-flight challenge must not replace the first origin.
			res.Header.Set("WWW-Authenticate", kvChallenge2)
			require.ErrorIs(t, k.authorizeOnChallenge(other, res, authorize), errChallengeOrigin)
			require.ErrorIs(t, k.authorize(other, authorize), errChallengeOrigin)
			require.ErrorIs(t, k.authorize(request("https://one.vault.azure.net:8443"), authorize), errChallengeOrigin)
			require.Error(t, k.authorize(request("http://one.vault.azure.net"), authorize))
			require.Equal(t, 1, calls)

			require.NoError(t, k.authorize(request("https://ONE.vault.azure.net:443/keys?page=2"), authorize))
			require.Equal(t, 2, calls)
			require.NoError(t, k.authorize(request("https://one.vault.azure.net:0443/keys"), authorize))
			require.Equal(t, 3, calls)
		})
	}
}

func TestChallengePolicy_RedirectedChallenge(t *testing.T) {
	const origin = "https://vault.a.b"
	const challenge = `Bearer authorization="https://login.microsoftonline.com/tenant", resource="https://a.b"`
	for _, verify := range []bool{true, false} {
		for _, test := range []struct {
			name, target string
			allowed      bool
		}{
			{"same origin", "/end", true},
			{"same origin with default port", "https://vault.a.b:443/end", true},
			{"different host", "https://other.a.b/end", false},
			{"different port", "https://vault.a.b:8443/end", false},
			{"different scheme", "http://vault.a.b/end", false},
		} {
			t.Run(fmt.Sprintf("verify=%t/%s", verify, test.name), func(t *testing.T) {
				var requests, tokenRequests int
				client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
					if !test.allowed {
						return http.ErrUseLastResponse
					}
					return nil
				}, Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					requests++
					if req.URL.Path == "/start" {
						return &http.Response{
							StatusCode: http.StatusFound,
							Header:     http.Header{"Location": []string{test.target}},
							Body:       http.NoBody,
							Request:    req,
						}, nil
					}
					if tokenRequests == 0 {
						require.Empty(t, req.Header.Get("Authorization"))
						return &http.Response{
							StatusCode: http.StatusUnauthorized,
							Header:     http.Header{"Www-Authenticate": []string{challenge}},
							Body:       http.NoBody,
							Request:    req,
						}, nil
					}
					require.Equal(t, "Bearer token", req.Header.Get("Authorization"))
					return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
				})}
				cred := credentialFunc(func(_ context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
					tokenRequests++
					require.Equal(t, []string{"https://a.b/.default"}, tro.Scopes)
					return azcore.AccessToken{Token: "token", ExpiresOn: time.Now().Add(time.Hour)}, nil
				})
				p := NewKeyVaultChallengePolicy(cred, &KeyVaultChallengePolicyOptions{DisableChallengeResourceVerification: !verify})
				pl := runtime.NewPipeline("", "", runtime.PipelineOptions{PerRetry: []policy.Policy{p}},
					&policy.ClientOptions{Transport: client})
				req, err := runtime.NewRequest(context.Background(), http.MethodGet, origin+"/start")
				require.NoError(t, err)
				res, err := pl.Do(req)
				if !test.allowed {
					require.ErrorIs(t, err, errChallengeOrigin)
					var nre errorinfo.NonRetriable
					require.ErrorAs(t, err, &nre)
					require.Zero(t, tokenRequests)
					require.Equal(t, 1, requests)
					return
				}
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, res.StatusCode)
				require.Equal(t, 1, tokenRequests)
				require.Equal(t, 4, requests)
				runtime.Drain(res)
			})
		}
	}
}

func TestChallengePolicy_RedirectedResponse(t *testing.T) {
	const origin = "https://vault.a.b"
	const challenge = `Bearer authorization="https://login.microsoftonline.com/tenant", resource="https://a.b"`
	var tokenRequests int
	client := &http.Client{
		CheckRedirect: func(req *http.Request, _ []*http.Request) error {
			req.Header.Del("Authorization")
			return nil
		},
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/prime":
				if req.Header.Get("Authorization") == "" {
					return &http.Response{
						StatusCode: http.StatusUnauthorized,
						Header:     http.Header{"Www-Authenticate": []string{challenge}},
						Body:       http.NoBody,
						Request:    req,
					}, nil
				}
			case "/start":
				require.Equal(t, "Bearer token", req.Header.Get("Authorization"))
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{"https://other.a.b/end"}},
					Body:       http.NoBody,
					Request:    req,
				}, nil
			case "/end":
				require.Empty(t, req.Header.Get("Authorization"))
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
		}),
	}
	cred := credentialFunc(func(_ context.Context, _ policy.TokenRequestOptions) (azcore.AccessToken, error) {
		tokenRequests++
		return azcore.AccessToken{Token: "token", ExpiresOn: time.Now().Add(time.Hour)}, nil
	})
	p := NewKeyVaultChallengePolicy(cred, nil)
	pl := runtime.NewPipeline("", "", runtime.PipelineOptions{PerRetry: []policy.Policy{p}},
		&policy.ClientOptions{Transport: client})
	req, err := runtime.NewRequest(context.Background(), http.MethodGet, origin+"/prime")
	require.NoError(t, err)
	res, err := pl.Do(req)
	require.NoError(t, err)
	runtime.Drain(res)
	req, err = runtime.NewRequest(context.Background(), http.MethodGet, origin+"/start")
	require.NoError(t, err)
	_, err = pl.Do(req)
	require.ErrorIs(t, err, errChallengeOrigin)
	var nre errorinfo.NonRetriable
	require.ErrorAs(t, err, &nre)
	require.Equal(t, 1, tokenRequests)
}

func TestChallengePolicy_RedirectedBody(t *testing.T) {
	const origin = "https://vault.a.b"
	const challenge = `Bearer authorization="https://login.microsoftonline.com/tenant", resource="https://a.b"`
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for _, test := range []struct {
			name, target string
			sameOrigin   bool
			unauthorized bool
		}{
			{"same origin", "/end", true, true},
			{"other origin success", "https://other.a.b/end", false, false},
			{"other origin challenge", "https://other.a.b/end", false, true},
		} {
			for _, verify := range []bool{true, false} {
				t.Run(fmt.Sprintf("%d/%s/verify=%t", status, test.name, verify), func(t *testing.T) {
					var requests, tokenRequests int
					client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
						if !test.sameOrigin {
							return http.ErrUseLastResponse
						}
						return nil
					}, Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						requests++
						var body string
						if req.Body != nil {
							data, err := io.ReadAll(req.Body)
							require.NoError(t, err)
							body = string(data)
						}
						authorized := req.Header.Get("Authorization") != ""
						if !test.sameOrigin || requests <= 2 {
							require.Empty(t, body, "unauthenticated requests must not send or replay the body")
							require.Nil(t, req.GetBody, "a stripped body must not be replayable")
							require.False(t, authorized)
						} else {
							require.Equal(t, "probe-body", body)
							require.Equal(t, "text/plain", req.Header.Get("Content-Type"))
							require.NotNil(t, req.GetBody)
							require.True(t, authorized)
						}
						if req.URL.Path == "/start" {
							return &http.Response{
								StatusCode: status,
								Header:     http.Header{"Location": []string{test.target}},
								Body:       http.NoBody,
								Request:    req,
							}, nil
						}
						if test.unauthorized && !authorized {
							return &http.Response{
								StatusCode: http.StatusUnauthorized,
								Header:     http.Header{"Www-Authenticate": []string{challenge}},
								Body:       http.NoBody,
								Request:    req,
							}, nil
						}
						return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
					})}
					cred := credentialFunc(func(_ context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
						tokenRequests++
						require.Equal(t, []string{"https://a.b/.default"}, tro.Scopes)
						return azcore.AccessToken{Token: "probe", ExpiresOn: time.Now().Add(time.Hour)}, nil
					})
					p := NewKeyVaultChallengePolicy(cred, &KeyVaultChallengePolicyOptions{DisableChallengeResourceVerification: !verify})
					pl := runtime.NewPipeline("", "", runtime.PipelineOptions{PerRetry: []policy.Policy{p}},
						&policy.ClientOptions{Transport: client})
					req, err := runtime.NewRequest(context.Background(), http.MethodPut, origin+"/start")
					require.NoError(t, err)
					require.NoError(t, req.SetBody(streaming.NopCloser(strings.NewReader("probe-body")), "text/plain"))
					res, err := pl.Do(req)
					if !test.sameOrigin {
						require.ErrorIs(t, err, errChallengeOrigin)
						var nre errorinfo.NonRetriable
						require.ErrorAs(t, err, &nre)
						require.Zero(t, tokenRequests)
						require.Equal(t, 1, requests)
						return
					}
					require.NoError(t, err)
					require.Equal(t, http.StatusOK, res.StatusCode)
					require.Equal(t, 1, tokenRequests)
					require.Equal(t, 4, requests)
					runtime.Drain(res)
				})
			}
		}
	}
}

func TestChallengePolicy_OpaqueRedirectedBody(t *testing.T) {
	const origin = "https://vault.a.b/start"
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var tokenRequests int
			transport := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				require.Empty(t, req.Header.Get("Authorization"))
				require.Nil(t, req.GetBody, "a cold request must not expose a replay callback to an opaque transport")
				require.Nil(t, req.Body)
				target, err := req.URL.Parse("https://other.a.b/end")
				require.NoError(t, err)
				return &http.Response{
					StatusCode: status,
					Header:     http.Header{},
					Body:       http.NoBody,
					Request:    &http.Request{URL: target},
				}, nil
			})
			cred := credentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
				tokenRequests++
				return azcore.AccessToken{}, nil
			})
			p := NewKeyVaultChallengePolicy(cred, nil)
			pl := runtime.NewPipeline("", "", runtime.PipelineOptions{PerRetry: []policy.Policy{p}},
				&policy.ClientOptions{Transport: transport})
			req, err := runtime.NewRequest(context.Background(), http.MethodPut, origin)
			require.NoError(t, err)
			require.NoError(t, req.SetBody(streaming.NopCloser(strings.NewReader("probe-body")), "text/plain"))
			_, err = pl.Do(req)
			require.ErrorIs(t, err, errChallengeOrigin)
			require.Zero(t, tokenRequests)
		})
	}
}

func TestChallengePolicy_RestoreGetBody(t *testing.T) {
	for _, test := range []struct {
		name string
		kind string
	}{
		{"default replay", "default"},
		{"custom replay", "custom"},
		{"explicitly disabled replay", "nil"},
	} {
		t.Run(test.name, func(t *testing.T) {
			req, err := runtime.NewRequest(context.Background(), http.MethodPut, "https://vault.a.b/start")
			require.NoError(t, err)
			require.NoError(t, req.SetBody(streaming.NopCloser(strings.NewReader("probe-body")), "text/plain"))
			var calls int
			switch test.kind {
			case "custom":
				req.Raw().GetBody = func() (io.ReadCloser, error) {
					calls++
					return io.NopCloser(strings.NewReader("custom-body")), nil
				}
			case "nil":
				req.Raw().GetBody = nil
			}
			k := keyVaultAuthorizer{verifyChallengeResource: true}
			require.NoError(t, k.authorize(req, func(policy.TokenRequestOptions) error { return nil }))
			require.Nil(t, req.Raw().GetBody)
			res := &http.Response{Header: http.Header{}}
			res.Header.Set("WWW-Authenticate", `Bearer authorization="https://login.microsoftonline.com/tenant", resource="https://a.b"`)
			require.NoError(t, k.authorizeOnChallenge(req, res, func(policy.TokenRequestOptions) error { return nil }))
			if test.kind == "nil" {
				require.Nil(t, req.Raw().GetBody)
				return
			}
			require.NotNil(t, req.Raw().GetBody)
			body, err := req.Raw().GetBody()
			require.NoError(t, err)
			defer func() { require.NoError(t, body.Close()) }()
			data, err := io.ReadAll(body)
			require.NoError(t, err)
			if test.kind == "custom" {
				require.Equal(t, 1, calls)
				require.Equal(t, "custom-body", string(data))
			} else {
				require.Equal(t, "probe-body", string(data))
			}
		})
	}
}

func TestChallengePolicy_ResourceHostname(t *testing.T) {
	for _, endpoint := range []string{
		"https://vault.a.b:443",
		"https://vault.a.b:8443",
		"https://VAULT.a.b:8443",
	} {
		t.Run(endpoint, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, endpoint, nil)
			require.NoError(t, err)
			res := &http.Response{Header: http.Header{}}
			res.Header.Set("WWW-Authenticate", `Bearer authorization="https://login.microsoftonline.com/tenant", resource="https://a.b"`)
			k := keyVaultAuthorizer{verifyChallengeResource: true}
			tro, err := k.parseChallenge(res, req)
			require.NoError(t, err)
			require.Equal(t, []string{"https://a.b/.default"}, tro.Scopes)
		})
	}
}

func TestRequestOrigin(t *testing.T) {
	for _, test := range []struct {
		a, b string
		same bool
	}{
		{"https://vault.a.b", "https://VAULT.a.b:443/path?query=1", true},
		{"https://vault.a.b", "https://vault.a.b:0443", true},
		{"https://[2001:db8::1]", "https://[2001:0db8:0:0:0:0:0:1]:443", true},
		{"https://vault.a.b", "https://vault.a.b:8443", false},
		{"https://vault.a.b", "https://other.a.b", false},
		{"https://vault.a.b", "https://vault.a.b.evil", false},
	} {
		t.Run(test.a+" "+test.b, func(t *testing.T) {
			a, err := url.Parse(test.a)
			require.NoError(t, err)
			b, err := url.Parse(test.b)
			require.NoError(t, err)
			originA, err := requestOrigin(a)
			require.NoError(t, err)
			originB, err := requestOrigin(b)
			require.NoError(t, err)
			require.Equal(t, test.same, originA == originB)
		})
	}
	_, err := requestOrigin(&url.URL{Scheme: "http", Host: "vault.a.b"})
	require.Error(t, err)
	_, err = requestOrigin(nil)
	require.Error(t, err)
}

func TestChallengePolicy_Tenant(t *testing.T) {
	srv, close := mock.NewServer(mock.WithTransformAllRequestsToTestServerUrl())
	defer close()
	srv.AppendResponse(
		mock.WithHeader("WWW-Authenticate", kvChallenge1),
		mock.WithStatusCode(401),
	)
	srv.AppendResponse()
	srv.AppendResponse(
		mock.WithHeader("WWW-Authenticate", kvChallenge2),
		mock.WithStatusCode(401),
	)
	srv.AppendResponse()

	tkReqs := 0
	cred := credentialFunc(func(ctx context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
		require.True(t, tro.EnableCAE)
		tkReqs += 1
		switch tkReqs {
		case 1:
			require.Equal(t, "tenant", tro.TenantID)
		case 2:
			require.Equal(t, "tenant2", tro.TenantID)
		default:
			t.Fatal("unexpected token request")
		}
		return azcore.AccessToken{Token: "token", ExpiresOn: time.Now().Add(time.Hour)}, nil
	})
	p := NewKeyVaultChallengePolicy(cred, nil)
	pl := runtime.NewPipeline("", "",
		runtime.PipelineOptions{PerRetry: []policy.Policy{p}},
		&policy.ClientOptions{Transport: srv},
	)
	req, err := runtime.NewRequest(context.Background(), "GET", "https://42.vault.azure.net")
	require.NoError(t, err)
	res, err := pl.Do(req)
	require.NoError(t, err)
	require.Equal(t, 200, res.StatusCode)
	require.Equal(t, tkReqs, 1)

	req, err = runtime.NewRequest(context.Background(), "GET", "https://42.vault.azure.net")
	require.NoError(t, err)
	res, err = pl.Do(req)
	require.NoError(t, err)
	require.Equal(t, 200, res.StatusCode)
	require.Equal(t, tkReqs, 2)
}

func TestChallengePolicy_CAE(t *testing.T) {
	srv, close := mock.NewServer(mock.WithTransformAllRequestsToTestServerUrl())
	defer close()
	srv.AppendResponse(
		mock.WithHeader("WWW-Authenticate", kvChallenge1),
		mock.WithStatusCode(401),
		mock.WithPredicate(requireToken(t, "")),
	)
	srv.AppendResponse() // when a response's predicate returns true, srv pops the following one
	srv.AppendResponse()

	srv.AppendResponse(
		mock.WithHeader("WWW-Authenticate", caeChallenge1),
		mock.WithStatusCode(401),
		mock.WithPredicate(requireToken(t, challengedToken)),
	)
	srv.AppendResponse() // when a response's predicate returns true, srv pops the following one
	srv.AppendResponse(
		mock.WithPredicate(requireToken(t, claimsToken)),
	)
	srv.AppendResponse() // when a response's predicate returns true, srv pops the following one

	tkReqs := 0
	cred := credentialFunc(func(ctx context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
		require.True(t, tro.EnableCAE)
		tkReqs += 1
		tk := challengedToken
		switch tkReqs {
		case 1:
			require.Empty(t, tro.Claims)
		case 2:
			tk = claimsToken
			require.Equal(t, "testing1", tro.Claims)
		default:
			t.Fatal("unexpected token request")
		}
		return azcore.AccessToken{Token: tk, ExpiresOn: time.Now().Add(time.Hour)}, nil
	})
	p := NewKeyVaultChallengePolicy(cred, nil)
	pl := runtime.NewPipeline("", "",
		runtime.PipelineOptions{PerRetry: []policy.Policy{p}},
		&policy.ClientOptions{Transport: srv},
	)

	// req 1 kv then regular
	req, err := runtime.NewRequest(context.Background(), "POST", "https://42.vault.azure.net")
	require.NoError(t, err)
	err = req.SetBody(streaming.NopCloser(bytes.NewReader([]byte("test"))), "text/plain")
	require.NoError(t, err)
	res, err := pl.Do(req)
	require.NoError(t, err)
	require.Equal(t, 200, res.StatusCode)
	require.Equal(t, 1, tkReqs)

	// req 2 cae
	req, err = runtime.NewRequest(context.Background(), "POST", "https://42.vault.azure.net")
	require.NoError(t, err)
	err = req.SetBody(streaming.NopCloser(bytes.NewReader([]byte("test2"))), "text/plain")
	require.NoError(t, err)
	res, err = pl.Do(req)
	require.NoError(t, err)
	require.Equal(t, 200, res.StatusCode)
	require.Equal(t, 2, tkReqs)
}

func TestChallengePolicy_KVThenCAE(t *testing.T) {
	srv, close := mock.NewServer(mock.WithTransformAllRequestsToTestServerUrl())
	defer close()
	srv.AppendResponse(
		mock.WithHeader("WWW-Authenticate", kvChallenge1),
		mock.WithStatusCode(401),
		mock.WithPredicate(requireToken(t, "")),
	)
	srv.AppendResponse() // when a response's predicate returns true, srv pops the following one
	srv.AppendResponse(
		mock.WithHeader("WWW-Authenticate", caeChallenge1),
		mock.WithStatusCode(401),
		mock.WithPredicate(requireToken(t, challengedToken)),
	)
	srv.AppendResponse() // when a response's predicate returns true, srv pops the following one
	srv.AppendResponse(
		mock.WithPredicate(requireToken(t, claimsToken)),
	)
	srv.AppendResponse() // when a response's predicate returns true, srv pops the following one

	tkReqs := 0
	cred := credentialFunc(func(ctx context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
		require.True(t, tro.EnableCAE)
		tkReqs += 1
		tk := challengedToken
		switch tkReqs {
		case 1:
			require.Empty(t, tro.Claims)
		case 2:
			tk = claimsToken
			require.Equal(t, "testing1", tro.Claims)
		default:
			t.Fatal("unexpected token request")
		}
		return azcore.AccessToken{Token: tk, ExpiresOn: time.Now().Add(time.Hour)}, nil
	})
	p := NewKeyVaultChallengePolicy(cred, nil)
	pl := runtime.NewPipeline("", "",
		runtime.PipelineOptions{PerRetry: []policy.Policy{p}},
		&policy.ClientOptions{Transport: srv},
	)
	req, err := runtime.NewRequest(context.Background(), "GET", "https://42.vault.azure.net")
	require.NoError(t, err)
	res, err := pl.Do(req)
	require.NoError(t, err)
	require.Equal(t, 200, res.StatusCode)
	require.Equal(t, tkReqs, 2)
}

func TestChallengePolicy_TwoCAEChallenges(t *testing.T) {
	srv, close := mock.NewServer(mock.WithTransformAllRequestsToTestServerUrl())
	defer close()
	srv.AppendResponse(
		mock.WithHeader("WWW-Authenticate", kvChallenge1),
		mock.WithStatusCode(401),
		mock.WithPredicate(requireToken(t, "")),
	)
	srv.AppendResponse() // when a response's predicate returns true, srv pops the following one
	srv.AppendResponse()

	srv.AppendResponse(
		mock.WithHeader("WWW-Authenticate", caeChallenge1),
		mock.WithStatusCode(401),
		mock.WithPredicate(requireToken(t, challengedToken)),
	)
	srv.AppendResponse() // when a response's predicate returns true, srv pops the following one
	srv.AppendResponse(
		mock.WithHeader("WWW-Authenticate", caeChallenge2),
		mock.WithStatusCode(401),
		mock.WithPredicate(requireToken(t, claimsToken)),
	)
	srv.AppendResponse() // when a response's predicate returns true, srv pops the following one
	tkReqs := 0
	cred := credentialFunc(func(ctx context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
		require.True(t, tro.EnableCAE)
		tk := challengedToken
		tkReqs += 1
		switch tkReqs {
		case 1:
			require.Empty(t, tro.Claims)
		case 2:
			tk = claimsToken
			require.Equal(t, "testing1", tro.Claims)
		default:
			t.Fatal("unexpected token request")
		}
		return azcore.AccessToken{Token: tk, ExpiresOn: time.Now().Add(time.Hour)}, nil
	})
	p := NewKeyVaultChallengePolicy(cred, nil)
	pl := runtime.NewPipeline("", "",
		runtime.PipelineOptions{PerRetry: []policy.Policy{p}},
		&policy.ClientOptions{Transport: srv},
	)

	// req 1 kv then regular
	req, err := runtime.NewRequest(context.Background(), "GET", "https://42.vault.azure.net")
	require.NoError(t, err)
	res, err := pl.Do(req)
	require.NoError(t, err)
	require.Equal(t, 200, res.StatusCode)
	require.Equal(t, tkReqs, 1)

	// req 2 cae twice
	req, err = runtime.NewRequest(context.Background(), "GET", "https://42.vault.azure.net")
	require.NoError(t, err)
	res, err = pl.Do(req)
	require.NoError(t, err)
	require.Equal(t, 401, res.StatusCode)
	require.Equal(t, caeChallenge2, res.Header.Get("WWW-Authenticate"))
	require.Equal(t, tkReqs, 2)
}

func TestParseTenant(t *testing.T) {
	actual := parseTenant("")
	require.Empty(t, actual)

	expected := "00000000-0000-0000-0000-000000000000"
	sampleURL := "https://login.microsoftonline.com/" + expected
	actual = parseTenant(sampleURL)
	require.Equal(t, expected, actual, "tenant was not properly parsed, got %s, expected %s", actual, expected)
}

func TestChallengePolicy_ConcurrentRequests(t *testing.T) {
	concurrentRequestCount := 10

	var srv *httptest.Server
	srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authz := r.Header.Values("Authorization")
		if len(authz) == 0 {
			// Initial request without Authorization header. Send a
			// challenge response to the client.
			resource := srv.URL
			w.Header().Add("WWW-Authenticate", fmt.Sprintf(`Bearer authorization="https://login.microsoftonline.com/{tenant}", resource="%s"`, resource))
			w.WriteHeader(401)
		} else {
			// Authenticated request.
			if len(authz) != 1 || authz[0] != "Bearer ***" {
				t.Errorf(`unexpected Authorization "%s"`, authz)
			}
			// Return nothing.
			w.WriteHeader(200)
		}
	}))
	defer srv.Close()
	srv.StartTLS()

	cred := credentialFunc(func(ctx context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
		return azcore.AccessToken{Token: "***", ExpiresOn: time.Now().Add(time.Hour)}, nil
	})
	p := NewKeyVaultChallengePolicy(cred, &KeyVaultChallengePolicyOptions{
		// Challenge resource verification will always fail because we
		// use local IPs instead of domain names and subdomains in this
		// test.
		DisableChallengeResourceVerification: true,
	})
	pl := runtime.NewPipeline("", "",
		runtime.PipelineOptions{PerRetry: []policy.Policy{p}},
		&policy.ClientOptions{Transport: srv.Client()},
	)

	wg := sync.WaitGroup{}
	wg.Add(concurrentRequestCount)
	for i := 0; i < concurrentRequestCount; i += 1 {
		go (func() {
			defer wg.Done()
			req, err := runtime.NewRequest(context.Background(), "GET", srv.URL)
			require.NoError(t, err)
			res, err := pl.Do(req)
			require.NoError(t, err)
			defer runtime.Drain(res)
		})()
	}
	wg.Wait()
}
