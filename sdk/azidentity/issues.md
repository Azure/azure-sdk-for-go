# mTLS PoP review issues

Issues found while reviewing the staged mTLS PoP changes, which add support via
[AzureAD/microsoft-authentication-library-for-go#662](https://github.com/AzureAD/microsoft-authentication-library-for-go/pull/662).
Each entry records the original problem and its disposition. The combined candidate
for #28184 pins public MSAL Go `3a911b0406f6` in azidentity and the smoke app
without a local MSAL replacement. Earlier review measurements and fixture results
describe those revisions; neither this log nor smoke instructions are live evidence for this candidate.

**Status values**

- **Open**: needs a fix or a decision.
- **Fixed**: resolved; the entry records what changed.
- **Not an issue**: investigation showed the concern doesn't apply; the entry records why.
- **Won't fix**: deliberately not changing; the reason is recorded.
- **By design**: the behavior is intended; documentation may still be needed.
- **Deferred**: tracked elsewhere or after this change.

**Priority values**

- **P0**: blocks release.
- **P1**: should fix before release.
- **P2**: nice to have.

## Summary

| ID | Area | Title | Priority | Status |
|---|---|---|---|---|
| [REL-1](#rel-1-module-manifests-arent-releasable) | all | Module manifests aren't releasable | P0 | Open |
| [AZC-1](#azc-1-mtls-client-cache-is-keyed-by-certificate-pointer) | azcore | mTLS client cache is keyed by certificate pointer | P1 | Fixed |
| [AZC-2](#azc-2-authorization-scheme-check-scans-the-whole-token) | azcore | Authorization scheme check scans the whole token | P1 | Fixed |
| [AZC-3](#azc-3-arm-auxiliary-tenant-error-is-retriable) | azcore/arm | ARM auxiliary-tenant error is retriable | P2 | Not an issue |
| [AZC-4](#azc-4-response-classifier-contract-is-implicit) | azcore/internal | Response classifier contract is implicit | P2 | Fixed |
| [AZC-5](#azc-5-bound-401-retries-reuse-the-cached-token) | azcore/keyvault | Bound 401 retries reuse the cached token | P1 | Fixed |
| [AZC-6](#azc-6-bound-connection-pools-arent-shared-across-clients) | azcore | Bound connection pools aren't shared across clients | P2 | Fixed |
| [AZC-7](#azc-7-separate-bearer-and-pop-token-caches) | azcore | Separate bearer and PoP token caches | — | By design |
| [AZC-8](#azc-8-mtlspolicy-acts-as-a-transport-selector) | azcore | mtlsPolicy acts as a transport selector | P2 | Fixed |
| [AZC-9](#azc-9-x-ms-tokenboundauth-is-set-in-azcore-rather-than-per-service) | azcore | x-ms-tokenboundauth is set in azcore rather than per service | P2 | Fixed |
| [AZC-10](#azc-10-bound-auxiliary-tokens-are-sent-as-bearer-tokens) | azcore/arm | Bound auxiliary tokens are sent as bearer tokens | P2 | Fixed |
| [AZC-11](#azc-11-certificate-expiry-is-ignored-without-a-parsed-leaf) | azcore | Certificate expiry is ignored without a parsed leaf | P2 | Fixed |
| [AZC-12](#azc-12-evicted-transports-can-keep-connections-open) | azcore | Evicted transports can keep connections open | P1 | Fixed |
| [AZC-13](#azc-13-wrapped-transports-fail-pop-requests) | azcore/azidentity | Wrapped transports fail PoP requests | P1 | Fixed |
| [AZC-14](#azc-14-bound-connections-depend-on-tls-12-renegotiation) | azcore | Bound connections depend on TLS 1.2 renegotiation | P1 | Open (human follow-up) |
| [AZI-1](#azi-1-dac-imds-probe-performs-binding-strength-discovery) | azidentity | DAC IMDS probe performs binding-strength discovery | P1 | Fixed |
| [AZI-2](#azi-2-error-unwrapping-is-a-new-public-behavior) | azidentity | Error unwrapping is a new public behavior | P1 | Fixed (unwrapping removed) |
| [AZI-3](#azi-3-attestation-activation-is-process-wide) | azidentity | Attestation activation is process-wide | P2 | Fixed (documented) |
| [AZI-4](#azi-4-unreachable-and-redundant-checks-in-gettoken) | azidentity | Unreachable and redundant checks in GetToken | P2 | Fixed |
| [AZI-5](#azi-5-designmd-ships-in-the-module) | azidentity | design.md ships in the module | P1 | Open |
| [AZI-6](#azi-6-attestation-module-doesnt-isolate-native-code) | azidentity | Attestation module doesn't isolate native code | — | Won't fix |
| [AZI-7](#azi-7-transient-keyguard-failure-selects-bearer-for-the-tokens-lifetime) | azidentity | Transient KeyGuard failure selects bearer for the token's lifetime | P2 | Fixed |
| [AZI-8](#azi-8-retained-client-options-share-the-callers-slices) | azidentity | Retained client options share the caller's slices | P2 | Fixed |
| [KV-1](#kv-1-tenant-denial-detection-depends-on-error-text) | keyvault | Tenant-denial detection depends on error text | — | Won't fix |
| [KV-2](#kv-2-extra-bearer-acquisition-after-tenant-denial) | keyvault | Extra bearer acquisition after tenant denial | — | Fixed |
| [KV-3](#kv-3-empty-tenant-id-shares-one-fallback-entry) | keyvault | Empty tenant ID shares one fallback entry | P2 | Not an issue |
| [KV-4](#kv-4-go-accepts-wrappers-that-c-rejects) | keyvault | Go accepts wrappers that C# rejects | — | By design |
| [TEST-1](#test-1-race-detector-not-run) | all | Race detector not run | P1 | Open |

---

## Release

### REL-1: Module manifests aren't releasable

**Priority:** P0 · **Status:** Open

The modules only build together through local replacements or a temporary workspace.

- `sdk/azcore/go.mod` replaces `sdk/internal` with `../internal`.
- `sdk/security/keyvault/internal/go.mod` replaces both `azcore` and `sdk/internal`.
- `sdk/azidentity/go.mod` requires released `azcore v1.23.3` and `internal v1.13.0`,
  but builds against their local replacements. The declared floors lack the new APIs.
- `sdk/azidentity/attestation/go.mod` requires `azidentity v1.16.0-beta.1` and replaces
  it with the local parent. Consumers don't inherit dependency modules' replacements.

**Consumer check (2026-12-06):** The unchanged Dependency Check builds a fresh
main module. It does not replace either `internal` module, even when both are in
its package list. Its build failed on `exported.ResponseClassifier` with
`sdk/internal v1.13.0` selected. A consumer replacing only the client under test
also failed on `internal.NewTokenBindingPolicy` in Secrets, Keys, Certificates,
and all four Admin subpackages with `keyvault/internal v1.2.0`. Neither the
published tags nor the checked upstream `main` (`9002405f09c1`) provide these
contracts. Passing a checkout build with `GOWORK=off` still uses the main
module's own `replace` directives; it does not establish consumer compatibility.

**Resolution:** split the work and bump each shipping module to an available,
verified upstream prerequisite before releasing it:

1. `sdk/internal`: release `exported.ResponseClassifier` and
   `errorinfo.AuthenticationFailure` / `AuthenticationFailureInfo` (`Unavailable`,
   `Chained`, `Causes`). Do not raise its Core/Identity floors to unreleased versions.
2. `azcore`: require that `sdk/internal` release; release
   `policy.TokenRequestOptions.EnableMTLSPoP`, `azcore.AccessToken.BindingCertificate`,
   the auth/retry classifier handling, and `runtime.NewTokenBindingTransport` /
   `TokenBindingTransportOptions`.
3. `azidentity` and `keyvault/internal` can now proceed independently; both need
   matching Core and SDK internals. Identity implements the typed credential errors
   and `azidentity/internal/attestation.Register` / `Registered`; keep the public
   MSAL floor `v1.11.0-beta.1.0.20261116231815-3a911b0406f6` (includes reboot
   recovery). Key Vault shared publishes `NewTokenBindingPolicy` and its
   challenge/tenant-fallback behavior.
4. Release the four public Key Vault clients with the new shared-policy and Core
   floors. Secrets also needs the new Identity for its credential-chain tests.
   Then release optional `azidentity/attestation` with the real parent Identity
   version and matching Secrets example/test dependencies. It needn't wait on the
   other three clients.

At each step remove temporary sibling replacements from **shipping** manifests,
tidy from the module root with `GOWORK=off`, and rerun the unchanged gate plus
an independent consumer building the actual packages. The Admin root alone
doesn't compile `backup`, `ekm`, `rbac`, or `settings`. Check attestation
explicitly as well: package discovery found no version constant for it.

`RetryOptions.ShouldRetry` alone cannot stop authentication-challenge resends
or return a response-body read error. Operation values use `reflect.Type` as
their key: two privately defined classifier types don't match. Aliases to an
unnamed function type would match each other, but not the staged named type,
and unrelated values of the same signature could collide. Likewise, the return
type of `AuthenticationFailure()` must match exactly; `NonRetriable` doesn't
describe chained or unavailable causes. Neither alternative supplies the missing
Core fields or Key Vault policy to an external build.

The Key Vault clients (azsecrets, azkeys, azcertificates, azadmin) must be released too, not just have their dependencies bumped.
Since [AZC-4](#azc-4-response-classifier-contract-is-implicit), each enables PoP by adding `internal.NewTokenBindingPolicy()` to its pipeline, and a client without that line stays bearer-only.
Each needs a changelog entry.
**Done (review of #28119):** each now has an Unreleased beta section describing PoP support, and its version constant is bumped to match: azsecrets `1.6.0-beta.1`, azkeys, azcertificates, and azadmin `1.7.0-beta.1`. Every module in the PR takes a minor-version beta because each adds features: sdk/internal `1.14.0-beta.1`, azcore `1.25.0-beta.1`, azidentity `1.16.0-beta.1`, keyvault/internal `1.3.0-beta.1`. The clients can only ship as betas while those are betas.

---

## azcore and sdk/internal

### AZC-1: mTLS client cache is keyed by certificate pointer

**Priority:** P1 · **Status:** Fixed

`mtlsPolicy.clients` was a `map[*tls.Certificate]*http.Client`.
MSAL's `copyBindingCertificate` returns a new `*tls.Certificate` on every acquisition, including MSAL cache hits
(`managedidentity.go:946`, `imdsv2_api.go:379` in MSAL v1.11.0-beta.1).

As a result, every time the bearer policy acquires a token again (refresh, 401 expiry, CAE), the cache misses even when the certificate hasn't changed. Each miss:

- builds a new HTTP client and connection pool;
- forces a new TLS 1.2 handshake plus renegotiation to present the client certificate;
- leaves the old pool idle until eviction at 8 entries;
- keeps the old entry's `retainedSigner`, and so a reference to the binding key, until that eviction.

**Original fix:** using leaf DER as the cache key allowed certificate copies to
reuse a connection. Replacing the pool's signer on a hit, however, could change
the OS key handle used for a different request already in flight.

**Combined candidate:** `mtlsPool.matches` in `azcore/internal/exported/transport_mtls.go`
keeps the signer immutable for the lifetime of the pool. It can reuse a certificate
copy with matching handshake data and the same RSA or ECDSA private-key pointer.
For opaque signers, including OS handles, only the same certificate instance
reuses the pool. Rotation or a different handle gets a separate pool.

**Tests:** `TestMTLSPoPReacquiredCertificateReusesConnection` and
`TestMTLSPoPReacquiredCertificateUsesLatestSigner` in `azcore/runtime/policy_mtls_test.go`
cover reuse and replacement. `TestTransportPolicyMTLSOverlappingSigners` checks
that simultaneous same-leaf signers cannot replace each other.

### AZC-2: Authorization scheme check scans the whole token

**Priority:** P1 · **Status:** Fixed (scan removed)

`mtlsPolicy` is in every azcore pipeline. When a request had no binding certificate, it scanned every header for `x-ms-tokenboundauth` and called `strings.Fields` on every `Authorization` value.
If either named PoP, it rejected the request with a non-retriable error.
`strings.Fields` walked the whole token to find the scheme.

Measured with a 1.5 KB bearer token:

| Case | Cost per request |
|---|---|
| `mtlsPolicy` with no certificate, original | ~1,600 ns, 4 allocations |
| scheme-only check (interim fix) | ~200 ns, 3 allocations |
| no-op policy (baseline) | ~92 ns, 2 allocations |

**Interim fix, since superseded:** a `hasMTLSPoPScheme` helper checked only the scheme.
It cut at the first `unicode.IsSpace` rune so that tab-separated values still matched.

**Final fix:** the scan is removed. With no certificate recorded, `mtlsPolicy` then called `req.Next()` directly; since [AZC-8](#azc-8-mtlspolicy-acts-as-a-transport-selector), `transportPolicy` sends the request with the pipeline's transport.
`hasMTLSPoPScheme`, `TestHasMTLSPoPScheme` and `TestMTLSPoPRejectsAuthenticationWithoutCertificate` are deleted.

**Rationale:**

- **The SDK's own requests can't trigger it.** `BearerTokenPolicy` records the certificate and sets the scheme; Key Vault sets or removes `x-ms-tokenboundauth` after authorization.
  The scan could only catch headers from other code: `PerRetryPolicies`, `policy.WithHTTPHeader`, or pipelines with no bearer policy.
- **It wasn't a security boundary.** A bound token sent without its certificate still goes only to the intended server over HTTPS, and it can't be used without the private key.
  The real guarantee, that a bound token is never sent as a bearer token, comes from the bearer policy choosing the scheme from `BindingCertificate`.
- **It blocked a legitimate setup:** an app doing its own PoP with a custom policy plus a transport configured with the client certificate.
- **C# has no equivalent check.** Azure.Core's `HttpClientTransport` never inspects `Authorization`.
  Key Vault's `UpdateTokenBoundAuthHeader` derives `x-ms-tokenboundauth` from the scheme rather than rejecting anything.

**Trade-off accepted:** custom code that sets PoP headers without a certificate now gets a 401 from the service instead of an immediate client-side error.
For Key Vault, a binding-validation 401 on such a request is classified as retriable, so it fails after the retry budget.
Revisit if this causes confusion in practice.

### AZC-3: ARM auxiliary-tenant error is retriable

**Priority:** P2 · **Status:** Not an issue

The concern was that the new auxiliary-tenant check in
`azcore/arm/runtime/policy_bearer_token.go` returns a plain `fmt.Errorf`, so the retry policy would retry a deterministic failure.
This path is defensive: ARM never requests PoP, so it only triggers if a credential returns a bound token nobody asked for.

**Finding:** the error is already non-retriable.
ARM's `onRequest` is the `AuthorizationHandler.OnRequest` of azcore's `BearerTokenPolicy`, and `BearerTokenPolicy.Do` wraps every `OnRequest` error with `errorinfo.NonRetriableError`.

This was verified with a temporary pipeline test, since deleted:

- an ARM pipeline with an auxiliary tenant and `MaxRetries: 3`;
- a credential returning an already-expired bound token, so any retry would have to acquire a new one.

The credential was called once and the server received no requests.
Wrapping the error locally would duplicate the central handling, so no change was made.

### AZC-4: Response classifier contract is implicit

**Priority:** P2 · **Status:** Fixed

Key Vault's `ResponseClassifier` operation value was set by Key Vault's per-*retry* policy but read by the retry policy, which runs *before* it.
That only worked because every `Request.Next()` and `Clone()` copy shares one operation-value map.

Operation values are meant to flow *down* the pipeline. Every other use in the repo does this:

- the log policy's per-try state;
- `SkipBodyDownload`;
- `mtlsRequest`, from the bearer policy to `mtlsPolicy`;
- Cosmos `retryContext`.

So this reverse flow could easily break in a refactor.
The classifier's other requirements weren't written down either:

- it runs twice on a 401, once in the bearer policy and once in the retry policy;
- the retry policy calls it on every response;
- it must read the body with `runtime.Payload`.

**Compared with C#:** the flow is the same, including two evaluations and the classified 401 bypassing challenge handling.
C#, however, uses Azure.Core's existing public `HttpMessage.ResponseClassifier`.
Its Key Vault policy wraps that classifier, buffers the body explicitly, and rewinds the stream after reading.

**Alternatives considered:**

- **A. Public `Request.SetResponseClassifier`, like C#:** deferred. It would be new public API on GA azcore. It would need decisions on a public classifier type, replace-versus-compose semantics, auth-policy interaction, and `ShouldRetry` precedence, plus azcore review.
- **B. A classifier field on `runtime.PipelineOptions`:** still public, but narrower API for SDK authors.
- **C. Document the reverse flow and pin it with a test:** keeps the unusual direction.
- **D. Install the classifier from a per-call policy:** chosen.

**Fix (D):**

- **`sdk/security/keyvault/internal/challenge_policy.go`:**
  - New `NewTokenBindingPolicy()` per-call policy sets the classifier operation value before the retry policy runs, so it flows downward like every other use.
  - The classifier is now a stateless `classifyTokenBindingFailure` that reads `x-ms-tokenboundauth` from `res.Request`, the request as sent, instead of capturing the per-try request.
  - The authorizer delegates authentication to the bearer policy for the operation's tenant and scope.
- **Compatibility gate:** the challenge policy requests PoP only for requests that passed through `NewTokenBindingPolicy`. `updateTokenRequestOptions` no longer stores `EnableMTLSPoP`; a new `tokenRequestOptions` helper sets it per request.
  Go selects one `keyvault/internal` version per build, so an already-released client can end up running this module's new challenge policy.
  Such a client stays bearer-only, rather than getting PoP with a challenge resend instead of a retry.
  `NewKeyVaultChallengePolicy`'s signature is unchanged; the module is released at v1.
  The [smoke app][smoke] hit exactly this case.
  It replaced keyvault/internal locally but built the released `azsecrets v1.5.0`, so the live run failed with "SDK didn't propagate EnableMTLSPoP to the credential".
  Its go.mod now also replaces azsecrets, and `verifyBuild` requires that, so a mismatched build fails at startup with a clear message.
  Its unit tests reproduce the failure without the replacement and pass with it.
- **Clients:** azsecrets, azkeys, azcertificates, and azadmin's backup, ekm, rbac and settings each add `PerCall: []policy.Policy{internal.NewTokenBindingPolicy()}`, one line in each handwritten `custom_client.go`.
- **`sdk/internal/exported.ResponseClassifier`** documents the contract:
  - set it before the retry policy;
  - it may run more than once and must return quickly when it doesn't apply;
  - read the body with `runtime.Payload`;
  - inspect `res.Request`;
  - an error replaces the response.
- **Tests:**
  - The binding-retry and automatic-PoP tests add the per-call policy.
  - New `TestChallengePolicy_MTLSPoPRequiresTokenBindingPolicy` covers the gate.
  - The `EnableMTLSPoP` assertion the baseline added to `TestChallengePolicy` is removed, because that pipeline has no per-call policy.
  - Every client's `mtls_pop_test.go` passes, confirming the wiring end to end.
- **Pre-existing bug fixed along the way:** `azadmin/mtls_pop_test.go` didn't compile. It called the beta method name `GetEkmConnection`, which was renamed to `GetConnection` before release.
- **Docs:**
  - the keyvault/internal CHANGELOG and README;
  - the azidentity CHANGELOG and README: "Updated Key Vault clients", not "shared authentication";
  - the [design record][design].

**Follow-up (optional):** a public response classifier on `policy.Request` (option A), matching C#, is a reasonable future feature on its own merits; it isn't required for this work.
The retry policy could also call the classifier only for error responses, as C# does; that wasn't done here.

### AZC-5: Bound 401 retries reuse the cached token

**Priority:** P1 · **Status:** Fixed

When the classifier returned true, the bearer policy handed the 401 back to the retry policy without expiring its token caches.
Each retry therefore sent the same bound token over the same pooled connection.

**Original reason:** the Key Vault README says this is intended: a bound 401 whose message contains `[MtlsCnfClaimRequestDataValidationFailed]` "is retriable under the normal outer retry policy. It isn't an authentication challenge resend or bearer fallback."
It was treated as a transient service-side condition, and C# behaves the same way.

**Why it changed:** Vinay confirmed the C# behavior on #28119 and pointed out that both share a flaw. If the cause persists, for example a TLS-inspecting proxy that drops the client certificate, the retries only add latency. .NET will make the same change.

**Fix:** when the classifier recognizes a rejected binding, `BearerTokenPolicy.handleChallenge` in `azcore/runtime/policy_bearer_token.go`:
- expires the cache entry that authorized the rejected request, not a newer entry. The retry can pick up a rotated token or certificate.
- sets `exported.MTLSReconnect` naming the rejected certificate. Before the next send, `transportPolicy` retires the matching pool that actually sent that request, so a replacement generation is not closed by a late rejection.

The close has to happen at send time, not in `handleChallenge`: the rejected response is still being read then, so its connection isn't idle yet. The retry policy drains the response before its delay, which returns the connection to the pool.
Other clients sharing that [binding transport](#azc-6-bound-connection-pools-arent-shared-across-clients) also stop using the retired pool.
Retries remain bounded by the retry policy; the alternative of capping binding retries at one wasn't needed.

**Tests:** `TestMTLSPoPBindingRejectionReconnects` (azcore) counts new TLS connections and acquisitions; both are 1 instead of 2 without the fix. The Key Vault retry tests now expect one acquisition per binding-rejected attempt.

### AZC-6: Bound connection pools aren't shared across clients

**Priority:** P2 · **Status:** Fixed

Each pipeline had its own certificate client cache (formerly `mtlsPolicy`, then in `transportPolicy`), so separate Key Vault clients didn't share bound connections, even when they shared a base transport.
With bearer tokens they share the base transport's pool, by default azcore's process-wide `DefaultHTTPClient`.

The cost:

- each client paid its own TLS 1.2 handshake and renegotiation per certificate; each handshake calls `Sign`, which for KeyGuard keys runs inside VBS;
- bound requests are HTTP/1.1 only, so they need one connection per concurrent request, which makes pooling matter more than for HTTP/2;
- a discarded client's idle bound connections stayed open until `IdleConnTimeout` (90 s by default).

The cache had been per pipeline since `mtlsPolicy` was introduced; [AZC-8](#azc-8-mtlspolicy-acts-as-a-transport-selector) didn't change this.

**Original fix:** a process-wide weak-key cache shared derived transports across
pipelines using the same base. That design required runtime cleanup and assumed a
caller-supplied `*http.Transport` could be cloned without losing routing behavior.

**Combined candidate:** the SDK-owned `tokenBindingTransport` owns its pools.
Clients using the default transport share its pools. For custom TLS or proxy
settings, clients share pools only when they share the transport returned by
`runtime.NewTokenBindingTransport`; separate transports never share connections.

- A transport keeps at most eight pools, evicting the least recently used.
  [Certificate and signer identity](#azc-1-mtls-client-cache-is-keyed-by-certificate-pointer) determines reuse.
- `transportPolicy.clientFor` copies the `http.Client` for a bound send, retaining
  its timeout and cookie jar but rejecting redirects. Ordinary sends use the
  original client. No global cache or GC callback is needed.
- `TestTransportPolicyMTLSClient`, `TestTransportPolicyMTLSOverlappingSigners`,
  and `TestTransportPolicyMTLSRetiresActivePool` in `azcore/internal/exported/transport_mtls_test.go`
  cover pool identity and retirement.

At the original review, the azsecrets tenant subtests could not validate the
combined changes: the test module selected released azidentity. That was a
dependency mismatch, not a result for the candidate's pinned MSAL.
The race detector wasn't run; see [TEST-1](#test-1-race-detector-not-run).

### AZC-7: Separate bearer and PoP token caches

**Priority:** — · **Status:** By design

`BearerTokenPolicy` has separate `mainResource` and `mtlsResource` caches in `azcore/runtime/policy_bearer_token.go`.

**Reason:** `EnableMTLSPoP=false` means the caller can't accept a bound token.
With a single cache, a handler that sets the flag per request could be given a cached bound token on a request that must stay bearer.
The separation upholds the public contract. [KV-2](#kv-2-extra-bearer-acquisition-after-tenant-denial) explains how Key Vault retains the fallback bearer in the requesting cache.

### AZC-8: mtlsPolicy acts as a transport selector

**Priority:** P2 · **Status:** Fixed

When a request had a binding certificate, `mtlsPolicy` (formerly `azcore/runtime/policy_mtls.go`) sent it with a certificate-specific `*http.Client` and skipped the pipeline's `transportPolicy`.
In practice it was a transport selector placed as the last policy.

**Considered and rejected: moving it to azidentity.**
The certificate-specific client replaces the *service client's* transport, such as `azsecrets.ClientOptions.Transport`, not the credential's.
azidentity already handles its own connection, credential to IMDS/Entra, through MSAL's `NewMtlsClient`/`ConfigureClient`.
Moving the service-side switch into credentials would require:

- `AccessToken` to carry a transport, so every credential that returns a binding certificate builds a correct mTLS client;
- credentials to know each service client's base transport, which they don't, especially when one credential is shared;
- users to wire an azidentity transport into each service client, giving up automatic selection.

**Considered and rejected: enabling it only when `azidentity/attestation` is imported.**
That import is today's only source of bound tokens in azidentity, but `AccessToken.BindingCertificate` is public azcore API.
Custom credentials, future credentials (for example certificate-based PoP without attestation), and direct `EnableMTLSPoP` callers can all return bound tokens.
azcore can't see azidentity, so gating would need global state in `sdk/internal`, and it would make azcore's handling of `BindingCertificate` depend on an unrelated import.
The policy costs a few tens of nanoseconds per request when no certificate is present.

**Fix: the selection is folded into `transportPolicy`**, so one place chooses each request's client.

- **`azcore/internal/exported/pipeline.go`:** `transportPolicy` holds the pipeline's transport. [AZC-6](#azc-6-bound-connection-pools-arent-shared-across-clients) describes where its certificate pools live.
  `Do` reads the `MTLSRequest` operation value:
  - with no certificate, it uses the base transport;
  - with one, it requires HTTPS and uses that certificate's client.

  Bound requests now also get the "received nil response" check, which the separate policy skipped.
- **`azcore/internal/exported/transport_mtls.go`:** defines the `MTLSRequest` operation value set by the bearer policy, `mtlsPool`, and `transportPolicy.clientFor`.
- **runtime:** `policy_mtls.go` is deleted, `NewPipeline` no longer adds a separate policy, and the bearer policy sets `exported.MTLSRequest`.
- **Placement:** the code went into `azcore/internal/exported` rather than a new internal package, to keep client selection with `transportPolicy`.
- **Tests:** direct transport checks moved to `azcore/internal/exported/transport_mtls_test.go`. Pipeline-level tests remain in `azcore/runtime/policy_mtls_test.go`.
  All of azcore, keyvault/internal, the Key Vault clients' PoP tests, azidentity, attestation, and the smoke app pass.

Moving policy selection did not itself change public API. Customizing the resource transport is covered by [AZC-13](#azc-13-wrapped-transports-fail-pop-requests).

### AZC-9: x-ms-tokenboundauth is set in azcore rather than per service

**Priority:** P2 · **Status:** Fixed

Go's `BearerTokenPolicy` set `x-ms-tokenboundauth: true` for every bound token, for any service, and deleted it for bearer tokens.
C# sets it only in Key Vault's `ChallengeBasedAuthenticationPolicy.UpdateTokenBoundAuthHeader`, which derives it from the `mtls_pop` authorization prefix after each authorization.
Azure.Core never touches it.

The header isn't part of mTLS PoP itself; RFC 8705 uses the `mtls_pop` scheme plus the client certificate.
Neither repo documents what the service does with it, so it's treated as a Key Vault protocol detail.

Before the fix, Go and C# behaved the same only because only Key Vault requests PoP.
Go's ARM pipeline would have sent the header with a bound token nobody asked for, and Go would send it to any future PoP service.

**Fix (C# parity):**

- **`azcore/runtime/policy_bearer_token.go`:** no longer sets or deletes the header. It chooses only the `mtls_pop`/`Bearer` scheme and records the certificate.
- **`sdk/security/keyvault/internal/challenge_policy.go`:**
  - `authorizeWith` wraps `authNZ`. After a successful authorization it sets the header for `mtls_pop ` authorization and deletes it otherwise.
  - This covers every authorization, including CAE: azcore's CAE path calls the handler's `OnRequest`.
  - The header name is now a `tokenBoundAuthHeader` constant shared with `classifyTokenBindingFailure`.
- **Tests:**
  - `azcore/runtime/policy_mtls_test.go`: the bound-path assertions are removed, and one now asserts azcore does *not* set the header. The stale-header setup is removed, since clearing is no longer azcore's job.
  - `TestChallengePolicy_AutomaticMTLSPoP` starts each request with a stale header, and checks it's replaced with `true` for bound tokens and removed for bearer tokens. Disabling the delete makes this test fail.
  - The azsecrets "tenant transition" test still covers clearing within one request (a bound attempt, then a bearer resend after a challenge).
  - The smoke app's `TestAutomaticPipeline` builds a plain azcore pipeline, so it now asserts the header is absent. Its live checks run through azsecrets, or set the header manually in `resourceGET`, and are unaffected.
- **Docs:** the [Key Vault shared policy][kv-policy] and the [design record][design].

**Compatibility:** the new keyvault/internal already requires the new azcore. Released keyvault/internal versions never request PoP, so they behave the same with an azcore that no longer sets the header.

### AZC-10: Bound auxiliary tokens are sent as bearer tokens

**Priority:** P2 · **Status:** Fixed

Found by Copilot code review on #28119.
ARM's `onRequest` rejected auxiliary tenants only when the *primary* authorization was `mtls_pop`.
A credential returning a bearer primary token and a bound auxiliary token got past that check, and the bound token went out in `x-ms-authorization-auxiliary` as `Bearer`, without its certificate.

ARM never requests PoP for auxiliary tokens, so this needs a credential that returns a bound token nobody asked for. azcore's contract is that authorization follows the returned token, as for the primary token (see [AZC-3](#azc-3-arm-auxiliary-tenant-error-is-retriable)).

**Fix (`azcore/arm/runtime/policy_bearer_token.go`):** a non-nil `BindingCertificate` on any auxiliary token fails with the same error as a bound primary token, before the request is sent.
It's non-retriable for the same reason as AZC-3.
`TestBearerPolicy_MTLSPoPAuxiliaryTenants` now also covers a bearer primary token with a bound auxiliary token, and asserts the auxiliary header isn't set. It fails without the fix.

### AZC-11: Certificate expiry is ignored without a parsed leaf

**Priority:** P2 · **Status:** Fixed

Found by Copilot code review on #28119.
`acquire` capped a bound token's cache expiry at the certificate's `NotAfter`, and `shouldRefresh` refreshed 5 minutes before it, but only when `tls.Certificate.Leaf` was set.
`Leaf` is optional. A credential returning only the DER chain skipped both checks, so a token whose certificate expired first stayed cached and failed every handshake until the token expired.
MSAL always sets `Leaf` (`copyBindingCertificate`), so this affected only custom credentials.

**Fix (`azcore/runtime/policy_bearer_token.go`):**

- A new `bindingCertificateNotAfter` uses `Leaf` when set and otherwise parses the leaf DER. It never modifies the caller's certificate.
  An unparseable leaf is ignored there; the handshake fails on its own, as before.
- The parse runs once, in `acquire`. Rather than parsing in `shouldRefresh`, which runs on every request, `acquire` writes the certificate's refresh deadline (`NotAfter` − 5 minutes) into the cached copy's `RefreshOn` when it's earlier than the token's own refresh time. `shouldRefresh` no longer looks at the certificate.
- `TestMTLSPoPCertificateExpiration` runs each case with `Leaf` and with only DER, using a real certificate, and asserts `Leaf` stays nil. The DER subtests fail without the fix.

### AZC-12: Evicted transports can keep connections open

**Priority:** P1 · **Status:** Fixed

Found by Copilot code review on #28119.
A request can get a certificate's transport from the cache and, before sending, have another request evict it.
Eviction calls `CloseIdleConnections`, but that doesn't stop later use: the first request opens a connection and returns it to the evicted transport's idle pool, which nothing manages any more.
If the base transport has no `IdleConnTimeout`, as with a plain `&http.Transport{}`, the connection stays open until the server closes it. It keeps the transport, the certificate, and its signer (for KeyGuard, OS key handles) alive, beyond the 8-entry limit.
azcore's default transport sets a 90-second timeout, so the default configuration was already limited. The per-pipeline cache before [AZC-6](#azc-6-bound-connection-pools-arent-shared-across-clients) had the same race.

**Considered and rejected: tracking in-flight requests**, as the review suggested, and retiring an evicted transport after its last response body finishes.
net/http doesn't guarantee the connection is back in the pool by then. When a body is closed before EOF, `persistConn.readLoop` unblocks the caller's `Close`, then drains the rest of the body and returns the connection to the pool (`transport.go`, `errClosedEarly` case). So a close hook can run before the connection it's meant to close is idle.

**Fix:** bound pools in `azcore/internal/exported/transport_mtls.go` now derive
only from the SDK-owned transport, which has a finite idle timeout. Eviction or
retirement closes idle connections immediately; connections still in use do not
remain open indefinitely after they become idle. `TestTransportPolicyMTLSRetiresActivePool`
exercises retirement while a request is in flight.

### AZC-13: Wrapped transports fail PoP requests

**Priority:** P1 · **Status:** Fixed

Raised by Vinay on #28119 (blocking).
Wrapping an `http.RoundTripper` or `Transporter` is idiomatic Go (otelhttp, logging, retries).
The original implementation tried to derive a bound client from a caller-supplied `*http.Transport`. Wrappers could fail in two places:
- **Managed identity acquisition:** `NewMtlsClient` returned an error when the credential's `ClientOptions.Transport` wasn't an `*http.Client`.
- **Service requests:** `BearerTokenPolicy` requested PoP regardless of the pipeline's transport. When the credential returned a bound token, `transportPolicy` failed the request with a non-retriable error.

Because importing `azidentity/attestation` activates PoP process-wide ([AZI-3](#azi-3-attestation-activation-is-process-wide)), a dependency's import could break an application that worked before.

**Fix:** request PoP only when binding can work, so these configurations get bearer tokens, as they would without PoP support.
- **Resource client (azcore):** use the default SDK transport or set `ClientOptions.Transport`
  to an `*http.Client` whose `Transport` is `runtime.NewTokenBindingTransport(options)`.
  The factory supports custom TLS and proxy settings without cloning a caller's
  transport or bypassing its routing. Use pipeline policies for middleware rather
  than wrapping the returned round tripper. A plain `*http.Client` or `*http.Transport`
  supplied by the caller does not opt in. `exported.CanBind(req)` checks the HTTPS
  request, transport and proxy route before acquisition. If they cannot bind,
  `BearerTokenPolicy` clears `EnableMTLSPoP`. A route that becomes incompatible
  at send time fails rather than sending a bound token as bearer.
- **Credential (azidentity):** `mtlsTransportSupported` in `managed_identity_client.go` mirrors MSAL's requirements for its IMDSv2 mTLS client: a nil transport, or an `*http.Client` whose `Transport` is nil or an `*http.Transport` without custom TLS dialing.
  It doesn't share azcore's check because MSAL permits TLS 1.3 for that request.
  When it's false, PoP isn't selected, and DAC's probe skips MSAL discovery ([AZI-1](#azi-1-dac-imds-probe-performs-binding-strength-discovery)).
  If the request asked for PoP and attestation is imported, the credential logs an `EventAuthentication` message explaining why it didn't request PoP.
  The credential can't see the other case: when the service client's transport can't bind, azcore clears `EnableMTLSPoP` before the credential is called.
  So `BearerTokenPolicy` also logs, at `log.EventRequest`, the first time it clears the option. It logs once per policy, so once per client, because it can't tell whether the application wants PoP.
  A policy marks itself as logged only while a listener is enabled, so enabling logging later still produces the message.

This deliberately differs from C#, whose transport-update path doesn't request a bearer token when a custom transport can't accept the certificate.
It isn't a fallback after a failure: the policy doesn't request PoP at all, so no bound token is ever presented as bearer.
Exposing a wrapper's underlying `*http.Transport` would not preserve custom routing;
the SDK-owned factory avoids that assumption.

**Decision: no strict mode.** An application that imports attestation but uses a transport that can't bind gets bearer tokens, and only the logs say why.
That matches other cases where PoP isn't possible, such as hosts without KeyGuard, and Go can't distinguish an intentional import from a transitive one.
The README states that importing the integration permits PoP rather than requiring it. Revisit an opt-in "require PoP" option if customers ask for enforcement.

**Tests:**
- azcore: `TestCanBind` checks transport and TLS eligibility; `TestTransportPolicyMTLSPreservesCustomRouting` covers caller routing. `TestMTLSPoPCustomTransport` checks that the credential sees no PoP request and the request succeeds with bearer.
- azidentity: `TestMTLSTransportSupported`, an "unbindable transport" case in `TestManagedIdentityCredential_Attestation`, and a "transport can't bind" case in the DAC probe regression test.
- attestation (imported): "transport can't bind" for the credential, and "Key Vault transport can't bind" for the service client, both end to end.
- Resource tests exercising PoP use the default binding transport or an `*http.Client` configured with the factory.

### AZC-14: Bound connections depend on TLS 1.2 renegotiation

**Priority:** P1 · **Status:** Open (human follow-up)

Raised by Vinay on #28119.
Key Vault requests the client certificate after the initial handshake. Go's `crypto/tls` can respond only through TLS 1.2 renegotiation: its TLS 1.3 client answers a post-handshake `CertificateRequest` with an `unexpected_message` alert (`handlePostHandshakeMessage` in `crypto/tls/conn.go`), and renegotiation isn't defined in TLS 1.3.
So `tokenBindingTransport.poolFor` pins bound connections to TLS 1.2 with `RenegotiateOnceAsClient`, and to HTTP/1.1, because HTTP/2 forbids renegotiation (RFC 9113, section 9.2.1).
Consequences:
- A base transport whose TLS config requires TLS 1.3 can't bind. Since [AZC-13](#azc-13-wrapped-transports-fail-pop-requests), such pipelines get bearer tokens instead of failing.
- Bound traffic doesn't use HTTP/2. Bearer and unauthenticated requests keep the base transport's TLS and HTTP versions.
- Go PoP depends on Key Vault's front end continuing to allow TLS 1.2 renegotiation.

**Done:** the rationale is documented alongside the bound TLS configuration and in the azidentity README. `policy.ClientOptions.Transport` distinguishes ordinary custom transports from binding-capable ones.
**On-demand live check:** the [smoke app][smoke] reads a secret through the SDK with a bound token, so it fails if Key Vault stops renegotiating. Running it requires KeyGuard hardware; the instructions are not a run result.
**Remaining (human):** confirm with the Key Vault team that TLS 1.2 renegotiation will stay supported, and ask whether TLS 1.3 post-handshake authentication is planned. If Go adds post-handshake authentication to `crypto/tls`, bound connections can allow TLS 1.3.

---

## azidentity

### AZI-1: DAC IMDS probe performs binding-strength discovery

**Priority:** P1 · **Status:** Fixed (capability discovery only for eligible PoP requests)

The initial implementation called MSAL's `Capabilities()` for DAC's first IMDS
probe, even without the attestation import, when only source availability mattered.

Discovery also works out the binding strength. What that costs depends on the host:

| Host | Original availability probe | Unconditional capability probe (superseded) |
|---|---|---|
| IMDSv1-only VM | 1 request | 3 requests: IMDSv2 probe, IMDSv1 probe, compute metadata |
| IMDSv2 Windows VM | 1 request | IMDSv2 probe, then creates and persists a KeyGuard CNG key |
| IMDSv2 Linux VM | 1 request | IMDSv2 probe; the key provider fails immediately |

That discovery ran under the same 1-second `imdsProbeTimeout`.
A timeout makes DAC skip managed identity and move to the next credential.
The timeout doesn't cover key provisioning, though: `bindingStrengthFor` calls `getOrCreateKey`, which takes no context and can wait up to `bindingKeyLockTimeout` (10 seconds) for the cross-process key lock, plus the time to create the VBS key. So on an IMDSv2 Windows host the probe can block for well over a second. `Capabilities` then sees the expired context, returns an error, and caches nothing, so DAC reports a working managed identity as unavailable, and the key has been created anyway.

**Resolution:** `managedIdentityClient.discover` distinguishes availability from
binding strength. During initial chain selection, a bearer request gets one
headerless IMDS request under a one-second deadline. When registered, expect HTTP
400 for the missing header (including ACI's response), not a proxy's 403. Without
registration, retain the legacy any-response check. Neither performs key provisioning.
Only a request signaling PoP on Windows amd64 IMDS, with registration, no opt-out
and a bindable credential transport, uses `Capabilities()` under a ten-second
probe deadline. Both probes disable retries and respect earlier caller deadlines.
Token acquisition uses the original context. Selecting MIC alone in DAC skips
the availability probe.

`TestDefaultAzureCredential_IMDS` covers ordinary requests with the import, absent
registration, opt-out, an unbindable transport, and an unsupported platform.
[MSAL issue #695](https://github.com/AzureAD/microsoft-authentication-library-for-go/issues/695)
records the separate request for source-only discovery and context-aware key provisioning.

### AZI-2: Error unwrapping is a new public behavior

**Priority:** P1 · **Status:** Fixed (unwrapping removed)

The baseline gave azidentity's error types `Is` and `Unwrap() []error` methods for the first time.
That let `errors.Is` and `errors.As` reach MSAL error types, `context` errors, and each credential's error inside a chain.
Reachable errors are public API ([Working with Errors in Go 1.13](https://go.dev/blog/go1.13-errors), "Whether to Wrap").

**Why it was added:** the only consumer was Key Vault's `classifyAuthenticationFailure`. It needed to:

- recognize azidentity errors without importing azidentity;
- read the unavailable and chain flags;
- walk causes to classify each chain child and find `AADSTS3921996` in MSAL's error.

Applications never needed it.

**Alternatives considered:**

- **Keep `Unwrap` and document it:** rejected; it commits to MSAL types and chain structure.
- **Wrap returned errors in an `errorinfo` type:** rejected. Every credential's concrete return type would change, breaking `err.(*AuthenticationFailedError)` type assertions at runtime.
- **A classifier registered from `init`:** this would add no public method, but it needs global state.
- **Match on the top-level message only:** this loses per-child classification of chain errors.

**Fix:** a single `AuthenticationFailure` method, following the same pattern as the existing `NonRetriable` marker.

- **`sdk/internal/errorinfo`:**
  - The `AuthenticationFailure` interface and the `AuthenticationFailureInfo{Unavailable, Chained, Causes}` struct replace the `AuthenticationError` interface and three sentinel errors.
  - The struct allows fields to be added later. Each field's zero value means "no" or "unknown", so a mismatched module version is safe.
  - Go's `internal` import rule (verified) keeps applications from naming the type or the interface.
- **`sdk/azidentity/errors.go`:**
  - `AuthenticationFailedError` and `credentialUnavailableError` implement `AuthenticationFailure()`, documented as being for Azure SDK modules and not covered by compatibility guarantees.
  - `Is` and `Unwrap` are removed, so `errors.Is` and `errors.As` behave exactly as in 1.15.0.
  - `AuthenticationRequiredError` gets the method through embedding, as it does `NonRetriable`.
- **`sdk/azidentity/chained_token_credential.go`:** the extra `errors.As(err, &authFailedErr)` stop condition is reverted. It only existed because of `Unwrap`.
- **`sdk/security/keyvault/internal/tenant_token_binding_credential.go`:**
  - The classifier type-asserts each node it visits to `errorinfo.AuthenticationFailure` and reads the info struct; the classification rules are unchanged.
  - `errors.Is` can't see causes any more, so cancellation is checked on each node visited.
- **Changelogs:**
  - azidentity drops the unwrapping bullet and notes the SDK-only method under Other Changes.
  - sdk/internal describes the new `errorinfo` types.
  - The [design record][design] describes the same contract.
- **Tests:**
  - `TestAuthenticationFailedErrorFromMSAL` and `TestChainedTokenCredential_AuthenticationFailure`, covering nested chains and all-unavailable chains, check the info returned and that causes are *not* reachable through `errors.Is`.
  - They replace the three unwrapping tests.
  - Key Vault's `authenticationTestError` now implements the new interface without `Unwrap`, matching azidentity, and the 23-case classification table passes unchanged.

**Standard library precedent for exported-but-internal API:**

- `testing.InternalTest`: "an internal type but exported because it is cross-package".
- `testing.MainStart`: "not subject to the Go 1 compatibility document"; its signature uses the unexported `testDeps` type.
- `net/http.NoBody`: an exported variable of an unexported type.

### AZI-3: Attestation activation is process-wide

**Priority:** P2 · **Status:** Fixed (documented)

Importing `azidentity/attestation` anywhere in the build permits attested PoP
process-wide; it does not require PoP. MIC and DAC each have a per-credential
`DisableMTLSPoP` option. A library's transitive import changes what eligible
requests can do in every app that depends on it.

**Decision:** accept the design and add guidance.
A stray activation only affects requests that meet all of these:

- the request comes from a managed identity credential that hasn't opted out;
- a service policy signals PoP for it (today only updated Key Vault clients);
- the resource route and credential transport can bind;
- the process runs on Windows amd64 and IMDS discovery reports KeyGuard binding.

Everything else stays bearer.
A requirement in `go.mod` alone doesn't activate the integration; the package must be imported.

**Fix:** `attestation/attestation.go` and the [integration README][attestation] explain that importing the package is an application-level decision and that libraries shouldn't import it.
The README also points to `DisableMTLSPoP` for keeping an individual credential on bearer authentication.

### AZI-4: Unreachable and redundant checks in GetToken

**Priority:** P2 · **Status:** Fixed

In the PoP path of `managedIdentityClient.GetToken`:

- At the revision reviewed, `Capabilities()` returned errors only when the context was canceled, so the other error branches appeared unreachable.
- `capabilities.IsMtlsPoPSupportedByHost()` was redundant.
  It's true whenever binding strength is above `None`, so the `>= MtlsBindingStrengthKeyGuard` check that followed already implied it.

**Fix (`sdk/azidentity/managed_identity_client.go`):**

- **Redundant call removed.** Selection is now just `MaxSupportedBindingStrength >= MtlsBindingStrengthKeyGuard`.
  A comment explains why the code doesn't use `IsMtlsPoPSupportedByHost`: it's also true for software keys, and MSAL binds only KeyGuard keys.
  The existing table test covers `None` ("unsupported host"), `Software` and `KeyGuard`.
- **Error branches retained.** The pinned revision reports ordinary lower-strength
  results without returning an error. A missing source during the DAC probe can
  still let the chain continue; a canceled caller doesn't select bearer.
  See [AZI-7](#azi-7-transient-keyguard-failure-selects-bearer-for-the-tokens-lifetime).

### AZI-5: design.md ships in the module

**Priority:** P1 · **Status:** Open

The [design record][design] includes the implementation plan, historical
validation, and decisions. It sits at the module root and would ship in the module zip.

**Resolution:** move the content to the PR description or an engineering doc outside the module.
The [Key Vault shared policy][kv-policy] documents its own behavior and no longer links to the plan.
This file (`issues.md`) needs the same treatment before merge.

### AZI-6: Attestation module doesn't isolate native code

**Priority:** — · **Status:** Won't fix

`azidentity/attestation` only sets a process-wide flag.
The native attestation loader (`LoadLibraryEx` in `attestation_windows.go`), the IMDSv2 code, and the CNG key provider all live in MSAL's core `managedidentity` package.
They're compiled into every azidentity build whether or not the module is imported.

**Reason:** this comes from MSAL's packaging, not this change.
The module is an opt-in switch; it was never meant to isolate dependencies.
The DLL is loaded only when an attested acquisition actually runs.

### AZI-7: Transient KeyGuard failure selects bearer for the token's lifetime

**Priority:** P2 · **Status:** Fixed

Found by Copilot code review on #28119.
When PoP is requested, `managedIdentityClient.GetToken` binds only if discovery succeeds and `MaxSupportedBindingStrength >= MtlsBindingStrengthKeyGuard`.
In MSAL v1.11.0-beta.1, `bindingStrengthFor` (`imdsv2_capabilities.go`) reports a key-provider failure as `Software` with an `ErrorReason` and no error, and marks the result unsettled, so MSAL's own cache re-asks after 30 seconds.
With that beta, azidentity selected bearer. Key Vault's PoP token cache could keep that bearer token until refresh, typically hours, even after KeyGuard recovered.

**Why beta.1 couldn't distinguish a transient failure from a permanent one:**

- A Windows host without VBS fails key creation, which `bindingKeyCreateError` (`keyprovider_windows.go:294`) wraps as `ErrCredentialGuardNotAvailable`.
  `bindingStrengthFor` treats only `ErrMtlsNotSupportedForPlatform` as settled, so this permanent condition produces the same `Capabilities` as a briefly unavailable key storage provider.
- MSAL documents that `ErrorReason` "is not a reliable signal that binding is unavailable" and sets it for settled cases too.
- Failing on `Software` with an `ErrorReason` would therefore break every PoP-requesting call (Key Vault) on Windows hosts without VBS, which get bearer tokens today.

**Interim mitigation (#28119):** cap bearer `RefreshOn` at five minutes on Windows
when discovery reported less than KeyGuard with an `ErrorReason`. This reduced the
delay after recovery but unnecessarily rechecked permanently unsupported hosts.
[MSAL issue #694](https://github.com/AzureAD/microsoft-authentication-library-for-go/issues/694)
records the need to distinguish an unsupported host from failed discovery.

**Combined candidate:** use public `3a911b0406f6`, which recovers stale post-reboot
keys without changing preselection policy. The later `54f0ba3a6889` turns a v1
compute-metadata failure or an unrecognized Windows provider status (including
`NTE_VBS_UNAVAILABLE`) into a discovery error. It also treats
`ErrCredentialGuardNotAvailable` as definitive when repeated cross-process key
replacement can return that same error. A token refresh can't repair a
credential-lifetime negative capability cache.

At the recovery floor, these failures leave a detected source and a lower tier;
MSAL expires transient answers after 30 seconds. On eligible Windows x64 requests,
cap bearer `RefreshOn` at five minutes **regardless of `ErrorReason`**: a v1
software result following temporary v2 loss can have no reason. Preserve earlier
refresh times and expiration. There's no extra network probe for a definitive
result in MSAL's cache. `TestManagedIdentityCredential_IMDSv1Discovery` exercises
the public MSAL cache and token-request retries; `TestManagedIdentityCredential_BindingRecheck`
models native provider outcomes and a later KeyGuard selection without touching CNG.
After selection, attestation failures are returned; this rule never retries a failed bound request as bearer.

### AZI-8: Retained client options share the caller's slices

**Priority:** P2 · **Status:** Fixed

Found by Copilot code review on #28119.
`newManagedIdentityClient` keeps a copy of the caller's `ClientOptions`, and `NewMtlsClient` builds a new pipeline from it each time MSAL needs an mTLS client, long after construction.
The copy still shared the caller's slices, so changing a policy in the caller's options after construction changed later mTLS pipelines but not the original one. Copying the slices at construction keeps the configuration stable, consistent with the Go SDK's [client immutability guideline](https://azure.github.io/azure-sdk/golang_introduction.html#client-immutability).

**Fix (`sdk/azidentity/managed_identity_client.go`):** the constructor clones every slice the pipeline reads (`PerCallPolicies`, `PerRetryPolicies`, `Logging.AllowedHeaders`, `Logging.AllowedQueryParams`, `Retry.StatusCodes`) before building either pipeline, so both use the values from construction time.
`slices.Clone` keeps nil slices nil, so the defaulting of IMDS retry status codes is unchanged.
**Test:** `TestManagedIdentityClient_MTLSFactory` replaces the caller's per-call policy after construction and asserts mTLS pipelines still run the original. It fails without the fix.

---

## keyvault/internal

### KV-1: Tenant-denial detection depends on error text

**Priority:** — · **Status:** Won't fix

`classifyAuthenticationFailure` in `sdk/security/keyvault/internal/tenant_token_binding_credential.go`
matches `AADSTS3921996` in the text of individual errors, not a flattened chain message.

**Reason:** C# does the same.

- `Azure.Security.KeyVault.Shared/src/TenantTokenBindingCredential.cs` matches `\bAADSTS3921996\b` against each `Exception.Message`.
- Its tests deliberately reject structured `error_codes` JSON.

On the real managed identity path, Go finds the code at three levels:

1. azidentity's formatting of the response body in `AuthenticationFailedError.Error()`;
2. MSAL's `CallErr`;
3. MSAL's `entraTokenError`, which includes Entra's `error_description`.

A change to azidentity's error formatting therefore wouldn't break detection.

**Residual risk:** errors with no MSAL cause, such as third-party credentials, depend only on azidentity's formatting.
The azsecrets end-to-end test exercises that more fragile shape.
The keyvault/internal "inner message" test case covers the MSAL shape.

### KV-2: Extra bearer acquisition after tenant denial

**Priority:** — · **Status:** Fixed

After a denial, the fallback bearer token was stored in azcore's PoP cache.
Clearing the flag on the next lookup switched caches and called `GetToken` again.

**Fix:** keep the service's PoP signal stable for cache lookup. The credential
wrapper applies per-tenant bearer-only memory on acquisition instead. Subsequent
reads reuse the fallback token without merging the [two caches](#azc-7-separate-bearer-and-pop-token-caches).
The azsecrets `TestClientMTLSPoP` tenant-fallback case expects one PoP attempt and
one bearer acquisition per fresh client, not another acquisition on the second read.

### KV-3: Empty tenant ID shares one fallback entry

**Priority:** P2 · **Status:** Not an issue

The fallback memory is keyed by `strings.ToLower(tro.TenantID)` in `tenantTokenBindingCredential`.
The concern was that if `parseTenant` returns `""`, every such tenant shares one entry, so a denial for one would switch all of them to bearer.

**Finding:** one shared entry is correct.

- **When it can happen:** a valid challenge can supply a scope while leaving
  tenant selection to the credential. The absence of a scope, not of a tenant,
  determines whether the client must send an unauthenticated request first.
- **Why sharing is right:** an empty `TenantID` means "use the credential's own default tenant".
  The memory belongs to one client and wraps one credential, so every request recorded under `""` goes to the same tenant.
- **C# parity:** `TenantTokenBindingCredential.cs` keys both lookup and insert on `context.TenantId ?? string.Empty`.
- **The proposed fix would be worse:** skipping memory for `""` would make that tenant request PoP, and be denied, on every token acquisition.

No change was made.

### KV-4: Go accepts wrappers that C# rejects

**Priority:** — · **Status:** By design

Go falls back through ordinary single-error wrappers above the authentication error, such as `fmt.Errorf("…: %w", authErr)`.
C#'s `arbitrary-wrapper` test requires the top-level exception to be `AuthenticationFailedException`.

**Reason:** wrapping with `%w` is normal in Go, and the code comment says so.
Text in a wrapper above the authentication error is never matched, so the divergence doesn't widen what can trigger a fallback.

---

## Validation

### TEST-1: Race detector not run

**Priority:** P1 · **Status:** Open

During review, the tests passed for azcore, sdk/internal, azidentity (through a temporary workspace), azidentity/attestation, and keyvault/internal.
They weren't run with `-race`, because cgo wasn't available.
The new code has concurrent state:

- the certificate pools on each SDK-owned `tokenBindingTransport`, including concurrent reuse and retirement;
- `tenantTokenBindingCredential.bearerOnlyTenants`;
- the two token caches;
- `TestTenantTokenBindingCredential_Concurrent`.

**Resolution:** run the race detector on a machine with cgo, or confirm CI does, for all of these modules:

- `azcore/internal/exported/...`
- `azcore/runtime/...`
- `azcore/arm/runtime/...`
- `azidentity/...`
- `security/keyvault/internal/...`
- the Key Vault client `mtls_pop_test.go` files

[design]: https://github.com/Azure/azure-sdk-for-go/blob/main/sdk/azidentity/design.md
[kv-policy]: https://github.com/Azure/azure-sdk-for-go/blob/main/sdk/security/keyvault/internal/README.md#unreleased-mtls-proof-of-possession-integration
[attestation]: https://github.com/Azure/azure-sdk-for-go/blob/main/sdk/azidentity/attestation/README.md
[smoke]: https://github.com/Azure/azure-sdk-for-go/blob/main/sdk/azidentity/testdata/mtls-pop-smoke/README.md
