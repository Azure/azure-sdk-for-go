// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	azlog "github.com/Azure/azure-sdk-for-go/sdk/azcore/log"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	internalattestation "github.com/Azure/azure-sdk-for-go/sdk/azidentity/internal/attestation"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets"
)

const vaultScope = "https://vault.azure.net/.default"

func init() {
	// Diagnostics must go through the fixture, even with AZURE_SDK_GO_LOGGING=all.
	// net/http can also log unsolicited server data through the standard logger.
	azlog.SetListener(nil)
	log.SetOutput(io.Discard)
}

// smokeError contains only fixture-authored diagnostics, never text from an error,
// flag, response or token. SDK errors remain intact inside the SDK pipeline.
type smokeError string

func (e smokeError) Error() string { return string(e) }

func safeDetail(err error) string {
	var local smokeError
	var auth *azidentity.AuthenticationFailedError
	var service *azcore.ResponseError
	var request *url.Error
	var file *os.PathError
	switch {
	case errors.As(err, &local):
		return string(local)
	case errors.As(err, &auth) && auth != nil:
		if auth.RawResponse != nil {
			return "authentication failed: " + httpStatus(auth.RawResponse.StatusCode)
		}
		return "authentication failed"
	case errors.As(err, &service) && service != nil:
		return httpStatus(service.StatusCode)
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline exceeded"
	case errors.Is(err, os.ErrExist):
		return "file already exists"
	case errors.Is(err, os.ErrPermission):
		return "permission denied"
	case errors.As(err, &request):
		return "HTTP request failed"
	case errors.As(err, &file):
		return "file I/O failed"
	default:
		return "details omitted"
	}
}

func httpStatus(code int) string {
	if code < 100 || code > 599 {
		return "HTTP status unavailable"
	}
	return fmt.Sprintf("HTTP %d", code)
}

func stageError(stage string, err error) error {
	return smokeError(stage + ": " + safeDetail(err))
}

type configuration struct {
	vaultURL, secretName           string
	clientID, objectID, resourceID string
	timeout                        time.Duration
	concurrency                    int
	isolationClientID              string
	dac                            bool
	disableMTLSPoP                 bool
	recordSDK                      string
}

func main() {
	os.Exit(command(os.Args[1:], os.Stderr))
}

func command(args []string, stderr io.Writer) int {
	var cfg configuration
	fs := flag.NewFlagSet("mtls-pop-smoke", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // Parse errors echo argument names and values.
	fs.StringVar(&cfg.vaultURL, "vault-url", "", "HTTPS URL of an mTLS PoP-enabled public Azure Key Vault (required)")
	fs.StringVar(&cfg.secretName, "secret-name", "", "Existing secret the managed identity can read (required)")
	fs.StringVar(&cfg.clientID, "client-id", "", "User-assigned identity client ID; omit all identity flags for system-assigned")
	fs.StringVar(&cfg.objectID, "object-id", "", "User-assigned identity object ID (mutually exclusive with other identity flags)")
	fs.StringVar(&cfg.resourceID, "resource-id", "", "User-assigned identity resource ID (mutually exclusive with other identity flags)")
	fs.BoolVar(&cfg.dac, "dac", false, "Use DefaultAzureCredential; requires AZURE_TOKEN_CREDENTIALS=prod and matching AZURE_CLIENT_ID for UAMI")
	fs.BoolVar(&cfg.disableMTLSPoP, "disable-mtls-pop", false, "Run the explicit bearer opt-out control (MIC or DAC) instead of the positive PoP checks")
	fs.IntVar(&cfg.concurrency, "concurrency", 0, "Opt in to shared/multiple-client concurrent reads with 2-8 workers; zero disables")
	fs.StringVar(&cfg.isolationClientID, "isolation-client-id", "", "Opt in to alternating system-assigned and this UAMI client ID; both must read the secret")
	fs.DurationVar(&cfg.timeout, "timeout", 5*time.Minute, "Overall test timeout")
	fs.StringVar(&cfg.recordSDK, "record-sdk", "", "Write a status-only JSON trace of the two positive SDK reads to a new file")
	if err := fs.Parse(args); err == flag.ErrHelp {
		fs.SetOutput(stderr)
		fs.PrintDefaults()
		return 0
	} else if err != nil || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "FAIL: invalid command-line arguments; use -help")
		return 2
	}
	if err := run(context.Background(), cfg); err != nil {
		fmt.Fprintln(stderr, "FAIL:", safeDetail(err))
		return 1
	}
	return 0
}

func run(ctx context.Context, cfg configuration) error {
	if err := cfg.validate(); err != nil {
		return err
	}
	if internalattestation.Registered() != attestationImported {
		return smokeError("attestation activation doesn't match this smoke build's import configuration")
	}
	bearerControl := cfg.disableMTLSPoP || !attestationImported
	if bearerControl && (cfg.concurrency != 0 || cfg.isolationClientID != "") {
		return smokeError("concurrency and identity isolation are positive PoP checks; run bearer controls separately")
	}
	if cfg.disableMTLSPoP && !attestationImported {
		return smokeError("run disable-mtls-pop with the default imported build, and the no-import build without that flag")
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return smokeError("Go build information is unavailable")
	}
	if err := verifyBuild(info); err != nil {
		return err
	}
	if err := checkIMDSEnvironment(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.timeout)
	defer cancel()
	credential, err := newSmokeCredential(cfg)
	if err != nil {
		return stageError("creating credential", err)
	}
	if bearerControl {
		if err := verifyBearerControl(ctx, cfg, credential, nil); err != nil {
			return stageError("bearer control", err)
		}
		if cfg.disableMTLSPoP {
			fmt.Println("PASS: imported integration with explicit opt-out returns bearer tokens and SDK reads remain bearer")
		} else {
			fmt.Println("PASS: no-import control returns bearer tokens and SDK reads remain bearer")
		}
		return nil
	}
	if err := verifySDK(ctx, cfg, credential); err != nil {
		return stageError("automatic SDK mTLS PoP", err)
	}
	fmt.Println("PASS: cold Key Vault SDK reads secret twice with automatic mTLS PoP signaling")
	bearer, err := credential.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{vaultScope}})
	if err != nil {
		return stageError("initial bearer acquisition", err)
	}
	if err := validateBearer(bearer); err != nil {
		return stageError("initial bearer validation", err)
	}
	fmt.Println("PASS: ordinary bearer acquisition returns no binding certificate")

	bound, err := credential.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{vaultScope}, EnableMTLSPoP: true})
	if err != nil {
		return stageError("mTLS PoP acquisition (requires Windows x64, Credential Guard/KeyGuard, and IMDSv2)", err)
	}
	if err := validateBound(bound, time.Now()); err != nil {
		return stageError("mTLS PoP validation", err)
	}
	fmt.Println("PASS: bound token cnf.x5t#S256 matches the binding certificate")

	target := strings.TrimRight(cfg.vaultURL, "/") + "/secrets/" + url.PathEscape(cfg.secretName) + "?api-version=7.4"
	if err := verifyResource(ctx, target, bound, nil); err != nil {
		return err
	}
	fmt.Println("PASS: direct mTLS resource request succeeds; same token without certificate returns MissingClientCertificate")

	bearer, err = credential.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{vaultScope}})
	if err != nil {
		return stageError("bearer acquisition after mTLS PoP", err)
	}
	if err := validateBearer(bearer); err != nil {
		return stageError("bearer validation after mTLS PoP", err)
	}
	fmt.Println("PASS: bearer acquisition remains unbound after mTLS PoP acquisition")

	if cfg.concurrency > 0 {
		if err := verifySDKConcurrency(ctx, cfg, credential, nil); err != nil {
			return stageError("concurrent SDK mTLS PoP", err)
		}
		fmt.Printf("PASS: %d concurrent reads with one client and with two clients sharing a credential\n", cfg.concurrency)
	}
	if cfg.isolationClientID != "" {
		var credentials [2]azcore.TokenCredential
		for i, id := range []azidentity.ManagedIDKind{nil, azidentity.ClientID(cfg.isolationClientID)} {
			credentials[i], err = azidentity.NewManagedIdentityCredential(&azidentity.ManagedIdentityCredentialOptions{
				ID: id,
			})
			if err != nil {
				return stageError(fmt.Sprintf("creating identity-isolation credential #%d", i+1), err)
			}
		}
		if err := verifyIdentityIsolation(ctx, cfg, credentials, nil); err != nil {
			return stageError("identity isolation", err)
		}
		fmt.Println("PASS: alternating system-assigned/UAMI SDK reads retain distinct token identities")
	}
	fmt.Println("PASS: all mTLS PoP smoke checks")
	return nil
}

func (c configuration) validate() error {
	if c.recordSDK != "" && (c.disableMTLSPoP || !attestationImported) {
		return smokeError("record-sdk requires the positive PoP mode")
	}
	u, err := url.Parse(c.vaultURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return smokeError("vault-url must be an HTTPS origin without credentials, path, query, or fragment")
	}
	if c.secretName == "" || strings.ContainsAny(c.secretName, "/\\?#") || c.timeout <= 0 {
		return smokeError("secret-name must be a nonempty secret name and timeout must be positive")
	}
	selectors := 0
	for _, id := range []string{c.clientID, c.objectID, c.resourceID} {
		if id != "" {
			selectors++
		}
	}
	if selectors > 1 {
		return smokeError("specify at most one of client-id, object-id, and resource-id")
	}
	if c.concurrency != 0 && (c.concurrency < 2 || c.concurrency > 8) {
		return smokeError("concurrency must be zero (disabled) or between 2 and 8")
	}
	if c.dac && (c.objectID != "" || c.resourceID != "" || c.isolationClientID != "") {
		return smokeError("dac supports only client-id selection; run identity isolation separately without dac")
	}
	return nil
}

func newSmokeCredential(cfg configuration) (azcore.TokenCredential, error) {
	if !cfg.dac {
		return azidentity.NewManagedIdentityCredential(&azidentity.ManagedIdentityCredentialOptions{
			ID: cfg.identity(), DisableMTLSPoP: cfg.disableMTLSPoP,
		})
	}
	if err := validateDACEnvironment(cfg); err != nil {
		return nil, err
	}
	return azidentity.NewDefaultAzureCredential(&azidentity.DefaultAzureCredentialOptions{DisableMTLSPoP: cfg.disableMTLSPoP})
}

func checkIMDSEnvironment() error {
	for _, name := range []string{
		"IDENTITY_ENDPOINT", "IDENTITY_HEADER", "IDENTITY_SERVER_THUMBPRINT",
		"IMDS_ENDPOINT", "MSI_ENDPOINT", "MSI_SECRET", "AZURE_POD_IDENTITY_AUTHORITY_HOST",
		"MSAL_MI_DISABLE_IMDS_V2",
	} {
		if os.Getenv(name) != "" {
			return smokeError(name + " is set; run from a clean Azure VM environment using native IMDS")
		}
	}
	return nil
}

func validateDACEnvironment(cfg configuration) error {
	if os.Getenv("AZURE_TOKEN_CREDENTIALS") != "prod" {
		return smokeError("dac requires AZURE_TOKEN_CREDENTIALS=prod to exercise probing without developer-credential fallback")
	}
	for _, name := range []string{
		"AZURE_TENANT_ID", "AZURE_CLIENT_SECRET", "AZURE_CLIENT_CERTIFICATE_PATH",
		"AZURE_USERNAME", "AZURE_PASSWORD", "AZURE_FEDERATED_TOKEN_FILE",
	} {
		if os.Getenv(name) != "" {
			return smokeError(name + " is set; dac smoke requires EnvironmentCredential and WorkloadIdentityCredential to be unconfigured")
		}
	}
	id, set := os.LookupEnv("AZURE_CLIENT_ID")
	if cfg.clientID == "" && set {
		return smokeError("unset AZURE_CLIENT_ID for system-assigned dac smoke")
	}
	if cfg.clientID != "" && (!set || !strings.EqualFold(id, cfg.clientID)) {
		return smokeError("AZURE_CLIENT_ID must match client-id for UAMI dac smoke")
	}
	return nil
}

func (c configuration) identity() azidentity.ManagedIDKind {
	switch {
	case c.clientID != "":
		return azidentity.ClientID(c.clientID)
	case c.objectID != "":
		return azidentity.ObjectID(c.objectID)
	case c.resourceID != "":
		return azidentity.ResourceID(c.resourceID)
	default:
		return nil
	}
}

func verifyBuild(info *debug.BuildInfo) error {
	// azsecrets enables PoP by installing keyvault/internal's token binding policy; a released
	// version without it stays bearer-only against the local keyvault/internal
	for _, name := range []string{"azcore", "azidentity", "internal", "security/keyvault/azsecrets", "security/keyvault/internal"} {
		path := "github.com/Azure/azure-sdk-for-go/sdk/" + name
		local := false
		for _, dep := range info.Deps {
			if dep.Path == path && dep.Replace != nil && dep.Replace.Path != "" &&
				(dep.Replace.Version == "" || dep.Replace.Version == "(devel)") {
				local = true
				break
			}
		}
		if !local {
			return smokeError("build verification: missing local replacement for " + strings.ReplaceAll(name, "/", " "))
		}
	}
	return nil
}

func validateBearer(token azcore.AccessToken) error {
	if token.Token == "" || !token.ExpiresOn.After(time.Now()) || token.BindingCertificate != nil {
		return smokeError("bearer acquisition must return a nonempty, unexpired token without a binding certificate")
	}
	return nil
}

func validateBound(token azcore.AccessToken, now time.Time) error {
	cert := token.BindingCertificate
	if token.Token == "" || !token.ExpiresOn.After(now) || cert == nil || len(cert.Certificate) == 0 || cert.PrivateKey == nil {
		return smokeError("mTLS PoP must return a nonempty, unexpired token and a binding certificate with a private key")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return smokeError("parsing binding certificate failed")
	}
	if now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return smokeError("binding certificate isn't currently valid")
	}
	signer, ok := cert.PrivateKey.(crypto.Signer)
	if !ok {
		return smokeError("binding private key doesn't implement crypto.Signer")
	}
	publicKey, err := x509.MarshalPKIXPublicKey(signer.Public())
	if err != nil {
		return smokeError("marshaling binding public key failed")
	}
	if !bytes.Equal(publicKey, leaf.RawSubjectPublicKeyInfo) {
		return smokeError("binding private key doesn't match the leaf certificate")
	}
	payload, err := tokenPayload(token.Token)
	if err != nil {
		return err
	}
	var claims struct {
		Confirmation struct {
			Thumbprint string `json:"x5t#S256"`
		} `json:"cnf"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return smokeError("decoding bound token claims failed")
	}
	hash := sha256.Sum256(leaf.Raw)
	thumbprint := base64.RawURLEncoding.EncodeToString(hash[:])
	if claims.Confirmation.Thumbprint != thumbprint {
		return smokeError("bound token cnf.x5t#S256 is missing or doesn't match the binding certificate")
	}
	return nil
}

func tokenPayload(token string) ([]byte, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, smokeError("access token isn't a three-part JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, smokeError("decoding token payload failed")
	}
	return payload, nil
}

type tokenIdentity struct {
	clientID, objectID, tenantID string
}

func readTokenIdentity(token string) (tokenIdentity, error) {
	payload, err := tokenPayload(token)
	if err != nil {
		return tokenIdentity{}, err
	}
	var claims struct {
		AppID    string `json:"appid"`
		AZP      string `json:"azp"`
		ObjectID string `json:"oid"`
		TenantID string `json:"tid"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return tokenIdentity{}, smokeError("decoding token identity claims failed")
	}
	if claims.AppID == "" {
		claims.AppID = claims.AZP
	}
	if claims.AppID == "" || claims.ObjectID == "" || claims.TenantID == "" {
		return tokenIdentity{}, smokeError("token identity requires appid/azp, oid, and tid claims")
	}
	if claims.AZP != "" && !strings.EqualFold(claims.AppID, claims.AZP) {
		return tokenIdentity{}, smokeError("token appid and azp claims disagree")
	}
	return tokenIdentity{strings.ToLower(claims.AppID), strings.ToLower(claims.ObjectID), strings.ToLower(claims.TenantID)}, nil
}

func newResourceClient(cert *tls.Certificate, roots *x509.CertPool) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			TLSClientConfig: &tls.Config{
				RootCAs:       roots,
				MinVersion:    tls.VersionTLS12,
				MaxVersion:    tls.VersionTLS12,
				Renegotiation: tls.RenegotiateOnceAsClient,
				// Key Vault asks for the certificate after reading the authorization header.
				GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
					if cert == nil {
						return &tls.Certificate{}, nil
					}
					return cert, nil
				},
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return smokeError("redirects aren't permitted for mTLS PoP")
		},
	}
}

func resourceGET(ctx context.Context, client *http.Client, target, token string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, nil, stageError("creating resource request", err)
	}
	req.Header.Set("Authorization", "mtls_pop "+token)
	req.Header.Set("x-ms-tokenboundauth", "true")
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, stageError("sending resource request", err)
	}
	defer resp.Body.Close()
	const maxBody = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return resp.StatusCode, nil, stageError("reading resource response ("+httpStatus(resp.StatusCode)+")", err)
	}
	if len(body) > maxBody {
		return resp.StatusCode, nil, smokeError("resource response exceeds 1 MiB")
	}
	return resp.StatusCode, body, nil
}

func verifyResource(ctx context.Context, target string, token azcore.AccessToken, roots *x509.CertPool) error {
	client := newResourceClient(token.BindingCertificate, roots)
	defer client.CloseIdleConnections()
	status, _, err := resourceGET(ctx, client, target, token.Token)
	if err != nil {
		return stageError("direct bound resource request", err)
	}
	if status != http.StatusOK {
		return smokeError("direct bound resource request: " + httpStatus(status) + ", want 200; check vault opt-in, RBAC, network access, and secret name")
	}
	// A separate transport prevents the negative request from reusing an authenticated connection.
	withoutCert := newResourceClient(nil, roots)
	defer withoutCert.CloseIdleConnections()
	status, body, err := resourceGET(ctx, withoutCert, target, token.Token)
	if err != nil {
		return stageError("missing-certificate request failed without an HTTP rejection; this isn't proof of binding", err)
	}
	return validateRejection(status, body)
}

func validateRejection(status int, body []byte) error {
	if status < 400 || status >= 500 || !bytes.Contains(body, []byte("MissingClientCertificate")) {
		return smokeError("missing-certificate request: " + httpStatus(status) + " without the required 4xx/MissingClientCertificate rejection")
	}
	return nil
}

type checkedCredential struct {
	credential azcore.TokenCredential
	calls      atomic.Int32
	identity   *tokenIdentity
	clientID   string
	bearer     bool
}

func (c *checkedCredential) GetToken(ctx context.Context, options policy.TokenRequestOptions) (azcore.AccessToken, error) {
	if !options.EnableMTLSPoP {
		return azcore.AccessToken{}, smokeError("SDK didn't propagate EnableMTLSPoP to the credential")
	}
	token, err := c.credential.GetToken(ctx, options)
	if err != nil {
		return azcore.AccessToken{}, err
	}
	if c.bearer {
		if err := validateBearer(token); err != nil {
			return azcore.AccessToken{}, err
		}
	} else {
		if err := validateBound(token, time.Now()); err != nil {
			return azcore.AccessToken{}, err
		}
	}
	if c.identity != nil || c.clientID != "" {
		got, err := readTokenIdentity(token.Token)
		if err != nil {
			return azcore.AccessToken{}, err
		}
		if c.identity != nil && got != *c.identity {
			return azcore.AccessToken{}, smokeError("credential returned a token for a different identity")
		}
		if c.clientID != "" && !strings.EqualFold(got.clientID, c.clientID) {
			return azcore.AccessToken{}, smokeError("credential returned a token for a different managed identity client ID")
		}
	}
	c.calls.Add(1)
	return token, nil
}

func verifySDK(ctx context.Context, cfg configuration, credential azcore.TokenCredential) error {
	checked := &checkedCredential{credential: credential, clientID: cfg.clientID}
	var trace sdkTrace
	var opts azsecrets.ClientOptions
	if cfg.recordSDK != "" {
		opts.PerRetryPolicies = []policy.Policy{&trace}
	}
	client, err := newSecretClient(cfg, checked, &opts)
	if err != nil {
		return err
	}
	for i := 1; i <= 2; i++ {
		if err := readSecret(ctx, client, cfg.secretName); err != nil {
			return stageError(fmt.Sprintf("GetSecret #%d", i), err)
		}
	}
	if checked.calls.Load() == 0 {
		return smokeError("SDK resource calls never requested a bound token")
	}
	if cfg.recordSDK != "" {
		return recordTrace(trace, cfg.recordSDK, "GetSecret")
	}
	return nil
}

func recordTrace(trace sdkTrace, path, operation string) error {
	if err := trace.write(path, operation); err != nil {
		return stageError("recording SDK trace", err)
	}
	return nil
}

func verifyBearerControl(ctx context.Context, cfg configuration, credential azcore.TokenCredential, options *azsecrets.ClientOptions) error {
	for _, requestPoP := range []bool{false, true} {
		token, err := credential.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{vaultScope}, EnableMTLSPoP: requestPoP})
		if err != nil {
			return stageError("direct control acquisition", err)
		}
		if err := validateBearer(token); err != nil {
			return err
		}
	}
	cp := azsecrets.ClientOptions{}
	if options != nil {
		cp = *options
	}
	observer := &bearerControlPolicy{}
	cp.PerRetryPolicies = append(slices.Clone(cp.PerRetryPolicies), observer)
	checked := &checkedCredential{credential: credential, clientID: cfg.clientID, bearer: true}
	client, err := newSecretClient(cfg, checked, &cp)
	if err != nil {
		return err
	}
	for i := 1; i <= 2; i++ {
		if err := readSecret(ctx, client, cfg.secretName); err != nil {
			return stageError(fmt.Sprintf("control GetSecret #%d", i), err)
		}
	}
	if checked.calls.Load() == 0 || observer.anonymous != 1 || observer.authenticated != 2 {
		return smokeError("bearer control didn't observe one cold challenge and two authenticated SDK reads")
	}
	return nil
}

type bearerControlPolicy struct {
	anonymous, authenticated int
}

func (p *bearerControlPolicy) Do(req *policy.Request) (*http.Response, error) {
	if req.Raw().Header.Get("x-ms-tokenboundauth") != "" {
		return nil, smokeError("bearer control unexpectedly sent a token-binding header")
	}
	if authorization := req.Raw().Header.Get("Authorization"); authorization == "" {
		p.anonymous++
	} else {
		if !strings.HasPrefix(authorization, "Bearer ") {
			return nil, smokeError("bearer control unexpectedly sent non-bearer authorization")
		}
		p.authenticated++
	}
	return req.Next()
}

func newSecretClient(cfg configuration, credential azcore.TokenCredential, options *azsecrets.ClientOptions) (*azsecrets.Client, error) {
	cp := azsecrets.ClientOptions{}
	if options != nil {
		cp = *options
	}
	cp.Retry.MaxRetries = -1
	client, err := azsecrets.NewClient(cfg.vaultURL, credential, &cp)
	if err != nil {
		return nil, stageError("creating Secrets client", err)
	}
	return client, nil
}

func readSecret(ctx context.Context, client *azsecrets.Client, name string) error {
	_, err := client.GetSecret(ctx, name, "", nil)
	if err != nil {
		return smokeError(safeDetail(err))
	}
	return nil
}

func verifySDKConcurrency(ctx context.Context, cfg configuration, credential azcore.TokenCredential, options *azsecrets.ClientOptions) error {
	checked := &checkedCredential{credential: credential}
	for _, clientCount := range []int{1, 2} {
		clients := make([]*azsecrets.Client, clientCount)
		for i := range clients {
			client, err := newSecretClient(cfg, checked, options)
			if err != nil {
				return err
			}
			clients[i] = client
		}
		if err := readSecret(ctx, clients[0], cfg.secretName); err != nil {
			return stageError(fmt.Sprintf("%d-client baseline", clientCount), err)
		}
		cx, cancel := context.WithCancel(ctx)
		var wg sync.WaitGroup
		var first sync.Once
		var failure error
		start := make(chan struct{})
		for i := range cfg.concurrency {
			wg.Go(func() {
				<-start
				if err := readSecret(cx, clients[i%len(clients)], cfg.secretName); err != nil {
					first.Do(func() {
						failure = stageError(fmt.Sprintf("%d-client read #%d", clientCount, i+1), err)
						cancel()
					})
				}
			})
		}
		close(start)
		wg.Wait()
		cancel()
		if failure != nil {
			return failure
		}
	}
	if checked.calls.Load() == 0 {
		return smokeError("concurrent SDK reads never requested a bound token")
	}
	return nil
}

func verifyIdentityIsolation(ctx context.Context, cfg configuration, credentials [2]azcore.TokenCredential, options *azsecrets.ClientOptions) error {
	var identities [2]tokenIdentity
	var checked [2]*checkedCredential
	for i, credential := range credentials {
		checked[i] = &checkedCredential{credential: credential}
		token, err := checked[i].GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{vaultScope}, EnableMTLSPoP: true})
		if err != nil {
			return stageError(fmt.Sprintf("identity #%d baseline", i+1), err)
		}
		identities[i], err = readTokenIdentity(token.Token)
		if err != nil {
			return err
		}
		checked[i].identity = &identities[i]
	}
	if !strings.EqualFold(identities[1].clientID, cfg.isolationClientID) {
		return smokeError("UAMI token doesn't match isolation-client-id")
	}
	if identities[0].clientID == identities[1].clientID || identities[0].objectID == identities[1].objectID {
		return smokeError("system-assigned and UAMI tokens must identify different principals")
	}
	if identities[0].tenantID != identities[1].tenantID {
		return smokeError("system-assigned and UAMI tokens must belong to the same tenant")
	}
	var clients [2]*azsecrets.Client
	for i := range clients {
		client, err := newSecretClient(cfg, checked[i], options)
		if err != nil {
			return err
		}
		clients[i] = client
	}
	for round := range 2 {
		for i := range clients {
			// Reenter each credential even when the SDK's own token cache is warm.
			if _, err := checked[i].GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{vaultScope}, EnableMTLSPoP: true}); err != nil {
				return stageError(fmt.Sprintf("identity #%d round #%d", i+1, round+1), err)
			}
			if err := readSecret(ctx, clients[i], cfg.secretName); err != nil {
				return stageError(fmt.Sprintf("identity #%d SDK round #%d", i+1, round+1), err)
			}
		}
	}
	return nil
}
