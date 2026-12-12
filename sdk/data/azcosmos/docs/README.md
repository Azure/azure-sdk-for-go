<!--
Copyright (c) Microsoft Corporation. All rights reserved.
Licensed under the MIT License.
-->

# Azure Cosmos DB SDK for Go design documents

<!-- cSpell:ignore adrs -->

This directory records the design of the Go Cosmos V2 SDK, which binds to the shared Rust
Cosmos driver. It follows the layout used by the
[Rust Cosmos documentation](https://github.com/Azure/azure-sdk-for-rust/tree/main/sdk/cosmos/docs).

| Directory | Contents |
| --- | --- |
| `adrs/` | Architecture decision records: finalized, cross-cutting decisions with the alternatives considered. A decision is changed by a new ADR that supersedes it. |
| `specs/` | Feature specifications: detailed designs that are updated as the implementation evolves. |

Files are named `NNNN-kebab-case-title.md`, numbered in order of creation.

## Architecture decision records

| Number | Decision | Status |
| --- | --- | --- |
| [0001](adrs/0001-go-v2-on-rust-driver.md) | Build Go Cosmos V2 on the shared Rust driver | Accepted; Linux arm64 and musl consequences superseded by [0003](adrs/0003-linux-arm64-and-musl-support.md) |
| [0002](adrs/0002-share-runtime-caches-and-credentials.md) | Share metadata caches and credentials across clients on a runtime | Accepted |
| [0003](adrs/0003-linux-arm64-and-musl-support.md) | Support Linux arm64 and musl, selecting musl with a build tag | Accepted |

## Specifications

| Number | Specification |
| --- | --- |
| [0001](specs/0001-go-v2-ffi-design.md) | Go Cosmos V2 FFI design |
