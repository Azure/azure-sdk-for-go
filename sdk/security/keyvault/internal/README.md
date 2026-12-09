# Key Vault Internal Module for Go

This module contains shared code for all the Key Vault SDKs, mainly the challenge authentication policy.

## Unreleased mTLS proof-of-possession integration

The shared policy signals mTLS PoP support for requests from clients that add
`NewTokenBindingPolicy` to their per-call policies: Secrets, Keys, Certificates, and
Administration clients, including Managed HSM. Clients built without it keep bearer
authentication. On the first unauthenticated request the policy withholds the body.
Once it knows the scope, it authorizes subsequent requests and CAE resends even when
the challenge leaves tenant selection to the credential.
Credentials returning ordinary bearer tokens continue to work without a special transport.

Challenge-resource verification is on by default. If a client explicitly disables it
for a custom gateway, the policy still prefers a resource matching the vault domain.
If none matches, it prefers the first absolute resource URL over a relative gateway
scope such as `read`. The tenant and scope always come from the same challenge.
An in-flight operation keeps its own authentication context on retry; another
operation's tenant or scope change cannot supply its token.

Eligible managed identity requests use the optional
[attestation integration](https://github.com/Azure/azure-sdk-for-go/blob/main/sdk/azidentity/attestation/README.md).
Customer code doesn't need a Key Vault PoP enable flag. Bound tokens use their binding
certificates through the default SDK transport. To customize TLS or proxy settings while
retaining binding support, use `runtime.NewTokenBindingTransport` as the transport of
an `http.Client`. After each authorization, the shared
policy sets `x-ms-tokenboundauth: true` for `mtls_pop` authorization and removes it otherwise.

Only a specifically classified token-acquisition denial containing the complete error code
`AADSTS3921996` permits a fresh acquisition with PoP disabled. The policy remembers this
decision case-insensitively per tenant, within that client, until the client is recreated,
even if the bearer acquisition fails. After a successful fallback, subsequent reads
use the cached bearer token until it needs renewal or the service challenges it.
Authentication logging reports the first decision
without tenant IDs or token contents. Cancellation, unclassified aggregate messages,
unrelated terminal authentication failures, and attestation/native dependency errors
don't permit fallback.

A bound HTTP 401 whose JSON `error.message` contains
`[MtlsCnfClaimRequestDataValidationFailed]` is retriable under the normal outer retry
policy. `NewTokenBindingPolicy` installs that classification ahead of the retry policy.
It isn't an authentication challenge resend or bearer fallback. Before retrying, the
authentication policy discards its cached PoP token and closes the certificate's idle
connections, so the retry uses the credential's current token and a new TLS handshake.
Configured retry counts, delays, operation overrides, and explicit `ShouldRetry` callbacks
still apply.
RBAC denials, other binding failures, and unsupported transports aren't fallback signals.

The internal bridges require matching unreleased local SDK modules for development.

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
