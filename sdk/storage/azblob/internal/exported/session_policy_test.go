// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package exported

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/streaming"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/internal/shared"
	"github.com/stretchr/testify/require"
)

const (
	testAccountName = "testaccount"
	// testSessionKey is the base64 encoding of "test-key"; session keys are shared keys so they
	// must be valid base64.
	testSessionKey   = "dGVzdC1rZXk="
	testSessionToken = "test-session-token"
	testBlobURL      = "https://testaccount.blob.core.windows.net/container/blob"
)

// fakeSessionCache is a SessionCache whose behavior is fully controlled by the test.
type fakeSessionCache struct {
	// creds are returned by getSession in order; the last entry is returned for any subsequent
	// call. A nil entry, or no entries, means no session: the request uses the bearer token.
	creds  []*sessionCredential
	getErr error

	getCalls int
	// getContexts and getCtxs record the SessionContext and context.Context of each getSession.
	getContexts []SessionContext
	getCtxs     []context.Context

	invalidateCalls int
	invalidatedWith sessionCredential
	invalidatedOf   SessionContext
}

func (f *fakeSessionCache) getSession(ctx context.Context, sc SessionContext) (*sessionCredential, error) {
	f.getCalls++
	f.getContexts = append(f.getContexts, sc)
	f.getCtxs = append(f.getCtxs, ctx)
	if f.getErr != nil {
		return nil, f.getErr
	}
	if len(f.creds) == 0 {
		return nil, nil
	}
	i := f.getCalls - 1
	if i >= len(f.creds) {
		i = len(f.creds) - 1
	}
	return f.creds[i], nil
}

func (f *fakeSessionCache) invalidateSession(sc SessionContext, current sessionCredential) {
	f.invalidateCalls++
	f.invalidatedWith = current
	f.invalidatedOf = sc
}

// newFakeSessionCache returns a cache that hands out a usable session credential.
func newFakeSessionCache() *fakeSessionCache {
	return &fakeSessionCache{
		creds: []*sessionCredential{{token: testSessionToken, key: testSessionKey}},
	}
}

// mockBearerPolicy is a stand-in for the bearer token policy.
type mockBearerPolicy struct {
	doCalls int
	// bodySeen records the request body observed by the policy, which is how tests verify that
	// the body was rewound before falling back.
	bodySeen []byte
	// headersSeen records the request headers observed by the policy.
	headersSeen http.Header
	doFn        func(req *policy.Request) (*http.Response, error)
}

func (m *mockBearerPolicy) Do(req *policy.Request) (*http.Response, error) {
	m.doCalls++
	m.headersSeen = req.Raw().Header.Clone()
	if body := req.Body(); body != nil {
		m.bodySeen, _ = io.ReadAll(body)
	}
	if m.doFn != nil {
		return m.doFn(req)
	}
	return newTestResponse(http.StatusOK), nil
}

// recordingTransport records the last request it saw and returns a canned response.
type recordingTransport struct {
	lastRequest *http.Request
	bodySeen    []byte
	calls       int
	statusCode  int
}

func (r *recordingTransport) Do(req *http.Request) (*http.Response, error) {
	r.calls++
	r.lastRequest = req
	if req.Body != nil {
		r.bodySeen, _ = io.ReadAll(req.Body)
	}
	code := r.statusCode
	if code == 0 {
		code = http.StatusOK
	}
	resp := newTestResponse(code)
	resp.Request = req
	return resp, nil
}

// errorTransport always fails, simulating a network-level failure.
type errorTransport struct {
	err   error
	calls int
}

func (e *errorTransport) Do(*http.Request) (*http.Response, error) {
	e.calls++
	return nil, e.err
}

// faultPolicy sits below the session policy and converts the response it receives into an
// *azcore.ResponseError. The pipeline itself never turns a status code into an error; that
// happens in the generated client code above the pipeline, so tests have to simulate it to
// exercise the session policy's error handling.
type faultPolicy struct {
	statusCode int
	errorCode  string
	calls      int
}

func (f *faultPolicy) Do(req *policy.Request) (*http.Response, error) {
	f.calls++
	resp, err := req.Next()
	if err != nil {
		return resp, err
	}
	if resp.StatusCode != f.statusCode {
		return resp, nil
	}
	return resp, &azcore.ResponseError{
		StatusCode:  f.statusCode,
		ErrorCode:   f.errorCode,
		RawResponse: resp,
	}
}

func newTestResponse(statusCode int) *http.Response {
	return &http.Response{
		StatusCode: statusCode,
		Status:     http.StatusText(statusCode),
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader("")),
	}
}

// newTestPipeline builds a pipeline whose first policy is the session policy under test. Any
// additional policies run after it, and retries are disabled so each call reaches the transport
// exactly once.
func newTestPipeline(sessionPol policy.Policy, transport policy.Transporter, extra ...policy.Policy) runtime.Pipeline {
	return runtime.NewPipeline("test", "v1.0.0", runtime.PipelineOptions{
		PerCall: append([]policy.Policy{sessionPol}, extra...),
	}, &policy.ClientOptions{
		Transport: transport,
		Retry:     policy.RetryOptions{MaxRetries: -1},
	})
}

func newTestPolicyRequest(t *testing.T, method, rawURL string) *policy.Request {
	t.Helper()
	req, err := runtime.NewRequest(context.Background(), method, rawURL)
	require.NoError(t, err)
	return req
}

func TestSessionPolicyIneligibleRequestUsesBearer(t *testing.T) {
	cache := newFakeSessionCache()
	bearer := &mockBearerPolicy{}
	transport := &recordingTransport{}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

	resp, err := pl.Do(newTestPolicyRequest(t, http.MethodPut, testBlobURL))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	require.Equal(t, 1, bearer.doCalls)
	require.Equal(t, 0, cache.getCalls, "an ineligible request must not access the session cache")
	require.Equal(t, 0, cache.invalidateCalls)
}

// The policy, not the cache, decides which requests are eligible for a session. Only Get Blob is,
// whether or not it requests a structured message body; every other request goes straight to the
// bearer token policy without consulting the cache.
func TestSessionPolicyEligibility(t *testing.T) {
	const blob = testBlobURL
	tests := []struct {
		name     string
		method   string
		url      string
		header   map[string]string
		eligible bool
	}{
		{"GetBlob", http.MethodGet, blob, nil, true},
		{"GetBlobNestedName", http.MethodGet, "https://testaccount.blob.core.windows.net/container/dir/sub/blob.txt", nil, true},
		{"GetBlobSnapshot", http.MethodGet, blob + "?snapshot=2026-01-01T00:00:00Z", nil, true},
		{"GetBlobVersion", http.MethodGet, blob + "?versionid=2026-01-01T00:00:00Z", nil, true},
		{"GetBlobWithSAS", http.MethodGet, blob + "?sv=2026-12-06&sig=x", nil, true},
		{"GetBlobPathStyleIP", http.MethodGet, "https://127.0.0.1:10000/devstoreaccount1/container/blob", nil, true},
		{"GetBlobPathStyleEmulatorPort", http.MethodGet, "https://localhost:10000/devstoreaccount1/container/blob", nil, true},

		// structured message, under its canonical key: supported with sessions
		{"GetBlobStructuredMessage", http.MethodGet, blob, map[string]string{"X-Ms-Structured-Body": "XSM/1.0; properties=crc64"}, true},
		{"GetBlobRangeStructuredMessage", http.MethodGet, blob, map[string]string{"X-Ms-Structured-Body": "XSM/1.0; properties=crc64", "X-Ms-Range": "bytes=0-1023"}, true},

		// the four operations the private drop also signed with a session
		{"GetBlobProperties", http.MethodHead, blob, nil, false},
		{"PutBlob", http.MethodPut, blob, map[string]string{"x-ms-blob-type": "BlockBlob"}, false},
		{"PutBlock", http.MethodPut, blob + "?comp=block&blockid=YQ==", nil, false},
		{"PutBlockList", http.MethodPut, blob + "?comp=blocklist", nil, false},
		{"PutBlobStructuredMessage", http.MethodPut, blob, map[string]string{"X-Ms-Structured-Body": "XSM/1.0; properties=crc64"}, false},

		// sub-resource reads: any comp, even an empty one
		{"GetLayout", http.MethodGet, blob + "?comp=layout", nil, false},
		{"GetTags", http.MethodGet, blob + "?comp=tags", nil, false},
		{"GetBlockList", http.MethodGet, blob + "?comp=blocklist", nil, false},
		{"GetPageRanges", http.MethodGet, blob + "?comp=pagelist", nil, false},
		{"EmptyComp", http.MethodGet, blob + "?comp=", nil, false},
		{"EmptyResType", http.MethodGet, blob + "?restype=", nil, false},

		// container- and service-level requests
		{"GetContainerProperties", http.MethodGet, "https://testaccount.blob.core.windows.net/container?restype=container", nil, false},
		{"ListBlobs", http.MethodGet, "https://testaccount.blob.core.windows.net/container?restype=container&comp=list", nil, false},
		{"ContainerURLWithoutQuery", http.MethodGet, "https://testaccount.blob.core.windows.net/container", nil, false},
		{"ServiceURL", http.MethodGet, "https://testaccount.blob.core.windows.net/", nil, false},
		{"ServiceProperties", http.MethodGet, "https://testaccount.blob.core.windows.net/?restype=service&comp=properties", nil, false},
		{"PathStyleContainer", http.MethodGet, "https://localhost:10000/devstoreaccount1/container", nil, false},

		// other verbs
		{"DeleteBlob", http.MethodDelete, blob, nil, false},
		{"PostBlob", http.MethodPost, blob, nil, false},
		{"CopyBlob", http.MethodPut, blob, map[string]string{"x-ms-copy-source": "https://src/c/b"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cache := newFakeSessionCache()
			bearer := &mockBearerPolicy{}
			transport := &recordingTransport{}
			pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

			req := newTestPolicyRequest(t, tt.method, tt.url)
			for k, v := range tt.header {
				req.Raw().Header.Set(k, v)
			}
			_, err := pl.Do(req)
			require.NoError(t, err)

			if tt.eligible {
				require.Equal(t, 1, cache.getCalls)
				require.Zero(t, bearer.doCalls)
				require.True(t, strings.HasPrefix(transport.lastRequest.Header.Get(shared.HeaderAuthorization), "Session "))
			} else {
				require.Zero(t, cache.getCalls, "an ineligible request must not access the session cache")
				require.Equal(t, 1, bearer.doCalls)
				require.Zero(t, transport.calls, "the bearer token policy sends the request")
			}
		})
	}

	t.Run("StructuredMessageRawKey", func(t *testing.T) {
		// the generated clients write headers with wire casing directly into the map
		req, err := http.NewRequest(http.MethodGet, blob, nil)
		require.NoError(t, err)
		req.Header["x-ms-structured-body"] = []string{"XSM/1.0; properties=crc64"}
		require.True(t, isSessionEligible(req))
	})
	t.Run("NilRequest", func(t *testing.T) {
		require.False(t, isSessionEligible(nil))
		require.False(t, isSessionEligible(&http.Request{Method: http.MethodGet}))
	})
}

// A structured message Get Blob is signed with the session, and the structured body header is
// part of what's signed.
func TestSessionPolicySignsStructuredMessageRequest(t *testing.T) {
	cache := newFakeSessionCache()
	bearer := &mockBearerPolicy{}
	transport := &recordingTransport{}
	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

	req := newTestPolicyRequest(t, http.MethodGet, testBlobURL)
	req.Raw().Header[shared.HeaderXmsStructuredBody] = []string{"XSM/1.0; properties=crc64"}
	_, err := pl.Do(req)
	require.NoError(t, err)
	require.Zero(t, bearer.doCalls)

	cred, err := NewSharedKeyCredential(testAccountName, testSessionKey)
	require.NoError(t, err)
	stringToSign, err := cred.buildStringToSign(transport.lastRequest)
	require.NoError(t, err)
	require.Contains(t, stringToSign, "x-ms-structured-body:XSM/1.0; properties=crc64")
	signature, err := cred.computeHMACSHA256(stringToSign)
	require.NoError(t, err)
	require.Equal(t, "Session "+testSessionToken+":"+signature, transport.lastRequest.Header.Get(shared.HeaderAuthorization))
}

// The policy asks the cache for a session with the request's URL and context: the context carries
// the request's cancellation and deadline, and the URL selects the container.
func TestSessionPolicyPassesSessionContextAndRequestContext(t *testing.T) {
	cache := newFakeSessionCache()
	transport := &recordingTransport{}
	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, &mockBearerPolicy{}, false), transport)

	type ctxKey struct{}
	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), ctxKey{}, "v"), time.Hour)
	defer cancel()
	req, err := runtime.NewRequest(ctx, http.MethodGet, testBlobURL+"?snapshot=s")
	require.NoError(t, err)
	_, err = pl.Do(req)
	require.NoError(t, err)

	require.Len(t, cache.getContexts, 1)
	require.Equal(t, testBlobURL+"?snapshot=s", cache.getContexts[0].URL.String())
	_, hasDeadline := cache.getCtxs[0].Deadline()
	require.True(t, hasDeadline, "the request's deadline bounds the acquisition")
	require.Equal(t, "v", cache.getCtxs[0].Value(ctxKey{}), "the policy hands the cache the request's context")
}

// Layout routing replaces the URL host with the layout endpoint and keeps the account authority in
// req.Host. The request remains eligible, even when the layout endpoint is an IP address that would
// make the path look path-style, and the cache is asked for the session of the account URL's
// container, which is also the context a 401 invalidates.
func TestSessionPolicyRoutedRequestUsesAccountURL(t *testing.T) {
	for _, path := range []string{"/container/blob", "/container/dir/blob"} {
		t.Run(path, func(t *testing.T) {
			cache := newFakeSessionCache()
			transport := &recordingTransport{statusCode: http.StatusUnauthorized}
			pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, &mockBearerPolicy{}, false), transport)

			req := newTestPolicyRequest(t, http.MethodGet, "https://10.0.0.4"+path)
			req.Raw().Host = "testaccount.blob.core.windows.net"
			_, err := pl.Do(req)
			require.NoError(t, err)

			require.Len(t, cache.getContexts, 1, "a Get Blob routed to an IP endpoint is eligible")
			require.Equal(t, "https://testaccount.blob.core.windows.net"+path, cache.getContexts[0].URL.String())
			require.Equal(t, "10.0.0.4", transport.lastRequest.URL.Host, "the request itself still goes to the layout endpoint")
			require.Equal(t, 1, cache.invalidateCalls)
			require.Equal(t, cache.getContexts[0], cache.invalidatedOf)
		})
	}
}

// An error from the cache fails the request: nothing is sent and there is no bearer fallback.
func TestSessionPolicyGetSessionErrorPropagates(t *testing.T) {
	expectedErr := errors.New("failed to acquire session")
	cache := &fakeSessionCache{getErr: expectedErr}
	bearer := &mockBearerPolicy{}
	transport := &recordingTransport{}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

	resp, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
	require.ErrorIs(t, err, expectedErr)
	require.Nil(t, resp)
	require.Equal(t, 1, cache.getCalls)
	require.Equal(t, 0, bearer.doCalls, "an acquisition error is not a bearer fallback")
	require.Equal(t, 0, transport.calls, "the original request isn't sent")
}

// No session and no error means sessions are unavailable: the request uses the bearer token.
func TestSessionPolicyNoSessionUsesBearer(t *testing.T) {
	cache := &fakeSessionCache{creds: []*sessionCredential{nil}}
	bearer := &mockBearerPolicy{}
	transport := &recordingTransport{}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

	resp, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	require.Equal(t, 1, cache.getCalls)
	require.Equal(t, 1, bearer.doCalls)
	require.Empty(t, bearer.headersSeen.Get(shared.HeaderAuthorization), "no session header reaches the bearer policy")
	require.Equal(t, 0, transport.calls, "the bearer token policy sends the request")
	require.Equal(t, 0, cache.invalidateCalls, "no session is not a rejected session")
}

// The policy and a real TokenCredentialSessionCache together: a Create Session failure that means
// sessions are unavailable sends the request with the bearer token, while any other failure is
// returned without sending the request.
func TestSessionPolicyWithTokenCredentialSessionCacheOutcomes(t *testing.T) {
	for _, tt := range []struct {
		name       string
		status     int
		code       string
		wantBearer bool
	}{
		{"FallbackServiceUnavailable", http.StatusServiceUnavailable, "ServerBusy", true},
		{"FallbackForbidden", http.StatusForbidden, "AuthorizationPermissionMismatch", true},
		{"FallbackFeatureNotEnabled", http.StatusBadRequest, "FeatureNotEnabled", true},
		{"ErrorBadRequest", http.StatusBadRequest, "InvalidHeaderValue", false},
		{"ErrorNotFound", http.StatusNotFound, "ContainerNotFound", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc := &sessionService{respond: func(string, int) *http.Response { return errorResponse(tt.status, tt.code) }}
			cache := newTestCache(t, svc)
			bearer := &mockBearerPolicy{}
			transport := &recordingTransport{}
			pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

			resp, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
			if tt.wantBearer {
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, resp.StatusCode)
				require.Equal(t, 1, bearer.doCalls)
			} else {
				var respErr *azcore.ResponseError
				require.ErrorAs(t, err, &respErr)
				require.Equal(t, tt.status, respErr.StatusCode)
				require.Zero(t, bearer.doCalls)
			}
			require.Zero(t, transport.calls)
			require.Len(t, svc.allCalls(), 1)
		})
	}
}

func TestSessionPolicySignsRequest(t *testing.T) {
	cache := newFakeSessionCache()
	bearer := &mockBearerPolicy{}
	transport := &recordingTransport{}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

	before := time.Now().UTC().Add(-time.Second).Truncate(time.Second)
	resp, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	require.Equal(t, 1, cache.getCalls)
	require.Equal(t, 0, bearer.doCalls, "an eligible request must not use the bearer token policy")
	require.Equal(t, 1, transport.calls)

	authHeader := transport.lastRequest.Header.Get(shared.HeaderAuthorization)
	require.True(t, strings.HasPrefix(authHeader, "Session "), "unexpected auth header %q", authHeader)

	token, signature, found := strings.Cut(strings.TrimPrefix(authHeader, "Session "), ":")
	require.True(t, found, "auth header must be of the form 'Session <token>:<signature>'")
	require.Equal(t, testSessionToken, token)
	sigBytes, err := base64.StdEncoding.DecodeString(signature)
	require.NoError(t, err, "the signature must be base64 encoded")
	require.Len(t, sigBytes, 32, "the signature must be an HMAC-SHA256")

	dateHeader := transport.lastRequest.Header.Get(shared.HeaderXmsDate)
	require.NotEmpty(t, dateHeader)
	parsedDate, err := time.Parse(http.TimeFormat, dateHeader)
	require.NoError(t, err)
	require.False(t, parsedDate.Before(before))
}

func TestSessionPolicySignatureMatchesSharedKeySignature(t *testing.T) {
	cache := newFakeSessionCache()
	transport := &recordingTransport{}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, &mockBearerPolicy{}, false), transport)

	_, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
	require.NoError(t, err)

	// recompute the signature over the request the transport observed; it must match the one the
	// policy produced using the session key
	cred, err := NewSharedKeyCredential(testAccountName, testSessionKey)
	require.NoError(t, err)
	stringToSign, err := cred.buildStringToSign(transport.lastRequest)
	require.NoError(t, err)
	expectedSignature, err := cred.computeHMACSHA256(stringToSign)
	require.NoError(t, err)

	require.Equal(t, "Session "+testSessionToken+":"+expectedSignature, transport.lastRequest.Header.Get(shared.HeaderAuthorization))
}

// The configured account name is used verbatim when signing; it is never re-derived from the
// request URL. Configuring the wrong account therefore produces a signature the service rejects.
func TestSessionPolicyUsesConfiguredAccountNameForSignature(t *testing.T) {
	const wrongAccountName = "wrongaccount"

	cache := newFakeSessionCache()
	transport := &recordingTransport{}

	// the request targets testaccount, but the policy is configured with a different account
	pl := newTestPipeline(NewSessionPolicy(wrongAccountName, cache, &mockBearerPolicy{}, false), transport)

	_, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
	require.NoError(t, err)

	authHeader := transport.lastRequest.Header.Get(shared.HeaderAuthorization)

	// the signature matches the configured account name...
	wrongCred, err := NewSharedKeyCredential(wrongAccountName, testSessionKey)
	require.NoError(t, err)
	stringToSign, err := wrongCred.buildStringToSign(transport.lastRequest)
	require.NoError(t, err)
	require.Contains(t, stringToSign, "/"+wrongAccountName+"/", "the canonicalized resource uses the configured account name")
	wrongSignature, err := wrongCred.computeHMACSHA256(stringToSign)
	require.NoError(t, err)
	require.Equal(t, "Session "+testSessionToken+":"+wrongSignature, authHeader)

	// ...and therefore does not match the account the request is actually addressed to
	rightCred, err := NewSharedKeyCredential(testAccountName, testSessionKey)
	require.NoError(t, err)
	rightStringToSign, err := rightCred.buildStringToSign(transport.lastRequest)
	require.NoError(t, err)
	rightSignature, err := rightCred.computeHMACSHA256(rightStringToSign)
	require.NoError(t, err)
	require.NotEqual(t, rightSignature, wrongSignature, "a mismatched account name yields a different signature")
}

func TestSessionPolicyRefreshesDateHeader(t *testing.T) {
	cache := newFakeSessionCache()
	transport := &recordingTransport{}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, &mockBearerPolicy{}, false), transport)

	req := newTestPolicyRequest(t, http.MethodGet, testBlobURL)
	stale := time.Now().UTC().Add(-time.Hour).Format(http.TimeFormat)
	req.Raw().Header.Set(shared.HeaderXmsDate, stale)

	_, err := pl.Do(req)
	require.NoError(t, err)

	require.NotEqual(t, stale, transport.lastRequest.Header.Get(shared.HeaderXmsDate), "the date must be refreshed on every attempt")
}

func TestSessionPolicyInvalidSessionKeyReturnsError(t *testing.T) {
	cache := &fakeSessionCache{
		creds: []*sessionCredential{{token: testSessionToken, key: "not-base64!"}},
	}
	bearer := &mockBearerPolicy{}
	transport := &recordingTransport{}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

	resp, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
	require.Error(t, err)
	require.Nil(t, resp)
	require.Equal(t, 0, transport.calls)
	require.Equal(t, 0, bearer.doCalls)
}

// A 401 response is the service rejecting the session, even though the pipeline surfaces it
// without an error. The session must be discarded and the request retried with bearer auth.
func TestSessionPolicyInvalidatesSessionOnUnauthorizedResponse(t *testing.T) {
	cache := newFakeSessionCache()
	bearer := &mockBearerPolicy{}
	transport := &recordingTransport{statusCode: http.StatusUnauthorized}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

	resp, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "the bearer token response is returned")

	require.Equal(t, 1, cache.invalidateCalls, "the rejected session must be discarded")
	require.Equal(t, testSessionToken, cache.invalidatedWith.token)
	require.Equal(t, 1, bearer.doCalls)
}

// A non-401 response without an error is returned unchanged.
func TestSessionPolicyNonUnauthorizedResponseIsReturned(t *testing.T) {
	cache := newFakeSessionCache()
	bearer := &mockBearerPolicy{}
	transport := &recordingTransport{statusCode: http.StatusNotFound}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

	resp, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
	require.Equal(t, 0, cache.invalidateCalls)
	require.Equal(t, 0, bearer.doCalls)
}

// A transport error is not a rejected session, so it propagates untouched.
func TestSessionPolicyTransportErrorPropagates(t *testing.T) {
	expectedErr := errors.New("connection reset")
	cache := newFakeSessionCache()
	bearer := &mockBearerPolicy{}
	transport := &errorTransport{err: expectedErr}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

	resp, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
	require.ErrorIs(t, err, expectedErr)
	require.Nil(t, resp)
	require.Equal(t, 0, cache.invalidateCalls)
	require.Equal(t, 0, bearer.doCalls)
}

// An error takes precedence over the status code: the request already failed, so the session is
// left alone and the error is returned to the caller.
func TestSessionPolicyUnauthorizedWithErrorIsReturned(t *testing.T) {
	cache := newFakeSessionCache()
	bearer := &mockBearerPolicy{}
	transport := &recordingTransport{statusCode: http.StatusUnauthorized}
	fault := &faultPolicy{statusCode: http.StatusUnauthorized, errorCode: "AuthenticationFailed"}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport, fault)

	resp, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
	require.Error(t, err)
	require.NotNil(t, resp)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	require.Equal(t, 0, cache.invalidateCalls)
	require.Equal(t, 0, bearer.doCalls)
}

func TestSessionPolicyRewindsBodyBeforeBearerFallback(t *testing.T) {
	body := []byte("request payload")

	cache := newFakeSessionCache()
	bearer := &mockBearerPolicy{}
	transport := &recordingTransport{statusCode: http.StatusUnauthorized}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

	req := newTestPolicyRequest(t, http.MethodGet, testBlobURL)
	require.NoError(t, req.SetBody(streaming.NopCloser(bytes.NewReader(body)), "application/octet-stream"))

	_, err := pl.Do(req)
	require.NoError(t, err)

	require.Equal(t, body, transport.bodySeen, "the session-authenticated attempt sends the body")
	require.Equal(t, body, bearer.bodySeen, "the body must be rewound before falling back to bearer auth")
}

// The headers added to authenticate the request with the session must not be handed to the
// bearer token policy; the request falls back as it would have had no session been applied.
func TestSessionPolicyClearsSessionHeadersBeforeBearerFallback(t *testing.T) {
	cache := newFakeSessionCache()
	bearer := &mockBearerPolicy{}
	transport := &recordingTransport{statusCode: http.StatusUnauthorized}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

	_, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
	require.NoError(t, err)

	require.Equal(t, 1, bearer.doCalls)
	require.Empty(t, bearer.headersSeen.Get(shared.HeaderAuthorization), "the session authorization header must be cleared")
	require.Empty(t, bearer.headersSeen.Get(shared.HeaderXmsDate), "the date set for the session signature must be cleared")
}

func TestSessionPolicyNonUnauthorizedErrorPropagates(t *testing.T) {
	cache := newFakeSessionCache()
	bearer := &mockBearerPolicy{}
	transport := &recordingTransport{statusCode: http.StatusForbidden}
	fault := &faultPolicy{statusCode: http.StatusForbidden, errorCode: "AuthorizationFailure"}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport, fault)

	resp, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
	require.Error(t, err)
	require.NotNil(t, resp)
	require.Equal(t, http.StatusForbidden, resp.StatusCode)

	var respErr *azcore.ResponseError
	require.True(t, errors.As(err, &respErr))
	require.Equal(t, http.StatusForbidden, respErr.StatusCode)

	require.Equal(t, 0, cache.invalidateCalls, "only a rejected session is invalidated")
	require.Equal(t, 0, bearer.doCalls)
}

func TestSessionPolicyAcquiresSessionPerRequest(t *testing.T) {
	// the cache owns caching, so the policy asks for a session on every eligible request
	cache := newFakeSessionCache()
	transport := &recordingTransport{}

	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, &mockBearerPolicy{}, false), transport)

	for i := 0; i < 3; i++ {
		resp, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, testBlobURL))
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
	}

	require.Equal(t, 3, cache.getCalls)
	require.Equal(t, 3, transport.calls)
}

func TestSessionPolicyRefusesHTTPUnlessAllowed(t *testing.T) {
	const httpBlobURL = "http://testaccount.blob.core.windows.net/container/blob"
	// an eligible Get Blob and an ineligible Put Blob are both refused
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		cache := newFakeSessionCache()
		bearer := &mockBearerPolicy{}
		transport := &recordingTransport{}
		pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, bearer, false), transport)

		_, err := pl.Do(newTestPolicyRequest(t, method, httpBlobURL))
		require.ErrorContains(t, err, "non-TLS")
		require.Zero(t, cache.getCalls, "no session is acquired")
		require.Zero(t, bearer.doCalls)
		require.Zero(t, transport.calls, "nothing is sent")
	}

	cache := newFakeSessionCache()
	transport := &recordingTransport{}
	pl := newTestPipeline(NewSessionPolicy(testAccountName, cache, &mockBearerPolicy{}, true), transport)
	_, err := pl.Do(newTestPolicyRequest(t, http.MethodGet, httpBlobURL))
	require.NoError(t, err)
	require.Equal(t, 1, cache.getCalls)
	require.True(t, strings.HasPrefix(transport.lastRequest.Header.Get(shared.HeaderAuthorization), "Session "))
}
