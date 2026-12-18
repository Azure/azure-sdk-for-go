// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package transport

import (
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// DefaultHTTPClient is the default configured http.Client used by all clients.
var DefaultHTTPClient *http.Client

func init() {
	defaultTransport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: defaultTransportDialContext(&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion:    tls.VersionTLS12,
			Renegotiation: tls.RenegotiateFreelyAsClient,
		},
		HTTP2: &http.HTTP2Config{
			// if the connection has been idle for 10 seconds, send a ping frame for a health check
			SendPingTimeout: 10 * time.Second,
			// if there's no response to the ping within the timeout, the connection will be closed
			PingTimeout: 5 * time.Second,
		},
	}
	DefaultHTTPClient = &http.Client{
		Transport:     defaultTransport,
		CheckRedirect: checkRedirect,
	}
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if len(via) > 0 && via[0] != nil {
		if !sameOrigin(via[0].URL, req.URL) {
			// net/http forwards Authorization to subdomains and other ports on the same host.
			// The token is only valid for the origin that received the initial request.
			req.Header.Del("Authorization")
		} else if req.Header.Get("Authorization") == "" {
			// net/http can strip it for an equivalent origin spelled with different case or an explicit default port.
			if authorization := via[0].Header.Get("Authorization"); authorization != "" {
				req.Header.Set("Authorization", authorization)
			}
		}
	}
	return nil
}

func sameOrigin(a, b *url.URL) bool {
	return a != nil && b != nil && strings.EqualFold(a.Scheme, b.Scheme) &&
		hostname(a) == hostname(b) &&
		effectivePort(a) == effectivePort(b)
}

func hostname(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.String()
	}
	return host
}

func effectivePort(u *url.URL) string {
	p := strings.TrimLeft(u.Port(), "0")
	if p == "" && u.Port() != "" {
		return "0"
	}
	if p != "" {
		return p
	}
	switch {
	case strings.EqualFold(u.Scheme, "http"):
		return "80"
	case strings.EqualFold(u.Scheme, "https"):
		return "443"
	default:
		return ""
	}
}
