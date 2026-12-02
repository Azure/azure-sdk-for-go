<!--
Copyright (c) Microsoft Corporation. All rights reserved.
Licensed under the MIT License.
-->

# Go Cosmos V2 FFI design

<!-- cSpell:ignore adrs azcosmos cgo glibc musl libc Tokio oneshot repr intptr toolchains SBOM SBOMs MinGW amd64 arm64 GOMAXPROCS -->

**Date:** 2026-12-01
**Decisions:** [ADR-0001 — Build Go Cosmos V2 on the shared Rust driver](../adrs/0001-go-v2-on-rust-driver.md)
and [ADR-0002 — Share metadata caches and credentials across clients on a runtime](../adrs/0002-share-runtime-caches-and-credentials.md)

This specification describes how the Go Cosmos V2 SDK exposes an idiomatic Go API over the
shared Rust Cosmos driver: the responsibilities on each side of the C ABI, the path of a
request, resource ownership, concurrency, cancellation, errors, authentication, diagnostics,
native distribution, compatibility, and testing.

## Scope and evidence

The module [README][go-readme] documents usage and supported behavior, and
[AGENTS.md][go-guidance] states the responsibility and lifetime rules. The Rust
[architecture overview][rust-architecture] is the reference for driver internals.

**Implemented** means present in the current source. **Proposed** identifies follow-up work or
acceptance criteria. **Unknown** identifies evidence or a decision still needed.

## 1. Decision summary and packaging alternatives

[ADR-0001](../adrs/0001-go-v2-on-rust-driver.md) records the architecture decision: expose an
idiomatic Go API over the shared Rust Cosmos driver through cgo and its C ABI. Application types
and Go contracts stay in Go; Cosmos execution policy stays in the driver. The ADR also lists the
architecture alternatives that were rejected, including a pure-Go driver.

The benefit is one implementation of routing, retry, session, failover, and query policy.
It does **not** automatically provide identical defaults, APIs, diagnostics, or performance
across language SDKs. The Rust SDK calls the driver directly, without this C ABI; bindings still
need contract and differential tests.

How the native library reaches a Go build is a feature-specific choice, recorded here:

| Packaging alternative | Benefit | Cost and disposition |
| --- | --- | --- |
| One Go module carrying all native targets | Simple version alignment and artifact discovery. | Larger module payload and binary churn in the SDK repository. Not selected. |
| Separate native modules in the SDK repository | Platform modules can be versioned independently. | Still puts generated binary history and publishing in the SDK repository. Not selected. |
| Separate distribution repository | SDK source stays small; target artifacts, provenance, and release validation have a dedicated home. | Requires coordinated ABI and module releases. Implemented. |
| Customer-installed shared library | Fits some centrally managed native deployments. | Introduces search-path, loader, upgrade, and ABI risks. Not supported. |
| Automatic downloader or pure-Go fallback | Could appear to hide native setup. | Nonstandard build-time downloads conflict with offline builds; a functional fallback would still need a second driver. Neither is implemented. |

No direct-mode transport, sidecar, or new public API is proposed by this document.

## 2. Responsibility boundaries

| Layer | Owns | Does not own |
| --- | --- | --- |
| Public Go SDK | `Client`, resource clients, domain values, generic model methods, options, validation, serialization hooks, Go error/response contracts, pager ergonomics. | Cosmos routing and retry algorithms; native pointers in public signatures. |
| Go binding and C callback shims | Conversion to ABI structs, version checks, lifetime guards, opaque correlation cookies, queue draining, response copying, credential callbacks. | A parallel HTTP retry policy or application-schema inference. |
| Rust native wrapper | Flat C ABI, request validation/copying, native handles, Tokio task submission, completion publication and native deallocation. | Go application types, Go scheduling, or Go error interfaces. |
| Rust driver | Transport and connection pools, authorization/signing, metadata/topology caches, regional routing, retries/hedging, session handling, query/feed plans, wire encoding, native diagnostics. | Application model serialization and Go-facing compatibility. |

See [Go API construction][client], [item serialization][serializer], the [native entry points][rust-submit],
and the [Rust execution layers][rust-architecture].
`ClientOptions` deliberately does not embed `azcore.ClientOptions`: a Go HTTP transport, retry
policy, or per-call pipeline policy would not control the Rust transport.
`azcore.TokenCredential` is an authentication adapter, not an azcore HTTP pipeline.

Generic writes use `encoding/json`, including application model hooks. Explicit item IDs and
partition keys are passed separately; the binding does not infer them by parsing the item or
compare them with application fields. ReadItem returns owned text-JSON bytes. Generic query
results are decoded in Go. Query envelopes, partition-key metadata, and patch protocol payloads
must not be presented to item-model hooks.

## 3. One point read, from Go to completion

Assume a successfully initialized, long-lived client and resolved container. A cold metadata
cache can still add work: container factories are fallible resolution operations, not resource
creation, and resolving metadata/topology is not guaranteed to be free or networkless.
The sequence shows admitted work; an immediate rejection ends the call without a queued result.

```mermaid
sequenceDiagram
    participant App as Application goroutine
    participant Go as Go binding
    participant ABI as Rust C ABI
    participant Driver as Rust driver and transport
    participant CQ as Native completion queue
    participant Reactor as Go reactor
    App->>Go: ReadItem(ctx, partitionKey, itemID, options)
    Go->>Go: Validate, acquire client guard, capture options
    Go->>ABI: Resolve container through cache
    ABI-->>Go: Awaited completion with owned container reference
    Go->>ABI: Submit singleton, borrowed request, integer cookie
    ABI->>ABI: Copy request, retain native references
    ABI-->>Go: Operation handle or immediate rejection
    ABI->>Driver: Spawn asynchronous execution
    Note over Go,Driver: Go caller waits on a channel. Rust owns retries and I/O
    Driver-->>ABI: Final response or error
    ABI->>CQ: Publish completion
    Reactor->>CQ: Wait and drain a batch
    CQ-->>Reactor: Completion with cookie and borrowed payload views
    Reactor-->>Go: Transfer exclusive completion ownership
    Go->>Go: Copy body, metadata, and diagnostics, then free native backing
    Go-->>App: ItemResponse or zero response and error
```

| Step | Implementation and contract |
| --- | --- |
| Validate and enter | [`ReadItem`][read-item] checks required arguments and options and builds an internal request. [`executeItem`][execute-item] clones options, acquires the client's read guard, then checks the context. |
| Capture configuration | [`snapshot` / `captureSnapshot`][snapshot] resolve an immutable native options snapshot. Item operations use it across native submission; submitted work retains a copy. An unset native end-to-end timeout can use the remaining context deadline with a one-second minimum. |
| Resolve and build | [`nativeDriver.execute`][execute-native] ensures initialization and asynchronously resolves the container through the native cache. It builds a flat request with counted strings, inline partition-key components, option sentinels, and the snapshot. |
| Admit | [`awaitCompletion`][await-completion] creates a buffered waiter and `cgo.Handle`, passes its integer value as `user_data`, and calls `cosmos_submit_singleton_operation`. A null operation handle means immediate rejection, with no later completion expected. |
| Execute | The [native wrapper][rust-submit] copies/validates the request, retains driver/runtime references, reserves queue work, and spawns `execute_singleton_operation`. The [driver][rust-driver] executes operation/transport policy, including retries; Go does not re-submit the logical read for each attempt. |
| Deliver | The [reactor][reactor] drains up to 64 records per wait, correlates the cookie, moves a record out of the reusable batch, and clears the batch slot before publishing it. |
| Prepare | [`completionResult.prepare`][completion] runs on the waiting caller, copies Go-owned body/headers/diagnostics, detaches any side-payload handles, and frees native completion backing. Abandoned callers instead have their late result discarded and freed. |
| Return | `executeItem` attaches the body on success or returns a zero response on failure. It releases the lifetime guard before invoking the optional diagnostics handler. Submitted operation/cookie cleanup remains accounted for if delivery is late. |

This is not one C call per read: option resolution, container resolution, submission, completion
polling, metadata/diagnostics extraction, and frees all contribute boundary work. Container
resolution has its own submission/completion even when the required caches are warm.
The diagram groups that setup exchange for readability.

The caller-side completion preparation is deliberate: one expensive response or diagnostics
conversion must not stop the shared collector from delivering unrelated results.
[Completion-handoff tests][handoff-tests] exercise this distinction, batch reuse, abandonment,
and client closure. This is an implemented design choice, not a throughput claim.

## 4. Ownership and lifetime ledger

The [C ABI declarations][abi] define borrowing and transfer; the [Go request builder][request-builder]
and [completion translation][completion] implement the corresponding host rules.
Use the allocating side's matching release function; do not interchange Go, C, and Rust allocators.

| Resource | Owner and lifetime | Release or transfer |
| --- | --- | --- |
| Runtime handle | `Runtime` owns an opaque native runtime reference; clients attach under its mutex. Rust submissions/queues also retain native references. | `Runtime.Close` prevents new attachments; the Go-owned native handle is released only when closed and the last client detaches. |
| Driver/account handles | Client-owned references into the native runtime's shared state. Constructors can temporarily own a successful handle returned by a late completion. | Detach from a claimed completion; close on client teardown or discard if construction was abandoned. |
| Container reference | A resolution result, held for request setup; not a permanently cached Go container handle. | Free after submission/use. Admitted native work retains the state it needs. This avoids pinning a deleted container's old identity in Go. |
| Options snapshot | Native immutable snapshot returned to Go; input option buffers are borrowed during creation. | Go frees its snapshot after the call/wait; already-submitted operations retain a copy. |
| Request strings, component arrays, body | Go builds temporary C allocations (`toNativeString`, `C.CBytes`, component conversion). ABI borrows them only during submission and copies what it needs before returning. | The request builder releases temporary allocations in reverse order immediately after submit. They need not survive a cancelled wait. |
| Singleton correlation cookie | `cgo.Handle` retains the Go waiter; native code round-trips an integer and never dereferences a Go pointer. | Delete on immediate rejection or after delivery/discard and operation-handle cleanup. Do not delete just because the context was cancelled. |
| Poll batch and completion record | Reactor owns a C-allocated reusable batch. A moved, Go-owned C-layout record exclusively owns the native payload pointers, independently of that batch. | Caller prepares or discard path frees the moved record's native backing exactly once; batch cleanup owns only unmoved slots. |
| Returned data | Go copies bytes, strings, headers, diagnostics fields, and retained attempts before freeing their native owner. | Ordinary Go lifetime; no result requires the client or completion to remain alive. This is copying, not a zero-copy public API. |
| Cursor and cursor completion | Client tracks retained cursors; each cursor operation uses a separate completion format and waiter map. | Pager/client closes the cursor; cursor-specific free releases each completion and any undetached cursor. Late submissions are tracked until cleanup. |
| Token-provider state | Go allocates a `cgo.Handle`; Rust takes ownership on successful account construction and may retain the credential in runtime caches. | On construction failure Go deletes it. Otherwise the native last-reference callback cancels provider state and deletes the handle. |

The small moved record contains native pointers, not retained pointers into Go application
objects. There is no permission to keep an arbitrary Go pointer beyond a cgo call.
Token completion uses borrowed Go byte buffers only for a synchronous call whose ABI copies them.
Native-returned buffers are released with `cosmos_*_free`, never `C.free`; host C buffers use
their host allocator. The [native allocator boundary][rust-native] makes that separation explicit.

## 5. Concurrency, cancellation, and shutdown

### Execution and concurrency

**Implemented:** a client is safe for concurrent calls. [`Client.acquire`][client-lifetime]
takes an `RWMutex` read guard; `Close` takes the write guard. A separate native-driver mutex
protects initialization and cursor bookkeeping, not a network wait. Concurrent initialization
waiters share an attempt while retaining their own contexts; a failed attempt is not a permanent
successful-initialization cache entry.

Each client has one singleton completion reactor; its blocking C wait uses a dedicated
`LockOSThread` goroutine. Callers wait on channels rather than each occupying a thread while
waiting for a result. The [native runtime][rust-runtime] has its own multithreaded Tokio executor.
Go `GOMAXPROCS` therefore does not bound all native execution or process thread count.
One lazily created [cursor reactor][cursor-reactor] serves all retained cursors on that client;
it does not use the singleton record layout.

The singleton queue uses `capacity_hint=64`, `max_capacity=0`; the cursor queue also uses zero
capacity to request an unbounded queue. The 250 ms wait is a wake/shutdown polling bound, not an
extra delay before returning an available completion. There is no Go-level outstanding-request
limit implied by these constants. Native transport controls are not proof of a bounded host
memory footprint under unlimited caller concurrency.

**Proposed:** validate memory and pending-work growth under saturation and cancellation before
setting product limits. Applications should bound concurrency; any new admission limit needs
an explicit API/behavior decision and tests, not a silent change to queue constants.

### Cancellation is not rollback

| Event | Implemented result |
| --- | --- |
| Invalid arguments, closed client, and cancelled context coincide | Stable argument validation precedes the client guard; closed-client state precedes context cancellation on guarded operations. Invalid arguments do not become `CodeClientClosed` merely because shutdown happened. |
| Context is already cancelled before submission | No new native submission at that boundary; the original context error can be returned directly. |
| Point/batch completion is already available when cancellation is observed | Atomically claim and return the actual completion, including body/ETag or its failure. Do not overwrite a known write outcome with cancellation. |
| Point/batch cancellation wins before a result is available | Return `CodeOperationCancelled`, wrapping the context error; retain native cleanup until late delivery. A submitted write may still commit. |
| Cursor delivery coincides with context cancellation | [`nativeQueryCursor.submit`][cursor] checks the context in its completion path and returns cancellation, freeing the completion. It can retain available cancellation metadata; change feed has its own richer mapping. Do not generalize point-operation outcome precedence to cursors. |
| Configured/inherited item or batch timeout exists | Preserve that native timeout, including native minimum clamping; an earlier Go context deadline still stops the Go wait. |
| No native item/batch timeout exists, but the context has a deadline | Capture the remaining time as a native budget, floored to one second. A subsecond Go wait can therefore end while native work continues. |
| Query/change-feed page context deadline | Bounds the Go wait, not admitted native execution, and does not supply the native page timeout. `Operation.EndToEndTimeout` applies separately to each native page fetch: nil inherits defaults; explicit values below one second, including zero, clamp to one second. |
| Public account construction is cancelled | Return a nil client and an error; asynchronous teardown drains native initialization. Account construction does not inherit operation timeout defaults. |

See [await/completion arbitration][await-completion], [snapshot capture][snapshot],
[cursor submission][cursor], [constructor cleanup][client], and the per-page timeout contracts in
[`QueryOptions`][query-options], [`ChangeFeedOptions`][change-feed-options], and
[`OperationOptions`][operation-options].

In V1, the request context flows through the azcore pipeline into `net/http`, so cancelling it
aborts the in-flight HTTP request. In V2, cancellation ends only the Go wait. The ABI has no
host operation-cancel call: Rust [specification 0020][rust-spec-0020-cancel] does not support
on-demand cancellation and reserves a cancelled completion outcome, a cancelled operation-handle
state, and substatus 20360 for a future cancel call. Admitted work therefore continues until it
completes or its native timeout or retries end; until then it holds its correlation cookie and
native state and can keep making network attempts. Freeing an operation handle, shutting down a
queue, or returning from a Go call does not mean the service stopped processing it.

Abandoned work can accumulate. A native timeout derived from a subsecond context deadline is
floored to one second, a configured native timeout can outlast the caller's deadline, and neither
completion queue limits outstanding work. An application that cancels on short deadlines and
retries immediately can keep adding native operations faster than abandoned ones finish.
Bound in-flight operations and retry with backoff. Retrying a cancelled write requires
application-level reconciliation or the operation's documented conditional/tracking semantics;
cancellation alone does not establish safe retry or exactly-once delivery.

### Teardown order

[`Client.Close`][client-lifetime] uses `sync.Once`, so concurrent/repeated callers observe the
same stored teardown result. Its write lock first waits for active guarded callers and prevents
new ones from entering. [`nativeDriver.close`][driver-close] then:

1. Marks native state closed and closes tracked idle cursors.
2. Waits for `pending` work left by abandoned Go callers, including late handle/completion cleanup.
3. Stops and frees the cursor reactor, then stops and frees the singleton reactor/queue.
4. Frees driver/account handles and retained client-option allocations, releases any privately
   owned native runtime, and lets `Client` detach from its shared runtime.

The queue remains drainable while pending submissions complete; stopping its consumer too early
could strand waiters or payloads. Successful singleton preparation still holds the client guard.
[`Runtime.Close`][runtime] instead releases the owner's reference and rejects new client
attachments; already-attached clients remain usable until they close.

`Client.Close` has no context or maximum-duration argument. It can wait beyond a caller's expired
deadline for native timeouts/retries and credential work. The default runtime is process-wide,
so closing a client does not necessarily reclaim runtime caches or credentials.
**Unknown release contract:** a bounded shutdown SLO and any native cancellation extension.
No cleanup guarantee applies after forced process termination.

### Retained query and change-feed plans

[`QueryItemsPager`][query-pager] and change-feed pagers retain native state. Close them when
stopping early. Do not call iteration and checkpoint methods concurrently. Empty query pages
and empty continuation tokens are not exhaustion signals; use the pager's contract. Change-feed
idle/304 pages are not end-of-stream. Checkpoint support depends on the native plan; not every
query can produce a resumable snapshot.

Generic query model conversion happens after native fetching and outside the client guard.
An already-fetched page can finish conversion after `Close`. A decoding failure returns a zero
page and stops iteration; a supported checkpoint can skip the entire fetched-but-undelivered
page. Application code must not interpret that checkpoint as acknowledgement of individually
processed models. These semantics require validation independently of point-read throughput.

## 6. Errors, authentication, and diagnostics

### Error boundary

[`Error`][errors] classifies Cosmos failures with `Code` and preserves available HTTP status,
substatus, request charge, activity ID, session token, ETag, retry delay, response body, diagnostics,
and `FromWire`. Failed operations return a zero response; failed requests can still consume RUs.
Use `errors.As` for classified errors and `errors.Is` for wrapped cancellation, not text parsing
or an assumption that every validation failure is `*Error`.

The ABI's packed 32-bit status and rich completion fields are different representations.
[Translation][completion] preserves the numeric information and explicit error origin.
Unknown wire statuses map to `CodeServiceError`; unknown synthetic substatuses to `CodeClientError`.
A synthesized HTTP status is not evidence that the service replied. `FromWire=false` is also
not proof that an earlier write failed to commit, including a local decoding error after success.

The [Rust singleton task path][rust-submit] catches an unwinding panic around asynchronous driver
work/success conversion so it can publish an error completion instead of stranding the waiter.
That is not a claim that every synchronous C entry, allocator failure, process abort, or user
callback panic is recoverable. **Proposed gate:** explicitly exercise failure containment and
exactly-once completion/cleanup at every new ABI entry. Do not rely on Go `recover` to repair
native memory corruption.

### Authentication

Prefer Microsoft Entra ID through `NewClient(ctx, endpoint, azcore.TokenCredential, options)`.
The [token adapter][token-provider] copies a borrowed scope, schedules `GetToken` on a Go goroutine,
and completes the native request with copied token/error bytes and expiry. Each token acquisition
has its own one-minute context derived from provider lifetime, not the individual request context.
Custom credentials must honor cancellation.

`NewClientWithKey` copies the account key through a temporary host buffer into native account
state and clears the construction configuration's credential references. That is not a secure
zeroization guarantee for Go strings. The current data-plane database/container create/delete
APIs require key authentication; metadata reads can use Entra ID with the appropriate data action.
Do not infer that sharing a driver implements new authentication capabilities.

### Runtime sharing and identity

[ADR-0002](../adrs/0002-share-runtime-caches-and-credentials.md) records this default. Each client
creates its own native driver, but drivers created from one [native runtime][rust-driver-runtime]
share its state. Clients constructed without `ClientOptions.Runtime` use the
[process-wide default runtime][runtime].

| State | Scope | Identity effect |
| --- | --- | --- |
| Tokio worker pool, HTTP transport and connection pool, CPU sampler, runtime defaults, and `ApplicationID` | Runtime | None. |
| Account metadata cache, keyed by account endpoint | Runtime | Loaded with the credential of the client that fetches it. |
| Container cache, keyed by account endpoint plus database and container name, or by container RID | Runtime | A cached container reference carries the account and credential of the client that resolved it. The [driver][rust-driver] signs each operation with the credential on its resource reference, so a request can be signed with another client's credential, even after that client closes. |
| Partition-key-range routing maps, session tokens, location state, and hedging budget | Client (driver) | Not shared. |

This differs from V1, where each client builds its own pipeline and credential policy. The Rust
SDK's runtime wraps the same driver runtime, but its [`with_runtime`][rust-with-runtime]
documentation names only the HTTP transport, connection pool, CPU sampler, and runtime-level
defaults.

For isolated identities, create one runtime per identity with `NewRuntime` and pass it in
`ClientOptions.Runtime`. Constructing another client on the default runtime is not identity
isolation. Each runtime starts its own multithreaded [Tokio pool][rust-runtime], by default with
one worker thread per CPU core, and has its own connections and caches.
Native reference release, not `Client.Close` alone, controls token-provider disposal.

**Proposed release gates:** credential rotation/revocation and cache isolation tests, proxy/TLS
and trust-store behavior on supported systems, and an explicit diagnostics-redaction policy.
The Rust transport owns network/TLS behavior; Go HTTP client settings do not configure it.
Never include keys, tokens, customer bodies, resource identifiers, or unreviewed credential error
text in public performance artifacts.

### Diagnostics cost and contract

The binding [copies typed diagnostics][diagnostics-native] before native completion release:
elapsed time, request charge/count, completion flags, contacted regions, and retained attempts.
These Go-owned fields survive client closure. `AttemptCount` can exceed retained attempt count
when native diagnostics compact older records; contacted regions can omit an unfinished losing
hedge. Missing diagnostics do not mean zero native attempts.

[Diagnostics preparation][diagnostics-json] eagerly captures an additional Go-owned snapshot;
`Diagnostics.JSON` then lazily renders and caches its JSON.
Summary output omits per-attempt records; detailed output includes retained attempts.
It is not the complete native JSON schema or a stable serialization contract. Avoiding `JSON()`
avoids rendering, **not** the preceding native-to-Go field copies or snapshot allocations.
Copy failures are logged and do not turn an otherwise successful operation into a failure.

The client diagnostics handler runs synchronously after an item call releases its lifetime
guard, must be safe for concurrent invocation, and can receive nil diagnostics. It is not a
universal callback for all query, batch, or management operations. Slow handlers still add
caller-visible work; application callbacks are not generally isolated from panics.
SDK/application identity belongs in the documented User-Agent fields, without personal data.
Do not claim automatic azcore HTTP tracing or full Rust telemetry equivalence.

### Logging and telemetry emission

**Implemented:** V2 writes two `azcore/log` events: [`CosmosDiagnostics`][diagnostics-json], when
[copying diagnostics][completion] fails, and [`CosmosRouting`][routing], when an application region
is not recognized. The C ABI has no logging callback, so native driver logs do not reach
`azcore/log` listeners. V1's request, response, retry, response-error, and query-engine log events
and its OpenTelemetry spans have no V2 equivalent. See
[Logging in the module README](../../README.md#logging) for the available Go events and
operation diagnostics.

Rust [ADR-0014][rust-adr-0014] separates collection from emission: the driver collects
diagnostics, and each language SDK decides which logs, spans, or metrics to emit from them.
Until Go emits them, use `ClientOptions.DiagnosticsHandler` for item operations and the
`Diagnostics` field on responses and errors.

**Proposed release gate:** define the Go emission policy (log events, OpenTelemetry spans and
metrics, sampling, and redaction) and decide whether a native log bridge is needed.

## 7. Distribution, build, platform, and ABI compatibility

### Customer build and deployment

**Implemented:** [`go.mod`][go-mod] declares `go 1.27.0`, requiring Go 1.27.0 or later. The
[`ContainerClient.CreateItem`][read-item] and [`ContainerClient.NewQueryItemsPager`][query-pager]
declarations introduce method-specific type parameters (`[T any]`) on the non-generic
`ContainerClient` receiver type. This generic-method syntax requires Go 1.27; it is not merely
the generic-type syntax supported by earlier Go releases.

The module requires one native distribution module per supported target.
Target-constrained [blank imports][linux-import] make the matching native
package reachable, and its generated
[`#cgo LDFLAGS`][linux-link] contributes the archive and system-library dependencies to the final link.
A `require` line alone would not link the archive.

Native modules keep `libazurecosmosdriver.a` and `azurecosmosdriver.h` at the module root so
module ZIPs and vendoring preserve them. A supported build needs a working C compiler/linker
and target system development dependencies, but not a Rust compiler, manual archive copy,
runtime downloader, or separate driver service.
Go's normal proxy/checksum/cache and vendoring mechanisms apply; full-graph download, cache
prewarming, or vendoring can fetch multiple target modules. Only the active import is linked.
Do not promise that every tooling command downloads only one architecture.

Statically linking the Rust archive does **not** make the executable independent of its operating
system. The [Linux link file][linux-link] names libc and other system libraries; the
[Darwin link file][darwin-link] names system libraries and frameworks. The final application's
runtime dependencies, container base image, CA trust, and minimum OS versions must be verified.
Cross-compiling requires a compatible C cross-toolchain/sysroot as well as a matching archive;
setting `GOOS`/`GOARCH` alone is not the pure-Go cross-compilation experience.
See the [cgo rules](https://pkg.go.dev/cmd/cgo) and
[Go module reference](https://go.dev/ref/mod).

### Actual Go support versus published artifacts

| Target/configuration | Current state |
| --- | --- |
| cgo, Linux amd64, glibc | Native binding and `x86_64-unknown-linux-gnu` archive selected; native execution lane exists. |
| cgo, macOS arm64 | Native binding and `aarch64-apple-darwin` archive selected; dedicated Go CI lane compiles/links tests without executing them. |
| cgo, Linux amd64, musl/Alpine | Go selects the Linux binding, whose [glibc guard][glibc-guard] rejects this build. The separate published musl archive is not wired in. |
| Linux arm64, including musl | Native artifacts exist in the distribution, but this Go binding selects the diagnostic stub. |
| Windows, macOS amd64, Android, iOS, WebAssembly, other unsupported targets | No functional native Go binding. |
| `CGO_ENABLED=0` | API can compile using the [diagnostic stub][stub]; public native constructors fail. No functional pure-Go or degraded fallback. |

These distinctions come from [build selection][linux-import], [stub constraints][stub],
[CI definitions][ci], and [published distribution contents][distribution].
A compiled Windows test or no-cgo build is not evidence of native operation support.
**Unknown:** committed minimum glibc/macOS versions and the complete tested compiler/linker
matrix. Producer toolchain versions in provenance are not a supported runtime-version floor.
Additional targets require binding selection, ABI/toolchain compatibility, and native execution
coverage, not just a new artifact.

### Size, provenance, and supply chain

Each target's static archive is tens of megabytes uncompressed. Archive size is not the
compressed module download, the incremental executable size, or memory usage; measure the final
linked application and its full dependency footprint.

The [distribution][distribution] carries [provenance][provenance], `SHA256SUMS`, third-party notices,
and `_manifest/` SBOM metadata. Its [validation workflow][distribution-ci] checks generated
module integrity and links/runs a Linux amd64 consumer both directly and through vendoring.
That scope does not cover runtime behavior on every target.

**Proposed release gates:** verify source-to-artifact provenance, header/archive hashes, dependency
inventory and license notices, and the applicable signing/attestation policy in the release
process. Hashes/version strings alone do not establish producer authenticity or reproducible
builds. **Unknown:** the supported customer verification workflow, signature trust policy, and
bit-for-bit rebuild guarantee. SBOM/signature-related files being present do not settle those
policy questions.

Static native vulnerabilities require publishing corrected artifacts, updating the Go dependency,
and customers rebuilding/redeploying their executables; replacing a sidecar cannot patch this
design. The Go release owner, driver owner, and distribution/release owner need coordinated
advisory, rollback, and supported-version policies.

### ABI and upgrade contract

[`nativeDriverVersion`][driver-pin], local header version, and `cosmos_version()` must match
exactly before struct-sensitive construction calls. [`verifyDriverVersion`][version-check]
returns a classified mismatch error. The pin is the **native interface** version, not the
Rust driver's independently versioned crate or the Go SDK version.
Cursor results also validate `abi_version` and minimum struct size.

**Implemented protection:** fail early for different version strings and reject unsupported
cursor layouts. **Not guaranteed:** arbitrary ABI compatibility within a semantic-version range,
protection from an incorrectly labelled artifact, or simultaneous linkage of incompatible
archives exporting the same C symbols. Go module version selection can raise a transitive
native requirement; that is a reason to test the resulting graph, not bypass the runtime check.
Application `replace` directives can also defeat the intended pin.

**Proposed coordinated upgrade procedure:**

1. Produce and validate immutable native module releases with provenance and notices.
2. Update both Go module requirements/checksums, `nativeDriverVersion`, and the byte-identical
   local header together. Review new fields, sentinel values, ownership, and error classifications.
3. Exercise matching/mismatched versions, header drift, native calls, vendoring, and each advertised
   platform; rerun contract/performance gates before accepting the new pin.
4. Document externally visible changes and the supported migration/rollback path. Do not silently
   change transport, timeout, identity-sharing, or binary defaults under a packaging-only update.

The [version tests][version-tests] cover mismatch combinations. Version checks supplement,
not replace, ABI layout and lifecycle tests.

## 8. Performance considerations

### Cost model

FFI trades duplicated driver policy for two runtimes, boundary conversions, native packaging,
and explicit lifetime management. A point read can include Go validation/option copies, several
cgo crossings, native request allocation, queue synchronization, Rust execution, response copying,
typed diagnostics extraction, and optional model/JSON processing. The service/network path,
cache misses, retries, and hedges can dominate or interact with those costs.

Binary wire encoding can reduce transport bytes while adding native encode/decode work.
The [Go binary options][binary-options] preserve request > client > runtime > environment >
enabled precedence, with the environment read at runtime creation. Responses are text JSON even
when the wire uses binary; application decoding remains Go work. Toggling a process environment
variable after runtime creation is not a valid way to reconfigure an existing client's baseline.

Potential improvements such as fewer crossings, consolidated diagnostics extraction, allocation
reuse, queue tuning, or fewer payload copies are **hypotheses**, not accepted changes.
Each needs a profile, a measurable acceptance criterion, and the existing ownership/error
contracts preserved. Lazy JSON rendering and caller-side completion preparation already exist.

### How performance is evaluated

Performance results depend on the workload, configuration, and host. Comparisons should pin the
Go, driver, and native revisions, keep wire mode, retries, diagnostics, and concurrency aligned,
and repeat runs to separate real differences from run-to-run drift. Go heap statistics omit
Rust/C allocations, so process CPU and memory are reported alongside Go profiles. Emulator
results are useful for client-side overhead but do not predict service latency or cost.
Representative point-read measurements and their methodology are published in the
[Go V2 performance report][point-read-report]. They are workload-specific results, not
general performance guarantees or quantitative release thresholds.

## 9. Testing and release decisions

### Test coverage

| Tier | Coverage | Where it runs |
| --- | --- | --- |
| Unit and native contract tests | Go API validation, options, serialization, and errors, plus FFI boundary behavior such as completion ownership, cancellation, cursors, and version checks. | `go test ./...` in CI; native tests require a supported target. |
| Emulator end-to-end tests | Scenarios from the Rust SDK's shared, language-neutral [scenario catalog][catalog], run against an in-memory emulator built from the Rust SDK. | Linux [CI][ci] stage. |
| Live tests | Opt-in smoke tests against an Azure Cosmos DB account using Microsoft Entra ID; see [CONTRIBUTING.md][contributing]. | Manual, scheduled, and weekly CI builds. |
| Performance tests | Go benchmarks for completion handoff and model serialization, plus load tests of representative workloads. | Dedicated hosts, on demand. |

Each tier complements the others: the emulator does not replace live coverage, and the Go race
detector does not cover memory errors inside Rust/C. Every advertised platform needs executed
tests; cross-compilation alone is not execution coverage.

### Decisions still requiring owners and evidence

| Decision | Proposed accountable area | Required before claiming support |
| --- | --- | --- |
| Final Go API/defaults and V1 migration | Go SDK API reviewers with Cosmos owners | Review major-version import migration, Go 1.27 requirement, cgo deployment, errors, explicit Close, ADR-0002 identity sharing, and pager semantics. V2 is not a drop-in V1 update. |
| Platform and native compatibility matrix | Go binding and native distribution owners | Executed target/toolchain tests, minimum OS/libc policy, and a decision on Windows, Linux arm64/musl, and macOS amd64. |
| Shutdown/cancellation/backpressure guarantees | Driver and Go binding owners | Defined limits and cancellation races/resource-growth evidence. A native cancel call using the values reserved by Rust specification 0020, or a Go admission limit, needs its own design. |
| Diagnostics, logging, and credential privacy | Go/Cosmos telemetry and identity owners | Reviewed fields, redaction, callback behavior, and cost; a Go log, span, and metric emission policy; and identity-isolation guidance and tests for ADR-0002. |
| Release integrity and maintenance | Driver/distribution/release owners | Verification and signing policy, notices/SBOM, immutable publication, coordinated updates, security servicing and rollback. |
| Performance acceptance | Go and Rust performance owners | Repeatable results and agreed CPU, memory, throughput, and tail-latency criteria. |

## Source references

Go source links are relative to this module. Rust and native distribution links point to their
default branches.

[go-readme]: ../../README.md
[go-guidance]: ../../AGENTS.md
[client]: ../../client.go
[client-lifetime]: ../../client.go
[serializer]: ../../serializer.go
[read-item]: ../../container_client_item.go
[execute-item]: ../../container_client_item.go
[execute-native]: ../../operation_native.go
[await-completion]: ../../operation_native.go
[request-builder]: ../../operation_native.go
[snapshot]: ../../runtime_native.go
[runtime]: ../../runtime.go
[reactor]: ../../reactor_native.go
[completion]: ../../completion_native.go
[driver-close]: ../../driver_native.go
[cursor]: ../../cursor_native.go
[cursor-reactor]: ../../cursor_reactor_native.go
[query-pager]: ../../container_client_query.go
[query-options]: ../../query.go
[change-feed-options]: ../../change_feed.go
[operation-options]: ../../operation_options.go
[errors]: ../../errors.go
[token-provider]: ../../token_credential_native.go
[diagnostics-native]: ../../diagnostics_native.go
[diagnostics-json]: ../../diagnostics.go
[routing]: ../../routing_strategy.go
[binary-options]: ../../operation_options.go
[go-mod]: ../../go.mod
[driver-pin]: ../../driver.go
[version-check]: ../../driver_native.go
[abi]: ../../azurecosmosdriver.h
[linux-import]: ../../link_linux_amd64.go
[glibc-guard]: ../../internal/native/linuxamd64/link.go
[stub]: ../../driver_stub.go
[ci]: ../../ci.yml
[handoff-tests]: ../../completion_handoff_native_test.go
[version-tests]: ../../driver_native_test.go
[catalog]: ../../internal/e2e/catalog/README.md
[contributing]: ../../CONTRIBUTING.md
[distribution]: https://github.com/Azure/azure-cosmos-driver
[provenance]: https://github.com/Azure/azure-cosmos-driver/blob/main/provenance.json
[distribution-ci]: https://github.com/Azure/azure-cosmos-driver/blob/main/.github/workflows/generated-driver-validation.yml
[linux-link]: https://github.com/Azure/azure-cosmos-driver/blob/main/linux/amd64/link_linux_amd64.go
[darwin-link]: https://github.com/Azure/azure-cosmos-driver/blob/main/darwin/arm64/link_darwin_arm64.go
[point-read-report]: https://github.com/Azure/azure-sdk-for-go/pull/27882
[rust-architecture]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/docs/Architecture.md
[rust-submit]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos_driver_native/src/submit.rs
[rust-driver]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos_driver/src/driver/cosmos_driver.rs
[rust-runtime]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos_driver_native/src/runtime.rs
[rust-driver-runtime]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos_driver/src/driver/runtime.rs
[rust-with-runtime]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos/src/clients/cosmos_client_builder.rs
[rust-spec-0020-cancel]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/docs/specs/0020-native-async-invocation.md#4-cancellation
[rust-adr-0014]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/docs/adrs/0014-diagnostics-collection-and-emission.md
[rust-native]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos_driver_native/src/lib.rs
