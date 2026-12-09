// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package runtime

import (
	"crypto/tls"
	"net/http"
	"net/url"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/internal/exported"
)

// TokenBindingTransportOptions configures a transport created by [NewTokenBindingTransport].
type TokenBindingTransportOptions struct {
	// TLSClientConfig configures TLS. Nil uses the SDK defaults. As with http.Transport,
	// do not modify the configuration or its contents after passing it to the transport.
	// For bound requests the SDK selects the token's client certificate, disables session
	// resumption, and uses TLS 1.2 with client renegotiation and HTTP/1.1.
	TLSClientConfig *tls.Config

	// Proxy selects the proxy for a request. Nil uses [http.ProxyFromEnvironment].
	// To use direct connections only, supply a function that returns (nil, nil).
	// For a binding-capable request the SDK consults Proxy before token acquisition
	// and again on the actual outbound request. HTTPS proxies don't support binding.
	Proxy func(*http.Request) (*url.URL, error)
}

// NewTokenBindingTransport creates an SDK transport with optional TLS and proxy settings.
// Set an [http.Client]'s Transport to the result and use that client as ClientOptions.Transport.
// Clients sharing the returned transport share connection pools. Use pipeline policies, rather
// than wrapping the returned RoundTripper, to add middleware while retaining binding support.
// Other custom transports remain usable unchanged for bearer and unauthenticated requests.
// On js/wasm the browser controls TLS, so these transports support only unbound requests.
func NewTokenBindingTransport(options *TokenBindingTransportOptions) http.RoundTripper {
	if options == nil {
		options = &TokenBindingTransportOptions{}
	}
	return exported.NewTokenBindingTransport(options.TLSClientConfig, options.Proxy)
}
