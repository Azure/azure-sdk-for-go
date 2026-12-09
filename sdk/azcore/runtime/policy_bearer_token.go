// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package runtime

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/internal/exported"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/internal/log"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/internal/shared"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
	internalexported "github.com/Azure/azure-sdk-for-go/sdk/internal/exported"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/temporal"
)

// BearerTokenPolicy authorizes requests with bearer or certificate-bound tokens acquired from a TokenCredential.
// It handles [Continuous Access Evaluation] (CAE) challenges. Clients needing to handle
// additional authentication challenges, or needing more control over authorization, should
// provide a [policy.AuthorizationHandler] in [policy.BearerTokenOptions].
//
// [Continuous Access Evaluation]: https://learn.microsoft.com/entra/identity/conditional-access/concept-continuous-access-evaluation
type BearerTokenPolicy struct {
	// mainResource caches tokens acquired without requesting PoP.
	mainResource tokenCache
	// mtlsResource caches the token acquired for requests whose TokenRequestOptions set EnableMTLSPoP.
	// The token may be bound or, when the credential can't bind, bearer. It's kept separate from
	// mainResource so a request that didn't set EnableMTLSPoP never reuses a token from a PoP request.
	mtlsResource tokenCache
	// unbindableLogged is set after the policy logs that it won't request PoP because the transport can't bind
	unbindableLogged atomic.Bool
	// the following fields are read-only
	authzHandler policy.AuthorizationHandler
	cred         exported.TokenCredential
	scopes       []string
	allowHTTP    bool
}

type acquiringResourceState struct {
	req *policy.Request
	p   *BearerTokenPolicy
	tro policy.TokenRequestOptions
}

// Each successful acquisition, including an eager refresh in the same temporal.Resource,
// has a distinct identity. A 401 rejects the generation sent, not whichever token is current.
type cachedToken struct {
	exported.AccessToken
	options policy.TokenRequestOptions
}

type tokenResource = temporal.Resource[*cachedToken, acquiringResourceState]

type tokenCache struct {
	mu         sync.Mutex
	current    *tokenResource
	options    policy.TokenRequestOptions // ordinary requests eligible to use current
	generation *cachedToken
	flights    []*tokenChallenge // only while the credential is acquiring a challenged token
}

type tokenChallenge struct {
	rejected *cachedToken
	options  policy.TokenRequestOptions
	done     chan struct{}
	token    *cachedToken
	err      error
	canceled bool
}

func cloneTokenOptions(opts policy.TokenRequestOptions) policy.TokenRequestOptions {
	opts.Scopes = slices.Clone(opts.Scopes)
	return opts
}

func sameTokenRequest(a, b policy.TokenRequestOptions) bool {
	return a.Claims == b.Claims && sameTokenAudience(a, b)
}

func sameTokenAudience(a, b policy.TokenRequestOptions) bool {
	return a.TenantID == b.TenantID && a.EnableCAE == b.EnableCAE &&
		a.EnableMTLSPoP == b.EnableMTLSPoP && slices.Equal(a.Scopes, b.Scopes)
}

func (c *tokenCache) newResource() *tokenResource {
	var r *tokenResource
	r = temporal.NewResourceWithOptions(func(as acquiringResourceState) (*cachedToken, time.Time, error) {
		tk, exp, err := acquire(as)
		if err != nil {
			return nil, exp, err
		}
		gen := &cachedToken{tk, cloneTokenOptions(as.tro)}
		c.mu.Lock()
		if c.current == r {
			c.generation = gen
		}
		c.mu.Unlock()
		return gen, exp, nil
	}, temporal.ResourceOptions[*cachedToken, acquiringResourceState]{
		ShouldRefresh: func(tk *cachedToken, as acquiringResourceState) bool {
			return tk != nil && shouldRefresh(tk.AccessToken, as)
		},
	})
	return r
}

func (c *tokenCache) reject(tk *cachedToken) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if tk == c.generation {
		c.current.Expire()
	}
}

func (c *tokenCache) get(as acquiringResourceState, challenge *authorizationChallenge) (*cachedToken, error) {
	c.mu.Lock()
	match := c.current != nil && sameTokenRequest(c.options, as.tro)
	if challenge != nil && (as.tro.Claims != "" || challenge.rejected == nil || !match) {
		c.mu.Unlock()
		return c.getChallenged(as, challenge.rejected)
	}
	if !match {
		c.current, c.options, c.generation = c.newResource(), cloneTokenOptions(as.tro), nil
	}
	r := c.current
	c.mu.Unlock()
	return r.Get(as)
}

// Keep the challenge resource private until it succeeds. Ordinary requests can refresh the
// rejected token independently; a late challenge must not overwrite that newer generation.
func (c *tokenCache) getChallenged(as acquiringResourceState, rejected *cachedToken) (*cachedToken, error) {
	ctx := as.req.Raw().Context()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c.mu.Lock()
		i := slices.IndexFunc(c.flights, func(f *tokenChallenge) bool {
			return rejected != nil && f.rejected == rejected && sameTokenRequest(f.options, as.tro)
		})
		if i >= 0 {
			f := c.flights[i]
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-f.done:
				if f.canceled {
					continue // the acquirer's context ended, not necessarily ours
				}
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return f.token, f.err
			}
		}
		f := &tokenChallenge{rejected: rejected, options: cloneTokenOptions(as.tro), done: make(chan struct{})}
		c.flights = append(c.flights, f)
		c.mu.Unlock()

		r := c.newResource()
		f.token, f.err = r.Get(as)
		f.canceled = f.err != nil && ctx.Err() != nil

		c.mu.Lock()
		if f.err == nil && (c.current == nil || (rejected != nil && c.generation == rejected)) {
			c.current, c.options, c.generation = r, f.options, f.token
			c.options.Claims = "" // subsequent ordinary requests may use the claims-authorized token
		}
		i = slices.Index(c.flights, f)
		c.flights = slices.Delete(c.flights, i, i+1)
		if len(c.flights) == 0 {
			c.flights = nil
		}
		close(f.done)
		c.mu.Unlock()
		return f.token, f.err
	}
}

// requestAuthorization identifies the token actually sent, including for bearer responses
// to PoP requests and bound responses to ordinary requests.
type requestAuthorization struct {
	policy *BearerTokenPolicy
	cache  *tokenCache
	token  *cachedToken
	header string
	retry  bool
}

type authorizationChallenge struct {
	rejected     *cachedToken // nil when an anonymous request elicited the challenge
	bindingRetry *cachedToken // binding rejected on the previous try, if any
}

// acquire acquires or updates a token. Each temporal resource serializes its own acquisitions.
func acquire(state acquiringResourceState) (newResource exported.AccessToken, newExpiration time.Time, err error) {
	tk, err := state.p.cred.GetToken(&shared.ContextWithDeniedValues{Context: state.req.Raw().Context()}, state.tro)
	if err != nil {
		return exported.AccessToken{}, time.Time{}, err
	}
	expiration := tk.ExpiresOn
	if notAfter, ok := bindingCertificateNotAfter(tk.BindingCertificate); ok {
		if notAfter.Before(expiration) {
			expiration = notAfter
		}
		// Refresh before the certificate expires, as for the token. tk is this policy's copy, so the
		// certificate's deadline is folded into its RefreshOn once here rather than parsed per request.
		certRefresh := notAfter.Add(-5 * time.Minute)
		tokenRefresh := tk.RefreshOn
		if tokenRefresh.IsZero() {
			tokenRefresh = tk.ExpiresOn.Add(-5 * time.Minute)
		}
		if certRefresh.Before(tokenRefresh) {
			tk.RefreshOn = certRefresh
		}
	}
	return tk, expiration, nil
}

// bindingCertificateNotAfter returns the expiry of cert's leaf. Leaf is optional, so when it's nil the
// leaf DER is parsed without modifying the caller's certificate. An unparseable leaf reports false;
// the handshake then fails on its own.
func bindingCertificateNotAfter(cert *tls.Certificate) (time.Time, bool) {
	if cert == nil {
		return time.Time{}, false
	}
	if cert.Leaf != nil {
		return cert.Leaf.NotAfter, true
	}
	if len(cert.Certificate) == 0 {
		return time.Time{}, false
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return time.Time{}, false
	}
	return leaf.NotAfter, true
}

// shouldRefresh determines whether the token should be refreshed. It's a variable so tests can replace it.
var shouldRefresh = func(tk exported.AccessToken, _ acquiringResourceState) bool {
	if tk.RefreshOn.IsZero() {
		return tk.ExpiresOn.Add(-5 * time.Minute).Before(time.Now())
	}
	// no offset in this case because the authority suggested a refresh window--between RefreshOn and ExpiresOn
	return tk.RefreshOn.Before(time.Now())
}

// NewBearerTokenPolicy creates a policy object that authorizes requests with bearer or certificate-bound tokens.
// cred: an azcore.TokenCredential implementation such as a credential object from azidentity
// scopes: the list of permission scopes required for the token.
// opts: optional settings. Pass nil to accept default values; this is the same as passing a zero-value options.
// PoP-aware services signal support with TokenRequestOptions.EnableMTLSPoP in their AuthorizationHandler.
// The policy clears that option, requesting a bearer token, unless the request is HTTPS and the pipeline's
// transport can present a binding certificate. Use the default SDK transport or an *http.Client with
// [NewTokenBindingTransport] for binding support.
// Authorization and transport selection follow the returned token's BindingCertificate, not the request flag.
func NewBearerTokenPolicy(cred exported.TokenCredential, scopes []string, opts *policy.BearerTokenOptions) *BearerTokenPolicy {
	if opts == nil {
		opts = &policy.BearerTokenOptions{}
	}
	ah := opts.AuthorizationHandler
	if ah.OnRequest == nil {
		// Set a default OnRequest that simply requests a token with the given scopes. OnChallenge
		// doesn't get a default so the policy can use a nil check to determine whether the caller
		// provided an implementation.
		ah.OnRequest = func(_ *policy.Request, authNZ func(policy.TokenRequestOptions) error) error {
			// authNZ sets EnableCAE: true in all cases, no need to duplicate that here
			return authNZ(policy.TokenRequestOptions{Scopes: scopes})
		}
	}
	return &BearerTokenPolicy{
		authzHandler: ah,
		cred:         cred,
		scopes:       scopes,
		allowHTTP:    opts.InsecureAllowCredentialWithHTTP,
	}
}

// authenticateAndAuthorize returns a function which authorizes req with a token from the policy's credential
func (b *BearerTokenPolicy) authenticateAndAuthorize(req *policy.Request, claims string, challenge *authorizationChallenge) func(policy.TokenRequestOptions) error {
	return func(tro policy.TokenRequestOptions) error {
		retry := challenge != nil && challenge.bindingRetry != nil
		tro.EnableCAE = true
		if tro.EnableMTLSPoP && !exported.CanBind(req) {
			if retry {
				return errorinfo.NonRetriableError(errors.New("cannot retry a rejected mTLS PoP binding on a request that can't present a binding certificate"))
			}
			// the request can't present a binding certificate, so a bound token would only fail in transport
			tro.EnableMTLSPoP = false
			// log once per policy; the credential can't explain this because it doesn't see the PoP request
			if log.Should(log.EventRequest) && b.unbindableLogged.CompareAndSwap(false, true) {
				log.Write(log.EventRequest, "BearerTokenPolicy won't request an mTLS PoP token because the request can't present a binding certificate. "+
					"PoP requires HTTPS and a binding-capable route using the default SDK transport or runtime.NewTokenBindingTransport")
			}
		}
		if claims != "" {
			tro.Claims = claims
		} else if retry && tro.Claims == "" {
			// A binding rejection doesn't remove the service's claims requirement. Reapply it
			// only for a retry of the same authorization, never for a different tenant or scope.
			if opts := challenge.bindingRetry.options; sameTokenAudience(opts, tro) {
				tro.Claims = opts.Claims
			}
		}
		cache := &b.mainResource
		if tro.EnableMTLSPoP {
			cache = &b.mtlsResource
		}
		as := acquiringResourceState{p: b, req: req, tro: tro}
		tk, err := cache.get(as, challenge)
		if err != nil {
			// consider this error non-retriable because if it could be resolved by
			// retrying authentication, the credential would have done so already
			return errorinfo.NonRetriableError(err)
		}
		// always set, even when nil: operation values persist across re-authorizations and retries,
		// so a bearer token must clear a certificate recorded by an earlier bound authorization
		req.SetOperationValue(exported.MTLSRequest{Certificate: tk.BindingCertificate})
		prefix := shared.BearerTokenPrefix
		if tk.BindingCertificate != nil {
			prefix = "mtls_pop "
		}
		header := prefix + tk.Token
		req.Raw().Header.Set(shared.HeaderAuthorization, header)
		req.SetOperationValue(&requestAuthorization{policy: b, cache: cache, token: tk, header: header})
		return nil
	}
}

// OnRequest may intentionally leave the request anonymous. Retry clones headers but shares operation
// values; a CAE resend shares both. Remove only this policy's previous bound authorization, not a
// caller's Authorization header, other policies' values, or transport's pending MTLSReconnect.
// Return the rejected authorization when retrying a binding.
func (b *BearerTokenPolicy) clearBoundAuthorization(req *policy.Request) *authorizationChallenge {
	var prior *requestAuthorization
	owned := req.OperationValue(&prior) && prior != nil && prior.policy == b
	var mtls exported.MTLSRequest
	if req.OperationValue(&mtls) && mtls.Certificate != nil {
		header := req.Raw().Header.Get(shared.HeaderAuthorization)
		switch {
		case header == "":
			// Even if a different policy authorized the previous try, there is no token to bind.
			req.SetOperationValue(exported.MTLSRequest{})
		case owned && mtls.Certificate == prior.token.BindingCertificate:
			if header == prior.header {
				req.Raw().Header.Del(shared.HeaderAuthorization)
				req.SetOperationValue(exported.MTLSRequest{})
			} else if scheme, _, _ := strings.Cut(header, " "); !strings.EqualFold(scheme, "mtls_pop") {
				req.SetOperationValue(exported.MTLSRequest{})
			}
		}
	}
	if owned {
		req.SetOperationValue((*requestAuthorization)(nil))
		if prior.retry {
			return &authorizationChallenge{rejected: prior.token, bindingRetry: prior.token}
		}
	}
	return nil
}

// Do authorizes a request with a bearer token
func (b *BearerTokenPolicy) Do(req *policy.Request) (*http.Response, error) {
	// skip adding the authorization header if no TokenCredential was provided.
	// this prevents a panic that might be hard to diagnose and allows testing
	// against http endpoints that don't require authentication.
	if b.cred == nil {
		return req.Next()
	}

	if err := checkHTTPSForAuth(req, b.allowHTTP); err != nil {
		return nil, err
	}

	challenge := b.clearBoundAuthorization(req)
	err := b.authzHandler.OnRequest(req, b.authenticateAndAuthorize(req, "", challenge))
	if err != nil {
		return nil, errorinfo.NonRetriableError(err)
	}

	// Allow at most one service challenge followed by one CAE challenge per try. Classify every
	// 401, including the terminal response, before deciding whether to handle another challenge.
	var handledService, handledCAE bool
	res, err := req.Next()
	if err != nil {
		return nil, err
	}
	for res.StatusCode == http.StatusUnauthorized {
		var sent *requestAuthorization
		if req.OperationValue(&sent) && sent != nil && sent.policy != b {
			sent = nil
		}
		var classify internalexported.ResponseClassifier
		if req.OperationValue(&classify) && classify != nil {
			retry, err := classify(res)
			if err != nil {
				Drain(res)
				return nil, err
			}
			if retry {
				// The service rejected the token's binding. Before the retry policy resends the request,
				// expire the PoP token and close the certificate's idle connections, so the retry gets
				// the credential's current token and a new handshake rather than repeating this request.
				var mtls exported.MTLSRequest
				if sent != nil && req.OperationValue(&mtls) && mtls.Certificate != nil && mtls.Certificate == sent.token.BindingCertificate {
					sent.cache.reject(sent.token)
					req.SetOperationValue(exported.MTLSReconnect(mtls))
					sent.retry = true
				}
				return res, nil
			}
		}
		if handledCAE {
			return res, nil
		}
		if challenge == nil {
			challenge = &authorizationChallenge{}
		}
		challenge.rejected = nil
		if sent != nil {
			challenge.rejected = sent.token
			sent.cache.reject(sent.token)
		}
		if res.Header.Get(shared.HeaderWWWAuthenticate) == "" {
			return res, nil
		}
		caeChallenge, err := parseCAEChallenge(res)
		if err != nil {
			return res, err
		}
		switch {
		case caeChallenge != nil:
			handledCAE = true
			b.clearBoundAuthorization(req)
			err = b.authzHandler.OnRequest(req, b.authenticateAndAuthorize(req, caeChallenge.params["claims"], challenge))
		case b.authzHandler.OnChallenge != nil && !handledService:
			handledService = true
			err = b.authzHandler.OnChallenge(req, res, b.authenticateAndAuthorize(req, "", challenge))
		default:
			return res, nil
		}
		if err != nil {
			return res, errorinfo.NonRetriableError(err)
		}
		if err = req.RewindBody(); err != nil {
			return res, err
		}
		if res, err = req.Next(); err != nil {
			return res, err
		}
	}
	return res, nil
}

func checkHTTPSForAuth(req *policy.Request, allowHTTP bool) error {
	if strings.ToLower(req.Raw().URL.Scheme) != "https" && !allowHTTP {
		return errorinfo.NonRetriableError(errors.New("authorized requests are not permitted for non-TLS protected (https) endpoints"))
	}
	return nil
}

// parseCAEChallenge returns a *authChallenge representing Response's CAE challenge (nil when Response has none).
// If Response includes a CAE challenge having invalid claims, it returns a NonRetriableError.
func parseCAEChallenge(res *http.Response) (*authChallenge, error) {
	var (
		caeChallenge *authChallenge
		err          error
	)
	for _, c := range parseChallenges(res) {
		if c.scheme == "Bearer" {
			if claims := c.params["claims"]; claims != "" && c.params["error"] == "insufficient_claims" {
				if b, de := base64.StdEncoding.DecodeString(claims); de == nil {
					c.params["claims"] = string(b)
					caeChallenge = &c
				} else {
					// don't include the decoding error because it's something
					// unhelpful like "illegal base64 data at input byte 42"
					err = errorinfo.NonRetriableError(errors.New("authentication challenge contains invalid claims: " + claims))
				}
				break
			}
		}
	}
	return caeChallenge, err
}

var (
	challenge, challengeParams *regexp.Regexp
	once                       = &sync.Once{}
)

type authChallenge struct {
	scheme string
	params map[string]string
}

// parseChallenges assumes authentication challenges have quoted parameter values
func parseChallenges(res *http.Response) []authChallenge {
	once.Do(func() {
		// matches challenges having quoted parameters, capturing scheme and parameters
		challenge = regexp.MustCompile(`(?:(\w+) ((?:\w+="[^"]*",?\s*)+))`)
		// captures parameter names and values in a match of the above expression
		challengeParams = regexp.MustCompile(`(\w+)="([^"]*)"`)
	})
	parsed := []authChallenge{}
	// WWW-Authenticate can have multiple values, each containing multiple challenges
	for _, h := range res.Header.Values(shared.HeaderWWWAuthenticate) {
		for _, sm := range challenge.FindAllStringSubmatch(h, -1) {
			// sm is [challenge, scheme, params] (see regexp documentation on submatches)
			c := authChallenge{
				params: make(map[string]string),
				scheme: sm[1],
			}
			for _, sm := range challengeParams.FindAllStringSubmatch(sm[2], -1) {
				// sm is [key="value", key, value] (see regexp documentation on submatches)
				c.params[sm[1]] = sm[2]
			}
			parsed = append(parsed, c)
		}
	}
	return parsed
}
