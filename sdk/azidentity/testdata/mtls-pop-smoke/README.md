# Managed identity mTLS PoP smoke test

This standalone, read-only app is an on-demand check of the local `azidentity` and
`azcore` integration with [MSAL's IMDSv2/mTLS PoP flow](https://github.com/AzureAD/microsoft-authentication-library-for-go/pull/662).
The smoke module and production `azidentity` share the same MSAL pin:
`v1.11.0-beta.1.0.20261116231815-3a911b0406f6` (the Windows reboot recovery commit).
The identity, core, SDK-internal, Key Vault shared, and Key Vault Secrets modules are
replaced with this checkout; replacements in a dependency's `go.mod` aren't inherited by an application.
The executable checks those five SDK replacements in its build metadata. Secrets must be local
because the client enables PoP by installing the shared module's token binding policy; a released
Secrets client stays bearer-only against the local shared module. The optional
attestation integration is also replaced locally and blank-imported by the default
build. A [separate negative-control build](#separate-activation-and-opt-out-checks)
omits that import.

The live smoke test is run on demand when a compatible VM and service fixture
are available. It is not intended for normal CI or weekly live CI, which cannot
assume those prerequisites. Fixture-free tests in the SDK module suites provide
the routine regression coverage described below.

## Prerequisites

- Go 1.26 or later to build.
- Run positive checks on an Azure Windows x64 (`windows/amd64`) VM with Credential Guard/VBS and KeyGuard available,
  native IMDSv2, and an assigned managed identity. Trusted Launch or Confidential
  VM configuration alone isn't proof that all these capabilities are enabled.
- An existing **public Azure** Key Vault configured to accept certificate-bound
  tokens and an existing test secret. Ordinary Key Vault availability does not
  establish that token binding is enabled. Use an approved mTLS PoP fixture.
- The identity needs permission to get that secret, for example the Key Vault
  Secrets User role, and network access to the vault, IMDS, and Entra.
- No managed identity source override environment variables. The app refuses
  `IDENTITY_*`, `IMDS_ENDPOINT`, `MSI_*`, `AZURE_POD_IDENTITY_AUTHORITY_HOST`,
  and `MSAL_MI_DISABLE_IMDS_V2` settings that could select another source or
  disable the feature. Run in a clean shell; the app doesn't clear variables.
  Configure `NO_PROXY` for `169.254.169.254` if your environment uses a proxy.

The app doesn't provision or modify Azure resources. MSAL may create a
VBS-isolated key and persist its issued certificate in the current user's
Windows certificate store. Don't export the private key, close its handle,
or delete a shared certificate/key container to obtain a cold-cache run.

## Test tenant and identity setup

Tenant access alone isn't sufficient. Follow the feature team's onboarding
instructions to obtain an IMDSv2-capable Windows VM and a token-binding-enabled
Key Vault in the test tenant. Generic VM or vault provisioning doesn't establish
that these preview capabilities are enabled.

From an administrative workstation with Azure CLI installed, select the test
tenant and subscription:

```powershell
az login --tenant "<test-tenant-id>"
az account set --subscription "<test-subscription-id>"
```

For a system-assigned identity, enable it on the test VM if necessary and obtain
its principal ID:

```powershell
az vm identity assign -g "<vm-resource-group>" -n "<vm-name>" --output none

$principalID = az vm show `
    -g "<vm-resource-group>" -n "<vm-name>" `
    --query identity.principalId -o tsv

$vaultID = az keyvault show --name "<vault-name>" --query id -o tsv
```

For an **RBAC-enabled** test vault, grant that identity permission to read secrets:

```powershell
az role assignment create `
    --assignee-object-id $principalID `
    --assignee-principal-type ServicePrincipal `
    --role "Key Vault Secrets User" `
    --scope $vaultID `
    --output none
```

Check that each Azure CLI command succeeds before proceeding. Allow time for RBAC
propagation. If the vault uses access policies instead of RBAC, grant the identity
the secret **Get** permission through an access policy. Use an existing,
non-sensitive test secret.

For a user-assigned identity, ensure it is attached to the VM and grant its
principal ID the same vault access instead. Obtain its `principalId` and
`clientId` with `az identity show -g "<identity-resource-group>" -n "<identity-name>"`.
Pass the **client ID**, not the principal ID, to the app's `-client-id` flag.

The app runs **on the VM** and authenticates as its managed identity, not the
Azure CLI account. It doesn't need Azure CLI on the VM, a client secret, or a
tenant-ID argument.

The default build blank-imports `azidentity/attestation`, automatically enabling attested issuance
for eligible mTLS PoP requests; there is no `-attestation` flag. Deploy `AttestationClientLib.dll`
from the `Microsoft.Azure.Security.KeyGuardAttestation` package
(`runtimes/win-x64/native`) alongside the executable or into System32, and install
the [x64 Microsoft Visual C++ 2015-2022 Redistributable](https://learn.microsoft.com/cpp/windows/latest-supported-vc-redist).
The DLL isn't loaded from the working directory or `PATH`. Deploying the DLL alone
doesn't activate attestation in an application without the import. Once selected,
attestation failures fail acquisition without falling back to an unattested credential.
Ordinary bearer requests remain unchanged.

## Build and run

From this directory in the current checkout, including the challenge
authentication fix:

```powershell
$env:GOWORK = "off" # Use this app's replacements, not a parent development workspace.
go test -mod=readonly -count=1 ./...
go build -mod=readonly -trimpath -o .\mtls-pop-smoke.exe .
if ($LASTEXITCODE -ne 0) { throw "Build failed" }

# System-assigned identity
.\mtls-pop-smoke.exe `
    -vault-url "https://<vault-name>.vault.azure.net" `
    -secret-name "<existing-test-secret>"

# User-assigned identity attached to this VM
.\mtls-pop-smoke.exe `
    -vault-url "https://<vault-name>.vault.azure.net" `
    -secret-name "<existing-test-secret>" `
    -client-id "<managed-identity-client-id>"
```

Alternatively select a user-assigned identity with `-object-id` or `-resource-id`.
Only one identity selector is permitted. Attestation selection is automatic.
The default overall timeout is five
minutes; override with `-timeout 10m`. To build elsewhere and copy to the VM,
preserve the relative SDK module replacements and build with `GOOS=windows`
and `GOARCH=amd64`. The VM doesn't need Go to run the executable.
Copy the newly built executable to the VM and run it there from a clean
PowerShell session. Check `$LASTEXITCODE` immediately after the app exits.

### Record the two positive SDK reads

Add `-record-sdk .\sdk-pop.json` to the positive command on the approved VM. The
file is created only after the SDK completes a cold challenge (401) and two
certificate-bound secret reads (200). Use a new file name for each run. The trace
contains only a format version, the operation name, and the authorization scheme
and status of each exchange. It does not include headers, URLs, certificate
identifiers, tokens, or response bodies. No TLS-intercepting proxy is used.
This is evidence for those two reads, not an HTTP playback asset or a result for
the rest of the smoke run; check the executable's exit status separately.

For an existing Key Vault key or Managed HSM, the smoke module also provides an
opt-in, read-only test using the VM's system-assigned identity. From this module
with `GOWORK=off`, build `go test -mod=readonly -trimpath -c -o service-reads.test.exe`. On the approved
VM set `AZURE_POP_LIVE_OPERATION` to `GetKey` or `GetSettings`, `AZURE_POP_LIVE_ENDPOINT`
to the corresponding public Azure service URL, and `AZURE_POP_LIVE_RECORDING`
to a new JSON file. For `GetKey` also set `AZURE_POP_LIVE_KEY` to an existing
test key name. Run `.\service-reads.test.exe -test.run '^TestLiveServiceBoundReads$' -test.v`
once per service and require PASS, not SKIP. Neither operation creates resources
or writes to the service. A bearer result or a service denial does not count as
a successful PoP read.

### Reboot recovery

After a successful run, rerun the same command after an owner-approved VM reboot,
without deleting keys or certificates. Every check must pass again. The pinned
MSAL fix recognizes `NCryptOpenKey` status `0x8009003A`
(`NTE_VBS_CANNOT_DECRYPT_KEY`) as an unusable per-boot key and recreates it through
the existing race-aware provisioning path. Access-denied and other unrelated
open failures are not treated as missing keys. Offline MSAL tests cover this
classification and concurrent-replacement decisions without requiring hardware
or a reboot.

### Optional concurrency and identity isolation

These are bounded, on-demand additions, disabled unless explicitly selected:

```powershell
.\mtls-pop-smoke.exe `
    -vault-url "https://<vault-name>.vault.azure.net" `
    -secret-name "<existing-test-secret>" `
    -concurrency 4 `
    -isolation-client-id "<user-assigned-client-id-guid>"
```

`-concurrency` accepts 2-8 workers (zero disables it). After the ordinary smoke
checks, it runs one concurrent wave against a shared SDK client, then another
against two SDK clients sharing the same credential. Each wave has an authorized
baseline. A failure cancels sibling requests, and all workers finish before the
app returns. The overall `-timeout` also applies to these checks.
For multi-process coverage, run two instances concurrently under the same Windows
account, selecting the system identity in one and a UAMI in the other. Keep both
processes bounded by `-timeout` and require both exit codes to be zero. This uses
normal key provisioning; do not clear shared keys or certificates beforehand.

`-isolation-client-id` independently creates a system-assigned credential and a
credential for the specified UAMI, regardless of the primary identity selector.
Both identities must be assigned to the VM and authorized to read the same
secret. It alternates system/UAMI SDK reads twice, with separate SDK clients and
credential caches, and directly reenters each credential between reads. Every
acquisition must retain its identity claims and valid certificate binding. The
UAMI's `appid` (or `azp`) must match the requested GUID; the two principals must
be distinct and belong to the same tenant. Identity claims aren't printed.
The identities may share the underlying CNG key or certificate; differing keys
are not required. These checks do not force cold native key creation.

Offline tests exercise actual concurrent local TLS reads, cancellation and
failure propagation, and alternating SDK reads with deliberately crossed
identity tokens. Like the rest of this app, they require an explicit test run
in this nested module, not ordinary SDK CI discovery.

### DefaultAzureCredential (DAC)

Add `-dac` to run the same smoke checks through `DefaultAzureCredential` instead
of directly constructing `ManagedIdentityCredential`. For this test, set
`AZURE_TOKEN_CREDENTIALS=prod`: it retains the production credential chain and
its IMDS probe, while excluding developer-credential fallback. Selecting only
`ManagedIdentityCredential` disables the probe and is rejected by this mode.

Run in a clean shell without environment/workload credentials. The app rejects
`AZURE_TENANT_ID`, client secrets/certificate paths, username/password, and
federated token files so another credential cannot satisfy the test. It doesn't
change the environment itself.

```powershell
$env:AZURE_TOKEN_CREDENTIALS = "prod"
# AZURE_CLIENT_ID must be unset (not merely empty) for system-assigned identity.
.\mtls-pop-smoke.exe -dac `
    -vault-url "https://<vault-name>.vault.azure.net" `
    -secret-name "<existing-test-secret>"

$env:AZURE_CLIENT_ID = "<user-assigned-client-id-guid>"
.\mtls-pop-smoke.exe -dac `
    -client-id $env:AZURE_CLIENT_ID `
    -vault-url "https://<vault-name>.vault.azure.net" `
    -secret-name "<existing-test-secret>"
```

DAC supports UAMI selection by client ID only. The environment value must match
`-client-id`; the app also checks the returned token's identity. Run
`-isolation-client-id` separately without `-dac`. `-concurrency` works with DAC.
The blank import activates the same automatic selection for DAC's managed identity credential.

The first call on a cold DAC is an ordinary Key Vault SDK read. The shared policy
requests PoP automatically, exercising the managed identity probe and bound-token
acquisition before the explicit bearer and PoP regression checks. Both the SDK
challenge cache and credential chain start cold; neither is pre-seeded.
The initial DAC probe has two paths, both without retries:

- For an eligible PoP request on Windows x64 (native IMDS, attestation imported,
  not opted out, binding-capable transports), DAC delegates to MSAL `Capabilities`
  with a **10-second** timeout. Discovery can provision a binding key on IMDSv2;
  the result determines whether KeyGuard strength is available. If IMDS is detected
  below KeyGuard, the credential uses bearer with `RefreshOn` capped at five minutes
  even without a diagnostic reason. A failure after selecting KeyGuard is returned,
  never retried as bearer by the credential.
- Otherwise (including ordinary bearer, no import, opt-out, and other platforms),
  DAC sends **one** IMDS availability request without the `Metadata` header, with
  a **1-second** timeout. When registered it expects HTTP 400 for the missing header,
  not a proxy's 403; without registration it retains the legacy any-response check.
  It does not probe binding strength.

The caller's earlier deadline wins in both cases. Token acquisition uses the
original context; neither probe timeout is an end-to-end limit. Fixture-free
`azidentity` tests exercise both probe paths, deadline/cancellation and reuse
of the initial capability result; mock IMDSv1 responses avoid native key creation.

### Certificate reissuance and cross-language coexistence

Use MSAL's existing Windows live test
`TestIMDSv2BoundTokenIsRejectedWithoutCertificate` for real certificate
reissuance. Configure `IMDSV2_E2E_VAULT` (hostname only) and `IMDSV2_E2E_SECRET`,
and select that test with the `e2e` build tag in the MSAL checkout. It requires a
working system-assigned identity, including Graph token acquisition in its
preflight. Keep `AttestationClientLib.dll` alongside the compiled test executable
(not merely in the current directory). This test must prove both original and
reissued token/certificate pairs work, the certificates differ, and presenting
the original token with the new certificate gets a binding-specific rejection.
An arbitrary 403 or transport failure is not proof.

For coexistence, run this Go smoke app, the supplied C# live runner with
`--expect pop`, then this Go app again, sequentially under the same Windows
account and with the same identity. Preserve the C# runner's verified bundle
and inspect its per-case results and skips. Never delete the shared
`KeyGuardRSAKey` container or certificates between runs. This checks sequential
cross-language reuse, not concurrent Go/C# key replacement.

MSAL force refresh reissues a certificate; it does not prove natural
lifetime-driven renewal or rotation of the underlying key. Neither scenario
requires exposing force refresh through `azidentity`.

## Required results

For the default positive run, every check must pass, the process must exit zero, and the final message must be
`PASS: all mTLS PoP smoke checks`:

1. A fresh `azsecrets.Client` with no PoP enable flag reads the secret twice, before
   any direct token acquisition. A credential wrapper requires propagation of the
   request-level PoP signal, validates every returned binding, and checks a selected
   UAMI's client ID. The client starts cold, including its initial unauthenticated
   challenge; the app doesn't pre-seed it or substitute a hand-built pipeline.
2. Ordinary token acquisition returns a nonempty, unexpired bearer token without
   a binding certificate.
3. `GetToken` with `policy.TokenRequestOptions.EnableMTLSPoP` returns a live
   binding certificate and matching private-key public component.
   The token's `cnf.x5t#S256` must equal the leaf certificate's SHA-256 thumbprint.
4. A direct HTTPS secret GET succeeds with `Authorization: mtls_pop`,
   `x-ms-tokenboundauth: true`, and the binding certificate.
5. The **same token**, same URL, and same headers on a fresh connection with
   **no certificate** produce a 4xx response naming `MissingClientCertificate`.
   A timeout, TLS failure, redirect, unrelated 403, or 5xx doesn't pass.
6. A subsequent ordinary acquisition on the same credential remains unbound,
   checking bearer/PoP cache isolation without assuming exact token reuse.

The SDK now supports narrowly classified tenant-denial fallback, but the positive
eligible-host scenario deliberately requires bound tokens. A bearer result isn't a passing PoP smoke check.
Binding-validation retries use the normal outer retry policy; this app continues to disable
automatic retries to make its live checks explicit.

JWT decoding checks the binding claim, **not the signature**. Resource requests
on an approved fixture are needed to establish server acceptance and enforcement.
Console failures identify the check and, when available, the HTTP status or a
fixed diagnostic such as `deadline exceeded`. Neither console output nor the JSON
trace includes token strings, certificate identifiers, fixture URLs or paths,
secret values, driver messages, or response content (including service error codes).

The direct HTTPS checks use dedicated transports, TLS 1.2, client renegotiation,
and `GetClientCertificate`. They verify the server certificate and refuse
redirects. The automatic SDK path leaves binding and connection pooling to `azcore`.

## Failure interpretation

- Acquisition failure: inspect Windows Credential Guard/KeyGuard, IMDSv2,
  identity assignment, Entra connectivity, and resource opt-in. The SDK selects bearer
  on a known unsupported host; the positive scenario requires a bound token and reports that as a
  smoke-test failure. Selected attestation failures don't continue to another credential.
- If attestation is suspected, check that the default build includes the blank
  import and that the attestation DLL and x64 Visual C++ runtime are installed.
  Raw IMDS and native-library messages are intentionally omitted.
- Direct request HTTP 403/404: check token-binding opt-in, network restrictions,
  RBAC propagation, and secret existence. The status alone doesn't distinguish
  authorization, network, and binding failures. A successful token request alone
  does not verify resource access.
- Missing-certificate request succeeds: token binding isn't being enforced.
- Missing-certificate request fails for another reason: inconclusive, not a pass.
- Automatic SDK request fails before requesting a token: the resource client's
  challenge/pipeline integration is failing, even if a separate direct request succeeds.

Offline unit tests exercise certificate/claim validation, rejection criteria,
TLS and headers, redirects, SDK flag checking, and local-module guards. They
don't prove that a machine has IMDSv2, a real KeyGuard key, or a token-binding
enabled vault. A live run on the fixture is required for end-to-end verification.

### Challenge authentication regression coverage

The offline `TestKeyVaultSDKColdChallenge` test runs the real `azsecrets.Client`
against a local TLS server. It requires one certificate-free, unauthenticated
challenge followed by two successful, certificate-authenticated secret reads,
with the PoP flag reaching the credential and its token cached.

For the SDK **resource client**, leave `ClientOptions.Transport` unset, or pass
an `*http.Client` whose `Transport` is the unwrapped result of
`azcore/runtime.NewTokenBindingTransport`. The loopback Secrets, Keys and Managed
HSM tests use the latter with their test server's root CA. A plain `*http.Client`
(including one with a nil or ordinary `*http.Transport`) or a wrapped round
tripper is not binding-capable. Use pipeline policies for middleware. Unsupported
routes request bearer rather than PoP; they cannot send a returned bound token.

Anonymous challenges use the ordinary connection pool without installing the
token's certificate. Bound requests require HTTPS with TLS 1.2 renegotiation
and HTTP/1.1, refuse redirects, and use separate certificate-scoped pools without
TLS session resumption. The SDK checks proxy compatibility before acquisition
and again for the outbound request. HTTPS proxies aren't supported for binding.

### Separate activation and opt-out checks

The default executable includes the blank import and requires bound tokens.
Build a separate executable without the import, and run explicit opt-out on
the imported executable:

```powershell
$env:GOWORK = "off"
go test -mod=readonly -count=1 ./...
go test -mod=readonly -tags=noattestation -count=1 ./...
go build -mod=readonly -trimpath -tags=noattestation -o .\mtls-pop-smoke-noimport.exe .
if ($LASTEXITCODE -ne 0) { throw "No-import build failed" }

.\mtls-pop-smoke-noimport.exe `
    -vault-url "https://<vault-name>.vault.azure.net" `
    -secret-name "<existing-test-secret>"

# Use the default imported executable built above.
.\mtls-pop-smoke.exe -disable-mtls-pop `
    -vault-url "https://<vault-name>.vault.azure.net" `
    -secret-name "<existing-test-secret>"
```

Both controls require ordinary and PoP-requested direct acquisitions to return
bearer tokens without binding certificates. A fresh SDK client must then read the
secret twice with bearer authorization and no token-binding header. The
fixture-free TLS control tests additionally reject presentation of a client certificate.
Each control must exit zero with its own final message:

- No import: `PASS: no-import control returns bearer tokens and SDK reads remain bearer`
- Imported opt-out: `PASS: imported integration with explicit opt-out returns bearer tokens and SDK reads remain bearer`

Repeat with `-client-id` for UAMI. Both executables also accept `-dac` with the
[DAC environment requirements](#defaultazurecredential-dac); with `-disable-mtls-pop`,
that sets `DefaultAzureCredentialOptions.DisableMTLSPoP`. Don't combine the no-import
build with explicit opt-out, or
combine either control with concurrency/identity-isolation flags.
The `noattestation` build tag is private to this smoke app, not the SDK activation
contract. It removes the optional package from the compiled dependency graph;
merely keeping that module in `go.mod` does not activate it. Both variants check
their actual registration state before running.

Keep the parent identity suite and optional integration suite as separate binaries
as well. The integration test commands in the "Offline activation checks" section of the
[attestation README](https://github.com/Azure/azure-sdk-for-go/blob/main/sdk/azidentity/attestation/README.md)
provide routine imported/unimported and opt-out coverage without hardware.

### Offline regression coverage in normal CI

The standalone app and its tests are intentionally in a nested module under
`testdata`. Ordinary module `go test ./...` and SDK CI discovery do not include
that module; the hardware-backed smoke test remains an on-demand check, not a
CI prerequisite.
The following fixture-free regressions are in the normal SDK module suites:

- `azidentity`: automatic selection gates (including no import, opt-out, unsupported
  hosts, and discovery failures), MSAL attestation and minimum-strength options,
  binding-certificate propagation, failure without downgrade, and certificate-scoped
  acquisition pipelines that preserve middleware and caller-owned transports.
- `azidentity/attestation`: a separate imported test binary verifies activation,
  unsupported-host bearer selection, opt-out, ordinary bearer requests, and
  construction without discovery. These tests run from the optional module, not
  as part of the parent module's `go test ./...`.
- `azidentity`: on Windows, real MSAL IMDSv2 metadata requests select the requested
  client, object, or resource ID (or the system-assigned identity). A mocked
  metadata rejection stops the test before native key creation, attestation, or
  certificate-store access, and must not trigger an IMDSv1 fallback.
- `azcore/runtime`: certificate-free cold challenges followed by bound requests,
  authorization scheme and binding headers, CAE challenges, concurrent cached
  requests, bearer/PoP cache isolation, certificate expiration, redirects,
  server trust, and unsupported transports.
- `keyvault/internal`: automatic request signaling, POST body replay, strict tenant-denial
  classification, concurrent tenant memory, cancellation, and bounded binding-validation
  retries that preserve response bodies and caller overrides.
- Key Vault clients: real TLS secrets reads, real credential-chain fallback, late
  bound-to-bearer tenant transitions, and request signaling through every shared-policy
  consumer (Secrets, Keys, Certificates, and the four Administration clients).
- `azcore/runtime`: forcing SDK cache reacquisition switches the certificate
  actually presented on the TLS connection. A retried 503 and a subsequent
  cached request retain the renewed token/certificate pair. This is synthetic
  certificate replacement, not proof of real IMDS/Entra renewal or rotation.

Run the focused suites from their respective module directories:

```powershell
# sdk\azidentity
go test -count=1 -run 'MTLSPoP|Attestation|BindingCertificate|BindingRecheck|IMDSv1Discovery|DiscoveryCancellation|MTLSFactory|^TestDefaultAzureCredential_IMDS$' .

# sdk\azcore
go test -count=1 -run MTLSPoP ./runtime ./arm/runtime
```

These tests need no managed identity, Azure permissions, attestation DLL, or
token-binding-enabled vault. They guard SDK integration behavior without relying
on the availability of the live fixture. They cannot establish native KeyGuard
availability, successful MAA attestation, real certificate issuance/rotation, or
service-side binding enforcement. Preserve a successful live smoke run as
separate evidence, and repeat it for release or authentication-dependency
changes when the fixture is available.
