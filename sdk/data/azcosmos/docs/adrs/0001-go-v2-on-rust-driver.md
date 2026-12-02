<!--
Copyright (c) Microsoft Corporation. All rights reserved.
Licensed under the MIT License.
-->

# ADR-0001 — Build Go Cosmos V2 on the shared Rust driver

<!-- cSpell:ignore azcosmos cgo -->

**Status:** Approved (approval takes effect when this PR is merged)
**Date:** 2026-12-01

## Context

Cosmos DB execution policy (endpoint routing, retries and hedging, session consistency,
partition-level failover, query and change-feed planning, wire encoding, and diagnostics) is
large, changes often, and must behave consistently across language SDKs. The Rust driver
already implements that policy and exposes a native C ABI for non-Rust hosts. A separate Go
engine would duplicate the policy and risk drift. Go users still expect an idiomatic API:
modules, `context.Context`, typed errors, and Go-native data types.

## Alternatives considered

- **Implement a pure-Go driver.** Rejected because Go would maintain a second implementation of
  driver policy and would need its own parity effort for every driver change.
- **Bind to the typed Rust SDK.** Rejected because it would carry Rust models and serialization
  across the ABI; Rust [ADR-0001][rust-adr-0001] places the native layer over the driver, never
  the typed SDK, so Go keeps its own public types and model handling.
- **Run the driver out of process (sidecar or local service).** Rejected because it adds a
  deployment unit, an inter-process protocol, and another failure surface to every application.
- **Load a customer-installed shared library.** Rejected as the default because loader paths,
  upgrades, and ABI mismatches would become deployment problems instead of build-time errors.

## Decision

The Go V2 module (`github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/v2`) calls the Rust
driver through its C ABI using cgo.

- **Go owns** the public API, options, input validation, model serialization, error types, and
  application-facing lifetimes. No native pointers or handles appear in the public API.
- **The driver owns** transport, request signing, routing, retries, sessions, failover,
  query and feed execution, and diagnostics collection. Go does not run a second HTTP or retry
  pipeline; `ClientOptions` does not embed `azcore.ClientOptions`.
- **Data crosses the ABI** as flat, owned records following Rust [ADR-0005][rust-adr-0005].
  Go copies results it keeps before releasing the native owner.
- **Native code ships** as prebuilt static archives in target-specific Go modules, so a normal
  `go build` links the driver without a runtime download or library search path.
- **Versions must match.** The Go pin, vendored header, and linked library must report the same
  native interface version before any other ABI call is made.

Mechanics (request flow, ownership, concurrency, cancellation, errors, authentication,
diagnostics, and packaging) are specified in
[specification 0001](../specs/0001-go-v2-ffi-design.md).

## Consequences and exceptions

- cgo and a C toolchain are required. A build without cgo, or for a target without a native
  module, compiles a diagnostic stub whose constructors fail with a clear error.
- Supported platforms are limited to targets with published native modules. Adding a target
  requires a native artifact and executed tests on that target.
- Native fixes, including security fixes, reach applications only when they update the module
  and rebuild.
- Transport behavior comes from the driver. Following Rust [ADR-0006][rust-adr-0006] and the
  [adaptive HTTP transport][rust-transport] design, the Go `net/http` client and azcore
  pipeline policies do not apply to data-plane requests.
- A shared driver reduces policy drift but does not guarantee identical public APIs, defaults,
  or diagnostics across languages.
- Boundary costs (cgo crossings, copies, and a second runtime) are real and are tracked through
  performance testing rather than assumed negligible.

## Authoritative references

- [Specification 0001 — Go Cosmos V2 FFI design](../specs/0001-go-v2-ffi-design.md)
- Rust [ADR-0001][rust-adr-0001], [ADR-0005][rust-adr-0005], and [ADR-0006][rust-adr-0006]
- Rust [native wrapper][rust-spec-0019] and [native async invocation][rust-spec-0020] specifications
- Native distribution: [Azure/azure-cosmos-driver][distribution]
- Implementation move to the feature branch: [#28123](https://github.com/Azure/azure-sdk-for-go/pull/28123);
  earlier proposal: [#27238](https://github.com/Azure/azure-sdk-for-go/pull/27238) (closed)

[rust-adr-0001]: https://github.com/Azure/azure-sdk-for-rust/blob/1eb20f6aab4887b3e8cf13383761e3e6d97a826a/sdk/cosmos/docs/adrs/0001-sdk-driver-native-layering.md
[rust-adr-0005]: https://github.com/Azure/azure-sdk-for-rust/blob/1eb20f6aab4887b3e8cf13383761e3e6d97a826a/sdk/cosmos/docs/adrs/0005-flat-native-abi-data-model.md
[rust-adr-0006]: https://github.com/Azure/azure-sdk-for-rust/blob/1eb20f6aab4887b3e8cf13383761e3e6d97a826a/sdk/cosmos/docs/adrs/0006-internal-http-transport.md
[rust-transport]: https://github.com/Azure/azure-sdk-for-rust/blob/1eb20f6aab4887b3e8cf13383761e3e6d97a826a/sdk/cosmos/docs/specs/0005-operation-and-transport-pipelines.md#6-adaptive-http-transport-layer
[rust-spec-0019]: https://github.com/Azure/azure-sdk-for-rust/blob/1eb20f6aab4887b3e8cf13383761e3e6d97a826a/sdk/cosmos/docs/specs/0019-native-wrapper.md
[rust-spec-0020]: https://github.com/Azure/azure-sdk-for-rust/blob/1eb20f6aab4887b3e8cf13383761e3e6d97a826a/sdk/cosmos/docs/specs/0020-native-async-invocation.md
[distribution]: https://github.com/Azure/azure-cosmos-driver
