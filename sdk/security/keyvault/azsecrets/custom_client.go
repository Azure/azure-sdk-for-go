// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package azsecrets

// this file contains handwritten additions to the generated code

import (
	"cmp"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/internal"
)

// ClientOptions contains optional settings for Client.
type ClientOptions struct {
	azcore.ClientOptions

	// DisableChallengeResourceVerification controls whether the policy requires the
	// authentication challenge resource to match the Key Vault or Managed HSM domain.
	// See https://aka.ms/azsdk/blog/vault-uri for more information.
	DisableChallengeResourceVerification bool
}

// NewClient creates a client that accesses a Key Vault's secrets. vaultURL must be an absolute
// HTTPS URL without user information. You should validate that it references a valid Key Vault.
// See https://aka.ms/azsdk/blog/vault-uri for details.
func NewClient(vaultURL string, credential azcore.TokenCredential, options *ClientOptions) (*Client, error) {
	endpoint, err := url.Parse(vaultURL)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil {
		return nil, errors.New("vaultURL must be an absolute HTTPS URL without user information")
	}
	if options == nil {
		options = &ClientOptions{}
	}
	authPolicy := internal.NewKeyVaultChallengePolicy(
		credential,
		&internal.KeyVaultChallengePolicyOptions{
			DisableChallengeResourceVerification: options.DisableChallengeResourceVerification,
		},
	)
	azcoreClient, err := azcore.NewClient(moduleName, version, runtime.PipelineOptions{
		APIVersion: runtime.APIVersionOptions{
			Location: runtime.APIVersionLocationQueryParam,
			Name:     "api-version",
		},
		PerRetry: []policy.Policy{vaultOriginPolicy{endpoint}, authPolicy},
		Tracing: runtime.TracingOptions{
			Namespace: "Microsoft.KeyVault",
		},
	}, &options.ClientOptions)
	if err != nil {
		return nil, err
	}
	return &Client{vaultBaseUrl: vaultURL, internal: azcoreClient}, nil
}

// Check the resolved URL before challenge authentication, even on pages fetched
// before the client has received its first challenge.
type vaultOriginPolicy struct {
	endpoint *url.URL
}

func (p vaultOriginPolicy) Do(req *policy.Request) (*http.Response, error) {
	u := req.Raw().URL
	if u.Scheme != p.endpoint.Scheme || u.User != nil ||
		!sameVaultHost(u.Hostname(), p.endpoint.Hostname()) ||
		effectivePort(u) != effectivePort(p.endpoint) {
		return nil, errorinfo.NonRetriableError(errors.New("request URL does not match the configured vault origin"))
	}
	return req.Next()
}

func sameVaultHost(a, b string) bool {
	if strings.EqualFold(a, b) {
		return true
	}
	// IPv6 literals may use different spellings of the same address.
	addr, err := netip.ParseAddr(a)
	if err != nil {
		return false
	}
	other, err := netip.ParseAddr(b)
	return err == nil && addr == other
}

func effectivePort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		return "443"
	}
	return cmp.Or(strings.TrimLeft(port, "0"), "0")
}

// ID is a secret's unique ID, containing its name and version.
type ID string

// Name of the secret.
func (i *ID) Name() string {
	_, name, _ := internal.ParseID((*string)(i))
	return *name
}

// Version of the secret. This returns an empty string when the ID contains no version.
func (i *ID) Version() string {
	_, _, version := internal.ParseID((*string)(i))
	if version == nil {
		return ""
	}
	return *version
}
