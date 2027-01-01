// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package internal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/exported"
)

const challengeMatchError = `challenge resource "%s" doesn't match the requested domain. Set DisableChallengeResourceVerification to true in your client options to disable. See https://aka.ms/azsdk/blog/vault-uri for more information`
const tokenBindingValidationFailure = "[MtlsCnfClaimRequestDataValidationFailed]"

// tokenBoundAuthHeader tells Key Vault a request carries a certificate-bound (mtls_pop) token
const tokenBoundAuthHeader = "x-ms-tokenboundauth"

type KeyVaultChallengePolicyOptions struct {
	// DisableChallengeResourceVerification controls whether the policy requires the
	// authentication challenge resource to match the Key Vault or Managed HSM domain
	DisableChallengeResourceVerification bool
}

type keyVaultAuthorizer struct {
	verifyChallengeResource bool
	credential              azcore.TokenCredential
	mu                      sync.RWMutex
	current                 *vaultAuthContext // most recent accepted challenge; protected by mu
}

// Each context owns its token cache. In-flight operations keep their context when another
// operation discovers a new tenant or scope; new operations use the most recent context.
type vaultAuthContext struct {
	owner   *keyVaultAuthorizer
	options policy.TokenRequestOptions
	bearer  *runtime.BearerTokenPolicy
}

// BearerTokenPolicy handles CAE itself. Hand a service challenge back to the Key Vault
// policy so it can select the right token cache before authorizing the resend.
type vaultChallenge struct{ response *http.Response }

func (*vaultChallenge) Error() string { return "Key Vault authentication challenge" }

var errClaimsWithoutScope = errors.New("claims challenge has no resource or scope")

func NewKeyVaultChallengePolicy(cred azcore.TokenCredential, opts *KeyVaultChallengePolicyOptions) policy.Policy {
	if opts == nil {
		opts = &KeyVaultChallengePolicyOptions{}
	}
	kv := keyVaultAuthorizer{
		verifyChallengeResource: !opts.DisableChallengeResourceVerification,
	}
	if cred != nil {
		kv.credential = &tenantTokenBindingCredential{credential: cred}
	}
	kv.contextFor(policy.TokenRequestOptions{})
	return &kv
}

func (k *keyVaultAuthorizer) Do(req *policy.Request) (*http.Response, error) {
	if k.credential == nil {
		return req.Next()
	}
	var auth *vaultAuthContext
	if !req.OperationValue(&auth) || auth.owner != k {
		k.mu.RLock()
		auth = k.current
		k.mu.RUnlock()
		req.SetOperationValue(auth)
	}
	var res *http.Response
	var err error
	var challenge *vaultChallenge
	cold := len(auth.options.Scopes) == 0
	if cold {
		// Elicit the audience before entering BearerTokenPolicy: its CAE handler
		// can only reauthorize a request for which we already know the scope.
		if !strings.EqualFold(req.Raw().URL.Scheme, "https") {
			return nil, errorinfo.NonRetriableError(errors.New("authorized requests are not permitted for non-TLS protected (https) endpoints"))
		}
		probe := req.Clone(req.Raw().Context())
		probe.Raw().Header.Del(tokenBoundAuthHeader)
		if probe.Body() != nil {
			if err := probe.SetBody(nil, ""); err != nil {
				return nil, err
			}
		}
		res, err = probe.Next()
		if err != nil || res.StatusCode != http.StatusUnauthorized || len(res.Header.Values("WWW-Authenticate")) == 0 {
			return res, err
		}
	} else {
		res, err = auth.bearer.Do(req)
		if !errors.As(err, &challenge) {
			return res, err
		}
		res = challenge.response
	}
	auth, err = k.acceptChallenge(req, res)
	if cold && errors.Is(err, errClaimsWithoutScope) {
		return res, nil
	}
	if err != nil {
		return res, errorinfo.NonRetriableError(err)
	}
	if !cold { // Only a warm request can have consumed the original body.
		if err = req.RewindBody(); err != nil {
			return res, err
		}
	}
	runtime.Drain(res)
	req.SetOperationValue(auth)
	res, err = auth.bearer.Do(req)
	if errors.As(err, &challenge) {
		// At most one Key Vault challenge resend per try. Return a second challenge to the caller.
		return challenge.response, nil
	}
	return res, err
}

// NewTokenBindingPolicy returns a policy that enables mTLS proof-of-possession authentication for a
// client's requests. Add it to the client's per-call policies, alongside the per-retry policy returned
// by NewKeyVaultChallengePolicy. It must precede the retry policy, which uses it to retry binding
// validation failures. The challenge policy requests PoP tokens only for requests that passed through
// this policy, so clients built before it existed keep using bearer authentication.
func NewTokenBindingPolicy() policy.Policy {
	return tokenBindingPolicy{}
}

type tokenBindingPolicy struct{}

func (tokenBindingPolicy) Do(req *policy.Request) (*http.Response, error) {
	req.SetOperationValue(exported.ResponseClassifier(classifyTokenBindingFailure))
	return req.Next()
}

// classifyTokenBindingFailure reports whether res is a binding validation failure, which the retry policy
// should retry rather than the bearer policy treating it as an authentication challenge. It reads the
// headers from res.Request, the request actually sent, because it's installed before the per-try
// policies that authorize each request.
func classifyTokenBindingFailure(res *http.Response) (bool, error) {
	if res.StatusCode != http.StatusUnauthorized || res.Request == nil {
		return false, nil
	}
	if _, bound := res.Request.Header[http.CanonicalHeaderKey(tokenBoundAuthHeader)]; !bound {
		return false, nil
	}
	body, err := runtime.Payload(res)
	if err != nil {
		return false, err
	}
	// Decode only error.message; unrelated metadata needn't be representable as Go values.
	var document map[string]json.RawMessage
	if json.Unmarshal(body, &document) != nil {
		return false, nil
	}
	var serviceError map[string]json.RawMessage
	if json.Unmarshal(document["error"], &serviceError) != nil {
		return false, nil
	}
	var message string
	return json.Unmarshal(serviceError["message"], &message) == nil && strings.Contains(message, tokenBindingValidationFailure), nil
}

// authorizeWith sets Key Vault's token-bound header to match the authorization scheme azcore
// chose. Every authorization, including responses to CAE challenges, passes through here.
func authorizeWith(req *policy.Request, authNZ func(policy.TokenRequestOptions) error, tro policy.TokenRequestOptions) error {
	// Signal the same capability on cache lookup and refresh. The credential applies tenant denial
	// memory only on acquisition, so a successful fallback remains in the cache that requested it.
	var classify exported.ResponseClassifier
	tro.EnableMTLSPoP = req.OperationValue(&classify)
	if err := authNZ(tro); err != nil {
		return err
	}
	if strings.HasPrefix(req.Raw().Header.Get("Authorization"), "mtls_pop ") {
		req.Raw().Header.Set(tokenBoundAuthHeader, "true")
	} else {
		// A challenge or CAE response re-authorizes the same request within a try, and the new token
		// may be bearer where the previous one was bound (e.g. after a tenant denies PoP), so remove
		// any header left by an earlier authorization
		req.Raw().Header.Del(tokenBoundAuthHeader)
	}
	return nil
}

func (a *vaultAuthContext) authorize(req *policy.Request, authNZ func(policy.TokenRequestOptions) error) error {
	return authorizeWith(req, authNZ, a.options)
}

// A scoped first-response CAE challenge belongs to this operation, not to
// every subsequent request to the vault. New CAE claims take precedence.
type initialClaimsCredential struct {
	azcore.TokenCredential
	claims string
}

func (c initialClaimsCredential) GetToken(ctx context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
	if tro.Claims == "" {
		tro.Claims = c.claims
	}
	return c.TokenCredential.GetToken(ctx, tro)
}

func (k *keyVaultAuthorizer) acceptChallenge(req *policy.Request, res *http.Response) (*vaultAuthContext, error) {
	tro, err := k.parseTokenRequestOptions(res, req.Raw())
	if err != nil {
		return nil, err
	}
	claims := tro.Claims
	tro.Claims = ""
	auth := k.contextFor(tro)
	if claims != "" {
		// Share the audience, but not a cache whose ordinary acquisitions require
		// these claims. Retries of this operation keep the private context.
		auth = k.newContext(tro, initialClaimsCredential{k.credential, claims})
	}
	return auth, nil
}

// The authority identifies the tenant at /{tenant} or /dstsv2/{tenant}.
func parseTenant(authority string) string {
	u, err := url.Parse(authority)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return ""
	}
	tenant, rest, _ := strings.Cut(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	if strings.EqualFold(tenant, "dstsv2") {
		tenant, _, _ = strings.Cut(rest, "/")
	}
	tenant, err = url.PathUnescape(tenant)
	if err != nil || strings.ContainsAny(tenant, `/\`) {
		return ""
	}
	return tenant
}

// parseChallengeParams reads the first Bearer challenge without treating commas or
// spaces in quoted values as separators. Key Vault also sends whitespace-only
// separators between parameters in older challenges.
func parseChallengeParams(header string) (map[string]string, string, error) {
	const separators = ", \t"
	// Some older clients and fixtures wrap the entire Bearer field in quotes.
	header = strings.TrimSpace(header)
	if len(header) > 8 && header[0] == '"' && header[len(header)-1] == '"' &&
		strings.EqualFold(header[1:7], "Bearer") && (header[7] == ' ' || header[7] == '\t') {
		header = header[1 : len(header)-1]
	}
	params := map[string]string{}
	bearer := true // also accept legacy parameter-only challenges
	for {
		header = strings.TrimLeft(header, separators)
		if header == "" {
			return params, "", nil
		}
		remaining := header
		end := strings.IndexAny(header, "="+separators)
		if end < 0 {
			end = len(header)
		}
		if end == 0 {
			return nil, "", errors.New("invalid WWW-Authenticate parameter name")
		}
		name := header[:end]
		header = strings.TrimLeft(header[end:], " \t")
		if !strings.HasPrefix(header, "=") {
			if bearer && (params["scope"] != "" || params["resource"] != "") {
				return params, remaining, nil
			}
			clear(params)
			bearer = strings.EqualFold(name, "Bearer")
			continue
		}
		header = strings.TrimLeft(header[1:], " \t")
		var value string
		if strings.HasPrefix(header, `"`) {
			// RFC 9110 quoted-pair: a backslash quotes the next byte.
			var b strings.Builder
			i := 1
			for ; i < len(header) && header[i] != '"'; i++ {
				if header[i] == '\\' {
					i++
					if i == len(header) {
						break
					}
				}
				b.WriteByte(header[i])
			}
			if i == len(header) {
				return nil, "", errors.New("unterminated quoted WWW-Authenticate parameter")
			}
			value, header = b.String(), header[i+1:]
			if header != "" && !strings.ContainsRune(separators, rune(header[0])) {
				return nil, "", errors.New("invalid WWW-Authenticate parameter separator")
			}
		} else {
			end = strings.IndexAny(header, separators)
			if end < 0 {
				end = len(header)
			}
			value, header = header[:end], header[end:]
		}
		if bearer {
			params[strings.ToLower(name)] = value
		}
	}
}

// parseTokenRequestOptions parses authentication parameters from Key Vault's challenge.
func (k *keyVaultAuthorizer) parseTokenRequestOptions(resp *http.Response, req *http.Request) (policy.TokenRequestOptions, error) {
	headers := resp.Header.Values("WWW-Authenticate")
	if len(headers) == 0 || (len(headers) == 1 && headers[0] == "") {
		return policy.TokenRequestOptions{}, errors.New("response has no WWW-Authenticate header for challenge authentication")
	}

	// Strip down to auth and resource
	// Format is "Bearer authorization=\"<site>\" resource=\"<site>\"" OR
	// "Bearer authorization=\"<site>\" scope=\"<site>\" resource=\"<resource>\""
	var vals map[string]string
	var scope string
	var absolute bool
	var unscopedClaims bool
	var matchErr error
	// Prefer a vault-matching challenge even for clients that allow other
	// resources. Never take the tenant from one challenge and the scope from another.
fields:
	for _, h := range headers {
		for h != "" {
			params, rest, err := parseChallengeParams(h)
			if err != nil {
				return policy.TokenRequestOptions{}, err
			}
			h = rest
			candidate, ok := params["scope"]
			if !ok {
				candidate = params["resource"]
			}
			if candidate == "" {
				unscopedClaims = unscopedClaims || (params["error"] == "insufficient_claims" && params["claims"] != "")
				continue
			}
			u, err := url.Parse(candidate)
			if err == nil && u.Host != "" && strings.HasSuffix(req.URL.Host, "."+u.Host) {
				scope, vals, matchErr = candidate, params, nil
				break fields
			}
			// A custom gateway's hostname may not match any challenge. In that case
			// prefer the first absolute resource to a gateway scope such as "read".
			// If there is no absolute resource, keep the historical first candidate.
			isAbsolute := err == nil && u.IsAbs() && u.Host != ""
			if vals == nil || (!k.verifyChallengeResource && !absolute && isAbsolute) {
				scope, vals, absolute = candidate, params, isAbsolute
				if err != nil {
					matchErr = fmt.Errorf("invalid challenge resource %q: %v", candidate, err)
				} else {
					matchErr = fmt.Errorf(challengeMatchError, candidate)
				}
			}
		}
	}
	if scope == "" {
		if unscopedClaims {
			return policy.TokenRequestOptions{}, errClaimsWithoutScope
		}
		return policy.TokenRequestOptions{}, errors.New("could not find a valid resource in the WWW-Authenticate header")
	}
	if k.verifyChallengeResource && matchErr != nil {
		return policy.TokenRequestOptions{}, matchErr
	}
	if !strings.HasSuffix(scope, "/.default") {
		scope += "/.default"
	}
	authority, ok := vals["authorization"]
	canonical := ok
	if !ok {
		authority, ok = vals["authorization_uri"]
	}
	tenant := parseTenant(authority)
	// Scope-only challenges keep the existing credential-default tenant behavior.
	if ok && tenant == "" {
		return policy.TokenRequestOptions{}, errors.New("could not find a valid tenant in the WWW-Authenticate authorization URI")
	}
	if !canonical {
		// These authorization endpoints describe the sign-in audience, not the
		// vault's tenant. Keep the tenant selection with the credential.
		switch strings.ToLower(tenant) {
		case "common", "organizations", "consumers":
			tenant = ""
		}
	}
	var claims string
	if vals["error"] == "insufficient_claims" && vals["claims"] != "" {
		decoded, err := base64.StdEncoding.DecodeString(vals["claims"])
		if err != nil {
			return policy.TokenRequestOptions{}, errors.New("authentication challenge contains invalid claims")
		}
		claims = string(decoded)
	}
	return policy.TokenRequestOptions{
		TenantID: tenant,
		Scopes:   []string{scope},
		Claims:   claims,
	}, nil
}

func (k *keyVaultAuthorizer) contextFor(tro policy.TokenRequestOptions) *vaultAuthContext {
	k.mu.Lock()
	defer k.mu.Unlock()
	if a := k.current; a != nil && a.options.TenantID == tro.TenantID && slices.Equal(a.options.Scopes, tro.Scopes) {
		return a
	}
	k.current = k.newContext(tro, k.credential)
	return k.current
}

func (k *keyVaultAuthorizer) newContext(tro policy.TokenRequestOptions, cred azcore.TokenCredential) *vaultAuthContext {
	a := &vaultAuthContext{owner: k, options: tro}
	a.bearer = runtime.NewBearerTokenPolicy(cred, nil, &policy.BearerTokenOptions{
		AuthorizationHandler: policy.AuthorizationHandler{
			OnRequest: a.authorize,
			OnChallenge: func(_ *policy.Request, res *http.Response, _ func(policy.TokenRequestOptions) error) error {
				return &vaultChallenge{res}
			},
		},
	})
	return a
}
