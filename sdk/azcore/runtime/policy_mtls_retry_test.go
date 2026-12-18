// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package runtime

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/internal/exported"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	internalexported "github.com/Azure/azure-sdk-for-go/sdk/internal/exported"
	"github.com/stretchr/testify/require"
)

// Force renewal in the mTLS transport tests without waiting for token expiry.
func (c *tokenCache) Expire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != nil {
		c.current.Expire()
	}
}

// The terminal test policy returns typed responses without invoking the HTTP transport.
func bindingRetryPipeline(t *testing.T, auth *BearerTokenPolicy, send exported.PolicyFunc) Pipeline {
	return exported.NewPipeline(nil, bindingTestClient(t, nil),
		NewRetryPolicy(&policy.RetryOptions{MaxRetries: 1, RetryDelay: -1}), auth, send)
}

func bindingRetryRequest(t *testing.T) *policy.Request {
	t.Helper()
	req, err := NewRequest(context.Background(), http.MethodGet, "https://localhost")
	require.NoError(t, err)
	req.SetOperationValue(internalexported.ResponseClassifier(func(resp *http.Response) (bool, error) {
		return resp.StatusCode == http.StatusUnauthorized && resp.Header.Get("Test-Binding") == "rejected", nil
	}))
	return req
}

func TestMTLSPoPCAERejection(t *testing.T) {
	const challenge = `Bearer error="insufficient_claims", claims="e30="`
	for _, requestPoP := range []bool{true, false} {
		t.Run(fmt.Sprintf("requested_PoP_%t", requestPoP), func(t *testing.T) {
			var acquisitions []string
			var certs [3]tls.Certificate
			cred := mockCredential{getTokenImpl: func(_ context.Context, opts policy.TokenRequestOptions) (exported.AccessToken, error) {
				require.True(t, opts.EnableCAE)
				require.Equal(t, requestPoP, opts.EnableMTLSPoP)
				n := len(acquisitions)
				require.Less(t, n, len(certs))
				acquisitions = append(acquisitions, opts.Claims)
				return exported.AccessToken{Token: fmt.Sprint(n), ExpiresOn: time.Now().Add(time.Hour), BindingCertificate: &certs[n]}, nil
			}}
			auth := NewBearerTokenPolicy(cred, nil, &policy.BearerTokenOptions{
				AuthorizationHandler: policy.AuthorizationHandler{OnRequest: func(_ *policy.Request, authorize func(policy.TokenRequestOptions) error) error {
					return authorize(policy.TokenRequestOptions{Scopes: []string{scope}, EnableMTLSPoP: requestPoP})
				}},
			})
			sends := 0
			p := bindingRetryPipeline(t, auth, func(req *policy.Request) (*http.Response, error) {
				sends++
				res := &http.Response{Header: http.Header{}, StatusCode: http.StatusOK, Body: http.NoBody}
				var binding exported.MTLSRequest
				require.True(t, req.OperationValue(&binding))
				i := min(sends-1, 2)
				require.Same(t, &certs[i], binding.Certificate)
				require.Equal(t, fmt.Sprintf("mtls_pop %d", i), req.Raw().Header.Get("Authorization"))
				switch sends {
				case 1, 2:
					res.StatusCode = http.StatusUnauthorized
					res.Header.Set("WWW-Authenticate", challenge)
					if sends == 2 {
						res.Header.Set("Test-Binding", "rejected")
					}
				}
				return res, nil
			})
			// The second operation must reuse the recovered token, not the rejected one.
			for range 2 {
				res, err := p.Do(bindingRetryRequest(t))
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, res.StatusCode)
			}
			require.Equal(t, []string{"", "{}", "{}"}, acquisitions)
			require.Equal(t, 4, sends)
		})
	}
}

func TestMTLSPoPClaimsRetryFileBody(t *testing.T) {
	const payload = "seekable fixture"
	path := filepath.Join(t.TempDir(), "payload")
	require.NoError(t, os.WriteFile(path, []byte(payload), 0600))
	file, err := os.Open(path)
	require.NoError(t, err)
	source := &countedBody{ReadSeekCloser: file}
	t.Cleanup(func() {
		if source.closes == 0 {
			_ = file.Close()
		}
	})

	var acquired []string
	cred := mockCredential{getTokenImpl: func(_ context.Context, opts policy.TokenRequestOptions) (exported.AccessToken, error) {
		acquired = append(acquired, opts.Claims)
		return exported.AccessToken{Token: fmt.Sprint(len(acquired)), ExpiresOn: time.Now().Add(time.Hour), BindingCertificate: &tls.Certificate{}}, nil
	}}
	auth := NewBearerTokenPolicy(cred, nil, &policy.BearerTokenOptions{
		AuthorizationHandler: policy.AuthorizationHandler{OnRequest: requestMTLSPoP},
	})
	sends := 0
	p := bindingRetryPipeline(t, auth, func(req *policy.Request) (*http.Response, error) {
		sends++
		body, err := io.ReadAll(req.Raw().Body)
		require.NoError(t, err)
		// Like net/http, the transport closes the body on every send, including a 401.
		require.NoError(t, req.Raw().Body.Close())
		require.Equal(t, payload, string(body))
		require.Equal(t, "text/plain", req.Raw().Header.Get("Content-Type"))
		require.Equal(t, fmt.Sprintf("mtls_pop %d", sends), req.Raw().Header.Get("Authorization"))
		res := &http.Response{Header: make(http.Header), StatusCode: http.StatusOK, Body: http.NoBody}
		switch sends {
		case 1:
			res.StatusCode = http.StatusUnauthorized
			res.Header.Set("WWW-Authenticate", `Bearer error="insufficient_claims", claims="e30="`)
		case 2:
			res.StatusCode = http.StatusUnauthorized
			res.Header.Set("Test-Binding", "rejected")
		}
		return res, nil
	})
	req := bindingRetryRequest(t)
	req.Raw().Method = http.MethodPost
	require.NoError(t, req.SetBody(source, "text/plain"))
	res, err := p.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.NoError(t, res.Body.Close())
	require.Equal(t, 3, sends)
	require.Equal(t, []string{"", "{}", "{}"}, acquired)
	require.Equal(t, 1, source.closes)
	_, err = file.Seek(0, io.SeekStart)
	require.ErrorIs(t, err, os.ErrClosed)
}

func TestMTLSPoPAnonymousAfterBound(t *testing.T) {
	for _, tc := range []struct {
		name, challenge, rejection string
		status                     int
		callerHeader               string
	}{
		{name: "ordinary retry", status: http.StatusServiceUnavailable},
		{name: "binding retry", status: http.StatusUnauthorized, rejection: "rejected"},
		{name: "retry with upstream header", status: http.StatusServiceUnavailable, callerHeader: "Test other-policy"},
		{name: "CAE resend", status: http.StatusUnauthorized, challenge: `Bearer error="insufficient_claims", claims="e30="`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type upstreamValue string
			cert := &tls.Certificate{}
			cred := mockCredential{getTokenImpl: func(_ context.Context, opts policy.TokenRequestOptions) (exported.AccessToken, error) {
				require.True(t, opts.EnableMTLSPoP)
				return exported.AccessToken{Token: tokenValue, ExpiresOn: time.Now().Add(time.Hour), BindingCertificate: cert}, nil
			}}
			checkUnbound := func(req *policy.Request) {
				var mtls exported.MTLSRequest
				req.OperationValue(&mtls)
				require.Nil(t, mtls.Certificate)
				require.Equal(t, tc.callerHeader, req.Raw().Header.Get("Authorization"))
				var v upstreamValue
				require.True(t, req.OperationValue(&v))
				require.Equal(t, upstreamValue("keep"), v)
			}
			calls := 0
			auth := NewBearerTokenPolicy(cred, nil, &policy.BearerTokenOptions{
				AuthorizationHandler: policy.AuthorizationHandler{OnRequest: func(req *policy.Request, authorize func(policy.TokenRequestOptions) error) error {
					calls++
					if calls == 1 {
						return requestMTLSPoP(req, authorize)
					}
					checkUnbound(req)
					return nil // intentionally send without acquiring a token
				}},
			})
			p := bindingRetryPipeline(t, auth, func(req *policy.Request) (*http.Response, error) {
				res := &http.Response{Header: http.Header{}, StatusCode: http.StatusOK, Body: http.NoBody}
				if calls == 1 {
					require.Equal(t, "mtls_pop "+tokenValue, req.Raw().Header.Get("Authorization"))
					res.StatusCode = tc.status
					res.Header.Set("WWW-Authenticate", tc.challenge)
					res.Header.Set("Test-Binding", tc.rejection)
				} else {
					checkUnbound(req)
				}
				return res, nil
			})
			req := bindingRetryRequest(t)
			if tc.callerHeader != "" {
				req.Raw().Header.Set("Authorization", tc.callerHeader)
			}
			req.SetOperationValue(upstreamValue("keep"))
			res, err := p.Do(req)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, res.StatusCode)
			require.Equal(t, 2, calls)
		})
	}
}

func TestMTLSPoPBindingRejectionExpiresOnlyOriginatingCache(t *testing.T) {
	// This credential returns bound tokens from both caches, even for a request not asking for PoP.
	var acquisitions []bool
	cred := mockCredential{getTokenImpl: func(_ context.Context, opts policy.TokenRequestOptions) (exported.AccessToken, error) {
		acquisitions = append(acquisitions, opts.EnableMTLSPoP)
		return exported.AccessToken{Token: fmt.Sprint(len(acquisitions)), ExpiresOn: time.Now().Add(time.Hour), BindingCertificate: &tls.Certificate{}}, nil
	}}
	requestPoP := true
	auth := NewBearerTokenPolicy(cred, nil, &policy.BearerTokenOptions{
		AuthorizationHandler: policy.AuthorizationHandler{OnRequest: func(_ *policy.Request, authorize func(policy.TokenRequestOptions) error) error {
			return authorize(policy.TokenRequestOptions{Scopes: []string{scope}, EnableMTLSPoP: requestPoP})
		}},
	})
	var sent []string
	p := bindingRetryPipeline(t, auth, func(req *policy.Request) (*http.Response, error) {
		sent = append(sent, req.Raw().Header.Get("Authorization"))
		res := &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}
		if len(sent) == 2 {
			res.StatusCode = http.StatusUnauthorized
			res.Header = http.Header{"Test-Binding": {"rejected"}}
		}
		return res, nil
	})
	for _, enabled := range []bool{true, false, true} {
		requestPoP = enabled
		res, err := p.Do(bindingRetryRequest(t))
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, res.StatusCode)
	}
	require.Equal(t, []bool{true, false, false}, acquisitions)
	require.Equal(t, []string{"mtls_pop 1", "mtls_pop 2", "mtls_pop 3", "mtls_pop 1"}, sent)
}

func TestMTLSPoPClaimsResendAfterConcurrentCacheFill(t *testing.T) {
	var acquisitions []string
	cred := mockCredential{getTokenImpl: func(_ context.Context, opts policy.TokenRequestOptions) (exported.AccessToken, error) {
		acquisitions = append(acquisitions, opts.Claims)
		return exported.AccessToken{Token: fmt.Sprint(len(acquisitions)), ExpiresOn: time.Now().Add(time.Hour), BindingCertificate: &tls.Certificate{}}, nil
	}}
	var p Pipeline
	outerCalls := 0
	auth := NewBearerTokenPolicy(cred, nil, &policy.BearerTokenOptions{
		AuthorizationHandler: policy.AuthorizationHandler{OnRequest: func(req *policy.Request, authorize func(policy.TokenRequestOptions) error) error {
			if req.Raw().URL.Path != "/other" {
				outerCalls++
				if outerCalls == 2 {
					// Deterministically interleave another operation between the challenge and its acquisition.
					other := bindingRetryRequest(t)
					other.Raw().URL.Path = "/other"
					res, err := p.Do(other)
					require.NoError(t, err)
					require.Equal(t, http.StatusOK, res.StatusCode)
				}
			}
			return requestMTLSPoP(req, authorize)
		}},
	})
	p = bindingRetryPipeline(t, auth, func(req *policy.Request) (*http.Response, error) {
		res := &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}
		if req.Raw().URL.Path == "/other" {
			require.Equal(t, "mtls_pop 2", req.Raw().Header.Get("Authorization"))
		} else {
			if outerCalls == 1 {
				res.StatusCode = http.StatusUnauthorized
				res.Header = http.Header{}
				res.Header.Set("WWW-Authenticate", `Bearer error="insufficient_claims", claims="e30="`)
			} else {
				require.Equal(t, "mtls_pop 3", req.Raw().Header.Get("Authorization"))
			}
		}
		return res, nil
	})
	res, err := p.Do(bindingRetryRequest(t))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, res.StatusCode)
	other := bindingRetryRequest(t)
	other.Raw().URL.Path = "/other"
	_, err = p.Do(other)
	require.NoError(t, err, "the older challenge must not replace the ordinary refill")
	require.Equal(t, []string{"", "", "{}"}, acquisitions)
}

func TestBearerTokenPolicy_ConcurrentCAE(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		challenges := make(chan struct{})
		var calls atomic.Int32
		auth := NewBearerTokenPolicy(mockCredential{getTokenImpl: func(ctx context.Context, opts policy.TokenRequestOptions) (exported.AccessToken, error) {
			calls.Add(1)
			if opts.Claims == "A" {
				select {
				case <-challenges:
				case <-ctx.Done():
					return exported.AccessToken{}, ctx.Err()
				}
			}
			return exported.AccessToken{Token: "token-" + opts.Claims, ExpiresOn: time.Now().Add(time.Hour)}, nil
		}}, []string{scope}, nil)

		// Hold the initial sends so all four requests use the same cached generation.
		reject := make(chan struct{})
		late := make(chan struct{})
		pl := exported.NewPipeline(nil, nil, auth, exported.PolicyFunc(func(req *policy.Request) (*http.Response, error) {
			res := &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: req.Raw(), Header: http.Header{}}
			if req.Raw().Header.Get("Authorization") == "Bearer token-" {
				res.StatusCode = http.StatusUnauthorized
				switch path := req.Raw().URL.Path; path {
				case "/late":
					<-late // plain 401 after another request has published a newer token
				default:
					<-reject
					res.Header.Set("WWW-Authenticate", fmt.Sprintf(`Bearer error="insufficient_claims", claims=%q`, base64.StdEncoding.EncodeToString([]byte(path[1:]))))
				}
			}
			return res, nil
		}))
		send := func(path string) <-chan string {
			req, err := NewRequest(t.Context(), http.MethodGet, "https://example.test/"+path)
			require.NoError(t, err)
			result := make(chan string, 1)
			go func() {
				res, err := pl.Do(req)
				if err != nil {
					result <- err.Error()
				} else {
					result <- fmt.Sprintf("%d %s", res.StatusCode, res.Request.Header.Get("Authorization"))
				}
			}()
			return result
		}
		first, second, different, delayed := send("A"), send("A"), send("B"), send("late")
		synctest.Wait()
		close(reject)
		synctest.Wait()
		require.Equal(t, "200 Bearer token-B", <-different, "different claims must progress independently")
		close(challenges)
		require.Equal(t, "200 Bearer token-A", <-first)
		require.Equal(t, "200 Bearer token-A", <-second)
		close(late)
		require.Equal(t, "401 Bearer token-", <-delayed)
		require.Equal(t, "200 Bearer token-B", <-send("check"), "neither the slower challenge nor the late 401 may displace B")
		require.EqualValues(t, 3, calls.Load(), "one ordinary acquisition and one per distinct challenge")
	})
}

func TestBearerTokenPolicy_ChallengeCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var calls atomic.Int32
		b := NewBearerTokenPolicy(mockCredential{getTokenImpl: func(ctx context.Context, _ policy.TokenRequestOptions) (exported.AccessToken, error) {
			calls.Add(1)
			select {
			case <-ctx.Done():
				return exported.AccessToken{}, ctx.Err()
			case <-release:
				return exported.AccessToken{Token: "ok", ExpiresOn: time.Now().Add(time.Hour)}, nil
			}
		}}, nil, nil)
		rejected := &cachedToken{}
		start := func(ctx context.Context) <-chan error {
			req, err := NewRequest(ctx, http.MethodGet, "https://example.test")
			require.NoError(t, err)
			result := make(chan error, 1)
			go func() {
				_, err := b.mainResource.getChallenged(acquiringResourceState{req: req, p: b, tro: policy.TokenRequestOptions{Claims: "A"}}, rejected)
				result <- err
			}()
			return result
		}
		ctx, cancelLeader := context.WithCancel(t.Context())
		leader := start(ctx)
		synctest.Wait()
		ctx, cancelWaiter := context.WithCancel(t.Context())
		waiter, survivor := start(ctx), start(t.Context())
		synctest.Wait()
		cancelWaiter()
		require.ErrorIs(t, <-waiter, context.Canceled)
		require.EqualValues(t, 1, calls.Load())
		cancelLeader()
		require.ErrorIs(t, <-leader, context.Canceled)
		close(release)
		require.NoError(t, <-survivor, "a live waiter may acquire with its own context")
		require.EqualValues(t, 2, calls.Load())
		require.Empty(t, b.mainResource.flights)
	})
}

func TestBearerTokenPolicy_ChallengeIdentity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var calls atomic.Int32
		b := NewBearerTokenPolicy(mockCredential{getTokenImpl: func(context.Context, policy.TokenRequestOptions) (exported.AccessToken, error) {
			n := calls.Add(1)
			<-release
			return exported.AccessToken{Token: fmt.Sprint(n), ExpiresOn: time.Now().Add(time.Hour)}, nil
		}}, nil, nil)
		var generations [2]cachedToken
		start := func(generation int, tenant string, scopes []string, cae, pop bool) <-chan *cachedToken {
			req, err := NewRequest(t.Context(), http.MethodGet, "https://example.test")
			require.NoError(t, err)
			opts := policy.TokenRequestOptions{Claims: "A", TenantID: tenant, Scopes: scopes, EnableCAE: cae, EnableMTLSPoP: pop}
			result := make(chan *cachedToken, 1)
			go func() {
				tk, err := b.mainResource.getChallenged(acquiringResourceState{req, b, opts}, &generations[generation])
				if err != nil {
					t.Error(err)
				}
				result <- tk
			}()
			return result
		}
		scopes := []string{"a b", "c"}
		first := start(0, "tenant", scopes, true, true)
		duplicate := start(0, "tenant", []string{"a b", "c"}, true, true)
		start(1, "tenant", scopes, true, true)
		start(0, "other", scopes, true, true)
		start(0, "tenant", []string{"a", "b c"}, true, true)
		start(0, "tenant", []string{"c", "a b"}, true, true)
		start(0, "tenant", scopes, false, true)
		start(0, "tenant", scopes, true, false)
		synctest.Wait()
		close(release)
		synctest.Wait()
		require.Same(t, <-first, <-duplicate)
		require.EqualValues(t, 7, calls.Load(), "only the two identical challenges may share an acquisition")
	})
}

func TestMTLSPoPAnonymousPreservesActiveUpstreamAuthorization(t *testing.T) {
	for _, header := range []string{"", "mtls_pop upstream"} {
		t.Run(header, func(t *testing.T) {
			cert := &tls.Certificate{}
			auth := NewBearerTokenPolicy(mockCredential{}, nil, &policy.BearerTokenOptions{
				AuthorizationHandler: policy.AuthorizationHandler{OnRequest: func(req *policy.Request, _ func(policy.TokenRequestOptions) error) error {
					var mtls exported.MTLSRequest
					req.OperationValue(&mtls)
					if header == "" {
						require.Nil(t, mtls.Certificate, "orphaned binding from another try")
					} else {
						require.Same(t, cert, mtls.Certificate)
					}
					require.Equal(t, header, req.Raw().Header.Get("Authorization"))
					return nil
				}},
			})
			p := bindingRetryPipeline(t, auth, func(*policy.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			})
			req := bindingRetryRequest(t)
			req.SetOperationValue(exported.MTLSRequest{Certificate: cert})
			if header != "" {
				req.Raw().Header.Set("Authorization", header)
			}
			_, err := p.Do(req)
			require.NoError(t, err)
		})
	}
}

func TestMTLSPoPBindingRetryRequiresCapableTransport(t *testing.T) {
	acquisitions := 0
	auth := NewBearerTokenPolicy(mockCredential{getTokenImpl: func(_ context.Context, opts policy.TokenRequestOptions) (exported.AccessToken, error) {
		acquisitions++
		require.True(t, opts.EnableMTLSPoP)
		return exported.AccessToken{Token: tokenValue, ExpiresOn: time.Now().Add(time.Hour), BindingCertificate: &tls.Certificate{}}, nil
	}}, nil, &policy.BearerTokenOptions{AuthorizationHandler: policy.AuthorizationHandler{OnRequest: requestMTLSPoP}})
	req := bindingRetryRequest(t)
	first := exported.NewPipeline(nil, bindingTestClient(t, nil), auth, exported.PolicyFunc(func(*policy.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusUnauthorized, Header: http.Header{"Test-Binding": {"rejected"}}, Body: http.NoBody}, nil
	}))
	res, err := first.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusUnauthorized, res.StatusCode)
	retry := exported.NewPipeline(nil, &http.Client{}, auth, exported.PolicyFunc(func(*policy.Request) (*http.Response, error) {
		t.Fatal("must not send a fallback request")
		return nil, nil
	}))
	res, err = retry.Do(req.Clone(req.Raw().Context()))
	require.ErrorContains(t, err, "cannot retry a rejected mTLS PoP binding")
	require.Nil(t, res)
	require.Equal(t, 1, acquisitions)
}
