// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package exported

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/internal/shared"
)

// sessionPolicy occupies the authentication slot of a token credential pipeline whose sessions
// resolve to enabled. It decides which requests are eligible for a session and signs those with
// one from its SessionCache; every other request, and any request for which the cache has no
// session, goes to the bearer token policy.
type sessionPolicy struct {
	bearerTokenPolicy policy.Policy
	cache             SessionCache
	accountName       string
	allowHTTP         bool
}

// NewSessionPolicy returns the authentication policy for a token credential client with sessions
// enabled. accountName signs session requests; bearerTokenPolicy authenticates everything else.
// allowHTTP is the client's InsecureAllowCredentialWithHTTP.
func NewSessionPolicy(accountName string, cache SessionCache, bearerTokenPolicy policy.Policy, allowHTTP bool) policy.Policy {
	return &sessionPolicy{
		accountName:       accountName,
		cache:             cache,
		bearerTokenPolicy: bearerTokenPolicy,
		allowHTTP:         allowHTTP,
	}
}

func (p *sessionPolicy) Do(req *policy.Request) (*http.Response, error) {
	// Like the bearer token policy, never send a credential over plain HTTP unless the client
	// allows it. The check comes first so that no session is acquired or sent for such a request.
	if !p.allowHTTP && !strings.EqualFold(req.Raw().URL.Scheme, "https") {
		return nil, errorinfo.NonRetriableError(errors.New("authorized requests are not permitted for non-TLS protected (https) endpoints"))
	}
	if !isSessionEligible(req.Raw()) {
		return p.bearerTokenPolicy.Do(req)
	}
	sc := SessionContext{URL: accountURL(req.Raw())}
	session, err := p.cache.getSession(req.Raw().Context(), sc)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return p.bearerTokenPolicy.Do(req)
	}

	resp, err := p.sendWithSession(req, *session)
	// The pipeline returns a 401 as a response rather than an error, so the status code is what
	// tells a rejected session apart.
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}

	// The service rejected the session. Free the connection, discard the session if it is still
	// the cached one so the next eligible request creates a new one, and send this request once
	// more with a bearer token. This request doesn't wait for a new session.
	runtime.Drain(resp)
	p.cache.invalidateSession(sc, *session)
	if err := req.RewindBody(); err != nil {
		return nil, err
	}
	// Hand the bearer token policy the request as it was before the session was applied. It
	// sets Authorization itself, and bearer requests don't carry the signing date.
	req.Raw().Header.Del(shared.HeaderAuthorization)
	req.Raw().Header.Del(shared.HeaderXmsDate)
	return p.bearerTokenPolicy.Do(req)
}

// isSessionEligible reports whether req is a Get Blob request, the only operation a session
// authenticates: a GET addressed to a blob, with neither a comp nor a restype query parameter
// (whatever their values). A Get Blob that requests a structured message body is eligible: the
// service supports sessions with x-ms-structured-body. Every other request, including Get Blob
// Properties, Put Blob, Put Block, Put Block List, Get Layout and every container- or
// service-level operation, is authenticated with the bearer token.
func isSessionEligible(req *http.Request) bool {
	if req == nil || req.URL == nil || req.Method != http.MethodGet {
		return false
	}
	if _, blob, err := shared.GetContainerAndBlobName(accountURL(req)); err != nil || blob == "" {
		return false
	}
	query := req.URL.Query()
	return !query.Has("comp") && !query.Has("restype")
}

// accountURL returns the request's URL addressed to the account it was sent for. Layout routing
// replaces the URL host with the layout endpoint and keeps the account authority in req.Host; the
// container must still be read from the path as the account endpoint lays it out, because a layout
// endpoint that is an IP address would otherwise make the path look path-style.
func accountURL(req *http.Request) *url.URL {
	if req.Host == "" || req.Host == req.URL.Host {
		return req.URL
	}
	u := *req.URL
	u.Host = req.Host
	return &u
}

// sendWithSession signs the request with the session key using the shared key scheme, sets
// "Authorization: Session <token>:<signature>", and sends it.
func (p *sessionPolicy) sendWithSession(req *policy.Request, session sessionCredential) (*http.Response, error) {
	cred, err := NewSharedKeyCredential(p.accountName, session.key)
	if err != nil {
		return nil, err
	}
	// a fresh date for every attempt keeps the signature current on retries
	req.Raw().Header.Set(shared.HeaderXmsDate, time.Now().UTC().Format(http.TimeFormat))
	stringToSign, err := cred.buildStringToSign(req.Raw())
	if err != nil {
		return nil, err
	}
	signature, err := cred.computeHMACSHA256(stringToSign)
	if err != nil {
		return nil, err
	}
	req.Raw().Header.Set(shared.HeaderAuthorization, "Session "+session.token+":"+signature)
	return req.Next()
}
