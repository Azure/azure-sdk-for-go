// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package exported

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/internal/generated"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/internal/shared"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/internal/autorefresh"
)

// ResolveSessionEnabled resolves SessionOptions.Enabled. Nil leaves the decision to the client
// library, which may change it in a future release; currently it resolves to disabled.
func ResolveSessionEnabled(enabled *bool) bool {
	if enabled == nil {
		return false
	}
	return *enabled
}

// SessionOptions configures session authentication. Sessions apply only to clients
// authenticated with an azcore.TokenCredential; clients using a shared key, a SAS or no
// credential ignore these options.
type SessionOptions struct {
	// Enabled specifies whether eligible requests are authenticated with a session, created and
	// cached per container. When false, every request is authenticated with a bearer token. When
	// true, the storage account name is required: if it can be determined from neither AccountName
	// nor the client's URL, client construction fails. The default, nil, leaves the decision to the
	// client library, which may change it in a future release; currently it resolves to disabled.
	Enabled *bool

	// AccountName is the storage account name used to sign requests with the session key. When
	// empty, it is derived from the client's URL. Set it when the URL is a custom domain from
	// which the account name can't be derived.
	// When the account name can be determined from neither this field nor the URL, client
	// construction fails if Enabled is true; otherwise the client authenticates every
	// request with a bearer token.
	AccountName string
}

// SessionContext describes the resource a session is requested for. A SessionCache selects,
// acquires and invalidates sessions from it, independently of the HTTP request being
// authenticated.
type SessionContext struct {
	// URL is the URL of the resource to authenticate, addressed to the storage account. Its
	// container selects the session.
	URL *url.URL
}

// SessionCache acquires, caches, refreshes and invalidates the sessions used to authenticate
// eligible requests. It doesn't decide which requests are eligible: that is the session policy's
// job, and the cache must only be asked for sessions for eligible requests. Each token credential
// client with sessions enabled creates one, shared with the clients derived from it (for example
// the container and blob clients created from a service client).
type SessionCache interface {
	// getSession returns the cached session for the resource described by sc, acquiring one if
	// needed. ctx bounds the wait for a new session; its values are not passed to the acquisition.
	// The outcomes are:
	//   - a non-nil session and a nil error: sign the request with the session;
	//   - a nil session and a nil error: sessions are unavailable, use the bearer token;
	//   - a non-nil error: the session couldn't be acquired, and the request fails with the error.
	getSession(ctx context.Context, sc SessionContext) (*sessionCredential, error)

	// invalidateSession discards the cached session for the resource described by sc, but only
	// when it is still used. The next eligible request acquires a new session.
	invalidateSession(sc SessionContext, used sessionCredential)
}

// sessionCredential is a session returned by Create Session, or, inside the cache, a marker that
// sessions are unavailable and requests should fall back to bearer token authentication.
type sessionCredential struct {
	token string
	key   string
	// fallback marks a cached "sessions are unavailable" decision. It is cached like a session
	// so that the service isn't asked again until it expires. It never leaves the cache:
	// getSession reports it as a nil session.
	fallback bool
}

const (
	// sessionRefreshBuffer is how long before a session expires that a background refresh starts.
	sessionRefreshBuffer = 30 * time.Second

	// sessionBackgroundAcquireTimeout bounds a background session refresh.
	sessionBackgroundAcquireTimeout = 30 * time.Second

	// sessionFallbackCooldown is how long a fallback-to-bearer decision is cached after Create
	// Session fails with a 5xx, a 403, or a 400 FeatureNotEnabled.
	sessionFallbackCooldown = 5 * time.Minute

	featureNotEnabled = "FeatureNotEnabled"
)

// TokenCredentialSessionCache is a SessionCache that creates sessions with an
// azcore.TokenCredential and caches one per container. It applies only to clients authenticated
// with a token credential.
//
// Use NewTokenCredentialSessionCacheFromClient to create one. The zero value is not usable.
type TokenCredentialSessionCache struct {
	client *generated.ServiceClient
	now    func() time.Time

	// caches maps a container name to the cache holding its session. Entries are never removed,
	// so a TokenCredentialSessionCache retains one entry per distinct container it has been used
	// with.
	caches sync.Map // map[string]*autorefresh.Cache[sessionCredential]
}

// NewTokenCredentialSessionCacheFromClient returns a TokenCredentialSessionCache that creates
// sessions through client, which must target a blob service endpoint and must not itself use
// sessions. It is the constructor the clients use once they have built a session-free pipeline.
func NewTokenCredentialSessionCacheFromClient(client *generated.ServiceClient) *TokenCredentialSessionCache {
	return &TokenCredentialSessionCache{client: client, now: time.Now}
}

// getSession returns the session for sc's container. A cached fallback decision, made when
// Create Session failed in a way that means sessions are unavailable, is returned as a nil
// session so that the caller uses the bearer token. A URL without a container is an error: the
// session policy only asks for sessions for requests addressed to a blob.
func (c *TokenCredentialSessionCache) getSession(ctx context.Context, sc SessionContext) (*sessionCredential, error) {
	container, err := sessionContainer(sc)
	if err != nil {
		return nil, err
	}
	session, err := c.cacheFor(container).Get(acquireContext(ctx))
	if err != nil {
		return nil, err
	}
	if session.fallback {
		return nil, nil
	}
	return &session, nil
}

// acquireContext returns the context a session is acquired with. It keeps ctx's deadline and
// cancellation, so a caller waiting for a new session can still give up, but none of ctx's values,
// which belong to the request being authenticated: a response capture target, such as azcore's
// runtime.WithCaptureResponse or Data Lake's, would otherwise receive the Create Session response,
// concurrently with the request's own when the session is refreshed in the background; and the
// request's layout endpoint would route Create Session away from the account endpoint.
func acquireContext(ctx context.Context) context.Context {
	return withoutValues{ctx}
}

// withoutValues is a context that hides its parent's values.
type withoutValues struct{ context.Context }

func (withoutValues) Value(any) any { return nil }

// invalidateSession discards sc's container session if it is still used. It never creates a
// cache, so invalidating a container that has no session is a no-op.
func (c *TokenCredentialSessionCache) invalidateSession(sc SessionContext, used sessionCredential) {
	container, err := sessionContainer(sc)
	if err != nil {
		return
	}
	cache, ok := c.caches.Load(cacheKey(container))
	if !ok {
		return
	}
	cache.(*autorefresh.Cache[sessionCredential]).InvalidateIf(func(current sessionCredential) bool {
		return current.token == used.token
	})
}

// sessionContainer returns the container that scopes sc's session.
func sessionContainer(sc SessionContext) (string, error) {
	if sc.URL == nil {
		return "", errors.New("a URL is required to determine the session container")
	}
	container, _, err := shared.GetContainerAndBlobName(sc.URL)
	return container, err
}

// cacheKey returns the key of container's cache: container names are case-insensitive to the
// service.
func cacheKey(container string) string {
	return strings.ToLower(container)
}

// cacheFor returns the session cache for container, creating it on first use.
func (c *TokenCredentialSessionCache) cacheFor(container string) *autorefresh.Cache[sessionCredential] {
	key := cacheKey(container)
	if cache, ok := c.caches.Load(key); ok {
		return cache.(*autorefresh.Cache[sessionCredential])
	}
	// Creating a cache has no side effects, so losing the race to store one only discards an
	// unused cache; it never causes an extra Create Session.
	cache := autorefresh.New(c.acquireFunc(container), &autorefresh.Options{
		BackgroundAcquireTimeout: sessionBackgroundAcquireTimeout,
		Now:                      c.now,
	})
	actual, _ := c.caches.LoadOrStore(key, cache)
	return actual.(*autorefresh.Cache[sessionCredential])
}

// acquireFunc returns the function that creates a session for container. A Create Session
// failure that indicates sessions are unavailable (any 5xx, a 403, or a 400 with error code
// FeatureNotEnabled) becomes a fallback marker cached for five minutes, during which this
// container's requests use bearer tokens without contacting the service again. Other failures
// are returned to the caller.
func (c *TokenCredentialSessionCache) acquireFunc(container string) autorefresh.AcquireFunc[sessionCredential] {
	containerClient := generated.NewContainerClient(runtime.JoinPaths(c.client.Endpoint(), container), c.client.InternalClient())
	return func(ctx context.Context) (autorefresh.Entry[sessionCredential], error) {
		resp, err := containerClient.CreateSession(ctx, generated.CreateSessionConfiguration{AuthenticationType: to.Ptr(generated.AuthenticationTypeHmac)}, nil)
		if err != nil {
			if isSessionFallbackError(err) {
				expires := c.now().Add(sessionFallbackCooldown)
				// no refresh before expiry: the decision holds for the whole cooldown
				return autorefresh.Entry[sessionCredential]{Value: sessionCredential{fallback: true}, ExpiresOn: expires, RefreshOn: expires}, nil
			}
			return autorefresh.Entry[sessionCredential]{}, err
		}
		if resp.Expiration == nil || resp.Credentials == nil || resp.Credentials.SessionToken == nil || resp.Credentials.SessionKey == nil {
			return autorefresh.Entry[sessionCredential]{}, errors.New("the Create Session response is missing the session credentials or their expiration")
		}
		return autorefresh.Entry[sessionCredential]{
			Value:     sessionCredential{token: *resp.Credentials.SessionToken, key: *resp.Credentials.SessionKey},
			ExpiresOn: *resp.Expiration,
			RefreshOn: resp.Expiration.Add(-sessionRefreshBuffer),
		}, nil
	}
}

// isSessionFallbackError reports whether a Create Session failure means sessions are
// unavailable rather than that the request was wrong.
func isSessionFallbackError(err error) bool {
	var respErr *azcore.ResponseError
	if !errors.As(err, &respErr) {
		return false
	}
	return respErr.StatusCode >= http.StatusInternalServerError ||
		respErr.StatusCode == http.StatusForbidden ||
		(respErr.StatusCode == http.StatusBadRequest && strings.EqualFold(respErr.ErrorCode, featureNotEnabled))
}
