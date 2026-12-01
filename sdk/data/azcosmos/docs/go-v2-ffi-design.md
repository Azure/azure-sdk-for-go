<!--
Copyright (c) Microsoft Corporation. All rights reserved.
Licensed under the MIT License.
-->

# Go Cosmos V2 FFI design

<!-- cSpell:ignore azcosmos cgo glibc musl libc Tokio oneshot repr intptr toolchains SBOM SBOMs MinGW amd64 arm64 GOMAXPROCS benchmem vCPU -->

**Status: design review of the implemented feature-branch architecture, with proposed release gates.**
V2 is under construction, not a generally available replacement for V1. This document does not
approve a release, change SDK behavior, or establish performance guarantees.

## Scope and evidence

This design covers the Go API, shared Rust driver, asynchronous C ABI, resource ownership,
concurrency, cancellation, authentication, diagnostics, distribution, compatibility, and validation.
The target branch is `feature/azcosmos/v2-next`, not `main`.

Implementation claims below are pinned to these public revisions, rather than moving branch links:

| Component | Reviewed revision | Meaning |
| --- | --- | --- |
| Go binding | [45566953ef3b1144426b06433244acae1296ca02][go-baseline] | Feature-branch implementation moved by [#28123](https://github.com/Azure/azure-sdk-for-go/pull/28123). |
| Native distribution | [27015e3386073125e8536bb08a25945e34929bd1][distribution] | The `linux/amd64/v0.3.0` and `darwin/arm64/v0.3.0` module tags resolve here. |
| Rust source | [1eb20f6aab4887b3e8cf13383761e3e6d97a826a][rust-architecture] | Recorded by the distribution's [provenance][provenance]: native interface `0.3.0`, driver `1.1.0-beta.3`. |

**Implemented** means present in those sources, not proven on every deployment or approved for GA.
**Proposed** identifies follow-up work or acceptance criteria; this PR implements none of it.
**Unknown** identifies evidence or a decision still needed.
When the implementation changes, update the affected claims and source pins together.

### Relationship to earlier documents

[#27238](https://github.com/Azure/azure-sdk-for-go/pull/27238) was closed without merging into
`main`. It contained an ADR index, an FFI decision ADR, a pure-Go alternative discussion, and a
distribution design. Its [decision note][historical-decision] argues for sharing driver policy
rather than maintaining a second engine; its [distribution note][historical-distribution] selects
separate platform modules in an Azure-owned repository. Those are useful rationale, not evidence
that the proposed platform matrix, approximate binary sizes, or every packaging option shipped.

The feature-branch [README][go-readme] already documents usage and supported behavior, and
[AGENTS.md][go-guidance] states the responsibility and lifetime rules. This document complements
them with an end-to-end design and evidence map; it does not copy the old proposals into a
supposedly finalized specification. The Rust [architecture overview][rust-architecture] remains
the reference for driver internals.

## 1. Architecture decision and alternatives

**Implemented direction:** expose an idiomatic Go API over the shared Rust Cosmos driver through
cgo and its C ABI. Keep application types and Go contracts in Go; keep Cosmos execution policy in
the driver. Ship prebuilt native archives through ordinary, target-specific Go modules.

The benefit is one implementation of routing, retry, session, failover, and query policy.
This reduces the work and drift risk of porting each driver change into Go. It does **not**
automatically provide identical defaults, APIs, diagnostics, or performance across language SDKs.
The Rust SDK calls the driver directly, without this C ABI; bindings still need contract and
differential tests.

| Alternative | Benefit | Cost and disposition |
| --- | --- | --- |
| Pure-Go driver | No cgo, ordinary Go cross-compilation, one runtime and allocator ecosystem. | Reimplements and maintains driver policy. The historical spike reported a bounded gateway/core-path demonstration, not complete parity. Not the current V2 implementation. |
| One Go module carrying all native targets | Simple version alignment and artifact discovery. | Larger module payload and binary churn in the SDK repository. Not selected. |
| Separate native modules in the SDK repository | Platform modules can be versioned independently. | Still puts generated binary history and publishing in the SDK repository. Not selected. |
| Separate distribution repository | SDK source stays small; target artifacts, provenance, and release validation have a dedicated home. | Requires coordinated ABI and module releases. Implemented. |
| Customer-installed shared library | Fits some centrally managed native deployments. | Introduces search-path, loader, upgrade, and ABI risks. Not a supported alternate mode in this Go baseline. |
| Automatic downloader or pure-Go fallback | Could appear to hide native setup. | Nonstandard build-time downloads conflict with offline builds; a functional fallback would still need a second driver. Neither is implemented. |

No direct-mode transport, sidecar, live workload, or new public API is proposed by this document.
Reconsidering pure Go would require a separate decision with maintained feature parity, staffing,
portability, and measured end-to-end costs, rather than a single latency comparison.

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
| Query/change-feed page context deadline | Bounds the Go wait, not cancellation of admitted cursor work. Do not promise the item snapshot's native timeout propagation for every cursor page. |
| Public account construction is cancelled | Return a nil client and an error; asynchronous teardown drains native initialization. Account construction does not inherit operation timeout defaults. |

See [await/completion arbitration][await-completion], [snapshot capture][snapshot],
[cursor submission][cursor], and [constructor cleanup][client].
The pinned ABI has no host operation-cancel call. Freeing an operation handle, shutting down a
queue, or returning from a Go call does not mean the service stopped processing it.
Retrying a cancelled write requires application-level reconciliation or the operation's documented
conditional/tracking semantics; cancellation alone does not establish safe retry or exactly-once delivery.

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

### Authentication and identity isolation

Prefer Microsoft Entra ID through `NewClient(ctx, endpoint, azcore.TokenCredential, options)`.
The [token adapter][token-provider] copies a borrowed scope, schedules `GetToken` on a Go goroutine,
and completes the native request with copied token/error bytes and expiry. Each token acquisition
has its own one-minute context derived from provider lifetime, not the individual request context.
Custom credentials must honor cancellation.

**Important implemented sharing:** clients for the same account on one runtime share native
caches, including credentials. A resource can continue using a credential supplied by another
client after that client closes. For isolated identities, create separate explicit runtimes;
constructing another client on the process-wide default runtime is not identity isolation.
Native reference release, not `Client.Close` alone, controls token-provider disposal.

`NewClientWithKey` copies the account key through a temporary host buffer into native account
state and clears the construction configuration's credential references. That is not a secure
zeroization guarantee for Go strings. The current data-plane database/container create/delete
APIs require key authentication; metadata reads can use Entra ID with the appropriate data action.
Do not infer that sharing a driver implements new authentication capabilities.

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

## 7. Distribution, build, platform, and ABI compatibility

### Customer build and deployment

**Implemented:** [`go.mod`][go-mod] requires Go 1.27 and two native distribution modules at
`v0.3.0`. This provisional generic API is not compatible with Go 1.26. Target-constrained
[blank imports][linux-import] make the matching native package reachable, and its generated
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

| Target/configuration | State in this Go baseline |
| --- | --- |
| cgo, Linux amd64, glibc | Native binding and `x86_64-unknown-linux-gnu` archive selected; native execution lane exists. |
| cgo, macOS arm64 | Native binding and `aarch64-apple-darwin` archive selected; dedicated Go CI lane compiles/links tests without executing them. |
| cgo, Linux amd64, musl/Alpine | Go selects the Linux binding, whose [glibc guard][glibc-guard] rejects this build. The separate published musl archive is not wired in. |
| Linux arm64, including musl | Native artifacts exist in the distribution, but this Go binding selects the diagnostic stub. |
| Windows, macOS amd64, Android, iOS, WebAssembly, other unsupported targets | No functional native Go binding in this baseline. Historical matrix discussions are not a support commitment. |
| `CGO_ENABLED=0` | API can compile using the [diagnostic stub][stub]; public native constructors fail. No functional pure-Go or degraded fallback. |

These distinctions come from [build selection][linux-import], [stub constraints][stub],
[CI definitions][ci], and [published distribution contents][distribution].
A compiled Windows test or no-cgo build is not evidence of native operation support.
**Unknown:** committed minimum glibc/macOS versions and the complete tested compiler/linker
matrix. Producer toolchain versions in provenance are not a supported runtime-version floor.
Additional targets require binding selection, ABI/toolchain compatibility, and native execution
coverage, not just a new artifact.

### Size, provenance, and supply chain

At the pinned distribution revision, the committed static archive sizes are:

| Archive | Uncompressed bytes |
| --- | ---: |
| `linux/amd64/libazurecosmosdriver.a` | 31,713,900 |
| `darwin/arm64/libazurecosmosdriver.a` | 21,731,808 |

These are Git blob sizes of the input archives, not compressed module downloads, incremental
executable size, memory usage, or an SLA. They replace neither a final-link measurement nor a
full dependency-footprint calculation. Do not reuse the historical approximate 5 MB/target
estimate as a current fact.

The [distribution][distribution] carries [provenance][provenance], `SHA256SUMS`, third-party notices,
and `_manifest/` SBOM metadata. Its [validation workflow][distribution-ci] checks generated
module integrity and links/runs a Linux amd64 consumer both directly and through vendoring.
That is existing validation scope, not evidence that this document reran a release build or
verified every target's runtime behavior.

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

The [version tests][version-tests] cover mismatch combinations today. Version checks supplement,
not replace, ABI layout and lifecycle tests.

## 8. Performance: costs, observations, and validation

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
contracts preserved. Lazy JSON rendering and caller-side completion preparation already exist;
do not propose them as missing or imply that they eliminate all diagnostics overhead.

### Motivating observations, not a causal result

The request for this design reported one four-vCPU point-read soak:

| Reported comparison | CPU/read delta, binary on minus off | Mean cycle delta |
| --- | ---: | ---: |
| W8 on versus average of two off segments | approximately +20.9 us | approximately +0.089 ms |
| W64 on versus off | approximately +23.2 us | approximately +0.352 ms |

The two W8 off segments themselves drifted by approximately 0.098 ms in mean cycle, larger than
the reported 0.089 ms on/off difference. These are requester-supplied, workload-specific
observations, not independently reproduced results in this PR. Public raw measurements, exact
revisions/configuration, segment durations, confidence intervals, and the harness definition of
"cycle" were not supplied with those numbers; do not substitute cycle time for service latency.

Both binary modes still use FFI. Their difference cannot establish total FFI overhead, isolate
the encoding cost, prove a collector bottleneck, or determine a product default by itself.
No private run paths, account details, or customer payloads are needed to motivate the following
reproducible plan.

### Proposed experiment and reporting contract

Record the exact Go/Rust/native commits, archive hashes, Go/Rust/C toolchains, build flags,
OS/libc/architecture, CPU quota/vCPU count, `GOMAXPROCS`, actual process threads, memory limits,
and native runtime configuration. Record fixture seed/schema/payload bytes, operation/query
shape, concurrency, account/region/consistency configuration, retry/hedge/session settings,
transport negotiation, diagnostics handling, and whether models are decoded.
Publish sanitized fixtures, commands, intervals, and aggregate results, never credentials or
unreviewed raw diagnostics.

Use a controlled local transport/emulator to study client overhead, then separately approved
service experiments for end-to-end behavior. Do not extrapolate emulator latency or cost to
the production service. Pin emulator and shared scenario-catalog revisions separately from
the driver: the [current catalog][catalog] explicitly records different revisions and remaining
backend limitations. Recreate equivalent runtimes for each configuration, warm account and
container caches explicitly, and measure cold construction separately.
Counterbalance/randomize repeated on/off segments (including before/after controls), keep the
load generator below its own saturation point, and quantify drift and uncertainty. W8 and W64
are useful starting points, not a complete concurrency sweep.

Report completed successful reads, failures/cancellations, native attempt counts, achieved
throughput, CPU and wall time, p50/p95/p99 latency, RU/read, wire bytes, queue/pending-work growth,
and post-cancellation drain time. Define every denominator. For an error-free interval:

```text
CPU microseconds/read = 1,000,000 * delta(process user CPU seconds + system CPU seconds)
                        / completed successful reads
```

If failures occur, report their counts and CPU contribution/denominator limitations instead of
silently attributing all CPU to successful work. Define mean cycle, operation latency, throughput,
and native attempt latency separately. Report process CPU/RSS alongside Go allocation/heap
metrics because Go heap statistics omit Rust/C allocations. Pair Go profiles with a native-aware
profile; a Go cgo frame alone cannot identify which Rust stage is expensive.

The existing [synthetic completion-handoff benchmark][handoff-benchmark] can isolate host handoff
changes on a supported native host:

```text
go test -run '^$' -bench '^BenchmarkCompletionHandoff$' -benchmem -count=10 .
```

Run it from `sdk/data/azcosmos` with the pinned native build. It does not exercise the service,
full transport, binary encoding, or full diagnostics cost; use it alongside, not instead of,
end-to-end measurements. This document does not record a benchmark run.

For cross-SDK comparisons, align the driver revision, wire mode, fixture, retries, diagnostics,
and success contract. Include a native-wrapper harness and direct Rust driver comparison when
isolating boundary costs; comparing Go with an unrelated SDK/default configuration is insufficient.
Set agreed CPU/throughput/tail-latency/memory tolerances **before** accepting an optimization.
No quantitative release thresholds have yet been established by this design.

## 9. Validation coverage and release decisions

The following is an evidence/acceptance map, not a claim that all tests passed in this docs PR.
Native tests require a supported native target; a no-cgo run cannot validate the FFI.

| Concern | Existing evidence in the Go baseline | Proposed additional gate or limitation |
| --- | --- | --- |
| Completion ownership | [Handoff tests][handoff-tests], `reactor_native_test.go`, `completion_native_test.go`. | Retain batch-reuse, late-discard, unknown-cookie, concurrent abandonment, copy-failure, and blocked-translation coverage for every ABI change. |
| Cancellation and closure | `driver_native_test.go`, `construction_native_test.go`, `write_cancellation_emulator_test.go`, `runtime_native_test.go`. | Stress cancelled writes, initialization, cursor operations, delayed credentials, and concurrent Close; measure drain bounds rather than asserting rollback. |
| Cursor contracts | `cursor_native_test.go`, `cursor_reactor_native_test.go`, query/change-feed contract tests. | Verify payload ownership, checkpoint/resume, decoding failures, idle pages, and topology transitions separately from singleton operations. |
| Errors and configuration | `errors_header_test.go`, `operation_options_native_test.go`, version tests, binary encoding tests. | Preserve every numeric field, unset/zero/false semantics, layer precedence, error origin, and unsupported-input rejection. |
| Authentication | `token_credential_native_test.go`, runtime/construction tests. | Validate runtime identity isolation, last-reference release, credential failures/rotation, and no secret-bearing output. |
| Native platforms | [Linux driver/emulator and Darwin compile lanes][ci]; distribution Linux direct/vendor smoke. | Execute on every advertised platform. Cross-compilation is not execution coverage; define minimum OS/libc versions. |
| Cross-SDK behavior | [Shared scenario catalog and coverage mapping][catalog]. | Keep scenario/revision/configuration parity; report unsupported or unimplemented scenarios rather than counting catalog entries as passing tests. |
| Live behavior | [Opt-in live smoke methodology][contributing]. | Bounded single-region smoke is not proof of full split/failover/multi-region behavior. Any wider billed run needs separate approval. |
| Performance and resource limits | Synthetic handoff benchmark and the reported observations above. | Reproducible baseline, native-aware profiling, repeated comparisons, and agreed thresholds; no causal or release verdict yet. |

For implementation work, the documented baseline commands from `sdk/data/azcosmos` are:

```text
go test ./...
go test -race ./...
go vet ./...
```

The Go race detector does not prove absence of races or memory errors inside Rust/C. Native
sanitizer/fault tests and ABI stress are complementary proposed gates. Emulator and live
execution must be identified separately; ordinary unit tests are not a live-service parity report.
For a documentation-only update, validate spelling, links, source anchors, and the docs-only diff;
do not provision accounts or start a soak.

### Decisions still requiring owners and evidence

| Decision | Proposed accountable area | Required before claiming support |
| --- | --- | --- |
| Final Go API/defaults and V1 migration | Go SDK API reviewers with Cosmos owners | Review major-version import migration, Go 1.27 requirement, cgo deployment, errors, explicit Close, identity sharing, and pager semantics. V2 is not a drop-in V1 update. |
| Platform and native compatibility matrix | Go binding and native distribution owners | Executed target/toolchain tests, minimum OS/libc policy, and a decision on Windows, Linux arm64/musl, and macOS amd64. |
| Shutdown/cancellation/backpressure guarantees | Driver and Go binding owners | Defined limits and cancellation races/resource-growth evidence; any new native cancellation ABI needs its own design. |
| Diagnostics and credential privacy | Go/Cosmos telemetry and identity owners | Reviewed fields, redaction, callback behavior, cost, and credential-cache isolation guidance. |
| Release integrity and maintenance | Driver/distribution/release owners | Verification and signing policy, notices/SBOM, immutable publication, coordinated updates, security servicing and rollback. |
| Performance acceptance | Go and Rust performance owners | Reproducible public/sanitized methodology, profiles and repeated results; agreed CPU, memory, throughput and tail-latency gates. |

These are proposed ownership areas, not assigned people, approvals, or scheduled commitments.
Merge of a design document records the discussion; it does not remove any open release gate.

## Source references

Source links use immutable revisions so that reviewers can reproduce the reasoning after the
feature branch moves. Local filenames in the validation table refer to that same Go baseline.

[go-baseline]: https://github.com/Azure/azure-sdk-for-go/commit/45566953ef3b1144426b06433244acae1296ca02
[go-readme]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/README.md
[go-guidance]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/AGENTS.md
[historical-decision]: https://github.com/Azure/azure-sdk-for-go/blob/7f816b2e71e32f2e5909ba9019704748cbd19116/sdk/data/azcosmos/docs/go-v2-ffi-decision.md
[historical-distribution]: https://github.com/Azure/azure-sdk-for-go/blob/7f816b2e71e32f2e5909ba9019704748cbd19116/sdk/data/azcosmos/docs/go-ffi-distribution-design.md
[client]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/client.go#L15-L240
[client-lifetime]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/client.go#L246-L287
[serializer]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/serializer.go#L12-L49
[read-item]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/container_client_item.go#L133-L165
[execute-item]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/container_client_item.go#L375-L420
[execute-native]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/operation_native.go#L59-L92
[await-completion]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/operation_native.go#L103-L176
[request-builder]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/operation_native.go#L225-L291
[snapshot]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/runtime_native.go#L62-L103
[runtime]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/runtime.go#L26-L104
[reactor]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/reactor_native.go
[completion]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/completion_native.go#L60-L260
[driver-close]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/driver_native.go#L487-L550
[cursor]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/cursor_native.go#L35-L305
[cursor-reactor]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/cursor_reactor_native.go
[query-pager]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/container_client_query.go#L15-L225
[errors]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/errors.go#L91-L242
[token-provider]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/token_credential_native.go#L29-L148
[diagnostics-native]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/diagnostics_native.go#L111-L198
[diagnostics-json]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/diagnostics.go#L91-L239
[binary-options]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/operation_options.go#L17-L137
[go-mod]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/go.mod
[driver-pin]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/driver.go
[version-check]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/driver_native.go#L136-L162
[abi]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/azurecosmosdriver.h
[linux-import]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/link_linux_amd64.go
[glibc-guard]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/internal/native/linuxamd64/link.go
[stub]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/driver_stub.go
[ci]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/ci.yml
[handoff-tests]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/completion_handoff_native_test.go#L25-L248
[handoff-benchmark]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/completion_handoff_native_test.go#L250-L263
[version-tests]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/driver_native_test.go#L107-L136
[catalog]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/internal/e2e/catalog/README.md
[contributing]: https://github.com/Azure/azure-sdk-for-go/blob/45566953ef3b1144426b06433244acae1296ca02/sdk/data/azcosmos/CONTRIBUTING.md
[distribution]: https://github.com/Azure/azure-cosmos-driver/tree/27015e3386073125e8536bb08a25945e34929bd1
[provenance]: https://github.com/Azure/azure-cosmos-driver/blob/27015e3386073125e8536bb08a25945e34929bd1/provenance.json
[distribution-ci]: https://github.com/Azure/azure-cosmos-driver/blob/27015e3386073125e8536bb08a25945e34929bd1/.github/workflows/generated-driver-validation.yml
[linux-link]: https://github.com/Azure/azure-cosmos-driver/blob/27015e3386073125e8536bb08a25945e34929bd1/linux/amd64/link_linux_amd64.go
[darwin-link]: https://github.com/Azure/azure-cosmos-driver/blob/27015e3386073125e8536bb08a25945e34929bd1/darwin/arm64/link_darwin_arm64.go
[rust-architecture]: https://github.com/Azure/azure-sdk-for-rust/blob/1eb20f6aab4887b3e8cf13383761e3e6d97a826a/sdk/cosmos/docs/Architecture.md
[rust-submit]: https://github.com/Azure/azure-sdk-for-rust/blob/1eb20f6aab4887b3e8cf13383761e3e6d97a826a/sdk/cosmos/azure_data_cosmos_driver_native/src/submit.rs
[rust-driver]: https://github.com/Azure/azure-sdk-for-rust/blob/1eb20f6aab4887b3e8cf13383761e3e6d97a826a/sdk/cosmos/azure_data_cosmos_driver/src/driver/cosmos_driver.rs
[rust-runtime]: https://github.com/Azure/azure-sdk-for-rust/blob/1eb20f6aab4887b3e8cf13383761e3e6d97a826a/sdk/cosmos/azure_data_cosmos_driver_native/src/runtime.rs
[rust-native]: https://github.com/Azure/azure-sdk-for-rust/blob/1eb20f6aab4887b3e8cf13383761e3e6d97a826a/sdk/cosmos/azure_data_cosmos_driver_native/src/lib.rs
