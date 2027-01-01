// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package transport

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestRedirectAuthorization(t *testing.T) {
	for _, test := range []struct {
		name, target string
		authorized   bool
	}{
		{"same origin", "/end", true},
		{"same origin with default port", "https://VAULT.example.com:443/end", true},
		{"subdomain", "https://sub.vault.example.com/end", false},
		{"different port", "https://vault.example.com:8443/end", false},
		{"different host", "https://other.example.com/end", false},
		{"downgrade", "http://vault.example.com/end", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var authorization string
			client := &http.Client{
				CheckRedirect: DefaultHTTPClient.CheckRedirect,
				Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					if req.URL.Path == "/start" {
						require.Equal(t, "Bearer token", req.Header.Get("Authorization"))
						return &http.Response{
							StatusCode: http.StatusFound,
							Header:     http.Header{"Location": []string{test.target}},
							Body:       http.NoBody,
							Request:    req,
						}, nil
					}
					authorization = req.Header.Get("Authorization")
					return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
				}),
			}
			req, err := http.NewRequest(http.MethodGet, "https://vault.example.com/start", nil)
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer token")
			res, err := client.Do(req)
			require.NoError(t, err)
			require.NoError(t, res.Body.Close())
			if test.authorized {
				require.Equal(t, "Bearer token", authorization)
			} else {
				require.Empty(t, authorization)
			}
		})
	}
}

func TestRedirectLimit(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://vault.example.com", nil)
	require.NoError(t, err)
	via := make([]*http.Request, 9)
	for i := range via {
		via[i] = req
	}
	require.NoError(t, checkRedirect(req, via))
	require.EqualError(t, checkRedirect(req, append(via, req)), "stopped after 10 redirects")
}

func TestSameOrigin(t *testing.T) {
	for _, test := range []struct {
		a, b string
		same bool
	}{
		{"https://vault.example.com", "https://VAULT.example.com:443/path", true},
		{"http://vault.example.com", "http://vault.example.com:80/path", true},
		{"https://vault.example.com", "https://vault.example.com:0443", true},
		{"https://[2001:db8::1]", "https://[2001:0db8:0:0:0:0:0:1]:443", true},
		{"https://vault.example.com", "https://vault.example.com:8443", false},
		{"https://vault.example.com", "https://sub.vault.example.com", false},
		{"https://vault.example.com", "http://vault.example.com", false},
	} {
		t.Run(test.a+" "+test.b, func(t *testing.T) {
			a, err := url.Parse(test.a)
			require.NoError(t, err)
			b, err := url.Parse(test.b)
			require.NoError(t, err)
			require.Equal(t, test.same, sameOrigin(a, b))
		})
	}
}
