// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package exported

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/tls"
	"errors"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"weak"

	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
	aztransport "github.com/Azure/azure-sdk-for-go/sdk/internal/transport"
)

// MTLSRequest records the binding certificate of the token authorizing a request.
type MTLSRequest struct {
	Certificate *tls.Certificate
}

// RetireMTLSConnection removes the pool that sent the rejected binding, even
// when the caller doesn't retry. An in-flight request may finish on the old pool.
func RetireMTLSConnection(req *Request, cert *tls.Certificate) {
	var last weak.Pointer[mtlsPool]
	if req.OperationValue(&last) {
		if pool := last.Value(); pool != nil && pool.matches(cert) {
			pool.owner.retire(pool)
		}
	}
}

const mtlsTransportsPerBase = 8

// Only clone transports built by the SDK. Transport.Clone cannot copy handlers installed
// by RegisterProtocol. Even http.DefaultTransport may have such a handler for "https".
var sdkTransportTemplate = aztransport.DefaultHTTPClient.Transport.(*http.Transport).Clone()

type tokenBindingTransport struct {
	normal     *http.Transport
	boundProxy func(*http.Request) (*url.URL, error)
	// bindErr records incompatibilities before net/http initializes the normal transport's HTTP/2 settings.
	bindErr error

	mu    sync.Mutex
	pools []*mtlsPool // least to most recently used
}

// NewTokenBindingTransport creates a transport owned by the SDK, with private certificate-scoped pools.
func NewTokenBindingTransport(config *tls.Config, proxy func(*http.Request) (*url.URL, error)) http.RoundTripper {
	tr := sdkTransportTemplate.Clone()
	if config != nil {
		tr.TLSClientConfig = config.Clone()
		// net/http can append to NextProtos during HTTP/2 initialization.
		tr.TLSClientConfig.NextProtos = slices.Clone(config.NextProtos)
	}
	if proxy != nil {
		tr.Proxy = proxy
	}
	return &tokenBindingTransport{normal: tr, boundProxy: checkedProxy(tr.Proxy), bindErr: checkBindingTLS(tr.TLSClientConfig)}
}

func checkBindingTLS(config *tls.Config) error {
	if runtime.GOOS == "js" {
		// Browser net/http uses Fetch, not the SDK transport's TLS configuration.
		return errors.New("mTLS PoP isn't supported by the browser transport")
	}
	if config.MinVersion > tls.VersionTLS12 || (config.MaxVersion != 0 && config.MaxVersion < tls.VersionTLS12) ||
		config.EncryptedClientHelloConfigList != nil {
		return errors.New("mTLS PoP requires TLS 1.2 without ECH")
	}
	if len(config.NextProtos) > 0 && !slices.Contains(config.NextProtos, "http/1.1") {
		return errors.New("mTLS PoP requires HTTP/1.1")
	}
	if config.CipherSuites != nil {
		// Go ignores TLS 1.3 suites in this list: only configurable TLS 1.2 suites count.
		for _, suites := range [][]*tls.CipherSuite{tls.CipherSuites(), tls.InsecureCipherSuites()} {
			for _, suite := range suites {
				if slices.Contains(suite.SupportedVersions, uint16(tls.VersionTLS12)) && slices.Contains(config.CipherSuites, suite.ID) {
					return nil
				}
			}
		}
		return errors.New("mTLS PoP requires a TLS 1.2 cipher suite")
	}
	return nil
}

func (t *tokenBindingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.normal.RoundTrip(req)
}

func (t *tokenBindingTransport) CloseIdleConnections() {
	t.normal.CloseIdleConnections()
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, pool := range t.pools {
		pool.tr.CloseIdleConnections()
	}
}

func (tp *transportPolicy) bindingTransport() (*http.Client, *tokenBindingTransport) {
	if client, ok := tp.trans.(*http.Client); ok && client != nil {
		if base, ok := client.Transport.(*tokenBindingTransport); ok {
			return client, base
		}
	}
	return nil, nil
}

// CanBind checks the route before token acquisition. If a proxy policy depends on request
// headers (which may not yet include authorization), the send-time decision is authoritative.
func CanBind(req *Request) bool {
	if n := len(req.policies); n > 0 && strings.EqualFold(req.Raw().URL.Scheme, "https") {
		if tp, ok := req.policies[n-1].(*transportPolicy); ok {
			if _, t := tp.bindingTransport(); t != nil && t.bindErr == nil {
				_, err := t.boundProxy(req.Raw())
				return err == nil
			}
		}
	}
	return false
}

// checkedProxy wraps the derived http.Transport's Proxy callback. net/http dials *this*
// result; it never calls the caller's proxy policy again to re-resolve a checked route.
func checkedProxy(resolve func(*http.Request) (*url.URL, error)) func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		proxy, err := resolve(req)
		if err != nil {
			return nil, errorinfo.NonRetriableError(err)
		}
		if proxy == nil {
			return nil, nil
		}
		route := *proxy
		switch route.Scheme {
		case "http", "socks5", "socks5h":
			return &route, nil
		default:
			// net/http uses TLSClientConfig for both legs of an HTTPS proxy connection.
			return nil, errorinfo.NonRetriableError(errors.New("mTLS PoP doesn't support this proxy scheme"))
		}
	}
}

type mtlsPool struct {
	cert  *tls.Certificate // immutable, including the signer used by every handshake on this pool
	tr    *http.Transport
	owner *tokenBindingTransport
}

var errBoundRedirect = errorinfo.NonRetriableError(errors.New("redirects aren't permitted for mTLS PoP"))

func (p *mtlsPool) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := p.tr.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	// Refuse at the response boundary. http.Client can fail parsing a Location or
	// reopening the body before calling CheckRedirect; that mustn't replay a completed send.
	switch res.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		if res.Header.Get("Location") != "" {
			_ = res.Body.Close() // A close error must not replace the non-retriable redirect error.
			return nil, errBoundRedirect
		}
	}
	return res, nil
}

// Same-leaf certificates can have independently valid (or closed) OS key handles. Never swap
// the signer under an outstanding request. For Go pointer keys it's safe to share copies;
// for opaque signers (including non-comparable values), use certificate instance identity.
func (p *mtlsPool) matches(cert *tls.Certificate) bool {
	if p.cert == cert {
		return true
	}
	switch k := cert.PrivateKey.(type) {
	case *rsa.PrivateKey:
		if k != p.cert.PrivateKey {
			return false
		}
	case *ecdsa.PrivateKey:
		if k != p.cert.PrivateKey {
			return false
		}
	default:
		return false
	}
	return slices.EqualFunc(p.cert.Certificate, cert.Certificate, slices.Equal[[]byte]) &&
		slices.Equal(p.cert.SupportedSignatureAlgorithms, cert.SupportedSignatureAlgorithms) &&
		slices.Equal(p.cert.OCSPStaple, cert.OCSPStaple) &&
		slices.EqualFunc(p.cert.SignedCertificateTimestamps, cert.SignedCertificateTimestamps, slices.Equal[[]byte])
}

func (tp *transportPolicy) clientFor(cert *tls.Certificate) (*http.Client, *mtlsPool, error) {
	if cert == nil || len(cert.Certificate) == 0 || len(cert.Certificate[0]) == 0 {
		return nil, nil, errors.New("mTLS PoP requires a certificate with a private key")
	}
	if signer, ok := cert.PrivateKey.(crypto.Signer); !ok || signer == nil {
		return nil, nil, errors.New("mTLS PoP requires a private key that implements crypto.Signer")
	}
	client, base := tp.bindingTransport()
	if base == nil {
		return nil, nil, errors.New("mTLS PoP requires the default SDK transport or an *http.Client using runtime.NewTokenBindingTransport")
	} else if base.bindErr != nil {
		return nil, nil, base.bindErr
	}
	pool := base.poolFor(cert)
	bound := *client
	bound.Transport = pool
	bound.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errBoundRedirect
	}
	return &bound, pool, nil
}

func (t *tokenBindingTransport) poolFor(cert *tls.Certificate) *mtlsPool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, p := range t.pools {
		if p.matches(cert) {
			copy(t.pools[i:], t.pools[i+1:])
			t.pools[len(t.pools)-1] = p
			return p
		}
	}
	if len(t.pools) == mtlsTransportsPerBase {
		t.pools[0].tr.CloseIdleConnections()
		t.pools = slices.Delete(t.pools, 0, 1)
	}
	// Clone synchronizes with net/http's lazy HTTP/2 initialization. This transport was
	// created here and never exposed to callers. Its finite SDK idle timeout also bounds
	// connections that finish after the pool is retired.
	tr := t.normal.Clone()
	tr.Proxy = t.boundProxy
	config := tr.TLSClientConfig
	// crypto/tls requires TLS 1.2 for client renegotiation (used by Key Vault), which
	// HTTP/2 forbids. Session resumption must not cross a binding or pool generation.
	config.MinVersion, config.MaxVersion = tls.VersionTLS12, tls.VersionTLS12
	config.Renegotiation = tls.RenegotiateOnceAsClient
	config.Certificates = nil
	config.ClientSessionCache = nil
	config.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return cert, nil }
	config.NextProtos = []string{"http/1.1"}
	tr.ForceAttemptHTTP2 = false
	tr.TLSNextProto = nil
	tr.Protocols = new(http.Protocols)
	tr.Protocols.SetHTTP1(true)
	p := &mtlsPool{tr: tr, cert: cert, owner: t}
	t.pools = append(t.pools, p)
	return p
}

// retire removes precisely the pool that sent the rejected request. An old or duplicate
// rejection must not invalidate a later generation, or a different customer's signer.
func (t *tokenBindingTransport) retire(pool *mtlsPool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if i := slices.Index(t.pools, pool); i >= 0 {
		t.pools = slices.Delete(t.pools, i, i+1)
		pool.tr.CloseIdleConnections()
	}
}
