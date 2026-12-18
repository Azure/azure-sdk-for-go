# Azure Identity Client Module for Go

The Azure Identity module provides [Microsoft Entra ID](https://learn.microsoft.com/entra/fundamentals/whatis) token-based authentication support across the Azure SDK. It includes a set of `TokenCredential` implementations, which can be used with Azure SDK clients supporting token authentication.

[![PkgGoDev](https://pkg.go.dev/badge/github.com/Azure/azure-sdk-for-go/sdk/azidentity)](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity)
| [Microsoft Entra ID documentation](https://learn.microsoft.com/entra/identity/)
| [Source code](https://github.com/Azure/azure-sdk-for-go/tree/main/sdk/azidentity)

# Getting started

## Install the module

This project uses [Go modules](https://github.com/golang/go/wiki/Modules) for versioning and dependency management.

Install the Azure Identity module:

```sh
go get -u github.com/Azure/azure-sdk-for-go/sdk/azidentity
```

## Prerequisites

- an [Azure subscription](https://azure.microsoft.com/free/)
- [Supported](https://aka.ms/azsdk/go/supported-versions) version of Go

### Authenticating during local development

When debugging and executing code locally, developers typically use their own accounts to authenticate calls to Azure services. The `azidentity` module supports authenticating through developer tools to simplify local development.

#### Authenticating via the Azure CLI

`DefaultAzureCredential` and `AzureCLICredential` can authenticate as the user
signed in to the [Azure CLI](https://learn.microsoft.com/cli/azure). To sign in to the Azure CLI, run `az login`. On a system with a default web browser, the Azure CLI will launch the browser to authenticate a user.

When no default browser is available, `az login` will use the device code
authentication flow. This can also be selected manually by running `az login --use-device-code`.

#### Authenticate via the Azure Developer CLI

Developers coding outside of an IDE can also use the [Azure Developer CLI](https://aka.ms/azure-dev) to authenticate. Applications using the `DefaultAzureCredential` or the `AzureDeveloperCLICredential` can use the account logged in to the Azure Developer CLI to authenticate calls in their application when running locally.

To authenticate with the Azure Developer CLI, run `azd auth login`. On a system with a default web browser, `azd` will launch the browser to authenticate. On systems without a default web browser, run `azd auth login --use-device-code` to use the device code authentication flow.

## Key concepts

### Credentials

A credential is a type which contains or can obtain the data needed for a
service client to authenticate requests. Service clients across the Azure SDK
accept a credential instance when they are constructed, and use that credential
to authenticate requests.

The `azidentity` module focuses on OAuth authentication with Microsoft Entra ID. It offers a variety of credential types capable of acquiring a Microsoft Entra access token. See [Credential Types](#credential-types "Credential Types") for a list of this module's credential types.

### DefaultAzureCredential

`DefaultAzureCredential` simplifies authentication while developing apps that deploy to Azure by combining credentials used in Azure hosting environments with credentials used in local development. For more information, see [DefaultAzureCredential overview][dac_overview].

## Managed Identity

`DefaultAzureCredential` and `ManagedIdentityCredential` support
[managed identity authentication](https://learn.microsoft.com/entra/identity/managed-identities-azure-resources/overview)
in any hosting environment which supports managed identities, such as (this list is not exhaustive):
* [Azure App Service](https://learn.microsoft.com/azure/app-service/overview-managed-identity)
* [Azure Arc](https://learn.microsoft.com/azure/azure-arc/servers/managed-identity-authentication)
* [Azure Cloud Shell](https://learn.microsoft.com/azure/cloud-shell/msi-authorization)
* [Azure Kubernetes Service](https://learn.microsoft.com/azure/aks/use-managed-identity)
* [Azure Service Fabric](https://learn.microsoft.com/azure/service-fabric/concepts-managed-identity)
* [Azure Virtual Machines](https://learn.microsoft.com/entra/identity/managed-identities-azure-resources/how-to-use-vm-token)

### Azure Arc user-assigned identities

On Azure Arc, `ManagedIdentityCredential` supports selecting a user-assigned identity by client,
object, or resource ID through `ManagedIdentityCredentialOptions.ID`. `DefaultAzureCredential`
supports selecting one by client ID through the `AZURE_CLIENT_ID` environment variable.
The Azure Arc agent must support user-assigned
identities and confirm the requested identity in its token response. Otherwise, token acquisition
fails rather than authenticating the machine's system-assigned identity.

### Managed identity mTLS proof of possession

`ManagedIdentityCredential`, including the instance used by `DefaultAzureCredential`, can
automatically select attested certificate-bound (`mtls_pop`) tokens on Windows virtual machines
with Credential Guard enabled and IMDSv2 available. Activate the optional
[attestation integration](https://github.com/Azure/azure-sdk-for-go/blob/main/sdk/azidentity/attestation/README.md) with a blank import:

```go
import (
  "github.com/Azure/azure-sdk-for-go/sdk/azidentity"
  _ "github.com/Azure/azure-sdk-for-go/sdk/azidentity/attestation"
  "github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets"
)

cred, err := azidentity.NewDefaultAzureCredential(nil)
if err != nil {
  // handle error
}
client, err := azsecrets.NewClient("https://<vault-name>.vault.azure.net/", cred, nil)
if err != nil {
  // handle error
}
```

Activation is process-wide, including transitive imports. Merely requiring the module in
`go.mod` doesn't activate it. Package initialization only registers availability: it doesn't
load native libraries, contact endpoints, or create keys. Native attestation remains in MSAL
and is performed lazily when required for issuance.

Importing the integration permits PoP; it doesn't require it. Managed identity uses ordinary bearer
tokens whenever PoP isn't possible: on hosts without KeyGuard support, when PoP is disabled, or when
a transport can't present the binding certificate (see below). Requests succeed either way, and
there's no option to require PoP. To confirm PoP is in use, check the `azcore/log` output, which
explains transport-related cases, or inspect `AccessToken.BindingCertificate` on direct token requests.
The credential uses public MSAL Go `v1.11.0-beta.1.0.20261116231815-3a911b0406f6`,
which includes Windows reboot recovery. For an eligible Windows x64 request, if MSAL detects
IMDS but reports less than KeyGuard, the credential requests bearer and caps its `RefreshOn`
at five minutes (or MSAL's earlier time). Even a valid IMDSv1 result can follow a temporary
loss of IMDSv2. This hint lets caches recheck on subsequent use without changing token expiry.

The target resource must support certificate-bound tokens. Updated Key Vault clients
automatically signal PoP support, so ordinary Key Vault client construction
doesn't need an enable flag. Other services aren't automatically opted in; their authentication
policies must explicitly signal support per token request. There is no client-level PoP enable
flag. Ordinary bearer requests don't evaluate binding strength. Without the import,
or when successful capability discovery reports an unsupported host, managed identity uses
ordinary bearer acquisition. Discovery errors aren't treated as known lack of support.
Set `ManagedIdentityCredentialOptions.DisableMTLSPoP: true` to opt a managed identity credential
out of bound-token acquisition, or `DefaultAzureCredentialOptions.DisableMTLSPoP: true` to opt out
the managed identity credential in a `DefaultAzureCredential` chain. Other credentials, in the chain
or used directly, don't acquire bound tokens in this release; mTLS PoP is supported only for
managed identity.
See the [compiled examples](https://github.com/Azure/azure-sdk-for-go/blob/main/sdk/azidentity/attestation/example_test.go) for default construction and MIC opt-out.

On eligible Windows hosts, deploy `AttestationClientLib.dll` from the
`Microsoft.Azure.Security.KeyGuardAttestation` package (`runtimes/win-x64/native`) alongside the
executable or into System32, and install the
[x64 Microsoft Visual C++ 2015-2022 Redistributable](https://learn.microsoft.com/cpp/windows/latest-supported-vc-redist).
The DLL isn't loaded from the working directory or `PATH`. Deploying the DLL alone doesn't
activate the integration. Once attested acquisition is selected, failures, including missing
native dependencies, are returned by the credential without retrying unattested acquisition
or continuing the default credential chain.

Key Vault has one narrowly classified exception: a token-service tenant denial with error code
`AADSTS3921996` triggers fresh bearer acquisition and a client-lifetime, tenant-scoped decision.
Cancellation and unrelated or mixed terminal errors don't permit fallback. The specific bound
HTTP 401 validation marker is handled by the normal bounded retry policy, not bearer fallback.
See the [shared Key Vault policy](https://github.com/Azure/azure-sdk-for-go/blob/main/sdk/security/keyvault/internal/README.md)
for details. This preview requires coordinated unreleased SDK modules.

Configure `AZURE_CLIENT_ID` to select a UAMI with `DefaultAzureCredential`.
When the chain includes managed identity and other credentials, it first probes IMDS
with retries disabled, under the caller's earlier deadline if there is one. If the
request enables PoP on Windows x64 (the integration is imported, PoP isn't
disabled, and the credential transport can bind), the probe delegates IMDS discovery to MSAL
under a ten-second deadline, and MSAL must detect an IMDS source. Otherwise it sends a
single request without the `Metadata` header under a one-second deadline. As in earlier
releases, any HTTP response to this reachability probe lets the credential attempt token
acquisition, even when the integration is imported. The actual token request uses the
original caller context and its configured retries, not the probe deadline.
Selecting only `ManagedIdentityCredential` through `AZURE_TOKEN_CREDENTIALS`
continues to skip this initial probe. A capability probe does not retry 404 on an IMDSv1-only
host. The IMDS token endpoint still uses its normal retry policy, including retries on 404.
MSAL's [native KeyGuard provisioning](https://github.com/AzureAD/microsoft-authentication-library-for-go/issues/695)
can finish after the probe context expires. The credential discards that discovery result;
ordinary bearer probes do not provision keys.

**Preview limitation:** The [pinned MSAL](https://github.com/AzureAD/microsoft-authentication-library-for-go/blob/3a911b0406f6d36b3f4fb5faf442f85c6d00f771/apps/managedidentity/managedidentity.go#L758-L776)
applies a 100-second deadline to each managed identity HTTP call, including ordinary bearer
calls without the import or with PoP disabled. One such call includes all SDK retries and
backoff for that HTTP request. A shorter caller deadline still wins. Increasing `TryTimeout`
or `MaxRetries` can't extend this limit. A slow endpoint can therefore exhaust its budget
before an attempt that would have succeeded with
[MSAL v1.10.1](https://github.com/AzureAD/microsoft-authentication-library-for-go/blob/v1.10.1/apps/managedidentity/managedidentity.go#L703-L713).
MSAL also [serializes cold managed identity acquisitions](https://github.com/AzureAD/microsoft-authentication-library-for-go/blob/3a911b0406f6d36b3f4fb5faf442f85c6d00f771/apps/managedidentity/managedidentity.go#L863-L888)
across the process. A request for a different resource can reach its own deadline while
waiting, before sending an HTTP request.

Bound resource connections use TLS 1.2 with client-certificate renegotiation, over HTTP/1.1.
Key Vault requests the client certificate after the initial TLS handshake. Go's `crypto/tls`
supports that only through TLS 1.2 renegotiation, not TLS 1.3 post-handshake authentication, and
HTTP/2 doesn't permit renegotiation. Bearer and unauthenticated requests keep the transport's own
TLS and HTTP versions. Redirects and ARM
auxiliary tenant authentication aren't supported for bound requests. Leave `ClientOptions.Transport`
nil on both the credential and the resource client for the default PoP-capable configuration.
For a custom **credential** transport, MSAL needs an `*http.Client` with a nil transport or a
standard `*http.Transport` without custom TLS dialing. IMDSv2 binding discovery and bound-token
acquisition do not follow redirects, even if the client's `CheckRedirect` callback permits them.
Ordinary bearer requests retain the caller's redirect policy. For a custom **resource client** transport,
use an `*http.Client` whose transport is constructed with `azcore/runtime.NewTokenBindingTransport`
and permits TLS 1.2 and HTTP/1.1. Other custom resource transports continue to use bearer tokens.
When the credential's own transport is the reason,
it logs an `EventAuthentication` message; when a client's transport is the reason, the client's
authentication policy logs once at `log.EventRequest`. Ordinary bearer requests preserve the caller's
transport configuration.

For direct token acquisition, set `policy.TokenRequestOptions.EnableMTLSPoP` and inspect the
returned `AccessToken.BindingCertificate`. When it is non-nil, present it through
`tls.Config.GetClientCertificate`, use the `mtls_pop` authorization scheme, and set
`x-ms-tokenboundauth: true`. Keep the certificate alive for as long as its token and connections
are used; don't modify it or close its private key. When no certificate is returned, use ordinary
bearer authorization instead. Azure SDK pipelines select the authorization and transport from
the actual returned token.

### Service Fabric transport requirements

On Service Fabric, `ManagedIdentityCredential` pins the endpoint certificate to
`IDENTITY_SERVER_THUMBPRINT` and rejects redirects. Leave `ClientOptions.Transport` `nil` to use
the default transport. A custom transport must be an `*http.Client` whose `Transport` is `nil` or
an `*http.Transport` without custom TLS dialing or verification callbacks. The credential derives
the pinned client without modifying the caller's client. Unsupported transports cause credential
construction to fail. See the [troubleshooting guide](https://aka.ms/azsdk/go/identity/troubleshoot#azure-service-fabric-managed-identity)
for configuration errors.

## Examples

- [Authenticate with DefaultAzureCredential](#authenticate-with-defaultazurecredential "Authenticate with DefaultAzureCredential")
- [Define a custom authentication flow with ChainedTokenCredential](#define-a-custom-authentication-flow-with-chainedtokencredential "Define a custom authentication flow with ChainedTokenCredential")
- [Specify a user-assigned managed identity for DefaultAzureCredential](#specify-a-user-assigned-managed-identity-for-defaultazurecredential)

### Authenticate with DefaultAzureCredential

This example demonstrates authenticating a client from the `armresources` module with `DefaultAzureCredential`.

```go
cred, err := azidentity.NewDefaultAzureCredential(nil)
if err != nil {
  // handle error
}

client := armresources.NewResourceGroupsClient("subscription ID", cred, nil)
```

### Specify a user-assigned managed identity for DefaultAzureCredential

To configure `DefaultAzureCredential` to authenticate a user-assigned managed identity, set the environment variable `AZURE_CLIENT_ID` to the identity's client ID.

### Define a custom authentication flow with `ChainedTokenCredential`

`DefaultAzureCredential` is generally the quickest way to get started developing apps for Azure. For more advanced scenarios, `ChainedTokenCredential` links multiple credential instances to be tried sequentially when authenticating. It will try each chained credential in turn until one provides a token or fails to authenticate due to an error.

The following example demonstrates creating a credential, which will attempt to authenticate using managed identity. It will fall back to authenticating via the Azure CLI when a managed identity is unavailable.

```go
managed, err := azidentity.NewManagedIdentityCredential(nil)
if err != nil {
  // handle error
}
azCLI, err := azidentity.NewAzureCLICredential(nil)
if err != nil {
  // handle error
}
chain, err := azidentity.NewChainedTokenCredential([]azcore.TokenCredential{managed, azCLI}, nil)
if err != nil {
  // handle error
}

client := armresources.NewResourceGroupsClient("subscription ID", chain, nil)
```

## Credential Types

### Credential chains

|Credential|Usage|Reference
|-|-|-
|[DefaultAzureCredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#DefaultAzureCredential)|Simplified authentication experience for getting started developing Azure apps|[DefaultAzureCredential overview][dac_overview]|
|[ChainedTokenCredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#ChainedTokenCredential)|Define custom authentication flows, composing multiple credentials|[ChainedTokenCredential overview][ctc_overview]|

### Authenticating Azure-Hosted Applications

|Credential|Usage
|-|-
|[EnvironmentCredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#EnvironmentCredential)|Authenticate a service principal or user configured by environment variables
|[ManagedIdentityCredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#ManagedIdentityCredential)|Authenticate the managed identity of an Azure resource
|[WorkloadIdentityCredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#WorkloadIdentityCredential)|Authenticate a workload identity on Kubernetes

### Authenticating Service Principals

|Credential|Usage
|-|-
|[AzurePipelinesCredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#AzurePipelinesCredential)|Authenticate an Azure Pipelines [service connection](https://learn.microsoft.com/azure/devops/pipelines/library/service-endpoints?view=azure-devops&tabs=yaml)
|[ClientAssertionCredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#ClientAssertionCredential)|Authenticate a service principal with a signed client assertion
|[ClientCertificateCredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#ClientCertificateCredential)|Authenticate a service principal with a certificate
|[ClientSecretCredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#ClientSecretCredential)|Authenticate a service principal with a secret

### Authenticating Users

|Credential|Usage
|-|-
|[InteractiveBrowserCredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#InteractiveBrowserCredential)|Interactively authenticate a user with the default web browser
|[DeviceCodeCredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#DeviceCodeCredential)|Interactively authenticate a user on a device with limited UI

### Authenticating via Development Tools

|Credential|Usage
|-|-
|[AzureCLICredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#AzureCLICredential)|Authenticate as the user signed in to the Azure CLI
|[AzureDeveloperCLICredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#AzureDeveloperCLICredential)|Authenticates as the user signed in to the Azure Developer CLI
|[AzurePowerShellCredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#AzurePowerShellCredential)|Authenticates as the user signed in to Azure PowerShell

## Environment Variables

`DefaultAzureCredential` and `EnvironmentCredential` can be configured with environment variables. Each type of authentication requires values for specific variables:

### Service principal with secret

|variable name|value
|-|-
|`AZURE_CLIENT_ID`|ID of a Microsoft Entra application
|`AZURE_TENANT_ID`|ID of the application's Microsoft Entra tenant
|`AZURE_CLIENT_SECRET`|one of the application's client secrets

### Service principal with certificate

|variable name|value
|-|-
|`AZURE_CLIENT_ID`|ID of a Microsoft Entra application
|`AZURE_TENANT_ID`|ID of the application's Microsoft Entra tenant
|`AZURE_CLIENT_CERTIFICATE_PATH`|path to a certificate file including private key
|`AZURE_CLIENT_CERTIFICATE_PASSWORD`|password of the certificate file, if any

Configuration is attempted in the above order. For example, if values for a client secret and certificate are both present, the client secret will be used.

## Token caching

Token caching is an `azidentity` feature that allows apps to:

* Cache tokens in memory (default) or on disk (opt-in).
* Improve resilience and performance.
* Reduce the number of requests made to Microsoft Entra ID to obtain access tokens.

For more details, see the [token caching documentation](https://aka.ms/azsdk/go/identity/caching).

## Troubleshooting

### Error Handling

Credentials return an `error` when they fail to authenticate or lack data they require to authenticate. For guidance on resolving errors from specific credential types, see the [troubleshooting guide](https://aka.ms/azsdk/go/identity/troubleshoot).

For more details on handling specific Microsoft Entra errors, see the Microsoft Entra [error code documentation](https://learn.microsoft.com/entra/identity-platform/reference-error-codes).

### Logging

This module uses the classification-based logging implementation in `azcore`. To enable console logging for all SDK modules, set `AZURE_SDK_GO_LOGGING` to `all`. Use the `azcore/log` package to control log event output or to enable logs for `azidentity` only. For example:
```go
import azlog "github.com/Azure/azure-sdk-for-go/sdk/azcore/log"

// print log output to stdout
azlog.SetListener(func(event azlog.Event, s string) {
    fmt.Println(s)
})

// include only azidentity credential logs
azlog.SetEvents(azidentity.EventAuthentication)
```

Credentials log basic information only, such as `GetToken` success or failure and errors. These log entries don't contain authentication secrets but may contain sensitive information.

## Next steps

Client and management modules listed on the [Azure SDK releases page](https://azure.github.io/azure-sdk/releases/latest/go.html) support authenticating with `azidentity` credential types. You can learn more about using these libraries in their documentation, which is linked from the release page.

## Provide Feedback

If you encounter bugs or have suggestions, please
[open an issue](https://github.com/Azure/azure-sdk-for-go/issues).

## Contributing

This project welcomes contributions and suggestions. Most contributions require
you to agree to a Contributor License Agreement (CLA) declaring that you have
the right to, and actually do, grant us the rights to use your contribution.
For details, visit [https://cla.microsoft.com](https://cla.microsoft.com).

When you submit a pull request, a CLA-bot will automatically determine whether
you need to provide a CLA and decorate the PR appropriately (e.g., label,
comment). Simply follow the instructions provided by the bot. You will only
need to do this once across all repos using our CLA.

This project has adopted the
[Microsoft Open Source Code of Conduct](https://opensource.microsoft.com/codeofconduct/).
For more information, see the
[Code of Conduct FAQ](https://opensource.microsoft.com/codeofconduct/faq/)
or contact [opencode@microsoft.com](mailto:opencode@microsoft.com) with any
additional questions or comments.

<!-- LINKS -->
[ctc_overview]: https://aka.ms/azsdk/go/identity/credential-chains#chainedtokencredential-overview
[dac_overview]: https://aka.ms/azsdk/go/identity/credential-chains#defaultazurecredential-overview
