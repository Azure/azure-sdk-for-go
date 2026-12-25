// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package internal

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
)

const challengeMatchError = `challenge resource "%s" doesn't match the requested domain. Set DisableChallengeResourceVerification to true in your client options to disable. See https://aka.ms/azsdk/blog/vault-uri for more information`

type KeyVaultChallengePolicyOptions struct {
	// DisableChallengeResourceVerification controls whether the policy requires the
	// authentication challenge resource to match the Key Vault or Managed HSM domain
	DisableChallengeResourceVerification bool
}

type keyVaultAuthorizer struct {
	// tro is the policy's authentication parameters. These are discovered from an authentication challenge
	// elicited ahead of the first client request.
	//
	// The options and the origin that supplied them are protected by troLock.
	tro     policy.TokenRequestOptions
	origin  challengeOrigin
	troLock sync.RWMutex

	verifyChallengeResource bool
}

type challengeOrigin struct {
	host string
	port string
}

func requestOrigin(u *url.URL) (challengeOrigin, error) {
	if u == nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" {
		return challengeOrigin{}, errors.New("authentication requires an HTTPS origin for Key Vault")
	}
	host := strings.ToLower(u.Hostname())
	if addr, err := netip.ParseAddr(host); err == nil {
		host = addr.String()
	}
	port := u.Port()
	if port == "" {
		port = "443"
	} else {
		port = strings.TrimLeft(port, "0")
		if port == "" {
			port = "0"
		}
	}
	return challengeOrigin{host: host, port: port}, nil
}

var errChallengeOrigin = errors.New("request origin doesn't match the Key Vault authentication challenge origin")

type reqBody struct {
	body        io.ReadSeekCloser
	contentType string
	getBody     func() (io.ReadCloser, error)
}

type keyVaultChallengePolicy struct {
	policy.Policy
	authenticate bool
}

func (p keyVaultChallengePolicy) Do(req *policy.Request) (*http.Response, error) {
	res, err := p.Policy.Do(req)
	if p.authenticate && err == nil && res != nil {
		origin, originErr := requestOrigin(req.Raw().URL)
		mismatch := false
		if originErr == nil && res.Request != nil && res.Request.URL != nil {
			responseOrigin, responseErr := requestOrigin(res.Request.URL)
			mismatch = responseErr != nil || responseOrigin != origin
		}
		if originErr == nil && !mismatch && (res.StatusCode == http.StatusMovedPermanently ||
			res.StatusCode == http.StatusFound || res.StatusCode == http.StatusSeeOther ||
			res.StatusCode == http.StatusTemporaryRedirect || res.StatusCode == http.StatusPermanentRedirect) {
			if location := res.Header.Get("Location"); location != "" {
				if target, parseErr := req.Raw().URL.Parse(location); parseErr == nil {
					redirectOrigin, redirectErr := requestOrigin(target)
					mismatch = redirectErr != nil || redirectOrigin != origin
				}
			}
		}
		if mismatch {
			if res.Body != nil {
				_ = res.Body.Close()
			}
			return nil, errorinfo.NonRetriableError(errChallengeOrigin)
		}
	}
	return res, err
}

func NewKeyVaultChallengePolicy(cred azcore.TokenCredential, opts *KeyVaultChallengePolicyOptions) policy.Policy {
	if opts == nil {
		opts = &KeyVaultChallengePolicyOptions{}
	}
	kv := keyVaultAuthorizer{
		verifyChallengeResource: !opts.DisableChallengeResourceVerification,
	}
	bearer := runtime.NewBearerTokenPolicy(cred, nil, &policy.BearerTokenOptions{
		AuthorizationHandler: policy.AuthorizationHandler{
			OnRequest:   kv.authorize,
			OnChallenge: kv.authorizeOnChallenge,
		},
	})
	return keyVaultChallengePolicy{Policy: bearer, authenticate: cred != nil}
}

func (k *keyVaultAuthorizer) authorize(req *policy.Request, authNZ func(policy.TokenRequestOptions) error) error {
	origin, err := requestOrigin(req.Raw().URL)
	if err != nil {
		return err
	}
	k.troLock.RLock()
	tro, cachedOrigin := k.tro, k.origin
	k.troLock.RUnlock()
	if cachedOrigin.host != "" && cachedOrigin != origin {
		return errChallengeOrigin
	}
	if len(tro.Scopes) == 0 || tro.TenantID == "" {
		if body := req.Body(); body != nil {
			// We don't know the scope or tenant ID because we haven't seen a challenge yet. We elicit one now by sending
			// the request without authorization, first removing its body, if any. authorizeOnChallenge will reattach the
			// body, authorize the request, and send it again.
			rb := reqBody{body: body, contentType: req.Raw().Header.Get("content-type"), getBody: req.Raw().GetBody}
			req.SetOperationValue(rb)
			if err := req.SetBody(nil, ""); err != nil {
				return err
			}
			// net/http can replay GetBody on a 307/308 even when Body is nil.
			req.Raw().GetBody = nil
		}
		// returning nil indicates the bearer token policy should send the request
		return nil
	}
	// else we know the auth parameters and can authorize the request as normal
	return authNZ(tro)
}

func (k *keyVaultAuthorizer) authorizeOnChallenge(req *policy.Request, res *http.Response, authNZ func(policy.TokenRequestOptions) error) error {
	origin, err := requestOrigin(req.Raw().URL)
	if err != nil {
		return err
	}
	if res.Request != nil && res.Request.URL != nil {
		responseOrigin, err := requestOrigin(res.Request.URL)
		if err != nil || responseOrigin != origin {
			return errChallengeOrigin
		}
	}
	tro, err := k.parseChallenge(res, req.Raw())
	if err != nil {
		return err
	}
	if err := k.cacheChallenge(origin, tro); err != nil {
		return err
	}
	// reattach the request's original body, if it was removed by authorize(). If a bug prevents recovering
	// the body, this policy will send the request without it and get a 400 response from Key Vault.
	var rb reqBody
	if req.OperationValue(&rb) {
		if err := req.SetBody(rb.body, rb.contentType); err != nil {
			return err
		}
		req.Raw().GetBody = rb.getBody
	}
	// authenticate with the parameters supplied by Key Vault, authorize the request, send it again
	return authNZ(tro)
}

// parses Tenant ID from auth challenge
// https://login.microsoftonline.com/00000000-0000-0000-0000-000000000000
func parseTenant(url string) string {
	if url == "" {
		return ""
	}
	parts := strings.Split(url, "/")
	tenant := parts[3]
	tenant = strings.ReplaceAll(tenant, ",", "")
	return tenant
}

func (k *keyVaultAuthorizer) parseChallenge(resp *http.Response, req *http.Request) (policy.TokenRequestOptions, error) {
	authHeader := resp.Header.Get("WWW-Authenticate")
	if authHeader == "" {
		return policy.TokenRequestOptions{}, errors.New("response has no WWW-Authenticate header for challenge authentication")
	}

	// Strip down to auth and resource
	// Format is "Bearer authorization=\"<site>\" resource=\"<site>\"" OR
	// "Bearer authorization=\"<site>\" scope=\"<site>\" resource=\"<resource>\""
	authHeader = strings.ReplaceAll(authHeader, "Bearer ", "")

	parts := strings.Split(authHeader, " ")

	vals := map[string]string{}
	for _, part := range parts {
		subParts := strings.Split(part, "=")
		if len(subParts) == 2 {
			stripped := strings.ReplaceAll(subParts[1], "\"", "")
			stripped = strings.TrimSuffix(stripped, ",")
			vals[subParts[0]] = stripped
		}
	}

	scope := ""
	if v, ok := vals["scope"]; ok {
		scope = v
	} else if v, ok := vals["resource"]; ok {
		scope = v
	}
	if scope == "" {
		return policy.TokenRequestOptions{}, errors.New("could not find a valid resource in the WWW-Authenticate header")
	}
	if k.verifyChallengeResource {
		// the challenge resource's host must match the requested vault's host
		parsed, err := url.Parse(scope)
		if err != nil {
			return policy.TokenRequestOptions{}, fmt.Errorf("invalid challenge resource %q: %v", scope, err)
		}
		host := strings.ToLower(req.URL.Hostname())
		resourceHost := strings.ToLower(parsed.Hostname())
		if resourceHost == "" || !strings.HasSuffix(host, "."+resourceHost) {
			return policy.TokenRequestOptions{}, fmt.Errorf(challengeMatchError, scope)
		}
	}
	if !strings.HasSuffix(scope, "/.default") {
		scope += "/.default"
	}
	return policy.TokenRequestOptions{
		TenantID: parseTenant(vals["authorization"]),
		Scopes:   []string{scope},
	}, nil
}

func (k *keyVaultAuthorizer) cacheChallenge(origin challengeOrigin, tro policy.TokenRequestOptions) error {
	k.troLock.Lock()
	defer k.troLock.Unlock()
	// Concurrent initial requests can both receive challenges before either is cached.
	if k.origin.host != "" && k.origin != origin {
		return errChallengeOrigin
	}
	k.origin, k.tro = origin, tro
	return nil
}
