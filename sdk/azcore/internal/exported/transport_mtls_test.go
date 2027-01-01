// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package exported

import (
	"context"
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"weak"

	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An opaque signer need not be comparable. Identity of its public key does not identify the handle.
type signerHandle struct {
	crypto.Signer
	handle []byte
}

func testTransport(t *testing.T, config *tls.Config, proxy func(*http.Request) (*url.URL, error)) *tokenBindingTransport {
	t.Helper()
	if runtime.GOOS == "js" {
		t.Skip("requires a transport with SDK-controlled TLS")
	}
	tr := NewTokenBindingTransport(config, proxy).(*tokenBindingTransport)
	t.Cleanup(tr.CloseIdleConnections)
	return tr
}

func canBindWith(t *testing.T, trans Transporter, endpoint string) bool {
	t.Helper()
	req, err := NewRequest(context.Background(), http.MethodGet, endpoint)
	require.NoError(t, err)
	var canBind bool
	_, err = NewPipeline(nil, trans, PolicyFunc(func(req *Request) (*http.Response, error) {
		canBind = CanBind(req)
		return &http.Response{}, nil
	})).Do(req)
	require.NoError(t, err)
	return canBind
}

func TestCanBind(t *testing.T) {
	req, err := NewRequest(context.Background(), http.MethodGet, "https://localhost")
	require.NoError(t, err)
	assert.False(t, CanBind(req), "not in a pipeline")
	ordinary := &http.Client{}
	assert.False(t, canBindWith(t, ordinary, "https://localhost"), "don't inspect or clone http.DefaultTransport")
	tr := testTransport(t, &tls.Config{MinVersion: tls.VersionTLS12}, nil)
	assert.True(t, canBindWith(t, &http.Client{Transport: tr}, "HTTPS://localhost"))
	assert.False(t, canBindWith(t, &http.Client{Transport: tr}, "http://localhost"))
	for _, config := range []*tls.Config{
		{MinVersion: tls.VersionTLS13}, {MaxVersion: tls.VersionTLS11},
		{EncryptedClientHelloConfigList: []byte{}}, {EncryptedClientHelloConfigList: []byte{1}},
		{NextProtos: []string{"h2"}}, {CipherSuites: []uint16{tls.TLS_AES_128_GCM_SHA256}},
	} {
		client := &http.Client{Transport: testTransport(t, config, nil)}
		assert.False(t, canBindWith(t, client, "https://localhost"))
		cert := &tls.Certificate{Certificate: [][]byte{{1}}, PrivateKey: signerHandle{}}
		_, _, err := (&transportPolicy{trans: client}).clientFor(cert)
		assert.Error(t, err)
	}
	for _, cert := range []*tls.Certificate{nil, {}, {Certificate: [][]byte{{1}}, PrivateKey: struct{}{}}} {
		_, _, err := (&transportPolicy{}).clientFor(cert)
		assert.ErrorContains(t, err, "private key")
	}
}

func TestTransportPolicyMTLSConcurrentInitialization(t *testing.T) {
	tr := testTransport(t, nil, nil)
	cert := &tls.Certificate{Certificate: [][]byte{{1}}, PrivateKey: signerHandle{}}
	start := make(chan struct{})
	var group sync.WaitGroup
	for i := range 32 {
		group.Go(func() {
			<-start
			switch i % 4 {
			case 0:
				_ = http.DefaultTransport.(*http.Transport).Clone()
			case 1:
				// http.Client{} is opaque even during net/http's lazy HTTP/2 initialization.
				assert.False(t, canBindWith(t, &http.Client{}, "https://localhost"))
			case 2:
				_ = tr.normal.Clone()
			case 3:
				assert.True(t, canBindWith(t, &http.Client{Transport: tr}, "https://localhost"))
				_ = tr.poolFor(cert)
			}
		})
	}
	close(start)
	group.Wait()
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTransportPolicyMTLSPreservesCustomRouting(t *testing.T) {
	for _, registered := range []bool{false, true} {
		if registered && runtime.GOOS == "js" {
			continue // the browser Fetch path doesn't dispatch http.Transport's registered protocols
		}
		calls := 0
		handler := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
		})
		client := &http.Client{Transport: handler}
		if registered {
			tr := &http.Transport{}
			tr.RegisterProtocol("https", handler)
			client.Transport = tr
		}
		req, err := NewRequest(context.Background(), http.MethodGet, "https://localhost")
		require.NoError(t, err)
		p := NewPipeline(nil, client, PolicyFunc(func(req *Request) (*http.Response, error) {
			require.False(t, CanBind(req))
			return req.Next()
		}))
		res, err := p.Do(req)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		require.Equal(t, 1, calls)
		req.SetOperationValue(MTLSRequest{Certificate: &tls.Certificate{Certificate: [][]byte{{1}}, PrivateKey: signerHandle{}}})
		_, err = p.Do(req)
		require.ErrorAs(t, err, new(errorinfo.NonRetriable))
		require.Equal(t, 1, calls, "unexpected bound tokens aren't sent via an opaque transport")
	}
}

func TestTransportPolicyMTLSRoute(t *testing.T) {
	for _, scheme := range []string{"direct", "http", "socks5", "socks5h", "https", "other"} {
		t.Run(scheme, func(t *testing.T) {
			proxy := &url.URL{Scheme: scheme, Host: "localhost"}
			if scheme == "direct" {
				proxy = nil
			}
			tr := testTransport(t, nil, http.ProxyURL(proxy))
			allowed := scheme != "https" && scheme != "other"
			require.Equal(t, allowed, canBindWith(t, &http.Client{Transport: tr}, "https://localhost"))
			cert := &tls.Certificate{Certificate: [][]byte{{1}}, PrivateKey: signerHandle{}}
			// Inspect the actual transport's selected route without making a proxy connection.
			req := httptest.NewRequest(http.MethodGet, "https://localhost", nil)
			got, err := tr.poolFor(cert).tr.Proxy(req)
			if !allowed {
				require.ErrorAs(t, err, new(errorinfo.NonRetriable))
				require.Nil(t, got)
				return
			}
			require.NoError(t, err)
			require.Equal(t, proxy, got)
			if proxy != nil {
				require.NotSame(t, proxy, got)
			}
		})
	}

	t.Run("actual request", func(t *testing.T) {
		routeErr := errors.New("route unavailable")
		calls := 0
		tr := testTransport(t, nil, func(r *http.Request) (*url.URL, error) {
			calls++
			if r.Header.Get("X-Route") == "updated" {
				return nil, routeErr
			}
			return nil, nil
		})
		req, err := NewRequest(context.Background(), http.MethodGet, "https://localhost")
		require.NoError(t, err)
		_, err = NewPipeline(nil, &http.Client{Transport: tr}, PolicyFunc(func(req *Request) (*http.Response, error) {
			require.True(t, CanBind(req))
			req.Raw().Header.Set("X-Route", "updated")
			req.SetOperationValue(MTLSRequest{Certificate: &tls.Certificate{Certificate: [][]byte{{1}}, PrivateKey: signerHandle{}}})
			return req.Next()
		})).Do(req)
		require.ErrorIs(t, err, routeErr)
		require.ErrorAs(t, err, new(errorinfo.NonRetriable))
		require.Equal(t, 2, calls, "one check before acquisition and one resolution on the actual send")
	})
}

func TestTransportPolicyMTLSProxyEnvironment(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("requires native HTTP transport and subprocesses")
	}
	// ProxyFromEnvironment snapshots the environment on first use. Isolate this test
	// from other tests' snapshots. No network request is made.
	if os.Getenv("AZCORE_TEST_BINDING_PROXY") == "" {
		t.Setenv("AZCORE_TEST_BINDING_PROXY", "1")
		t.Setenv("HTTPS_PROXY", "https://proxy.invalid")
		t.Setenv("NO_PROXY", "direct.invalid")
		out, err := exec.Command(os.Args[0], "-test.run=^TestTransportPolicyMTLSProxyEnvironment$").CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}
	client := &http.Client{Transport: testTransport(t, nil, nil)}
	require.False(t, canBindWith(t, client, "https://proxied.invalid"))
	require.True(t, canBindWith(t, client, "https://direct.invalid"))
	require.True(t, canBindWith(t, client, "https://localhost"))
}

func TestTransportPolicyMTLSClient(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(server.Close)
	cert := server.TLS.Certificates[0]
	config := server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	config.ClientSessionCache = tls.NewLRUClientSessionCache(1)
	tr := testTransport(t, config, nil)
	tp := &transportPolicy{trans: &http.Client{Transport: tr}}
	client, pool, err := tp.clientFor(&cert)
	require.NoError(t, err)
	bound := pool.tr.TLSClientConfig
	got, err := bound.GetClientCertificate(&tls.CertificateRequestInfo{})
	require.NoError(t, err)
	assert.Same(t, &cert, got)
	assert.Equal(t, tls.RenegotiateOnceAsClient, bound.Renegotiation)
	assert.Equal(t, uint16(tls.VersionTLS12), bound.MaxVersion)
	assert.Nil(t, bound.ClientSessionCache)
	assert.NotNil(t, tr.normal.TLSClientConfig.ClientSessionCache)
	assert.Same(t, config.RootCAs, bound.RootCAs)
	assert.ErrorAs(t, client.CheckRedirect(nil, nil), new(errorinfo.NonRetriable))
	copied := cert
	assert.Same(t, pool, tr.poolFor(&copied), "same leaf and native signer")
	_, shared, err := (&transportPolicy{trans: &http.Client{Transport: tr}}).clientFor(&copied)
	require.NoError(t, err)
	assert.Same(t, pool, shared, "clients with the same transport share bound pools")
	other := testTransport(t, config, nil)
	assert.NotSame(t, pool, other.poolFor(&cert))
	for i := range mtlsTransportsPerBase + 2 {
		copy := cert
		copy.Certificate = [][]byte{{byte(i)}}
		fresh := tr.poolFor(&copy)
		assert.NotSame(t, pool, fresh)
		require.Same(t, pool, tr.poolFor(&cert))
	}
	require.Len(t, tr.pools, mtlsTransportsPerBase)
	assert.Equal(t, byte(3), tr.pools[0].cert.Certificate[0][0], "older rotations must have been evicted")
	assert.Positive(t, pool.tr.IdleConnTimeout, "connections opened after eviction eventually close")

	untrusted := testTransport(t, &tls.Config{RootCAs: x509.NewCertPool()}, nil)
	untrustedClient, _, err := (&transportPolicy{trans: &http.Client{Transport: untrusted}}).clientFor(&cert)
	require.NoError(t, err)
	_, err = untrustedClient.Get(server.URL)
	require.ErrorAs(t, err, new(*tls.CertificateVerificationError))
}

func TestTransportPolicyMTLSKeepsNormalHTTP2(t *testing.T) {
	// Only the certificate-scoped pool should switch to TLS 1.2 and HTTP/1.1.
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	tr := testTransport(t, &tls.Config{RootCAs: server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs}, nil)
	tp := &transportPolicy{trans: &http.Client{Transport: tr}}
	for _, protocol := range []int{2, 1, 2} {
		req, err := NewRequest(t.Context(), http.MethodGet, server.URL)
		require.NoError(t, err)
		if protocol == 1 {
			req.SetOperationValue(MTLSRequest{Certificate: &server.TLS.Certificates[0]})
		}
		res, err := tp.Do(req)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		require.Equal(t, protocol, res.ProtoMajor)
	}
}

func TestTransportPolicyMTLSOverlappingSigners(t *testing.T) {
	tr := testTransport(t, nil, nil)
	a := &tls.Certificate{Certificate: [][]byte{{1}}, PrivateKey: signerHandle{handle: []byte{1}}}
	b := &tls.Certificate{Certificate: a.Certificate, PrivateKey: signerHandle{handle: []byte{2}}}
	first, second := tr.poolFor(a), tr.poolFor(b)
	require.NotSame(t, first, second)
	for _, c := range []*tls.Certificate{b, a, b, a} {
		require.Same(t, map[*tls.Certificate]*mtlsPool{a: first, b: second}[c], tr.poolFor(c))
	}
	for _, p := range []*mtlsPool{first, second} {
		cert, err := p.tr.TLSClientConfig.GetClientCertificate(&tls.CertificateRequestInfo{})
		require.NoError(t, err)
		require.Same(t, p.cert, cert)
	}
}

func TestTransportPolicyMTLSRetiresActivePool(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.(http.Flusher).Flush()
			<-release
		}
		_, _ = io.WriteString(w, "done")
	}))
	defer server.Close()
	defer close(release)
	cert := &server.TLS.Certificates[0]
	tr := testTransport(t, server.Client().Transport.(*http.Transport).TLSClientConfig, nil)
	req, err := NewRequest(context.Background(), http.MethodGet, server.URL)
	require.NoError(t, err)
	req.SetOperationValue(MTLSRequest{Certificate: cert})
	tp := &transportPolicy{trans: &http.Client{Transport: tr}}
	first, err := tp.Do(req)
	require.NoError(t, err)
	defer func() { assert.NoError(t, first.Body.Close()) }()
	var selected weak.Pointer[mtlsPool]
	require.True(t, req.OperationValue(&selected))
	old := selected.Value()
	require.NotNil(t, old)
	RetireMTLSConnection(req, cert)
	second, err := tp.Do(req)
	require.NoError(t, err)
	defer func() { assert.NoError(t, second.Body.Close()) }()
	body, err := io.ReadAll(second.Body)
	require.NoError(t, err)
	require.Equal(t, "done", string(body))
	fresh := tr.poolFor(cert)
	require.NotSame(t, old, fresh)
	tr.retire(old)
	require.Same(t, fresh, tr.poolFor(cert), "late rejections must not retire a new generation")
}
