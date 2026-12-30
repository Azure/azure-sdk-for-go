// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package exported

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/internal/generated"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/internal/locality"
	"github.com/stretchr/testify/require"
)

const cacheServiceURL = "https://testaccount.blob.core.windows.net/"

// cacheClock is a manually advanced clock for the session cache and its per-container caches.
type cacheClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *cacheClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *cacheClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// createSessionCall records one Create Session request the service received.
type createSessionCall struct {
	container string
	host      string
	query     string
	body      string
}

// sessionService is a scripted Create Session endpoint. By default it issues session
// "<container>-<n>" valid for an hour; respond overrides that per call.
type sessionService struct {
	clock *cacheClock

	mu    sync.Mutex
	calls []createSessionCall
	// respond, when set, produces the response for the nth (1-based) call to a container.
	respond func(container string, n int) *http.Response
	// gate, when set, blocks every Create Session until it is closed.
	gate chan struct{}
}

func (s *sessionService) Do(req *http.Request) (*http.Response, error) {
	if s.gate != nil {
		<-s.gate
	}
	body := ""
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		body = string(b)
	}
	container := strings.Trim(req.URL.Path, "/")
	s.mu.Lock()
	s.calls = append(s.calls, createSessionCall{container: container, host: req.URL.Host, query: req.URL.RawQuery, body: body})
	n := 0
	for _, c := range s.calls {
		if c.container == container {
			n++
		}
	}
	respond := s.respond
	s.mu.Unlock()

	if respond != nil {
		if resp := respond(container, n); resp != nil {
			resp.Request = req
			return resp, nil
		}
	}
	return sessionResponse(req, fmt.Sprintf("%s-%d", container, n), s.clock.Now().Add(time.Hour)), nil
}

func (s *sessionService) callsTo(container string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if c.container == container {
			n++
		}
	}
	return n
}

func (s *sessionService) allCalls() []createSessionCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]createSessionCall(nil), s.calls...)
}

func sessionResponse(req *http.Request, token string, expires time.Time) *http.Response {
	body := `<?xml version="1.0" encoding="utf-8"?><CreateSessionResult><AuthenticationType>HMAC</AuthenticationType>` +
		`<Id>id</Id><Credentials><SessionKey>` + testSessionKey + `</SessionKey><SessionToken>` + token + `</SessionToken></Credentials>` +
		`<Expiration>` + expires.UTC().Format(time.RFC1123) + `</Expiration></CreateSessionResult>`
	return &http.Response{StatusCode: http.StatusCreated, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}
}

func errorResponse(status int, code string) *http.Response {
	body := `<?xml version="1.0" encoding="utf-8"?><Error><Code>` + code + `</Code><Message>m</Message></Error>`
	h := http.Header{}
	h.Set("x-ms-error-code", code)
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

// newTestCache returns a cache that creates sessions through svc, with the locality
// policy in its pipeline as a real client's pipeline has.
func newTestCache(t *testing.T, svc *sessionService) *TokenCredentialSessionCache {
	t.Helper()
	if svc.clock == nil {
		svc.clock = &cacheClock{now: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)}
	}
	azClient, err := azcore.NewClient("test", "v0.0.0", runtime.PipelineOptions{PerCall: []policy.Policy{locality.NewPolicy()}},
		&policy.ClientOptions{Transport: svc, Retry: policy.RetryOptions{MaxRetries: -1}})
	require.NoError(t, err)
	p := NewTokenCredentialSessionCacheFromClient(generated.NewServiceClient(cacheServiceURL, azClient))
	p.now = svc.clock.Now
	return p
}

// sessionContext returns the SessionContext the session policy builds for a request to rawURL.
func sessionContext(t *testing.T, rawURL string) SessionContext {
	t.Helper()
	u, err := url.Parse(rawURL)
	require.NoError(t, err)
	return SessionContext{URL: u}
}

// getToken returns the session for rawURL, which is nil when the cache falls back to the bearer
// token.
func getToken(t *testing.T, p *TokenCredentialSessionCache, rawURL string) *sessionCredential {
	t.Helper()
	cred, err := p.getSession(context.Background(), sessionContext(t, rawURL))
	require.NoError(t, err)
	return cred
}

func TestSessionCacheCreatesSessionWithHMAC(t *testing.T) {
	svc := &sessionService{}
	p := newTestCache(t, svc)
	cred := getToken(t, p, "https://testaccount.blob.core.windows.net/container/blob")
	require.NotNil(t, cred)
	require.Equal(t, "container-1", cred.token)
	require.Equal(t, testSessionKey, cred.key)
	require.False(t, cred.fallback, "the fallback marker never leaves the cache")

	calls := svc.allCalls()
	require.Len(t, calls, 1)
	query, err := url.ParseQuery(calls[0].query)
	require.NoError(t, err)
	require.Equal(t, url.Values{"restype": {"container"}, "comp": {"session"}}, query)
	require.Contains(t, calls[0].body, "<AuthenticationType>HMAC</AuthenticationType>")
}

func TestSessionCacheCachesOneSessionPerContainer(t *testing.T) {
	svc := &sessionService{}
	p := newTestCache(t, svc)

	a1 := getToken(t, p, "https://testaccount.blob.core.windows.net/a/blob1")
	a2 := getToken(t, p, "https://testaccount.blob.core.windows.net/a/dir/blob2")
	b1 := getToken(t, p, "https://testaccount.blob.core.windows.net/b/blob1")

	require.Equal(t, a1, a2, "blobs in one container share its session")
	require.NotEqual(t, a1.token, b1.token, "containers never share a session")
	require.Equal(t, 1, svc.callsTo("a"))
	require.Equal(t, 1, svc.callsTo("b"))
}

func TestSessionCacheConcurrentColdRequestsCreateOneSession(t *testing.T) {
	svc := &sessionService{gate: make(chan struct{})}
	p := newTestCache(t, svc)

	const callers = 50
	tokens := make(chan string, callers)
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cred, err := p.getSession(context.Background(), sessionContext(t, "https://testaccount.blob.core.windows.net/container/blob"))
			require.NoError(t, err)
			tokens <- cred.token
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(svc.gate)
	wg.Wait()
	close(tokens)

	require.Equal(t, 1, svc.callsTo("container"))
	for token := range tokens {
		require.Equal(t, "container-1", token)
	}
}

func TestSessionCacheFallbackCachedForFiveMinutesPerContainer(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		code   string
	}{
		{"InternalServerError", http.StatusInternalServerError, "InternalError"},
		{"ServiceUnavailable", http.StatusServiceUnavailable, "ServerBusy"},
		{"Forbidden", http.StatusForbidden, "AuthorizationPermissionMismatch"},
		{"FeatureNotEnabled", http.StatusBadRequest, "FeatureNotEnabled"},
		{"FeatureNotEnabledAnyCase", http.StatusBadRequest, "featurenotenabled"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc := &sessionService{respond: func(container string, n int) *http.Response {
				if container == "unavailable" && n == 1 {
					return errorResponse(tt.status, tt.code)
				}
				return nil
			}}
			p := newTestCache(t, svc)
			const url = "https://testaccount.blob.core.windows.net/unavailable/blob"

			// The failure is a fallback decision, reported as no session and no error.
			require.Nil(t, getToken(t, p, url))

			// Honored for the whole cooldown: no refresh before it ends.
			svc.clock.Advance(5*time.Minute - time.Second)
			for range 5 {
				require.Nil(t, getToken(t, p, url))
			}
			require.Equal(t, 1, svc.callsTo("unavailable"), "the service isn't hammered during the cooldown")

			// Other containers aren't affected.
			require.NotNil(t, getToken(t, p, "https://testaccount.blob.core.windows.net/other/blob"))

			// One foreground attempt when the cooldown ends.
			svc.clock.Advance(time.Second)
			cred := getToken(t, p, url)
			require.NotNil(t, cred)
			require.Equal(t, "unavailable-2", cred.token)
			require.Equal(t, 2, svc.callsTo("unavailable"))
		})
	}
}

func TestSessionCacheConcurrentFallbackCallsCreateOnce(t *testing.T) {
	svc := &sessionService{gate: make(chan struct{}), respond: func(string, int) *http.Response {
		return errorResponse(http.StatusServiceUnavailable, "ServerBusy")
	}}
	p := newTestCache(t, svc)

	var fallbacks atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cred, err := p.getSession(context.Background(), sessionContext(t, "https://testaccount.blob.core.windows.net/container/blob"))
			require.NoError(t, err)
			if cred == nil {
				fallbacks.Add(1)
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(svc.gate)
	wg.Wait()
	require.Equal(t, int32(20), fallbacks.Load())
	require.Equal(t, 1, svc.callsTo("container"))
}

func TestSessionCacheOtherErrorsPropagateAndAreNotCached(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		code   string
	}{
		{"BadRequestOtherCode", http.StatusBadRequest, "InvalidHeaderValue"},
		{"NotFound", http.StatusNotFound, "ContainerNotFound"},
		{"Unauthorized", http.StatusUnauthorized, "InvalidAuthenticationInfo"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc := &sessionService{respond: func(_ string, n int) *http.Response {
				if n == 1 {
					return errorResponse(tt.status, tt.code)
				}
				return nil
			}}
			p := newTestCache(t, svc)
			const url = "https://testaccount.blob.core.windows.net/container/blob"

			cred, err := p.getSession(context.Background(), sessionContext(t, url))
			var respErr *azcore.ResponseError
			require.ErrorAs(t, err, &respErr, "an unexpected failure is an error, not a bearer fallback")
			require.Equal(t, tt.status, respErr.StatusCode)
			require.Nil(t, cred)

			require.Equal(t, "container-2", getToken(t, p, url).token, "an error isn't cached")
		})
	}
}

func TestSessionCacheIncompleteResponseIsAnError(t *testing.T) {
	svc := &sessionService{respond: func(string, int) *http.Response {
		body := `<?xml version="1.0" encoding="utf-8"?><CreateSessionResult><Id>id</Id></CreateSessionResult>`
		return &http.Response{StatusCode: http.StatusCreated, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	}}
	p := newTestCache(t, svc)
	_, err := p.getSession(context.Background(), sessionContext(t, "https://testaccount.blob.core.windows.net/container/blob"))
	require.ErrorContains(t, err, "missing the session credentials")
}

func TestSessionCacheRefreshesInBackgroundBeforeExpiry(t *testing.T) {
	svc := &sessionService{}
	p := newTestCache(t, svc)
	const url = "https://testaccount.blob.core.windows.net/container/blob"
	require.Equal(t, "container-1", getToken(t, p, url).token)

	// Not yet within 30 seconds of expiry: no refresh.
	svc.clock.Advance(time.Hour - 31*time.Second)
	require.Equal(t, "container-1", getToken(t, p, url).token)
	require.Equal(t, 1, svc.callsTo("container"))

	// Within the window, the caller still gets the current session without waiting while the
	// refresh runs in the background.
	svc.mu.Lock()
	svc.gate = make(chan struct{})
	svc.mu.Unlock()
	svc.clock.Advance(time.Second)
	require.Equal(t, "container-1", getToken(t, p, url).token)
	require.Equal(t, "container-1", getToken(t, p, url).token)

	close(svc.gate)
	require.Eventually(t, func() bool { return getToken(t, p, url).token == "container-2" }, 5*time.Second, time.Millisecond)
	require.Equal(t, 2, svc.callsTo("container"))
}

func TestSessionCacheInvalidateIsConditionalAndPerContainer(t *testing.T) {
	svc := &sessionService{}
	p := newTestCache(t, svc)
	const a, b = "https://testaccount.blob.core.windows.net/a/blob", "https://testaccount.blob.core.windows.net/b/blob"
	used := getToken(t, p, a)
	getToken(t, p, b)

	// A stale credential doesn't discard the current session.
	p.invalidateSession(sessionContext(t, a), sessionCredential{token: "stale"})
	require.Equal(t, used, getToken(t, p, a))

	// Invalidating never creates a session itself.
	p.invalidateSession(sessionContext(t, a), *used)
	require.Equal(t, 1, svc.callsTo("a"))

	// The next request creates a new session; the other container keeps its own.
	require.Equal(t, "a-2", getToken(t, p, a).token)
	require.Equal(t, "b-1", getToken(t, p, b).token)
	require.Equal(t, 1, svc.callsTo("b"))
}

func TestSessionCacheConcurrentInvalidationsReplaceSessionOnce(t *testing.T) {
	svc := &sessionService{}
	p := newTestCache(t, svc)
	const url = "https://testaccount.blob.core.windows.net/container/blob"
	rejected := getToken(t, p, url)

	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.invalidateSession(sessionContext(t, url), *rejected)
			cred, err := p.getSession(context.Background(), sessionContext(t, url))
			require.NoError(t, err)
			require.NotEqual(t, rejected.token, cred.token)
		}()
	}
	wg.Wait()
	require.Equal(t, 2, svc.callsTo("container"), "one replacement, not one per rejected request")
}

func TestSessionCacheCreatesSessionAtAccountEndpointForRoutedRequest(t *testing.T) {
	svc := &sessionService{}
	p := newTestCache(t, svc)
	ctx := locality.WithEndpoint(context.Background(), "https://layout.blob.core.windows.net")
	_, err := p.getSession(ctx, sessionContext(t, "https://testaccount.blob.core.windows.net/container/blob"))
	require.NoError(t, err)

	calls := svc.allCalls()
	require.Len(t, calls, 1)
	require.Equal(t, "testaccount.blob.core.windows.net", calls[0].host, "Create Session must not follow the chunk's layout endpoint")
}

// The session policy only asks for sessions for requests addressed to a blob, so a context
// without a container is a caller error: it is returned rather than turned into a bearer fallback,
// and no session is created.
func TestSessionCacheRequiresContainer(t *testing.T) {
	svc := &sessionService{}
	p := newTestCache(t, svc)
	cred, err := p.getSession(context.Background(), sessionContext(t, "https://testaccount.blob.core.windows.net/"))
	require.Error(t, err)
	require.Nil(t, cred)
	cred, err = p.getSession(context.Background(), SessionContext{})
	require.ErrorContains(t, err, "a URL is required")
	require.Nil(t, cred)
	require.Empty(t, svc.allCalls())
	// and invalidation of such a context is a harmless no-op
	p.invalidateSession(sessionContext(t, "https://testaccount.blob.core.windows.net/"), sessionCredential{})
	p.invalidateSession(SessionContext{}, sessionCredential{})
}

// Invalidating a container the cache has never acquired a session for neither creates a cache
// entry nor contacts the service.
func TestSessionCacheInvalidateWithoutSessionIsNoOp(t *testing.T) {
	svc := &sessionService{}
	p := newTestCache(t, svc)
	p.invalidateSession(sessionContext(t, "https://testaccount.blob.core.windows.net/container/blob"), sessionCredential{token: "t"})

	_, ok := p.caches.Load("container")
	require.False(t, ok, "invalidation doesn't create a cache")
	require.Empty(t, svc.allCalls())
}

// The cache selects the session from the context's URL alone: every URL in one container, whatever
// its blob, query or casing, shares the container's session, including URLs of operations the
// session policy wouldn't send with a session. Deciding eligibility is the policy's job.
func TestSessionCacheSelectsSessionByContainerOnly(t *testing.T) {
	svc := &sessionService{}
	p := newTestCache(t, svc)
	for _, u := range []string{
		"https://testaccount.blob.core.windows.net/container",
		"https://testaccount.blob.core.windows.net/container/blob",
		"https://testaccount.blob.core.windows.net/container/dir/blob",
		"https://testaccount.blob.core.windows.net/CONTAINER/blob",
		"https://testaccount.blob.core.windows.net/container/blob?snapshot=2026-01-01T00:00:00Z",
		"https://testaccount.blob.core.windows.net/container/blob?comp=blocklist",
		"https://testaccount.blob.core.windows.net/container?restype=container",
		"http://127.0.0.1:10000/devstoreaccount1/container/blob",
	} {
		cred := getToken(t, p, u)
		require.NotNil(t, cred, u)
		require.Equal(t, "container-1", cred.token, u)
	}
	require.Equal(t, 1, svc.callsTo("container"))
}

func TestSessionEnabledResolution(t *testing.T) {
	require.False(t, ResolveSessionEnabled(nil), "nil currently resolves to disabled")
	require.False(t, ResolveSessionEnabled(to.Ptr(false)))
	require.True(t, ResolveSessionEnabled(to.Ptr(true)))
	require.Nil(t, SessionOptions{}.Enabled, "the zero value leaves the decision to the client library")
}

// requestCaptureKey stands in for another module's response capture context key, such as Data
// Lake's, whose policy the pipeline that creates sessions inherits from the client options.
type requestCaptureKey struct{}

// capturePolicy writes each response to the **http.Response stored under requestCaptureKey, as
// Data Lake's include-blob-response policy does.
type capturePolicy struct{}

func (capturePolicy) Do(req *policy.Request) (*http.Response, error) {
	resp, err := req.Next()
	if out, ok := req.Raw().Context().Value(requestCaptureKey{}).(**http.Response); ok && resp != nil {
		*out = resp
	}
	return resp, err
}

// newCacheWithPolicies returns a cache whose session pipeline sends through transport and
// runs extra per-call policies after the locality policy.
func newCacheWithPolicies(t *testing.T, transport policy.Transporter, clock *cacheClock, extra ...policy.Policy) *TokenCredentialSessionCache {
	t.Helper()
	azClient, err := azcore.NewClient("test", "v0.0.0", runtime.PipelineOptions{PerCall: append([]policy.Policy{locality.NewPolicy()}, extra...)},
		&policy.ClientOptions{Transport: transport, Retry: policy.RetryOptions{MaxRetries: -1}})
	require.NoError(t, err)
	p := NewTokenCredentialSessionCacheFromClient(generated.NewServiceClient(cacheServiceURL, azClient))
	p.now = clock.Now
	return p
}

// Response capture targets in the request's context belong to the request being authenticated.
// Creating a session, in the foreground or as a background refresh, must not write to them: a
// background refresh would otherwise race the request for the target and could replace its
// captured response with the Create Session response.
func TestSessionCacheSessionAcquisitionDoesNotWriteRequestCaptureTargets(t *testing.T) {
	const url = "https://testaccount.blob.core.windows.net/container/blob"
	newCase := func(t *testing.T) (*TokenCredentialSessionCache, *sessionService, context.Context, **http.Response, **http.Response) {
		svc := &sessionService{clock: &cacheClock{now: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)}}
		p := newCacheWithPolicies(t, svc, svc.clock, capturePolicy{})
		var azcoreCapture, otherCapture *http.Response
		ctx := context.WithValue(policy.WithCaptureResponse(context.Background(), &azcoreCapture), requestCaptureKey{}, &otherCapture)
		return p, svc, ctx, &azcoreCapture, &otherCapture
	}

	t.Run("Foreground", func(t *testing.T) {
		p, _, captureCtx, azcoreCapture, otherCapture := newCase(t)
		cred, err := p.getSession(captureCtx, sessionContext(t, url))
		require.NoError(t, err)
		require.Equal(t, "container-1", cred.token)
		require.Nil(t, *azcoreCapture, "azcore capture target")
		require.Nil(t, *otherCapture, "policy capture target")
	})

	t.Run("BackgroundRefresh", func(t *testing.T) {
		p, svc, captureCtx, azcoreCapture, otherCapture := newCase(t)
		require.Equal(t, "container-1", getToken(t, p, url).token)

		// within 30 seconds of expiry, the request gets the current session and a refresh starts
		// in the background
		svc.clock.Advance(time.Hour - 29*time.Second)
		cred, err := p.getSession(captureCtx, sessionContext(t, url))
		require.NoError(t, err)
		require.Equal(t, "container-1", cred.token)
		require.Eventually(t, func() bool { return getToken(t, p, url).token == "container-2" }, 5*time.Second, time.Millisecond)

		require.Nil(t, *azcoreCapture, "azcore capture target")
		require.Nil(t, *otherCapture, "policy capture target")
	})
}

// blockingTransport holds each request until its context is done.
type blockingTransport struct{ started chan struct{} }

func (b *blockingTransport) Do(req *http.Request) (*http.Response, error) {
	close(b.started)
	<-req.Context().Done()
	return nil, req.Context().Err()
}

// A caller waiting for a session to be created can still cancel: the acquisition honors the
// request's cancellation.
func TestSessionCacheSessionAcquisitionHonorsRequestCancellation(t *testing.T) {
	tr := &blockingTransport{started: make(chan struct{})}
	p := newCacheWithPolicies(t, tr, &cacheClock{now: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)})

	ctx, cancel := context.WithCancel(context.Background())
	errs := make(chan error, 1)
	go func() {
		_, err := p.getSession(ctx, sessionContext(t, "https://testaccount.blob.core.windows.net/container/blob"))
		errs <- err
	}()
	<-tr.started
	cancel()
	select {
	case err := <-errs:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("the acquisition didn't return after its context was canceled")
	}
}
