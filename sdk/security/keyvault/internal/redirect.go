// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package internal

import (
	"errors"
	"net/http"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/transport"
)

// WrapTransport protects caller-provided HTTP clients without mutating them.
// Client constructors use a structural assertion so older shared-module versions still compile.
func (p keyVaultChallengePolicy) WrapTransport(t policy.Transporter) policy.Transporter {
	if !p.authenticate {
		return t
	}
	if t == nil {
		t = transport.DefaultHTTPClient
	}
	client, ok := t.(*http.Client)
	if !ok || client == nil {
		return t
	}
	clone := *client
	inner := clone.Transport
	if inner == nil {
		inner = http.DefaultTransport
	}
	if _, ok := inner.(originBoundRoundTripper); ok {
		return client
	}
	clone.Transport = originBoundRoundTripper{inner}
	previous := clone.CheckRedirect
	clone.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		hadAuthorization := req.Header.Get("Authorization") != ""
		var err error
		if previous != nil {
			err = previous(req, via)
		} else if len(via) >= 10 {
			err = errors.New("stopped after 10 redirects")
		}
		if len(via) > 0 && via[0] != nil {
			origin, originErr := requestOrigin(via[0].URL)
			redirectOrigin, redirectErr := requestOrigin(req.URL)
			if originErr == nil && (redirectErr != nil || redirectOrigin != origin) {
				// A caller callback can change Location after the raw transport checked it.
				if err != nil && err != http.ErrUseLastResponse {
					return err
				}
				return errorinfo.NonRetriableError(errChallengeOrigin)
			}
			if err == nil && !hadAuthorization && req.Header.Get("Authorization") == "" &&
				originErr == nil && redirectErr == nil && origin == redirectOrigin {
				// net/http can strip Authorization for an equivalent spelling of the origin.
				if authorization := via[0].Header.Get("Authorization"); authorization != "" {
					req.Header.Set("Authorization", authorization)
				}
			}
		}
		return err
	}
	return &clone
}

type originBoundRoundTripper struct {
	inner http.RoundTripper
}

func (t originBoundRoundTripper) CancelRequest(req *http.Request) {
	if canceler, ok := t.inner.(interface{ CancelRequest(*http.Request) }); ok {
		canceler.CancelRequest(req)
	}
}

func (t originBoundRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := t.inner.RoundTrip(req)
	if err != nil || res == nil {
		return res, err
	}
	switch res.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		if location := res.Header.Get("Location"); location != "" {
			target, parseErr := req.URL.Parse(location)
			if parseErr == nil {
				origin, originErr := requestOrigin(req.URL)
				redirectOrigin, redirectErr := requestOrigin(target)
				if originErr == nil && (redirectErr != nil || redirectOrigin != origin) {
					if res.Body != nil {
						_ = res.Body.Close()
					}
					// Stop before http.Client calls GetBody or the custom redirect callback.
					return nil, errorinfo.NonRetriableError(errChallengeOrigin)
				}
			}
		}
	}
	return res, nil
}
