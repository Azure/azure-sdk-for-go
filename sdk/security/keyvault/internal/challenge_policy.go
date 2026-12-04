// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package internal

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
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
	// tro is the policy's authentication parameters. These are discovered from an authentication challenge
	// elicited ahead of the first client request.
	//
	// Protected by troLock.
	tro policy.TokenRequestOptions
	// Lock protecting tro in case there are multiple concurrent initial requests.
	troLock sync.RWMutex

	verifyChallengeResource bool
	credential              *tenantTokenBindingCredential
	bearer                  *runtime.BearerTokenPolicy
}

type reqBody struct {
	body        io.ReadSeekCloser
	contentType string
}

func NewKeyVaultChallengePolicy(cred azcore.TokenCredential, opts *KeyVaultChallengePolicyOptions) policy.Policy {
	if opts == nil {
		opts = &KeyVaultChallengePolicyOptions{}
	}
	kv := keyVaultAuthorizer{
		verifyChallengeResource: !opts.DisableChallengeResourceVerification,
	}
	var wrapped azcore.TokenCredential
	if cred != nil {
		kv.credential = &tenantTokenBindingCredential{credential: cred}
		wrapped = kv.credential
	}
	kv.bearer = runtime.NewBearerTokenPolicy(wrapped, nil, &policy.BearerTokenOptions{
		AuthorizationHandler: policy.AuthorizationHandler{
			OnRequest:   kv.authorize,
			OnChallenge: kv.authorizeOnChallenge,
		},
	})
	return &kv
}

func (k *keyVaultAuthorizer) Do(req *policy.Request) (*http.Response, error) {
	return k.bearer.Do(req)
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
	var document map[string]any
	if json.Unmarshal(body, &document) != nil {
		return false, nil
	}
	serviceError, ok := document["error"].(map[string]any)
	if !ok {
		return false, nil
	}
	message, _ := serviceError["message"].(string)
	return strings.Contains(message, tokenBindingValidationFailure), nil
}

// tokenRequestOptions returns the options for authorizing req. It requests PoP only when the client
// installed the policy returned by NewTokenBindingPolicy, because without it binding validation failures
// can't be retried.
func (k *keyVaultAuthorizer) tokenRequestOptions(req *policy.Request, tro policy.TokenRequestOptions) policy.TokenRequestOptions {
	var classify exported.ResponseClassifier
	tro.EnableMTLSPoP = req.OperationValue(&classify)
	return k.credential.effectiveRequestOptions(tro)
}

// authorizeWith authorizes req, then sets Key Vault's token-bound header to match the authorization
// scheme azcore chose from the returned token. Every authorization, including responses to CAE
// challenges, passes through authorize or authorizeOnChallenge, so the header can't go stale.
func authorizeWith(req *policy.Request, authNZ func(policy.TokenRequestOptions) error, tro policy.TokenRequestOptions) error {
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

func (k *keyVaultAuthorizer) authorize(req *policy.Request, authNZ func(policy.TokenRequestOptions) error) error {
	tro := k.getTokenRequestOptions()
	if len(tro.Scopes) == 0 || tro.TenantID == "" {
		if body := req.Body(); body != nil {
			// We don't know the scope or tenant ID because we haven't seen a challenge yet. We elicit one now by sending
			// the request without authorization, first removing its body, if any. authorizeOnChallenge will reattach the
			// body, authorize the request, and send it again.
			rb := reqBody{body, req.Raw().Header.Get("content-type")}
			req.SetOperationValue(rb)
			if err := req.SetBody(nil, ""); err != nil {
				return err
			}
		}
		// returning nil indicates the bearer token policy should send the request
		return nil
	}
	// else we know the auth parameters and can authorize the request as normal
	return authorizeWith(req, authNZ, k.tokenRequestOptions(req, tro))
}

func (k *keyVaultAuthorizer) authorizeOnChallenge(req *policy.Request, res *http.Response, authNZ func(policy.TokenRequestOptions) error) error {
	// parse the challenge
	if err := k.updateTokenRequestOptions(res, req.Raw()); err != nil {
		return err
	}
	// reattach the request's original body, if it was removed by authorize(). If a bug prevents recovering
	// the body, this policy will send the request without it and get a 400 response from Key Vault.
	var rb reqBody
	if req.OperationValue(&rb) {
		if err := req.SetBody(rb.body, rb.contentType); err != nil {
			return err
		}
	}
	// authenticate with the parameters supplied by Key Vault, authorize the request, send it again
	return authorizeWith(req, authNZ, k.tokenRequestOptions(req, k.getTokenRequestOptions()))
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

// updateTokenRequestOptions parses authentication parameters from Key Vault's challenge
func (k *keyVaultAuthorizer) updateTokenRequestOptions(resp *http.Response, req *http.Request) error {
	headers := resp.Header.Values("WWW-Authenticate")
	if len(headers) == 0 || (len(headers) == 1 && headers[0] == "") {
		return errors.New("response has no WWW-Authenticate header for challenge authentication")
	}

	// Strip down to auth and resource
	// Format is "Bearer authorization=\"<site>\" resource=\"<site>\"" OR
	// "Bearer authorization=\"<site>\" scope=\"<site>\" resource=\"<resource>\""
	var vals map[string]string
	var scope string
	var matchErr error
	// Prefer a vault-matching challenge even for clients that allow other
	// resources. Never take the tenant from one challenge and the scope from another.
fields:
	for _, h := range headers {
		for h != "" {
			params, rest, err := parseChallengeParams(h)
			if err != nil {
				return err
			}
			h = rest
			candidate, ok := params["scope"]
			if !ok {
				candidate = params["resource"]
			}
			if candidate == "" {
				continue
			}
			u, err := url.Parse(candidate)
			if err == nil && strings.HasSuffix(req.URL.Host, "."+u.Host) {
				scope, vals, matchErr = candidate, params, nil
				break fields
			}
			if vals == nil {
				scope, vals = candidate, params
				if err != nil {
					matchErr = fmt.Errorf("invalid challenge resource %q: %v", candidate, err)
				} else {
					matchErr = fmt.Errorf(challengeMatchError, candidate)
				}
			}
		}
	}
	if scope == "" {
		return errors.New("could not find a valid resource in the WWW-Authenticate header")
	}
	if k.verifyChallengeResource && matchErr != nil {
		return matchErr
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
		return errors.New("could not find a valid tenant in the WWW-Authenticate authorization URI")
	}
	if !canonical {
		// These authorization endpoints describe the sign-in audience, not the
		// vault's tenant. Keep the tenant selection with the credential.
		switch strings.ToLower(tenant) {
		case "common", "organizations", "consumers":
			tenant = ""
		}
	}
	k.setTokenRequestOptions(policy.TokenRequestOptions{
		TenantID: tenant,
		Scopes:   []string{scope},
	})
	return nil
}

// Returns a (possibly-zero) copy of TokenRequestOptions.
//
// The returned value's Scopes and other fields must not be modified.
func (k *keyVaultAuthorizer) getTokenRequestOptions() policy.TokenRequestOptions {
	k.troLock.RLock()
	defer k.troLock.RUnlock()
	return k.tro // Copy.
}

// After calling this function, tro.Scopes and other fields must not be modified.
func (k *keyVaultAuthorizer) setTokenRequestOptions(tro policy.TokenRequestOptions) {
	k.troLock.Lock()
	defer k.troLock.Unlock()
	k.tro = tro // Copy.
}
