# Release History

<!-- cSpell:ignore documentdb unmarshalling -->

## 2.0.0-beta.1 (Unreleased)

### Features Added

* `ClientOptions.DiagnosticsHandler` now reports every operation, not only item calls: transactional
  batches, database, container and throughput management, feed-range lookups, and each page of
  query, read-many, change-feed and management pagers. Handlers that assumed item calls should
  check `OperationDiagnostic.Operation`. Reported diagnostics include setup reads, such as the
  metadata read before a query's first page, and a throughput poller reports each poll.
* Added change-feed pull reads through `ContainerClient.NewChangeFeedPager`, with explicit
  beginning, now, and point-in-time starts, LatestVersion and AllVersionsAndDeletes modes,
  typed change items, pollable idle pages, opaque
  checkpoint/resume tokens, and pager lifecycle through `Close` and
  `ContinuationToken(ctx)`. See [PR 27709](https://github.com/Azure/azure-sdk-for-go/pull/27709).
* Added management paging, conditional container replacement, and manual/autoscale throughput
  operations ([PR 28094](https://github.com/Azure/azure-sdk-for-go/pull/28094)).
* Added `AutoscaleSettings.IncrementPercent` to configure optional autoscale increases without nested
  policy types ([PR 28167](https://github.com/Azure/azure-sdk-for-go/pull/28167)).
* Aligned missing-offer throughput replacement errors with the driver's HTTP 404 and exposed
  `SubStatusClientNoThroughputOfferForResource` for substatus 20301 ([PR 28167](https://github.com/Azure/azure-sdk-for-go/pull/28167)).
* Upgraded the native Cosmos driver to published v0.4.0 artifacts, enabling typed creation
  throughput with inherited headers and cursor request ABI version 2 without preview build
  flags ([PR 28167](https://github.com/Azure/azure-sdk-for-go/pull/28167)).
* Added `ContainerClient.GetFeedRanges` and
  `ContainerClient.GetFeedRangeForPartitionKey` APIs ([PR 28170](https://github.com/Azure/azure-sdk-for-go/pull/28170)).
* Added `NewFeedScopeForFeedRange` so `ContainerClient.NewQueryItemsPager` and
  `ContainerClient.NewChangeFeedPager` can read one feed range returned by `GetFeedRanges`.
  Builds without the native driver return an error on the first read instead of reading the
  whole container ([PR 28171](https://github.com/Azure/azure-sdk-for-go/pull/28171)).
* Added `ContainerClient.NewReadManyItemsPager[T]` for reading many items by `ItemIdentity`
  (ID and partition key, including hierarchical prefixes), with an optional filter predicate.
  Duplicate identities are deduplicated, missing items are omitted, and result order is unspecified.
  See [PR 28011](https://github.com/Azure/azure-sdk-for-go/pull/28011).
* Added `ClientOptions.ResourceNameValidation` to enable or disable client-side validation of
  database, container, and item names. Nil keeps the native driver default (enabled).
  See [PR 28011](https://github.com/Azure/azure-sdk-for-go/pull/28011).
* Added generic item writes using `encoding/json` and model hooks, `ItemResponse.IntoModel[T]()`,
  and generic query results with metadata-preserving model conversion errors.
* Query model-conversion failures stop iteration but retain supported checkpoints so callers
  can explicitly resume after the entire failed page before closing the failed pager.
* Query model hooks run outside pager and client lifetime locks, allowing reentrant
  inspection and shutdown without deadlocking.
* Added transactional batches for create, read, upsert, replace, and delete with complete
  hierarchical partition keys, owned builders, Rust-compatible conditional options,
  ordered raw result metadata, and cancellation behavior consistent with point operations.
  Submitted batches may still commit after cancellation. Results preserve HTTP 304 and
  207 without inferring transaction commitment or rollback. Prefix batches and transactional PATCH
  are not exposed.
  See [PR 27708](https://github.com/Azure/azure-sdk-for-go/pull/27708).
* Added database/container management: `Client.CreateDatabase`;
  `DatabaseClient.Read`, `DatabaseClient.Delete`, `DatabaseClient.CreateContainer`;
  `ContainerClient.Read`, `ContainerClient.Delete`; and the
  `DatabaseProperties`/`ContainerProperties` model types, including `IndexingPolicy` and
  `UniqueKeyPolicy`. Creates and deletes require a key-credential client (`NewClientWithKey`);
  reads also support Microsoft Entra ID identities with the `readMetadata` data action. Container
  creates infer the partition-key kind and default to partition-key version 2.
  See [PR 27700](https://github.com/Azure/azure-sdk-for-go/pull/27700).
* Added all 15 shared driver operation settings through request `OperationOptions`,
  `ClientOptions.Operation`, and `RuntimeOptions.Operation`, including throughput controls, retry
  budgets, hedging, session capture, custom headers, and binary encoding.
  See [PR 27661](https://github.com/Azure/azure-sdk-for-go/pull/27661).
* Added a process-wide default runtime and `NewRuntime` for explicit construction-time defaults.
  `Runtime.Close` releases the owner's reference; attached clients keep the runtime alive.
  Same-account clients share native caches and cached credentials. Use separate runtimes for isolation.
  See [PR 27661](https://github.com/Azure/azure-sdk-for-go/pull/27661).
* Added validated `Precondition` values constructed with `IfMatch` or `IfNoneMatch` for item operations
  (PATCH retains its If-Match-only option) and client-side patch
  attempt, tracking ID, capacity, and retention controls. Effective patch tracking IDs are
  available on native success and error responses. A caller-supplied ID is retained when a
  submitted patch's Go wait is cancelled.
  See [PR 27661](https://github.com/Azure/azure-sdk-for-go/pull/27661).
* Query cursors now share a client-owned completion reactor instead of blocking one OS thread
  per waiting query. Cancellation and client shutdown retain late-completion cleanup.
  See [PR 27676](https://github.com/Azure/azure-sdk-for-go/pull/27676).
* Added full-container and hierarchical-prefix query scopes, retained query paging, fan-out
  limits, query-plan selection, and query/index metrics using native driver v0.2.0.
  See [PR 27676](https://github.com/Azure/azure-sdk-for-go/pull/27676).
* Query pagers now own native resources and expose `Close` and an explicit
  `ContinuationToken(ctx)` snapshot method. The return type is `*QueryItemsPager` rather than
  `*runtime.Pager[QueryItemsResponse]`; continuation tokens no longer appear on responses.
  Unsupported checkpoints do not prevent continued iteration.
  See [PR 27676](https://github.com/Azure/azure-sdk-for-go/pull/27676).
* Exposed native retry diagnostics and final status on v2 responses and errors, including Go-owned
  per-attempt details and session-token recovery. See [PR 27662](https://github.com/Azure/azure-sdk-for-go/pull/27662).
* Added `ClientOptions.DiagnosticsVerbosity` to control how much detail `Diagnostics.JSON()`
  renders on first use. The zero value, `DiagnosticsVerbosityDefault`, resolves to
  `DiagnosticsVerbositySummary`; `DiagnosticsVerbosityDetailed` additionally renders the retained
  per-attempt records already available through `Diagnostics.Attempts`. JSON is rendered and
  cached from the Go-owned snapshot instead of eagerly serialized by the native driver.
  See [PR 27662](https://github.com/Azure/azure-sdk-for-go/pull/27662).
* Added the Go SDK identity to the User-Agent header alongside the native driver identity,
  with an optional runtime application suffix. See [PR 27627](https://github.com/Azure/azure-sdk-for-go/pull/27627).
* Added optional operation timeouts with Rust's one-second minimum, runtime CPU sampling intervals,
  native diagnostics snapshots, and item-completion diagnostics handlers.
  See [PR 27661](https://github.com/Azure/azure-sdk-for-go/pull/27661).
* Added parameterized queries within a complete logical partition through `Query`, `FeedScope`,
  `QueryOptions`, and `ContainerClient.NewQueryItemsPager`, including page-size hints, raw JSON
  results, and resumable driver continuation tokens.
  See [PR 27635](https://github.com/Azure/azure-sdk-for-go/pull/27635).
* Query page fetches use shared operation-option validation, immutable input copies, and
  per-call timeout budgets. Queries honor client/request binary wire preferences; the native driver
  automatically converts binary item and query responses to text JSON.
  See [PR 27661](https://github.com/Azure/azure-sdk-for-go/pull/27661).
* Added the error and response model: `Error` classifies a failure with a `Code` and reports whether
  the service or the client produced it, and `Response`/`ItemResponse` carry what an operation
  returns. See [PR 27339](https://github.com/Azure/azure-sdk-for-go/pull/27339).
* Added `PartitionKey`, including hierarchical keys. Null and undefined components are distinct,
  because they route differently.
  See [PR 27333](https://github.com/Azure/azure-sdk-for-go/pull/27333).
* Added `Client`, `DatabaseClient` and `ContainerClient` with `ClientOptions`, `NewClient` and
  `NewClientWithKey`. See [PR 27334](https://github.com/Azure/azure-sdk-for-go/pull/27334).
* Added `ContainerClient.ReadItem` and `ContainerClient.CreateItem` with their options types.
  See [PR 27336](https://github.com/Azure/azure-sdk-for-go/pull/27336).
* Added `ContainerClient.ReplaceItem`, `ContainerClient.UpsertItem`, `ContainerClient.DeleteItem`,
  and `ContainerClient.PatchItem`. Patch operations support add, set, replace, remove, increment,
  and move through the owned `PatchOperations` builder.
* Added `PatchItemOptions.Strategy` to select automatic, client-side, or server-side PATCH
  execution.
* Added the Cosmos driver binding for cgo builds on `linux/amd64` and `darwin/arm64`. `ReadItem` and
  `CreateItem` run against the driver, including `LatestCommitted` reads; account constructors
  eagerly fill account and routing caches, and token credentials are supported.
  See [PR 27482](https://github.com/Azure/azure-sdk-for-go/pull/27482).
* Added proximity routing: `ProximityTo` expands an application region to a proximity-sorted
  routing order. See [PR 27589](https://github.com/Azure/azure-sdk-for-go/pull/27589).

### Breaking Changes

* Both account constructors and both `NewContainer` factories now take context first and initialize
  account or container metadata before success. Removed `Client.Initialize`; `NewDatabase` stays local.
  Account startup uses the caller's context, not client/runtime `EndToEndTimeout` defaults.
  Endpoint and option validation precede cancellation checks and native resource allocation.
* Replaced `BinaryEncodingOptions.Enabled` with `Disabled bool` and removed the dedicated
  `ClientOptions.BinaryEncoding` field. Use `ClientOptions.Operation.BinaryEncoding`; precedence is
  request, client, runtime, then environment captured at runtime construction.
* Removed serializer injection and retained serializer state. Use model JSON hooks or `json.RawMessage`.
* Raised the minimum Go version to 1.27 for concrete generic methods.
* Replaced provisional byte-oriented writes with generic `CreateItem`, `ReplaceItem`, and
  `UpsertItem`. Pass models directly or use `json.RawMessage` for pre-encoded JSON; plain
  `[]byte` is now serialized using `encoding/json`.
* Item writes reject serialized bodies that are not valid JSON objects before submission.
  This includes plain `[]byte` and nil models.
* Transactional batch writes accept models or `json.RawMessage` instead of raw `[]byte`.
  Both batch constructors use `encoding/json` and model hooks.
  Item serialization and copying occur when appended.
* `NewQueryItemsPager[T]`, `QueryItemsPager[T]`, and `QueryItemsResponse[T]` require an
  explicit query result type. There are no separate raw operation variants.
* `NewChangeFeedPager[T]`, `ChangeFeedPager[T]`, and `ChangeFeedResponse[T]` require an explicit
  item type, and `Items` is now `[]ChangeFeedItem[T]` instead of raw `[][]byte`. Removed
  `DecodeChangeFeedItem`; use `json.RawMessage` as `T` for raw images. Live entries are envelopes,
  so v1 code that unmarshalled each raw item directly into a model must read `Current` instead.
  Empty delete images (`"current":{}`) decode as nil; `ChangeFeedMetadata` adds `ID` and
  `PartitionKey` to identify deleted items.
* Removed `CreateDatabaseOptions.Throughput`, matching the Rust SDK. New databases no longer
  provision shared throughput; set `CreateContainerOptions.Throughput` for dedicated container
  throughput, which is recommended for most workloads. `DatabaseClient.ReadThroughput` and
  `DatabaseClient.BeginReplaceThroughput` still manage existing shared database offers.
* Replaced the eager `Diagnostics.JSON` string field with the lazy `Diagnostics.JSON() (string,
  error)` method. The method renders only fields exposed by the current native ABI and copied into
  the Go-owned snapshot; it does not reproduce the native driver's full diagnostics JSON schema.
* This is the first release of `github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/v2`. The v2
  module replaces the v1 pure-Go implementation with a binding to the shared Rust Cosmos driver,
  so it is a full rewrite of the public surface rather than an incremental change. The complete
  breaking-change list lands here before the beta ships. See [PR 27339](https://github.com/Azure/azure-sdk-for-go/pull/27339).

### Bugs Fixed

* Fixed autoscale throughput read-modify-replace and poller-result reuse when service responses
  include both throughput fields ([PR 28167](https://github.com/Azure/azure-sdk-for-go/pull/28167)).
* Fixed `ReadItem` (and other reads) waiting out the native driver's own retry budget before
  returning on context cancellation, instead of returning promptly. Reads now abandon immediately
  once the context ends. Write calls also stop waiting when their context ends, but submitted
  writes may still commit; native work is drained before releasing client resources.
  See [PR 27662](https://github.com/Azure/azure-sdk-for-go/pull/27662).

### Other Changes

* Client-generated service-unavailable failures (substatus 20310, 20311, and 20312) from native
  driver v0.3.0 map to `CodeServiceUnavailable`. The driver synthesizes these 503s after a service
  failure that it could not route around.
  See [PR 28011](https://github.com/Azure/azure-sdk-for-go/pull/28011).
* The User-Agent header uses the native driver v0.3.0 format:
  `azsdk-go-azcosmos/<version> (drv=<driver version>; <os>; <arch>; <rustc version>; ft=<features>)`,
  followed by the optional application ID.
  See [PR 28011](https://github.com/Azure/azure-sdk-for-go/pull/28011).
* Native driver v0.3.0 includes routing and session-token fixes and emits new change feed
  continuation tokens that still accept earlier tokens.
  See [PR 28011](https://github.com/Azure/azure-sdk-for-go/pull/28011).
* Moved the reactor's reusable completion batch to C-owned memory, released after draining stops.
  See [PR 27940](https://github.com/Azure/azure-sdk-for-go/pull/27940).
* Moved completion response copying and diagnostics conversion onto waiting callers so one
  caller's response preparation no longer delays unrelated completions.
  See [PR 27841](https://github.com/Azure/azure-sdk-for-go/pull/27841).

## 1.6.0-beta.2 (2026-08-03)

### Bugs Fixed

* Fixed partition key range cache refreshes failing against containers undergoing physical partition splits. A change-feed drain accumulates every page, so a range that is updated mid-split is re-delivered as a second revision of the same range ID; the routing map now deduplicates by range ID (keeping the latest revision) before validating range continuity, instead of rejecting the set with a "service returned an incomplete set of ranges" error reporting that the range overlaps itself. A full refresh that still observes an incomplete set is now retried up to three times with bounded jittered backoff before failing. See [PR 27282](https://github.com/Azure/azure-sdk-for-go/pull/27282).

## 1.6.0-beta.1 (2026-07-16)

### Features Added

* Restored the query engine feature originally present in 1.5.0-beta releases (but removed for the 1.5.0 GA release).

## 1.5.0 (2026-07-13)

### Breaking Changes

* Removed the external query engine integration from `QueryOptions` and deleted the `sdk/data/azcosmos/queryengine` package for the 1.5.0 GA release. This feature will return in the upcoming 1.6.0 preview release. See [PR 27134](https://github.com/Azure/azure-sdk-for-go/pull/27134).
* Renamed `ChangeFeedResponse.GetContRanges()` to `ChangeFeedResponse.GetContinuationRange()`. This API was previously only present in a beta release. See [PR 27148](https://github.com/Azure/azure-sdk-for-go/pull/27148).
* Renamed `ChangeFeedResponse.Documents` to `ChangeFeedResponse.Items` and changed its type from `[]json.RawMessage` to `[][]byte`. This API was previously only present in a beta release. See [PR 27175](https://github.com/Azure/azure-sdk-for-go/pull/27175).
* Renamed `ContainerClient.GetFeedRanges` and `ContainerClient.GetChangeFeed` to `ContainerClient.ReadFeedRanges` and `ContainerClient.ReadChangeFeed`, respectively. This API was previously only present in a beta release. See [PR 27183](https://github.com/Azure/azure-sdk-for-go/pull/27183).
* Renamed the `ReadManyOptions` type to `ReadManyItemsOptions` to align with the `ReadManyItems` method. This API was previously only present in a beta release. See [PR 27183](https://github.com/Azure/azure-sdk-for-go/pull/27183).
* Added a `*FeedRangesOptions` parameter to `ContainerClient.ReadFeedRanges`. This API was previously only present in a beta release. See [PR 27175](https://github.com/Azure/azure-sdk-for-go/pull/27175).
* Renamed `ChangeFeedRangeOptions.EpkMinHeader` and `ChangeFeedRangeOptions.EpkMaxHeader` to `EPKMinHeader` and `EPKMaxHeader`. These fields were previously only present in a beta release. See [PR 27166](https://github.com/Azure/azure-sdk-for-go/pull/27166).
* `Diagnostics.StartTimeUTC()` now returns a `time.Time` (zero value when no diagnostics are present) instead of a `*time.Time`. This API was previously only present in a beta release. See [PR 27166](https://github.com/Azure/azure-sdk-for-go/pull/27166).
* Removed the `NewFeedRange` constructor. Construct a `FeedRange` directly using a struct initializer instead. This API was previously only present in a beta release. See [PR 27166](https://github.com/Azure/azure-sdk-for-go/pull/27166).
* Removed the `PriorityLevel.ToPtr` method. Use [`to.Ptr`](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azcore/to#Ptr) from `azcore` instead. This API was previously only present in a beta release. See [PR 27166](https://github.com/Azure/azure-sdk-for-go/pull/27166).

### Other Changes

* The per-account metadata caches (the shared container-properties and partition-key-range caches, see [PR 26723](https://github.com/Azure/azure-sdk-for-go/pull/26723)) are now held in the process-wide registry via weak references. This lets the garbage collector reclaim a `Client`'s caches once the client is discarded, greatly reducing the memory retained when a `Client` is dropped without calling `Close`. See [PR 27166](https://github.com/Azure/azure-sdk-for-go/pull/27166).

## 1.5.0-beta.7 (2026-06-02)

### Features Added

* Added retry policy for transient `500`, `502`, and `504` server errors on read requests. The request is retried once in the current region and, if applicable, once against the next preferred region. Writes are not retried. This matches the behavior of the .NET, Java, and Python Cosmos SDKs. See [PR 26821](https://github.com/Azure/azure-sdk-for-go/pull/26821).

### Bugs Fixed

* Fixed missing OTel tracing spans for internal queries executed by `ReadManyItems`. Each per-partition query page now creates a `query_items` span, matching the tracing behavior of `NewQueryItemsPager`. See [PR 26813](https://github.com/Azure/azure-sdk-for-go/pull/26813).
* 403/`WriteForbidden` retries refresh the global endpoint manager fire-and-forget (CAS-gated) instead of blocking on a synchronous `gem.Update`. See [PR 26889](https://github.com/Azure/azure-sdk-for-go/pull/26889).
* Connection-error retry policy now attempts up to 3 retries against the current region before failing over, and performs at most one cross-region failover per call. Cross-region failover for writes only occurs when the error proves the request never reached the service (DNS, dial, TLS handshake, `ECONNREFUSED`, etc.); writes on ambiguous transport failures (e.g. `ECONNRESET`, `EOF`, transport-level timeouts) no longer fail over to another region, avoiding potential duplicate writes. Reads still fail over for any transport error. Caller-set context deadlines or cancellations short-circuit the policy without consuming the caller's budget with retries. See [PR 26858](https://github.com/Azure/azure-sdk-for-go/pull/26858) and [PR 26915](https://github.com/Azure/azure-sdk-for-go/pull/26915).
* HTTP `408 Request Timeout` responses are now handled by the Cosmos client retry policy: reads are retried exactly once against another region, and writes are returned to the caller immediately to avoid potential duplicates. See [PR 26858](https://github.com/Azure/azure-sdk-for-go/pull/26858).
* Fixed excessive `GetDatabaseAccount` HTTP calls when using preferred regions, and stopped data-plane retries from trailing into the customer-supplied (default) endpoint once account topology is populated. See [PR 26815](https://github.com/Azure/azure-sdk-for-go/pull/26815).
* Partition key range cache now serves concurrent callers from a single in-flight refresh per container, and the cached routing map remains readable while a refresh is in progress. The refresh runs on a detached background `context.Background()` so a caller's cancellation no longer aborts the shared fetch for other waiters; each caller continues to honor its own context deadline. See [PR 26855](https://github.com/Azure/azure-sdk-for-go/pull/26855).
* Partition key range cache change-feed pagination is now resilient to mid-drain throttling. 429 responses are retried indefinitely (with capped linear backoff + jitter) since the service is explicitly asking the client to slow down, and the pages already accumulated are preserved instead of restarting the drain from page 1 on the next refresh. See [PR 26855](https://github.com/Azure/azure-sdk-for-go/pull/26855).

### Other Changes

* Tightened the default HTTP client: 5s dial timeout (down from azcore's 30s), 65s `http.Client.Timeout` wall-clock cap per HTTP attempt (was unbounded), larger idle connection pool (1000 total / 100 per host, up from azcore's 100 / 10), and faster HTTP/2 health checks. Caller-supplied `Transport` and shorter `context` deadlines are unaffected. See [PR 26856](https://github.com/Azure/azure-sdk-for-go/pull/26856).

## 1.5.0-beta.6 (2026-05-15)

### Features Added

* Adds `PriorityLevel` and `ThroughputBucket` options at the client and per-request level for item, query, change-feed, batch, and read-many operations. See [PR 26750](https://github.com/Azure/azure-sdk-for-go/pull/26750)
* Added client-level partition key range cache and container properties cache, reducing redundant metadata round-trips for ReadMany and query operations. See [PR 26723](https://github.com/Azure/azure-sdk-for-go/pull/26723)
* Added operation diagnostics on responses and `DiagnosticsFromError` for retrieving diagnostics from failed operations. See [PR 26548](https://github.com/Azure/azure-sdk-for-go/pull/26548)

### Breaking Changes

* Removed `ChangeFeedResponse.PopulateCompositeContinuationToken()`. The method is no longer needed: `GetChangeFeed` now populates `ChangeFeedResponse.ContinuationToken` directly with the multi-range composite token. Callers who built single-range tokens manually can use `GetCompositeContinuationToken()` instead. See [PR 26792](https://github.com/Azure/azure-sdk-for-go/pull/26792).

### Bugs Fixed

* Fixed `GetChangeFeed` to survive partition splits: customer-supplied `FeedRange`s are now overlap-matched against the routing map, `410/Gone` triggers a cache refresh and bounded retry, split parents expand into per-child queue entries (inheriting the parent's ETag), and the continuation token persists multi-range state across calls. Continuation tokens are guarded against cross-container reuse. See [PR 26768](https://github.com/Azure/azure-sdk-for-go/pull/26768).
* Fixed V2 partition key routing: the top 2 bits of the first EPK byte are now masked to stay within the partition key range space [0x00, 0x3F]. Previously, items whose V2 hash started with a byte >= 0x40 could fail routing in ReadMany because the EPK lexicographically exceeded the "FF" range sentinel. See [PR 26723](https://github.com/Azure/azure-sdk-for-go/pull/26723)
* Fixed error handling for partition key range calls which would previously cause panics on any error. See [PR 26723](https://github.com/Azure/azure-sdk-for-go/pull/26723)
* Fixed partition key range cache to use change-feed pagination when fetching ranges, preventing incomplete range sets on containers with many partitions. The incremental refresh path now accumulates all pages before merging, correctly handling cascading splits across multiple change-feed pages. See [PR 26777](https://github.com/Azure/azure-sdk-for-go/pull/26777)

## 1.5.0-beta.5 (2026-03-09)

### Features Added

* Adds support for float 16 datatype for vector embedding policy. See [PR 25707](https://github.com/Azure/azure-sdk-for-go/pull/25707)
* Improved the performance of the built-in ReadMany implementation. See [PR 26007](https://github.com/Azure/azure-sdk-for-go/pull/26007)

### Breaking Changes

* Removed `QueryEngine` field from `ReadManyOptions`. ReadMany now always uses the built-in Go-native implementation.

### Other Changes

* Small performance optimizations to API's using query engine. See [PR 25669](https://github.com/Azure/azure-sdk-for-go/pull/25669)

## 1.4.2 (2025-12-10)

### Bugs Fixed

* Fixed issue with read endpoint selection causing most-preferred region to be skipped when selecting read region. See [PR 25738](https://github.com/Azure/azure-sdk-for-go/pull/25738)

## 1.5.0-beta.4 (2025-11-24)

### Features Added

* Added client engine support for `ReadManyItems`. See [PR 25458](https://github.com/Azure/azure-sdk-for-go/pull/25458)

## 1.5.0-beta.3 (2025-11-10)

### Features Added

* Adjusted the query engine abstraction to support future enhancements and optimizations. See [PR 25503](https://github.com/Azure/azure-sdk-for-go/pull/25503)

## 1.5.0-beta.2 (2025-11-03)

### Features Added

* Added `ReadManyItems` API to read documents across partitions. See [PR 25522](https://github.com/Azure/azure-sdk-for-go/pull/25522)

## 1.5.0-beta.1 (2025-10-16)

### Features Added

* Added support for BypassIntegratedCache option See [PR 24772](https://github.com/Azure/azure-sdk-for-go/pull/24772)
* Added support for specifying Full-Text Search indexing policies when creating a container. See [PR 24833](https://github.com/Azure/azure-sdk-for-go/pull/24833)
* Added support for specifying Vector Search indexing policies when creating a container. See [PR 24833](https://github.com/Azure/azure-sdk-for-go/pull/24833)
* Added support for reading Feed Ranges from a container. See [PR 24889](https://github.com/Azure/azure-sdk-for-go/pull/24889)
* Added support for reading Change Feed through Feed Ranges from a container. See [PR 24898](https://github.com/Azure/azure-sdk-for-go/pull/24898)
* Additional logging in the query engine integration code. See [PR 25444](https://github.com/Azure/azure-sdk-for-go/pull/25444)

## 1.4.1 (2025-08-27)

### Bugs Fixed

* Fixed bug where the correct header was not being sent for writes on multiple write region accounts. See [PR 25127](https://github.com/Azure/azure-sdk-for-go/pull/25127)

## 1.5.0-beta.0 (2025-06-09)

### Features Added

* Added an initial API for integrating an external client-side Query Engine with the Cosmos DB Go SDK. This API is unstable and not recommended for production use. See [PR 24273](https://github.com/Azure/azure-sdk-for-go/pull/24273) for more details.

## 1.4.0 (2025-04-29)

### Other Changes

* Requests to update region topology (often made automatically as part of other operations) now pass through the same Context as the request that triggered them. This allows for flowing telemetry spans and other Context values through HTTP pipeline policies. However, these requests do NOT use the cancellation signal provided in the original request Context, in order to ensure the region topology is properly updated even if the original request is cancelled. See [PR 24351](https://github.com/Azure/azure-sdk-for-go/issues/24351) for more details.

## 1.3.0 (2025-02-12)

### Features Added

* Added limited support for cross-partition queries that can be served by the gateway. See [PR 23926](https://github.com/Azure/azure-sdk-for-go/pull/23926) and this [querying with Cosmos document](https://learn.microsoft.com/rest/api/cosmos-db/querying-cosmosdb-resources-using-the-rest-api#queries-that-cannot-be-served-by-gateway) for more details.

### Other Changes

* All queries now set the `x-ms-documentdb-query-enablecrosspartition` header. This should not impact single-partition queries, but in the event that it does cause problems for you, this behavior can be disabled by setting the `EnableCrossPartitionQuery` value on `azcosmos.QueryOptions` to `false`.

## 1.2.0 (2024-11-12)

### Features Added

* Added API for creating Hierarchical PartitionKeys. See [PR 23577](https://github.com/Azure/azure-sdk-for-go/pull/23577)
* Set all Telemetry spans to have the Kind of SpanKindClient. See [PR 23618](https://github.com/Azure/azure-sdk-for-go/pull/23618)
* Set request_charge and status_code on all trace spans. See [PR 23652](https://github.com/Azure/azure-sdk-for-go/pull/23652)

### Bugs Fixed

* Pager Telemetry spans are now more consistent with the rest of the spans. See [PR 23658](https://github.com/Azure/azure-sdk-for-go/pull/23658)

## 1.1.0 (2024-09-10)

### Features Added

* Added support for OpenTelemetry trace spans. See [PR 23268](https://github.com/Azure/azure-sdk-for-go/pull/23268)
* Added support for MaxIntegratedCacheStaleness option See [PR 23406](https://github.com/Azure/azure-sdk-for-go/pull/23406)

### Bugs Fixed

* Fixed sending `Prefer` header with `return=minimal` value on metadata operations. See [PR 23335](https://github.com/Azure/azure-sdk-for-go/pull/23335)
* Fixed routing metadata requests to satellite regions when using ClientOptions.PreferredRegions and multiple write region accounts. See [PR 23339](https://github.com/Azure/azure-sdk-for-go/pull/23339)

## 1.0.3 (2024-06-17)

### Bugs Fixed

* Fixed data race on clientRetryPolicy. See [PR 23061](https://github.com/Azure/azure-sdk-for-go/pull/23061)

## 1.0.2 (2024-06-11)

### Bugs Fixed

* Fixed ReplaceThroughput operations on Database and Container. See [PR 22923](https://github.com/Azure/azure-sdk-for-go/pull/22923)

## 1.0.1 (2024-05-02)

### Bugs Fixed

* Reduces minimum required go version to 1.21

## 1.0.0 (2024-04-09)

### Features Added

* Added regional routing support through ClientOptions.PreferredRegions
* Added availability logic and failover mechanics to support cross-regional retries and resiliency enhancements
* Added extended logging for requests, responses, and client configuration

### Breaking Changes

* ItemOptions.SessionToken, QueryOptions.SessionToken, QueryOptions.ContinuationToken, QueryDatabasesOptions.ContinuationToken, QueryContainersOptions.ContinuationToken are now `*string`
* ItemResponse.SessionToken, QueryItemsResponse.ContinuationToken, QueryContainersResponse.ContinuationToken, QueryDatabasesResponse.ContinuationToken are now `*string`

## 0.3.6 (2023-08-18)

### Bugs Fixed

* Fixed PatchItem function to respect EnableContentResponseOnWrite

## 0.3.5 (2023-05-09)

### Features Added

* Added support for accounts with [merge support](https://aka.ms/cosmosdbsdksupportformerge) enabled

### Bugs Fixed

* Fixed unmarshalling error when using projections in value queries

## 0.3.4 (2023-04-11)

### Features Added

* Added `NullPartitionKey` variable to create and query documents with null partition key in CosmosDB

## 0.3.3 (2023-01-10)

### Features Added

* Added `PatchItem` function to patch documents
* Added support for querying databases and containers

## 0.3.2 (2022-08-09)

### Features Added

* Added `NewClientFromConnectionString` function to create client from connection string
* Added support for parametrized queries through `QueryOptions.QueryParameters`

### Bugs Fixed

* Fixed handling of ids with whitespaces and special supported characters

## 0.3.1 (2022-05-12)

### Features Added

* Added Transactional Batch support

### Other Changes

* Update to latest `azcore` and `internal` modules

## 0.3.0 (2022-05-10)

### Features Added

* Added single partition query support.
* Added Azure AD authentication support through `azcosmos.NewClient`

### Breaking Changes

* This module now requires Go 1.18

## 0.2.0 (2022-01-13)

### Features Added

* Failed API calls will now return an `*azcore.ResponseError` type.

### Breaking Changes

* Updated to latest `azcore`. Public surface area is unchanged.  However, the `azcore.HTTPResponse` interface has been removed.

## 0.1.0 (2021-11-09)

* This is the initial preview release of the `azcosmos` library
