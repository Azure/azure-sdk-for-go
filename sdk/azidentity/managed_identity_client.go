// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azidentity

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	azruntime "github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity/internal/attestation"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/log"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/transport"
	msalerrors "github.com/AzureAD/microsoft-authentication-library-for-go/apps/errors"
	"github.com/AzureAD/microsoft-authentication-library-for-go/apps/managedidentity"
)

const (
	arcIMDSEndpoint          = "IMDS_ENDPOINT"
	defaultIdentityClientID  = "DEFAULT_IDENTITY_CLIENT_ID"
	identityEndpoint         = "IDENTITY_ENDPOINT"
	identityHeader           = "IDENTITY_HEADER"
	identityServerThumbprint = "IDENTITY_SERVER_THUMBPRINT"
	headerMetadata           = "Metadata"
	imdsEndpoint             = "http://169.254.169.254/metadata/identity/oauth2/token"
	miResID                  = "mi_res_id"
	msiEndpoint              = "MSI_ENDPOINT"
	msiSecret                = "MSI_SECRET"
	azureArcAPIVersion       = "2020-06-01"
	qpClientID               = "client_id"
	serviceFabricAPIVersion  = "2019-07-01-preview"
)

const (
	imdsProbeTimeout = time.Second
	// attestedIMDSProbeTimeout bounds DefaultAzureCredential's probe when the attestation integration is
	// imported. That probe uses MSAL's capability discovery, which on IMDSv2 hosts provisions the binding
	// key and can wait up to 10 seconds for a cross-process lock on it.
	attestedIMDSProbeTimeout = 10 * time.Second
	// bindingRecheckInterval caps the RefreshOn of a bearer token acquired because capability discovery
	// may have failed transiently (see GetToken)
	bindingRecheckInterval = 5 * time.Minute
)

// keyGuardOS is whether KeyGuard binding is possible on this OS. It's a variable so tests can set it.
var keyGuardOS = runtime.GOOS == "windows"

type managedIdentityClient struct {
	azClient                      *azcore.Client
	imds, probeIMDS, userAssigned bool
	// chained indicates whether the client is part of a credential chain. If true, the client will return
	// a credentialUnavailableError instead of an AuthenticationFailedError for an unexpected IMDS response.
	chained    bool
	msalClient msalManagedIdentityClient
	// configurableClient is set when a source (Service Fabric or mTLS) requires MSAL to
	// configure the transport. MSAL applies certificate pinning and the redirect policy via
	// ConfigureClient, preserving the azcore pipeline's middleware. Its client field holds the
	// caller-supplied base until ConfigureClient replaces it with the augmented client.
	configurableClient configurableClient
	clientOptions      azcore.ClientOptions
	// ownsClient is true when ConfigureClient installed a client MSAL built, rather than a caller's base
	// client that other code may share. Only an owned client's idle connections may be closed.
	ownsClient           bool
	attestationAvailable func() bool
	disableMTLSPoP       bool
	// bindableTransport is whether MSAL can derive mTLS clients from the caller's transport
	bindableTransport bool
}

// setIMDSRetryOptionDefaults sets zero-valued fields to default values appropriate for IMDS
func setIMDSRetryOptionDefaults(o *policy.RetryOptions) {
	if o.MaxRetries == 0 {
		o.MaxRetries = 6
	}
	if o.MaxRetryDelay == 0 {
		o.MaxRetryDelay = 25 * time.Second
	}
	if o.RetryDelay == 0 {
		o.RetryDelay = 2 * time.Second
	}
	if o.StatusCodes == nil {
		o.StatusCodes = []int{
			// IMDS docs recommend retrying 404, 410, 429 and 5xx
			// https://learn.microsoft.com/entra/identity/managed-identities-azure-resources/how-to-use-vm-token#error-handling
			http.StatusNotFound,                      // 404
			http.StatusGone,                          // 410
			http.StatusTooManyRequests,               // 429
			http.StatusInternalServerError,           // 500
			http.StatusNotImplemented,                // 501
			http.StatusBadGateway,                    // 502
			http.StatusServiceUnavailable,            // 503
			http.StatusGatewayTimeout,                // 504
			http.StatusHTTPVersionNotSupported,       // 505
			http.StatusVariantAlsoNegotiates,         // 506
			http.StatusInsufficientStorage,           // 507
			http.StatusLoopDetected,                  // 508
			http.StatusNotExtended,                   // 510
			http.StatusNetworkAuthenticationRequired, // 511
		}
	}
	if o.TryTimeout == 0 {
		o.TryTimeout = 1 * time.Minute
	}
}

// newManagedIdentityClient creates a new instance of the ManagedIdentityClient with the ManagedIdentityCredentialOptions
// that are passed into it along with a default pipeline.
// options: ManagedIdentityCredentialOptions configure policies for the pipeline and the authority host that
// will be used to retrieve tokens and authenticate
func newManagedIdentityClient(options *ManagedIdentityCredentialOptions) (*managedIdentityClient, error) {
	if options == nil {
		options = &ManagedIdentityCredentialOptions{}
	}
	cp := options.ClientOptions
	// NewMtlsClient builds pipelines from these options after construction, so they mustn't share
	// slices the caller can modify
	cp.PerCallPolicies = slices.Clone(cp.PerCallPolicies)
	cp.PerRetryPolicies = slices.Clone(cp.PerRetryPolicies)
	cp.Logging.AllowedHeaders = slices.Clone(cp.Logging.AllowedHeaders)
	cp.Logging.AllowedQueryParams = slices.Clone(cp.Logging.AllowedQueryParams)
	cp.Retry.StatusCodes = slices.Clone(cp.Retry.StatusCodes)
	c := managedIdentityClient{
		attestationAvailable: attestation.Registered,
		bindableTransport:    mtlsTransportSupported(cp.Transport),
		disableMTLSPoP:       options.DisableMTLSPoP,
	}
	source, err := managedidentity.GetSource()
	if err != nil {
		return nil, err
	}
	env := string(source)
	if source == managedidentity.DefaultToIMDS {
		env = "IMDS"
		c.imds = true
		c.probeIMDS = options.dac
		setIMDSRetryOptionDefaults(&cp.Retry)
	}
	c.clientOptions = cp

	if source == managedidentity.ServiceFabric {
		if cp.Transport != nil {
			// This source has MSAL pin the base client, so a caller-supplied Transport must be an
			// *http.Client MSAL can clone. Any other transporter can't be pinned, so fail closed
			// rather than send credentials unpinned.
			base, ok := cp.Transport.(*http.Client)
			if !ok {
				return nil, errors.New(credNameManagedIdentity + ": Service Fabric managed identity requires ClientOptions.Transport to be an *http.Client")
			}
			c.configurableClient.client = base
		}
		// Install a client MSAL configures (see ConfigureClient) at the bottom of the pipeline,
		// so certificate verification and the redirect policy apply without discarding middleware.
		cp.Transport = &c.configurableClient
	}

	c.azClient, err = azcore.NewClient(module, version, azruntime.PipelineOptions{
		Tracing: azruntime.TracingOptions{
			Namespace: traceNamespace,
		},
	}, &cp)
	if err != nil {
		return nil, err
	}

	id := managedidentity.SystemAssigned()
	if options.ID != nil {
		c.userAssigned = true
		switch s := options.ID.String(); options.ID.idKind() {
		case miClientID:
			id = managedidentity.UserAssignedClientID(s)
		case miObjectID:
			id = managedidentity.UserAssignedObjectID(s)
		case miResourceID:
			id = managedidentity.UserAssignedResourceID(s)
		}
	}
	msalClient, err := managedidentity.New(id, managedidentity.WithHTTPClient(&c), managedidentity.WithRetryPolicyDisabled())
	if err != nil {
		return nil, err
	}
	c.msalClient = &msalClient

	if log.Should(EventAuthentication) {
		msg := fmt.Sprintf("%s will use %s managed identity", credNameManagedIdentity, env)
		if options.ID != nil {
			kind := "client"
			switch options.ID.(type) {
			case ObjectID:
				kind = "object"
			case ResourceID:
				kind = "resource"
			}
			msg += fmt.Sprintf(" with %s ID %q", kind, options.ID.String())
		}
		log.Write(EventAuthentication, msg)
	}

	return &c, nil
}

func (c *managedIdentityClient) CloseIdleConnections() {
	if c.ownsClient {
		c.configurableClient.client.CloseIdleConnections()
	}
}

// mtlsTransportSupported returns true when MSAL can derive clients for IMDSv2 mTLS requests from trans.
// That requires a nil transport or an *http.Client whose Transport is nil or an *http.Transport without
// custom TLS dialing, because MSAL can't install a client certificate on another transport without
// bypassing it.
func mtlsTransportSupported(trans policy.Transporter) bool {
	if trans == nil {
		return true
	}
	client, ok := trans.(*http.Client)
	if !ok || client == nil {
		return false
	}
	rt := client.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}
	tr, ok := rt.(*http.Transport)
	//nolint:staticcheck // Both hooks bypass TLSClientConfig.
	return ok && tr != nil && tr.DialTLS == nil && tr.DialTLSContext == nil
}

// mtlsPoPPossible returns true when the client may select mTLS PoP for a request that enables it
func (c *managedIdentityClient) mtlsPoPPossible() bool {
	return !c.disableMTLSPoP && c.bindableTransport && c.attestationAvailable()
}

// NewMtlsClient gives MSAL a certificate-scoped pipeline without changing the shared
// acquisition pipeline or the caller's transport.
func (c *managedIdentityClient) NewMtlsClient() (managedidentity.ClientConfigurer, error) {
	child := &managedIdentityClient{}
	cp := c.clientOptions
	if cp.Transport != nil {
		base, ok := cp.Transport.(*http.Client)
		if !ok || base == nil {
			return nil, errors.New(credNameManagedIdentity + ": mTLS requires ClientOptions.Transport to be an *http.Client")
		}
		child.configurableClient.client = base
	}
	cp.Transport = &child.configurableClient
	client, err := azcore.NewClient(module, version, azruntime.PipelineOptions{
		Tracing: azruntime.TracingOptions{Namespace: traceNamespace},
	}, &cp)
	if err != nil {
		return nil, err
	}
	child.azClient = client
	return child, nil
}

func (c *managedIdentityClient) Do(r *http.Request) (*http.Response, error) {
	return doForClient(c.azClient, r)
}

// ConfigureClient implements managedidentity.ClientConfigurer. MSAL passes an augmentation
// that applies a source's certificate pinning and redirect policy; azidentity supplies the caller's
// Transport as the base (or the SDK default when none was set) and installs the augmented client at
// the bottom of the pipeline, preserving the azcore middleware above.
func (c *managedIdentityClient) ConfigureClient(augment func(*http.Client) (*http.Client, error)) error {
	base := c.configurableClient.client
	if base == nil {
		// no caller provided transport so use our default
		base = transport.DefaultHTTPClient
	}
	client, err := augment(base)
	if err != nil {
		return err
	}
	c.configurableClient.client = client
	c.ownsClient = client != nil && client != base
	return nil
}

// authenticate acquires an access token
func (c *managedIdentityClient) GetToken(ctx context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
	var capabilities managedidentity.Capabilities
	discovered := false
	// no need to synchronize around this value because it's true only when DefaultAzureCredential constructed the client,
	// and in that case ChainedTokenCredential.GetToken synchronizes goroutines that would execute this block
	if c.probeIMDS {
		// MSAL's capability discovery can provision a binding key and make several requests, so use it only
		// when this credential might request PoP. Otherwise send the single, cheap probe request.
		probePoP := c.mtlsPoPPossible()
		timeout := imdsProbeTimeout
		if probePoP {
			timeout = attestedIMDSProbeTimeout
		}
		cx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		cx = policy.WithRetryOptions(cx, policy.RetryOptions{MaxRetries: -1})
		var err error
		if probePoP {
			capabilities, err = c.msalClient.Capabilities(cx)
		} else {
			// send a malformed request (no Metadata header) to IMDS to determine whether the endpoint is available
			var req *policy.Request
			req, err = azruntime.NewRequest(cx, http.MethodGet, imdsEndpoint)
			if err != nil {
				return azcore.AccessToken{}, fmt.Errorf("failed to create IMDS probe request: %s", err)
			}
			_, err = c.azClient.Pipeline().Do(req)
		}
		if err != nil {
			msg := err.Error()
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				msg = "managed identity timed out. See https://aka.ms/azsdk/go/identity/troubleshoot#dac for more information"
			}
			return azcore.AccessToken{}, newCredentialUnavailableError(credNameManagedIdentity, msg)
		}
		if probePoP && capabilities.Source == "" {
			return azcore.AccessToken{}, newCredentialUnavailableError(credNameManagedIdentity, "no managed identity endpoint detected: "+capabilities.ErrorReason)
		}
		c.probeIMDS = false
		discovered = probePoP
	}

	opts := []managedidentity.AcquireTokenOption{managedidentity.WithClaims(tro.Claims)}
	mtls, recheck := false, false
	if tro.EnableMTLSPoP && !c.bindableTransport && !c.disableMTLSPoP && c.attestationAvailable() {
		log.Write(EventAuthentication, credNameManagedIdentity+" won't request an mTLS PoP token because its transport can't present a binding certificate. "+
			"PoP requires ClientOptions.Transport to be nil or an *http.Client whose Transport is nil or an *http.Transport without custom TLS dialing")
	}
	if tro.EnableMTLSPoP && c.mtlsPoPPossible() {
		if !discovered {
			var err error
			capabilities, err = c.msalClient.Capabilities(ctx)
			if err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return azcore.AccessToken{}, err
				}
				// MSAL documents that Capabilities fails only when ctx is done. If a later version reports
				// other failures, keep the usual managed identity semantics so credential chains continue.
				if c.chained {
					return azcore.AccessToken{}, newCredentialUnavailableError(credNameManagedIdentity, err.Error())
				}
				return azcore.AccessToken{}, newAuthenticationFailedErrorFromMSAL(credNameManagedIdentity, err)
			}
			if capabilities.Source == "" {
				msg := "no managed identity endpoint detected: " + capabilities.ErrorReason
				if c.chained {
					return azcore.AccessToken{}, newCredentialUnavailableError(credNameManagedIdentity, msg)
				}
				return azcore.AccessToken{}, newAuthenticationFailedError(credNameManagedIdentity, msg, nil)
			}
		}
		// compare strength directly rather than calling IsMtlsPoPSupportedByHost, which is also true for
		// software keys; MSAL binds only KeyGuard keys
		mtls = capabilities.MaxSupportedBindingStrength >= managedidentity.MtlsBindingStrengthKeyGuard
		if mtls {
			opts = append(opts, managedidentity.WithMtlsProofOfPossession(), managedidentity.WithAttestationSupport(),
				managedidentity.WithMtlsPoPMinStrength(managedidentity.MtlsBindingStrengthKeyGuard))
		}
		// MSAL reports a key provider failure as a lower strength with an ErrorReason, whether the failure is
		// transient or permanent. Refresh the resulting bearer token soon, so a host that recovers gets PoP.
		// KeyGuard is Windows-only, so other hosts can't recover. Replace this heuristic when MSAL reports
		// whether the result is final (AzureAD/microsoft-authentication-library-for-go#694).
		recheck = !mtls && keyGuardOS && capabilities.ErrorReason != ""
	}
	ar, err := c.msalClient.AcquireToken(ctx, tro.Scopes[0], opts...)
	if err == nil {
		msg := fmt.Sprintf(scopeLogFmt, credNameManagedIdentity, strings.Join(ar.GrantedScopes, ", "))
		log.Write(EventAuthentication, msg)
		tk := azcore.AccessToken{
			Token: ar.AccessToken, ExpiresOn: ar.ExpiresOn.UTC(), RefreshOn: ar.Metadata.RefreshOn.UTC(),
			BindingCertificate: ar.BindingCertificate,
		}
		if recheck {
			if limit := time.Now().Add(bindingRecheckInterval).UTC(); tk.RefreshOn.IsZero() || limit.Before(tk.RefreshOn) {
				tk.RefreshOn = limit
				if log.Should(EventAuthentication) {
					log.Write(EventAuthentication, fmt.Sprintf("%s acquired a bearer token and will check again in %s whether it can acquire an mTLS PoP token. MSAL reported: %s",
						credNameManagedIdentity, bindingRecheckInterval, capabilities.ErrorReason))
				}
			}
		}
		return tk, nil
	}
	if c.imds && !mtls {
		var ije msalerrors.InvalidJsonErr
		if c.chained && errors.As(err, &ije) {
			// an unmarshaling error implies the response is from something other than IMDS such as a proxy listening at
			// the same address. Return a credentialUnavailableError so credential chains continue to their next credential
			return azcore.AccessToken{}, newCredentialUnavailableError(credNameManagedIdentity, err.Error())
		}
		resp := getResponseFromError(err)
		if resp == nil {
			return azcore.AccessToken{}, newAuthenticationFailedErrorFromMSAL(credNameManagedIdentity, err)
		}
		switch resp.StatusCode {
		case http.StatusBadRequest:
			if c.userAssigned {
				return azcore.AccessToken{}, newAuthenticationFailedError(credNameManagedIdentity, "the requested identity isn't assigned to this resource", resp)
			}
			msg := "failed to authenticate a system assigned identity"
			if body, err := azruntime.Payload(resp); err == nil && len(body) > 0 {
				msg += fmt.Sprintf(". The endpoint responded with %s", body)
			}
			return azcore.AccessToken{}, newCredentialUnavailableError(credNameManagedIdentity, msg)
		case http.StatusForbidden:
			// Docker Desktop runs a proxy that responds 403 to IMDS token requests. If we get that response,
			// we return credentialUnavailableError so credential chains continue to their next credential
			body, err := azruntime.Payload(resp)
			if err == nil && strings.Contains(string(body), "unreachable") {
				return azcore.AccessToken{}, newCredentialUnavailableError(credNameManagedIdentity, fmt.Sprintf("unexpected response %q", string(body)))
			}
		}
	}
	err = newAuthenticationFailedErrorFromMSAL(credNameManagedIdentity, err)
	return azcore.AccessToken{}, err
}

var _ managedidentity.ClientConfigurer = (*managedIdentityClient)(nil)
var _ managedidentity.MtlsHTTPClientFactory = (*managedIdentityClient)(nil)
