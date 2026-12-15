<!--
Copyright (c) Microsoft Corporation. All rights reserved.
Licensed under the MIT License.
-->

# ADR-0003 — Support Linux arm64 and musl, selecting musl with a build tag

<!-- cSpell:ignore adrs azcosmos cgo glibc musl libc amd64 arm64 QEMU -->

**Status:** Accepted
**Date:** 2026-12-10
**Supersedes:** the Linux arm64 and Alpine/musl platform consequences of
[ADR-0001](0001-go-v2-on-rust-driver.md). The rest of ADR-0001 is unchanged.

## Context

[ADR-0001](0001-go-v2-on-rust-driver.md) allows a target only when it has a Go binding, a
published native archive, and executed tests. At that time V2 linked only glibc Linux amd64 and
macOS arm64. Linux arm64 compiled the diagnostic stub even though its archive was published, and a
musl (Alpine) build for Linux amd64 failed on the binding's glibc guard.

The [driver distribution][distribution] publishes four Linux modules: `linux/amd64`,
`linux/amd64-musl`, `linux/arm64`, and `linux/arm64-musl`. Each glibc module and its musl
counterpart use the same `cgo && linux && <arch>` build constraint. They differ only in the
archive and the system libraries their `#cgo LDFLAGS` name: glibc links `-lgcc_s -lutil -lrt
-lpthread -lm -ldl -lc`, and musl links `-lgcc_eh -lc`. Go build constraints have no term for the
C library, so `GOOS` and `GOARCH` cannot choose between them.

## Alternatives considered

- **Detect the C library automatically.** Rejected because no build constraint describes it. A
  cgo preprocessor check can reject the wrong C library but cannot change which Go package is
  imported, and run-time detection is too late to change what was linked.
- **Remove the glibc guard.** Rejected because Go would still link the glibc archive and its
  glibc system libraries against musl, failing at link time or producing a binary that depends
  on glibc symbols.
- **Make musl the default and add a `glibc` tag.** Rejected because most Linux builds use glibc,
  and existing glibc builds would break or need a new tag.
- **Publish musl support from a separate Go module.** Rejected because applications would import
  a different module path depending on the target C library.
- **Keep Linux arm64 on the stub.** Rejected because glibc and musl archives are published and
  both can be executed in CI.

## Decision

Linux amd64 and arm64 are native targets for both glibc and musl.

- **glibc is the default.** A cgo build for `linux/amd64` or `linux/arm64` without build tags links
  the glibc archive, as glibc `linux/amd64` builds did before.
- **musl is opt-in through the `musl` build tag.** `go build -tags musl` links the
  `linux/amd64-musl` or `linux/arm64-musl` archive. The tag must be set for every build, test,
  and vet command, for example through `GOFLAGS=-tags=musl`.
- **A mismatch fails at compile time.** Each glibc binding rejects a musl C toolchain and names
  `-tags musl`. Each musl binding rejects a glibc C toolchain and names `remove -tags musl`.
  Neither falls back to the stub.
- **The tag has no effect elsewhere.** macOS arm64 and stub targets ignore it.
- **Each claimed target is executed.** The `LinuxNative` CI stage runs
  [`test-linux.sh`][linux-script] in a glibc `linux/arm64` container and in Alpine `linux/amd64`
  and `linux/arm64` containers. The script checks archive selection, the mismatch failure, and
  the linked driver version, then runs the module tests. glibc `linux/amd64` remains covered by
  the existing native execution lane.

The [specification's platform matrix][spec-platforms] lists the resulting targets.

## Consequences and exceptions

- Alpine and other musl distributions are supported with `-tags musl`. Forgetting the tag fails
  the build with guidance, not at run time.
- The musl executable links musl libc dynamically and needs the musl loader at run time.
  `scratch` and other images without a C library remain unsupported.
- The arm64 CI lanes run under QEMU emulation on amd64 agents. They exercise correctness, not
  arm64 hardware performance or timing. Native arm64 agents should replace emulation when
  available.
- Native driver upgrades must update all four Linux distribution modules together with the
  version pin, header, and compatibility tests.
- A full dependency-graph download or vendoring can fetch all four Linux modules. Only the
  selected module is linked.
- ADR-0001's other exclusions are unchanged: Windows, macOS amd64, `CGO_ENABLED=0` builds, and
  Go 1.26 toolchains remain unsupported.

## Authoritative references

- [ADR-0001 — Build Go Cosmos V2 on the shared Rust driver](0001-go-v2-on-rust-driver.md)
- [Specification 0001, actual Go support versus published artifacts][spec-platforms]
- [Module README, Alpine and other musl distributions](../../README.md#building-with-the-driver)
- [Linux validation script][linux-script] and [CI definition][ci]
- Native distribution: [Azure/azure-cosmos-driver][distribution]

[spec-platforms]: ../specs/0001-go-v2-ffi-design.md#actual-go-support-versus-published-artifacts
[linux-script]: ../../eng/scripts/test-linux.sh
[ci]: ../../ci.yml
[distribution]: https://github.com/Azure/azure-cosmos-driver
