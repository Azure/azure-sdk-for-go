// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package base

import (
	"errors"
	"fmt"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/log"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/internal/exported"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/internal/generated"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/internal/shared"
)

// NewTokenCredentialSessionCache creates a TokenCredentialSessionCache for the blob service
// endpoint of serviceURL, which may also be a container or blob URL; its path and query are
// discarded. Sessions are created through a pipeline built from options, with sessions disabled
// so that creating a session can't itself require one.
func NewTokenCredentialSessionCache(serviceURL string, cred azcore.TokenCredential, options *ClientOptions) (*exported.TokenCredentialSessionCache, error) {
	if cred == nil {
		return nil, errors.New("a token credential is required to create sessions")
	}
	svcURL, err := shared.GetServiceURL(serviceURL)
	if err != nil {
		return nil, err
	}
	var opts ClientOptions
	if options != nil {
		opts = *options
	}
	opts.Session = exported.SessionOptions{Enabled: to.Ptr(false)}
	// The Create Session response body holds the session key, so it is never logged.
	opts.Logging.IncludeBody = false
	azClient, err := GetAzClient(svcURL, cred, nil, &opts)
	if err != nil {
		return nil, err
	}
	return exported.NewTokenCredentialSessionCacheFromClient(generated.NewServiceClient(svcURL, azClient)), nil
}

// newSessionAuthPolicy returns the authentication policy for a token credential client: the
// session policy wrapping bearerTokenPolicy when sessions resolve to enabled, otherwise
// bearerTokenPolicy itself.
//
// The account name signs session requests. It comes from Session.AccountName or, failing that,
// from clientURL. When neither yields one, an explicit Enabled of true is a configuration error,
// while a nil Enabled that merely resolves to enabled leaves the client on bearer tokens.
//
// The session cache is created here and lives in the client's pipeline, so it is shared with
// every client derived from this one.
func newSessionAuthPolicy(clientURL string, cred azcore.TokenCredential, bearerTokenPolicy policy.Policy, options *ClientOptions) (policy.Policy, error) {
	sessionOpts := options.Session
	if !exported.ResolveSessionEnabled(sessionOpts.Enabled) {
		return bearerTokenPolicy, nil
	}
	explicit := sessionOpts.Enabled != nil

	accountName := sessionOpts.AccountName
	if accountName == "" {
		name, err := shared.GetAccountName(clientURL)
		if err != nil {
			// The URL is reported without its query, which could hold a SAS.
			endpoint := redactedURL(clientURL)
			if explicit {
				log.Writef(exported.EventSession, "Session authentication cannot be enabled: the account name could not be determined from the URL %s. Set ClientOptions.Session.AccountName to use sessions.", endpoint)
				return nil, fmt.Errorf("session authentication is enabled but the account name could not be determined from the URL %s; set ClientOptions.Session.AccountName when using a custom endpoint URL", endpoint)
			}
			log.Writef(exported.EventSession, "Session authentication disabled: the account name could not be determined from the URL %s. Falling back to bearer token authentication. Set ClientOptions.Session.AccountName to use sessions.", endpoint)
			return bearerTokenPolicy, nil
		}
		accountName = name
	}

	cache, err := NewTokenCredentialSessionCache(clientURL, cred, options)
	if err != nil {
		return nil, err
	}
	return exported.NewSessionPolicy(accountName, cache, bearerTokenPolicy, options.InsecureAllowCredentialWithHTTP), nil
}

// redactedURL returns rawURL without its query and fragment, for use in logs and errors.
func redactedURL(rawURL string) string {
	if u, err := shared.ParseURLWithoutQuery(rawURL); err == nil {
		return u
	}
	return "<unparseable URL>"
}
