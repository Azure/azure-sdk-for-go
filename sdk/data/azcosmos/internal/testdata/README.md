# Building the test emulator

<!-- cSpell:ignore PPAF ppaf -->

The Go native-driver tests use `azure_data_cosmos_emulator` from
[Azure/azure-sdk-for-rust](https://github.com/Azure/azure-sdk-for-rust).
This crate is not published to crates.io. Build it from source; it is separate from the
target-specific driver libraries consumed as Go modules.

The `DriverEmulator` stage in [`ci.yml`](../../ci.yml) pins:

- Rust source revision: `8ab5823f421e7d809be21ab6b5539c6b74d2eaf7`.
- Rust toolchain: `1.95.0`.
- Dependency versions: the source revision's `Cargo.lock`, enforced with `--locked`.

This revision matches the native driver v0.4.0 release source and supports aggregate query
execution and rewritten gateway plans. It also recognizes the empty-object `{}` partition-key
header sentinel as undefined, preserving its distinction from null.

Building requires Git, rustup, a C compiler/linker, and network access to GitHub,
Rust toolchain downloads, and Cargo dependencies. CI builds on glibc Linux/amd64.
CI copies the pinned Rust repository's Cargo feed configuration into an isolated
`CARGO_HOME` and authenticates using the same Azure Artifacts tasks as Rust CI.
Dependencies resolve through the Azure SDK Rust feed instead of direct crates.io access;
network isolation stays enabled. The pipeline identity needs read/upstream access to that feed.
For local use, build on a platform supported by the Go native binding (glibc Linux/amd64
or macOS/arm64).

From a directory outside the Go checkout, with rustup installed:

```sh
rustup toolchain install 1.95.0 --profile minimal
git init cosmos-emulator-source
git -C cosmos-emulator-source fetch --depth=1 \
  https://github.com/Azure/azure-sdk-for-rust.git \
  8ab5823f421e7d809be21ab6b5539c6b74d2eaf7
git -C cosmos-emulator-source checkout --detach FETCH_HEAD
cd cosmos-emulator-source
cargo +1.95.0 build --locked --release -p azure_data_cosmos_emulator \
  --target-dir ../emulator-target
```

Start `emulator-target/release/azure_data_cosmos_emulator` with `--config` pointing to
[`emulator-config.json`](emulator-config.json). Use the `accountEndpoint` in the stdout
JSON ready record as `AZCOSMOS_ENDPOINT`, and set `EMULATOR=true` for the Go tests.
When running in Docker, keep the emulator and Go tests in the same network namespace:
the configured listeners bind loopback.

The native availability tests also start
[`emulator-ppaf-config.json`](emulator-ppaf-config.json) as a separate single-write account
with per-partition failover enabled. Set its `accountEndpoint` as `AZCOSMOS_PPAF_ENDPOINT`;
tests that require that account skip when the variable is absent.

The pinned emulator still enforces East US as the account's only writer. The PPAF flag
advertises the capability but does not move a partition's writer to West US, and the
management API has no partition-writer transfer operation. Consequently,
`TestNativePPAFDiscoversWriteRegionPerPartition` uses test-only regional proxies to
model that service behavior. They identify physical partitions through missing-item
reads, advertise the original single-write account with proxy endpoints, and enforce
West US ownership for one physical partition while retaining East US ownership for
the others. Successful writes are forwarded to the real emulator's writer; the test
also reads the stored items directly from the emulator's West US replica. This tests
native discovery, partition-scoped routing, and persistence, not an actual emulator
or live-service writer transfer. The proxy does not implement client retry or cache policy.

When updating the emulator, change the pins in CI and this document together, then rerun
the Go emulator suite. A successful source build alone is not a compatibility check.

The configuration includes scalar `items`, two-level `query-hierarchical`, and three-level
`batch-hierarchical` containers in `itemdb`. Focused batch tests cover commit, persisted-state
rollback, conditional reads, null/undefined HPK isolation, prefix rejection, and content-response
ownership:

```sh
EMULATOR=true AZCOSMOS_ENDPOINT="<accountEndpoint>" \
  go test -run '^TestEmulatorTransactionalBatch' ./...
```

Batch Read If-None-Match tests check matching (304) and different (200) ETags without deriving
commitment from the outer status. The pinned emulator can commit writes around a conditional
304 read and then report HTTP 207. These conditional-read assertions are emulator-specific:
live-account checks with native driver v0.2.0 returned HTTP 200 for both matching and different
If-None-Match ETags, while a matching point-read control returned HTTP 304. Go preserves such raw
results, like the Rust SDK; emulator behavior does not establish real-service conditional or
commit/rollback semantics.

The emulator also retains batch read bodies when write content is disabled, unlike observed
live-account behavior with native driver v0.2.0. Explicit or inherited false can suppress both
read and write bodies on a live account; explicitly set
`TransactionalBatchOptions.Operation.EnableContentResponseOnWrite` to true when read bodies are
required. Passing emulator content-response tests does not certify this live-service behavior.
