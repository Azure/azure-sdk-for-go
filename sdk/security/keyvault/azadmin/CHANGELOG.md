## Release History

### 1.7.0-beta.1 (Unreleased)

#### Features Added
* The `backup`, `ekm`, `rbac`, and `settings` clients support certificate-bound mTLS proof-of-possession
  (PoP) tokens. They signal PoP support on each token request; when the credential returns a bound token,
  the client presents it with the token's certificate over mTLS. Otherwise they use bearer authentication
  as before. Today only `azidentity.ManagedIdentityCredential` returns bound tokens, on eligible hosts with
  the `azidentity/attestation` module imported. See the azidentity README for requirements.

#### Breaking Changes

#### Bugs Fixed

#### Other Changes

### 1.6.0 (2026-11-18)

#### Features Added
* Added the `ekm` package for external key management operations

#### Breaking Changes
> These changes affect only code written against beta version v1.6.0-beta.1
* Renamed `ekm.KeyVaultClient` to `ekm.Client`
* Renamed `fake.KeyVaultServer` to `fake.Server` and `fake.NewKeyVaultServerTransport` to `fake.NewServerTransport`
  in the `ekm/fake` package
* Removed "Ekm" from `ekm.Client` method names and their option and response types e.g. `CreateEkmConnection`
  is now `CreateConnection` and `GetEkmCertificate` is now `GetCertificate`
* Renamed `ekm.ProxyInfo` fields `EkmProduct` and `EkmVendor` to `EKMProduct` and `EKMVendor`
* Renamed `ekm.Connection.ServerCaCertificates` to `ServerCACertificates` and
  `ekm.ProxyClientCertificateInfo.CaCertificates` to `CACertificates`

#### Other Changes
* Upgraded to API service version `2026-04-01`

### 1.6.0-beta.1 (2026-06-09)

#### Features Added
* Added the `ekm` package for external key management operations

#### Other Changes
* Upgraded to API service version `2026-01-01-preview`
* Upgraded dependencies
* The `ekm` package's tests require two new environment variables when
  recording: `EKM_PROXY_HOST` (EKM proxy host:port), `EKM_SERVER_CA_CERTIFICATE`
  (PEM or base64-encoded DER CA chain)

### 1.5.0 (2026-05-25)

#### Other Changes
* Upgraded to API service version `2025-07-01`

### 1.4.0 (2025-06-12)

#### Features Added
* Add fakes support (https://github.com/Azure/azure-sdk-for-go/tree/main/sdk/samples/fakes)

#### Other Changes
* Upgraded to API service version `7.6`

### 1.4.0-beta.1 (2025-04-10)

#### Features Added
* Added `BeginPreFullBackup` and `BeginPreFullRestore` operations

#### Other Changes
* Upgraded to API service version `7.6-preview.2`
* Upgraded dependencies

### 1.3.0 (2024-11-13)

#### Features Added
* Added API Version support. Users can now change the default API Version by setting ClientOptions.APIVersion

### 1.2.0 (2024-10-21)

#### Features Added
* Added CAE support
* Client requests tokens from the Vault's tenant, overriding any credential default
  (thanks @francescomari)

### 1.1.0 (2024-02-13)

#### Other Changes
* Upgraded to API service version `7.5`
* Upgraded dependencies

### 1.1.0-beta.1 (2023-11-09)

#### Features Added
* Managed Identity can now be used in place of a SAS token to access the blob storage resource when performing backup and restore operations.

#### Other Changes
* Upgraded service version to `7.5-preview.1`
* Updated to latest version of `azcore`.
* Enabled spans for distributed tracing.

### 1.0.1 (2023-08-24)

#### Other Changes
* Upgraded dependencies 

### 1.0.0 (2023-07-17)

#### Features Added
* First stable release of the azadmin module

### 0.3.0 (2023-06-08)

### Breatking Changes
* Renamed `SASTokenParameter` to `SASTokenParameters`
* Renamed `RestoreOperationParameters.SasTokenParameters` to `RestoreOperationParameters.SASTokenParameters`

### Other Changes
* Updated dependencies

### 0.2.0 (2023-04-13)

#### Breaking Changes
* Renamed `ServerError` to `ErrorInfo`

### 0.1.0 (2023-03-13)
* This is the initial release of the `azadmin` library
