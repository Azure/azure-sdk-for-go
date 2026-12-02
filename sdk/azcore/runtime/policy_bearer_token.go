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
	// mainResource is the resource to be retreived using the tenant specified in the credential
	mainResource *temporal.Resource[exported.AccessToken, acquiringResourceState]
	// mtlsResource caches the token acquired for requests whose TokenRequestOptions set EnableMTLSPoP.
	// The token may be bound or, when the credential can't bind, bearer. It's kept separate from
	// mainResource so a request that didn't set EnableMTLSPoP never receives a cached bound token.
	mtlsResource *temporal.Resource[exported.AccessToken, acquiringResourceState]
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

// acquire acquires or updates the resource; only one
// thread/goroutine at a time ever calls this function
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
// transport can present a binding certificate. That requires an *http.Client whose Transport is nil or an
// *http.Transport that permits TLS 1.2 and has no custom TLS dialing.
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
	mr := temporal.NewResourceWithOptions(acquire, temporal.ResourceOptions[exported.AccessToken, acquiringResourceState]{
		ShouldRefresh: shouldRefresh,
	})
	return &BearerTokenPolicy{
		authzHandler: ah,
		cred:         cred,
		scopes:       scopes,
		mainResource: mr,
		mtlsResource: temporal.NewResourceWithOptions(acquire, temporal.ResourceOptions[exported.AccessToken, acquiringResourceState]{
			ShouldRefresh: shouldRefresh,
		}),
		allowHTTP: opts.InsecureAllowCredentialWithHTTP,
	}
}

// authenticateAndAuthorize returns a function which authorizes req with a token from the policy's credential
func (b *BearerTokenPolicy) authenticateAndAuthorize(req *policy.Request) func(policy.TokenRequestOptions) error {
	return func(tro policy.TokenRequestOptions) error {
		tro.EnableCAE = true
		if tro.EnableMTLSPoP && !exported.CanBind(req) {
			// the request can't present a binding certificate, so a bound token would only fail in transport
			tro.EnableMTLSPoP = false
			// log once per policy; the credential can't explain this because it doesn't see the PoP request
			if log.Should(log.EventRequest) && b.unbindableLogged.CompareAndSwap(false, true) {
				log.Write(log.EventRequest, "BearerTokenPolicy won't request an mTLS PoP token because the request can't present a binding certificate. "+
					"PoP requires an HTTPS request, and ClientOptions.Transport must be nil or an *http.Client whose Transport is nil "+
					"or an *http.Transport that permits TLS 1.2 without custom TLS dialing")
			}
		}
		as := acquiringResourceState{p: b, req: req, tro: tro}
		resource := b.mainResource
		if tro.EnableMTLSPoP {
			resource = b.mtlsResource
		}
		tk, err := resource.Get(as)
		if err != nil {
			// consider this error non-retriable because if it could be resolved by
			// retrying authentication, the credential would have done so already
			return errorinfo.NonRetriableError(err)
		}
		// always set, even when nil: operation values persist across re-authorizations and retries,
		// so a bearer token must clear a certificate recorded by an earlier bound authorization
		req.SetOperationValue(exported.MTLSRequest{Certificate: tk.BindingCertificate})
		if tk.BindingCertificate != nil {
			req.Raw().Header.Set(shared.HeaderAuthorization, "mtls_pop "+tk.Token)
		} else {
			req.Raw().Header.Set(shared.HeaderAuthorization, shared.BearerTokenPrefix+tk.Token)
		}
		return nil
	}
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

	err := b.authzHandler.OnRequest(req, b.authenticateAndAuthorize(req))
	if err != nil {
		return nil, errorinfo.NonRetriableError(err)
	}

	res, err := req.Next()
	if err != nil {
		return nil, err
	}

	res, err = b.handleChallenge(req, res, false)
	return res, err
}

// handleChallenge handles authentication challenges either directly (for CAE challenges) or by calling
// the AuthorizationHandler. It's a no-op when the response doesn't include an authentication challenge.
// It will recurse at most once, to handle a CAE challenge following a non-CAE challenge handled by the
// AuthorizationHandler.
func (b *BearerTokenPolicy) handleChallenge(req *policy.Request, res *http.Response, recursed bool) (*http.Response, error) {
	var err error
	if res.StatusCode == http.StatusUnauthorized {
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
				b.mtlsResource.Expire()
				var mtls exported.MTLSRequest
				if req.OperationValue(&mtls) && mtls.Certificate != nil {
					req.SetOperationValue(exported.MTLSReconnect{Certificate: mtls.Certificate})
				}
				return res, nil
			}
		}
		b.mainResource.Expire()
		b.mtlsResource.Expire()
		if res.Header.Get(shared.HeaderWWWAuthenticate) != "" {
			caeChallenge, parseErr := parseCAEChallenge(res)
			if parseErr != nil {
				return res, parseErr
			}
			switch {
			case caeChallenge != nil:
				authNZ := func(tro policy.TokenRequestOptions) error {
					// Take the TokenRequestOptions provided by OnRequest and add the challenge claims. The value
					// will be empty at time of writing because CAE is the only feature involving claims. If in
					// the future some client needs to specify unrelated claims, this function may need to merge
					// them with the challenge claims.
					tro.Claims = caeChallenge.params["claims"]
					return b.authenticateAndAuthorize(req)(tro)
				}
				if err = b.authzHandler.OnRequest(req, authNZ); err == nil {
					if err = req.RewindBody(); err == nil {
						res, err = req.Next()
					}
				}
			case b.authzHandler.OnChallenge != nil && !recursed:
				if err = b.authzHandler.OnChallenge(req, res, b.authenticateAndAuthorize(req)); err == nil {
					if err = req.RewindBody(); err == nil {
						if res, err = req.Next(); err == nil {
							res, err = b.handleChallenge(req, res, true)
						}
					}
				} else {
					// don't retry challenge handling errors
					err = errorinfo.NonRetriableError(err)
				}
			default:
				// return the response to the pipeline
			}
		}
	}
	return res, err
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
