// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/mock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultCosmosHTTPClient_Timeouts(t *testing.T) {
	require.Equal(t, 5*time.Second, defaultConnectTimeout)
	require.Equal(t, 65*time.Second, defaultHTTPRoundTripTimeout)

	c := newDefaultCosmosHTTPClient()
	require.NotNil(t, c)
	require.Equal(t, defaultHTTPRoundTripTimeout, c.Timeout)

	transport, ok := c.Transport.(*http.Transport)
	require.True(t, ok, "expected *http.Transport, got %T", c.Transport)
	require.NotNil(t, transport.DialContext)
}

func TestDefaultCosmosHTTPClient_TransportSettings(t *testing.T) {
	c := newDefaultCosmosHTTPClient()
	transport, ok := c.Transport.(*http.Transport)
	require.True(t, ok)

	assert.NotNil(t, transport.Proxy)
	assert.True(t, transport.ForceAttemptHTTP2)
	assert.Equal(t, 1000, transport.MaxIdleConns)
	assert.Equal(t, 100, transport.MaxIdleConnsPerHost)
	assert.Equal(t, 1000, transport.MaxConnsPerHost)
	assert.Equal(t, 90*time.Second, transport.IdleConnTimeout)
	assert.Equal(t, 10*time.Second, transport.TLSHandshakeTimeout)
	assert.Equal(t, time.Second, transport.ExpectContinueTimeout)
	require.NotNil(t, transport.TLSClientConfig)
	assert.Equal(t, uint16(tls.VersionTLS12), transport.TLSClientConfig.MinVersion)
	assert.Equal(t, tls.RenegotiateFreelyAsClient, transport.TLSClientConfig.Renegotiation)
	require.NotNil(t, transport.HTTP2)
	assert.Equal(t, 2*time.Second, transport.HTTP2.SendPingTimeout)
	assert.Equal(t, time.Second, transport.HTTP2.PingTimeout)
}

func TestDefaultCosmosHTTPClient_Protocols(t *testing.T) {
	for _, tt := range []struct {
		name       string
		tls        bool
		http2      bool
		protoMajor int
	}{
		{name: "HTTP1", protoMajor: 1},
		{name: "HTTPS_HTTP1", tls: true, protoMajor: 1},
		{name: "HTTPS_HTTP2", tls: true, http2: true, protoMajor: 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}))
			server.EnableHTTP2 = tt.http2
			if tt.tls {
				server.StartTLS()
			} else {
				server.Start()
			}
			t.Cleanup(server.Close)

			c := newDefaultCosmosHTTPClient()
			t.Cleanup(c.CloseIdleConnections)
			transport, ok := c.Transport.(*http.Transport)
			require.True(t, ok)
			if tt.tls {
				serverTransport, ok := server.Client().Transport.(*http.Transport)
				require.True(t, ok)
				transport.TLSClientConfig.RootCAs = serverTransport.TLSClientConfig.RootCAs
			}

			resp, err := c.Get(server.URL)
			require.NoError(t, err)
			defer func() { assert.NoError(t, resp.Body.Close()) }()
			assert.Equal(t, http.StatusNoContent, resp.StatusCode)
			assert.Equal(t, tt.protoMajor, resp.ProtoMajor)
		})
	}
}

func TestWithCosmosTransport_NilOptions(t *testing.T) {
	got := withCosmosTransport(nil)
	require.NotNil(t, got)
	transport, ok := got.Transport.(*cosmosTransport)
	require.True(t, ok)
	require.Same(t, defaultCosmosHTTPClient, transport.transport)
}

func TestWithCosmosTransport_PreservesCallerOptions(t *testing.T) {
	srv, close := mock.NewServer()
	defer close()

	in := &ClientOptions{
		ClientOptions:                azcore.ClientOptions{Transport: srv},
		EnableContentResponseOnWrite: true,
	}
	got := withCosmosTransport(in)
	require.NotSame(t, in, got)
	require.Same(t, srv, in.Transport)
	transport, ok := got.Transport.(*cosmosTransport)
	require.True(t, ok)
	require.Same(t, srv, transport.transport)
	require.True(t, got.EnableContentResponseOnWrite)
}

func TestCosmosUserAgent(t *testing.T) {
	operatingSystem := runtime.GOOS
	if operatingSystem == "windows" {
		operatingSystem = os.Getenv("OS")
	}
	sdkUserAgent := fmt.Sprintf("azsdk-go-azcosmos/%s (%s; %s)", serviceLibVersion, runtime.Version(), operatingSystem)
	for _, tt := range []struct {
		name       string
		http2      bool
		disable    bool
		appID      string
		wantSuffix string
		override   []string
		retry      bool
	}{
		{name: "default"},
		{
			name: "normalized application ID suffix", http2: true,
			appID: "my cosmos 0123456789ABCDE", wantSuffix: " my/cosmos/0123456789ABCD",
			override: []string{"custom agent", "second agent"},
		},
		{
			name: "disabled telemetry with empty override and retry", http2: true,
			disable: true, appID: "not sent", override: []string{""}, retry: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var discoveryAttempts, operationAttempts atomic.Int32
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, []string{sdkUserAgent + tt.wantSuffix}, r.Header.Values("User-Agent"))
				if tt.http2 {
					assert.Equal(t, 2, r.ProtoMajor)
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/":
					if discoveryAttempts.Add(1) == 1 && tt.retry {
						w.WriteHeader(http.StatusInternalServerError)
					}
					_, err := w.Write([]byte(`{}`))
					assert.NoError(t, err)
				case "/dbs/db":
					operationAttempts.Add(1)
					_, err := w.Write([]byte(`{"id":"db"}`))
					assert.NoError(t, err)
				default:
					t.Errorf("unexpected Cosmos request to %s", r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			server.EnableHTTP2 = tt.http2
			var options *ClientOptions
			if tt.http2 {
				server.StartTLS()
				options = &ClientOptions{ClientOptions: azcore.ClientOptions{
					Transport: server.Client(),
					Telemetry: policy.TelemetryOptions{ApplicationID: tt.appID, Disabled: tt.disable},
					Retry:     policy.RetryOptions{MaxRetries: 1, RetryDelay: time.Millisecond},
				}}
			} else {
				server.Start()
			}
			t.Cleanup(server.Close)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if tt.override != nil {
				ctx = policy.WithHTTPHeader(ctx, http.Header{"User-Agent": tt.override})
			}
			credential, err := NewKeyCredential("a2V5")
			require.NoError(t, err)
			client, err := NewClientWithKey(server.URL, credential, options)
			require.NoError(t, err)
			t.Cleanup(client.Close)

			_, err = client.gem.GetAccountProperties(ctx)
			require.NoError(t, err)
			if tt.retry {
				assert.EqualValues(t, 2, discoveryAttempts.Load())
			} else {
				assert.EqualValues(t, 1, discoveryAttempts.Load())
			}
			db, err := client.NewDatabase("db")
			require.NoError(t, err)
			_, err = db.Read(ctx, nil)
			require.NoError(t, err)
			assert.EqualValues(t, 1, operationAttempts.Load())
		})
	}
}
