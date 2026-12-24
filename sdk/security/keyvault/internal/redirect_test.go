// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package internal

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
	"github.com/stretchr/testify/require"
)

type redirectResponseBody struct{ closed bool }

func (*redirectResponseBody) Read([]byte) (int, error) { return 0, io.EOF }

func (b *redirectResponseBody) Close() error {
	b.closed = true
	return nil
}

type legacyCancelTransport struct {
	once     sync.Once
	canceled chan struct{}
}

func (t *legacyCancelTransport) RoundTrip(*http.Request) (*http.Response, error) {
	<-t.canceled
	return nil, errors.New("legacy transport canceled")
}

func (t *legacyCancelTransport) CancelRequest(*http.Request) {
	t.once.Do(func() { close(t.canceled) })
}

func TestWrapTransportPreservesLegacyCancellation(t *testing.T) {
	cred := credentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
		return azcore.AccessToken{}, nil
	})
	p := NewKeyVaultChallengePolicy(cred, nil).(interface {
		WrapTransport(policy.Transporter) policy.Transporter
	})
	legacy := &legacyCancelTransport{canceled: make(chan struct{})}
	client := &http.Client{Transport: legacy, Timeout: 50 * time.Millisecond}
	wrapped := p.WrapTransport(client).(*http.Client)
	req, err := http.NewRequest(http.MethodGet, "https://vault.a.b/start", nil)
	require.NoError(t, err)
	result := make(chan error, 1)
	go func() {
		_, err := wrapped.Do(req)
		result <- err
	}()
	select {
	case err := <-result:
		require.Error(t, err)
		select {
		case <-legacy.canceled:
		default:
			t.Fatal("legacy CancelRequest was not forwarded")
		}
	case <-time.After(2 * time.Second):
		legacy.CancelRequest(req)
		t.Fatal("wrapped transport did not honor the client timeout")
	}
}

func TestWrapTransportStopsCrossOriginBeforeReplay(t *testing.T) {
	cred := credentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
		return azcore.AccessToken{Token: "token", ExpiresOn: time.Now().Add(time.Hour)}, nil
	})
	p := NewKeyVaultChallengePolicy(cred, nil).(interface {
		WrapTransport(policy.Transporter) policy.Transporter
	})
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for _, target := range []string{
			"https://other.a.b/end",
			"https://sub.vault.a.b/end",
			"https://vault.a.b:8443/end",
			"http://vault.a.b/end",
		} {
			t.Run(http.StatusText(status)+"/"+target, func(t *testing.T) {
				var requests, callbacks, replays int
				responseBody := &redirectResponseBody{}
				client := &http.Client{
					CheckRedirect: func(*http.Request, []*http.Request) error {
						callbacks++
						return nil
					},
					Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						requests++
						return &http.Response{
							StatusCode: status,
							Header:     http.Header{"Location": []string{target}},
							Body:       responseBody,
							Request:    req,
						}, nil
					}),
				}
				wrapped := p.WrapTransport(client).(*http.Client)
				require.NotSame(t, client, wrapped)
				req, err := http.NewRequest(http.MethodPut, "https://vault.a.b/start", strings.NewReader("probe"))
				require.NoError(t, err)
				req.Header.Set("Authorization", "Bearer token")
				original := req.GetBody
				req.GetBody = func() (io.ReadCloser, error) {
					replays++
					return original()
				}
				_, err = wrapped.Do(req)
				require.ErrorIs(t, err, errChallengeOrigin)
				var nre errorinfo.NonRetriable
				require.ErrorAs(t, err, &nre)
				require.Equal(t, 1, requests)
				require.Zero(t, callbacks)
				require.Zero(t, replays)
				require.True(t, responseBody.closed)
				require.NotNil(t, client.CheckRedirect)
			})
		}
	}
}

func TestWrapTransportPreservesSameOriginAndCustomCallback(t *testing.T) {
	cred := credentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
		return azcore.AccessToken{}, nil
	})
	p := NewKeyVaultChallengePolicy(cred, nil).(interface {
		WrapTransport(policy.Transporter) policy.Transporter
	})
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for _, target := range []string{"/end", "https://VAULT.a.b:443/end"} {
			t.Run(http.StatusText(status)+"/"+target, func(t *testing.T) {
				var requests, callbacks int
				client := &http.Client{
					CheckRedirect: func(*http.Request, []*http.Request) error {
						callbacks++
						return nil
					},
					Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						requests++
						if req.URL.Path == "/start" {
							return &http.Response{
								StatusCode: status,
								Header:     http.Header{"Location": []string{target}},
								Body:       http.NoBody,
								Request:    req,
							}, nil
						}
						require.Equal(t, "Bearer token", req.Header.Get("Authorization"))
						data, err := io.ReadAll(req.Body)
						require.NoError(t, err)
						require.Equal(t, "probe", string(data))
						return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
					}),
				}
				wrapped := p.WrapTransport(client).(*http.Client)
				req, err := http.NewRequest(http.MethodPut, "https://vault.a.b/start", strings.NewReader("probe"))
				require.NoError(t, err)
				req.Header.Set("Authorization", "Bearer token")
				res, err := wrapped.Do(req)
				require.NoError(t, err)
				require.NoError(t, res.Body.Close())
				require.Equal(t, http.StatusOK, res.StatusCode)
				require.Equal(t, 2, requests)
				require.Equal(t, 1, callbacks)
			})
		}
	}
}

func TestWrapTransportRejectsCustomCallbackOriginChange(t *testing.T) {
	cred := credentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
		return azcore.AccessToken{}, nil
	})
	p := NewKeyVaultChallengePolicy(cred, nil).(interface {
		WrapTransport(policy.Transporter) policy.Transporter
	})
	var requests, callbacks int
	replay := &redirectResponseBody{}
	client := &http.Client{
		CheckRedirect: func(req *http.Request, _ []*http.Request) error {
			callbacks++
			req.URL.Host = "other.a.b"
			return nil
		},
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			return &http.Response{
				StatusCode: http.StatusTemporaryRedirect,
				Header:     http.Header{"Location": []string{"/end"}},
				Body:       http.NoBody,
				Request:    req,
			}, nil
		}),
	}
	wrapped := p.WrapTransport(client).(*http.Client)
	req, err := http.NewRequest(http.MethodPut, "https://vault.a.b/start", strings.NewReader("probe"))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer token")
	req.GetBody = func() (io.ReadCloser, error) { return replay, nil }
	_, err = wrapped.Do(req)
	require.ErrorIs(t, err, errChallengeOrigin)
	var nre errorinfo.NonRetriable
	require.ErrorAs(t, err, &nre)
	require.Equal(t, 1, requests)
	require.Equal(t, 1, callbacks)
	require.True(t, replay.closed)
}

func TestWrapTransportPreservesOpaqueAndUnauthenticatedTransports(t *testing.T) {
	opaque := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
	})
	cred := credentialFunc(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
		return azcore.AccessToken{}, nil
	})
	p := NewKeyVaultChallengePolicy(cred, nil).(interface {
		WrapTransport(policy.Transporter) policy.Transporter
	})
	require.NotNil(t, p.WrapTransport(opaque))
	require.NotNil(t, p.WrapTransport(nil))
	client := &http.Client{}
	wrapped := p.WrapTransport(client)
	require.Same(t, wrapped, p.WrapTransport(wrapped))
	unauthenticated := NewKeyVaultChallengePolicy(nil, nil).(interface {
		WrapTransport(policy.Transporter) policy.Transporter
	})
	require.Same(t, client, unauthenticated.WrapTransport(client))
}
