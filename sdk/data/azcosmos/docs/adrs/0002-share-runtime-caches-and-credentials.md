<!--
Copyright (c) Microsoft Corporation. All rights reserved.
Licensed under the MIT License.
-->

# ADR-0002 — Share metadata caches and credentials across clients on a runtime

<!-- cSpell:ignore azcosmos Tokio -->

**Status:** Accepted
**Date:** 2026-12-01

## Context

A Go [`Runtime`][go-runtime] wraps one native driver runtime. Each client attached to it creates
its own driver, but drivers created from one runtime share its state. A client constructed
without `ClientOptions.Runtime` attaches to a process-wide default runtime. Applications often
create several clients for one account; if each client acquires tokens and reads account and
container metadata on its own, the duplicate requests add load on the authentication service and
the account.

V1 has no runtime. Each V1 client builds its own azcore pipeline, credential policy, and endpoint
manager, so V1 clients never share credentials or metadata.

## Alternatives considered

- **Isolate every client by default.** Rejected because each client would repeat token
  acquisition and metadata reads, and giving each client a private runtime would add a Tokio
  worker pool and connection pool per client.
- **Key the shared caches by credential.** Not adopted. A token credential exposes no stable
  identity to compare, so the key would be the credential instance, and separate instances for
  the same identity would stop sharing tokens and metadata.

## Decision

Clients attached to the same runtime share runtime-scoped native state, and clients constructed
without `ClientOptions.Runtime` share the process-wide default runtime.

- **Shared per runtime:** the Tokio worker pool, HTTP transport and connection pool, CPU sampler,
  runtime-level defaults, and the account and container metadata caches.
- **Credentials are shared through the container cache.** A cached container reference carries the
  account, including the credential, of the client that resolved it. The driver signs each
  operation with the credential on the operation's resource reference, so one client's requests
  can be signed with another client's credential, including after that client closes.
- **Not shared:** partition-key-range routing maps, session tokens, regional location state, and
  the hedging budget belong to each client's driver.
- **Isolation is per runtime.** Clients that must use separate identities for the same account
  use separate runtimes created with `NewRuntime`.

[Specification 0001][spec-identity] lists the cache keys and the signing path.

## Consequences and exceptions

- Same-account clients on one runtime avoid duplicate token requests and metadata reads, which
  reduces authentication-service load when many clients target one account.
- Authorization and audit records for a request can reflect the credential that resolved the
  container rather than the calling client's credential. Applications that use different
  identities, roles, or keys for one account on the default runtime do not get identity isolation.
- This behavior differs from V1 and must be called out in migration guidance. The Rust SDK's
  [`CosmosRuntime`][rust-runtime] wraps the same driver runtime, but its
  [`with_runtime`][rust-with-runtime] documentation names only the shared HTTP transport,
  connection pool, CPU sampler, and runtime-level defaults.
- Each isolated runtime starts its own multithreaded [Tokio pool][rust-native-runtime], by default
  with one worker thread per CPU core, and has its own connections and caches. Applications should
  isolate per identity, not per client.
- Closing a client does not release shared caches or credentials. They live as long as the
  runtime, and the default runtime lives as long as the process.
- Credential rotation, revocation, and cache-isolation behavior must be tested before release.
- Changing this default, for example by keying caches by credential, is a behavior change and
  requires a new ADR that supersedes this one.

## Authoritative references

- [Specification 0001, runtime sharing and identity][spec-identity]
- Go [`Runtime`][go-runtime] and [`ClientOptions.Runtime`][go-client]
- Rust [driver runtime][rust-driver-runtime] and [driver][rust-driver]
- Rust SDK [`CosmosRuntime`][rust-runtime] and [`with_runtime`][rust-with-runtime]

[spec-identity]: ../specs/0001-go-v2-ffi-design.md#runtime-sharing-and-identity
[go-runtime]: ../../runtime.go
[go-client]: ../../client.go
[rust-driver-runtime]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos_driver/src/driver/runtime.rs
[rust-driver]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos_driver/src/driver/cosmos_driver.rs
[rust-native-runtime]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos_driver_native/src/runtime.rs
[rust-runtime]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos/src/runtime.rs
[rust-with-runtime]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos/src/clients/cosmos_client_builder.rs
