# Go Cosmos DB SDK v2 - Public API changes for review

> **DRAFT - review in progress.** **Decided** marks outcomes agreed in this review, **Proposed**
> marks suggestions not yet agreed, and **Open** marks questions still under discussion. See
> [Review progress](#review-progress) for the state of each section. Nothing here implies that an
> operation works beyond what the source and its tests show.

<!-- cSpell:ignore adrs azcore azcosmos azidentity azsdk azurecosmosdriver godoc omitempty substatus unmodelled -->

| | |
| --- | --- |
| Module under review | `github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/v2`, `serviceLibVersion = "v2.0.0-beta.1"` ([`version.go:17`](../version.go)) |
| Source | Branch [`feature/azcosmos/v2-next`](https://github.com/Azure/azure-sdk-for-go/tree/8bbdf6f3b279cb49da76fe59dfab05725ecb3196/sdk/data/azcosmos) at `8bbdf6f`; relative source links and line references are to this revision |
| Comparison pins | Go v1 at [`75d0c5f`](https://github.com/Azure/azure-sdk-for-go/tree/75d0c5f395eefc3d77e00d4ef1c6356e605482f2/sdk/data/azcosmos); Rust driver at [`8ab5823`](https://github.com/Azure/azure-sdk-for-rust/tree/8ab5823f421e7d809be21ab6b5539c6b74d2eaf7/sdk/cosmos/azure_data_cosmos_driver) |
| Native driver | `azure-cosmos-driver` `0.4.0` ([`driver.go`](../driver.go)) |
| Baseline for comparison | The v1 module on `main` (`v1.6.0-beta.7`, unreleased), from its exported symbols |
| Style model | [Python Cosmos DB SDK api-review.md](https://github.com/Azure/azure-sdk-for-python/blob/f7650d820740a6af5333e5708953a62d3a8efbcd/sdk/cosmos/azure-cosmos/docs/api-review.md#summary-for-reviewers). Structure is borrowed; its APIs are not. No parity with Python is claimed. |

The module is "under construction" ([`AGENTS.md`](../AGENTS.md)): the v2 surface is assembled
incrementally so it can be reviewed as it lands. This document follows the same rule.

## Contents

- [Summary for reviewers](#summary-for-reviewers)
  - [What this release is](#what-this-release-is)
  - [Supported platforms](#supported-platforms)
  - [Changes from v1 at a glance](#changes-from-v1-at-a-glance)
- [Rules shared across APIs](#rules-shared-across-apis)
  - [Error handling and azcore compatibility](#error-handling-and-azcore-compatibility)
- [Client setup and navigation](#client-setup-and-navigation)
- [Database and container operations](#database-and-container-operations)
  - [Throughput and management additions](#throughput-and-management-additions)
- [Item operations](#item-operations)
- [Queries, ReadMany and change feed](#queries-readmany-and-change-feed)
- [Transactional batch](#transactional-batch)
- [APIs not in this preview](#apis-not-in-this-preview)
- [Review progress](#review-progress)

## Summary for reviewers

### What this release is

v2 is a new major version of the Go module. It replaces the v1 pure-Go request pipeline with a
binding (cgo) to the shared Rust Cosmos driver, so routing, retries, session handling, failover and
query fan-out come from the same engine as the other Cosmos DB SDKs
([ADR-0001](adrs/0001-go-v2-on-rust-driver.md), [FFI design](specs/0001-go-v2-ffi-design.md)).
The Go layer owns the public API, option validation, response/error shaping and lifetime management.

The preview surface covers: client construction, database and container create/read/delete, single-item
create/read/replace/upsert/delete/patch, transactional batch, ReadMany, query paging, change-feed
paging and feed-range discovery ([`README.md`](../README.md#status-v2-preview), [`README.md`](../README.md#feed-ranges)).

[Changes from v1 at a glance](#changes-from-v1-at-a-glance) is the reviewer's checklist; each
section below holds the detail and the decision.

### Supported platforms

The module requires Go 1.27 ([`go.mod`](../go.mod)).

| Target | Status in this preview |
| --- | --- |
| `linux/amd64`, glibc, `CGO_ENABLED=1` | Driver binding selected automatically |
| `darwin/arm64`, `CGO_ENABLED=1` | Driver binding selected automatically |
| `linux/amd64` musl (Alpine), cgo on | **Build fails** by design ("the linux/amd64 driver requires glibc") |
| Windows, `darwin/amd64`, `linux/arm64`, WebAssembly, any `CGO_ENABLED=0` | Compiles against `driver_stub.go`; `NewClient` returns a driver-unavailable error |

The native driver already publishes `linux/arm64`, `linux/arm64-musl` and `linux/amd64-musl` ([driver tags](https://github.com/Azure/azure-cosmos-driver/tags)). Go links only `darwin/arm64` and `linux/amd64` (glibc). The arm64 and musl gaps are therefore Go-side wiring, not driver availability.

Source: [`README.md`](../README.md#prerequisites), [`README.md`](../README.md#building-with-the-driver).

> **In progress.** A separate implementation PR is being prepared for musl (Alpine) support on
> `linux/amd64` and `linux/arm64`, with explicit driver archive selection and Alpine execution
> tests for both architectures. The table above reflects the pinned source, before those changes.
>
> **Open question.** Should glibc `linux/arm64` also be supported and tested before preview?

### Changes from v1 at a glance

One line per change a migrating v1 caller will hit. Migration steps and review status are in the linked sections.

| Change | Who is affected | Details |
| --- | --- | --- |
| Constructors take `ctx`, connect eagerly; no connection-string constructor | Every caller | [Client setup](#client-setup-and-navigation) |
| `NewContainer` takes `ctx` and resolves metadata | Callers treating factories as local | [Client setup](#client-setup-and-navigation) |
| Go 1.27 and cgo on a supported platform required | Build and CI owners | [Supported platforms](#supported-platforms) |
| `ClientOptions` no longer embeds `azcore.ClientOptions` | Callers customizing transport, retry or policies | [Client setup](#client-setup-and-navigation) |
| Resource-name validation on by default | Callers with unusual IDs | [Client setup](#client-setup-and-navigation) |
| Same-account clients can sign with another client's credential | Apps with several credentials per account | [Client setup](#client-setup-and-navigation) |
| Errors are `*azcosmos.Error`, not `*azcore.ResponseError` | Every caller with error handling | [Error handling](#error-handling-and-azcore-compatibility) |
| Request options inherit unset fields from the client | Callers relying on v1's reset | [Rules shared across APIs](#rules-shared-across-apis) |
| Cancelled or timed-out writes may still commit | Callers retrying writes | [Rules shared across APIs](#rules-shared-across-apis) |
| `Response` drops `RawResponse`; failed calls return a zero response | Callers reading raw headers | [Rules shared across APIs](#rules-shared-across-apis) |
| `SessionToken` is a type; the client captures tokens itself | Callers forwarding tokens | [Rules shared across APIs](#rules-shared-across-apis) |
| Custom pagers with `Close` and `ContinuationToken(ctx)` | Code storing or mocking `*runtime.Pager` | [Rules shared across APIs](#rules-shared-across-apis) |
| Two ETag condition shapes | Callers using ETags | [Rules shared across APIs](#rules-shared-across-apis) |
| Database and container properties are values | Callers nil-checking properties | [Database and container operations](#database-and-container-operations) |
| Conditional database read/delete and `PopulateQuotaInfo` missing | Callers using ETags or quota headers | [Database and container operations](#database-and-container-operations) |
| `BeginReplaceThroughput` poller; throughput fails on Entra clients | Throughput callers | [Throughput and management additions](#throughput-and-management-additions) |
| Generic item writes with explicit `id`; byte-slice payloads gone | Callers passing pre-encoded JSON | [Item operations](#item-operations) |
| `PatchItem` provisional; no `SetCondition` | Conditional-patch callers | [Item operations](#item-operations) |
| Queries take `Query` and `FeedScope` | Query callers | [Queries, ReadMany and change feed](#queries-readmany-and-change-feed) |
| Change feed is a raw-JSON `ChangeFeedPager` | Change-feed readers | [Queries, ReadMany and change feed](#queries-readmany-and-change-feed) |
| `ReadFeedRanges` becomes `GetFeedRanges`; range-scoped reads not yet available | Feed-range callers | [APIs not in this preview](#apis-not-in-this-preview) |
| Batch options split per operation; batch `PatchItem` unsupported | Batch callers | [Transactional batch](#transactional-batch) |

## Rules shared across APIs

| Topic | Go v1 | Go v2 today | Question for reviewers |
| --- | --- | --- | --- |
| Options resolution | Client, then request; nil = unset. `EnableContentResponseOnWrite` was a plain `bool`, so any request options reset it to `false` ([v1 L288](https://github.com/Azure/azure-sdk-for-go/blob/75d0c5f395eefc3d77e00d4ef1c6356e605482f2/sdk/data/azcosmos/cosmos_container.go#L288)). | Request, client, runtime, driver ([`operation_options.go`](../operation_options.go)). Unset is a nil pointer, a zero enum, or a nil slice/map (where empty clears the inherited value). | Accept the three unset forms? Trap: JSON `"excludedRegions": []` clears client exclusions. **Proposed:** keep them and document once. Rejecting zero `EndToEndTimeout` is also **Proposed**; today zero is accepted and clamped to one second. |
| Timeouts and cancellation | `ctx` only, with no SDK timeout option. The item method docs say nothing about a cancelled write possibly committing. | `EndToEndTimeout *time.Duration` inherits when nil; explicit non-negative values below 1 s, including zero, are clamped to 1 s. Negative values are rejected. It bounds one native operation, including retries. Query and change-feed pager timeouts apply per page, not to the pager's lifetime. A page context deadline stops the Go wait, but submitted native work may continue and delay `Client.Close`. In-flight context cancellation returns `CodeOperationCancelled`, which unwraps to `context.Canceled`. Only [`doc.go`](../doc.go), [`errors.go`](../errors.go) and the batch docs warn that a write may still commit; CreateItem, ReplaceItem, UpsertItem, DeleteItem and PatchItem do not. | **Decided:** add a one-line "may still commit" note to each write method, and confirm with the driver whether `CodeClientOperationTimeout` can leave a committed write. |
| Errors | `*azcore.ResponseError` with `StatusCode`, `ErrorCode` and `RawResponse`. Sub-status, RU charge and activity ID had to be read from raw headers. | Its own `*Error`: a classified `Code` (for example `CodeNotFound`), `StatusCode`, `SubStatus`, `FromWire` and failure metadata such as `RequestCharge`, `RetryAfter`, `Body` and `Diagnostics` ([`errors.go:126-197`](../errors.go)). `Error()` text is not a stable contract. | **Decided:** keep `*azcosmos.Error` as a deliberate exception to "don't invent error types"; v1 `*azcore.ResponseError` handlers need migrating. See [Error handling and azcore compatibility](#error-handling-and-azcore-compatibility). Argument mistakes stay plain errors with no sentinel: **Decided** (see Database and container findings). |
| Paging | Standard `*runtime.Pager[T]` from azcore for queries over items, databases and containers ([cosmos_container.go:649](https://github.com/Azure/azure-sdk-for-go/blob/75d0c5f395eefc3d77e00d4ef1c6356e605482f2/sdk/data/azcosmos/cosmos_container.go#L649)). It had no `Close`, because no native cursor needed freeing. Change feed was a single `ReadChangeFeed` call per page, not a pager. | Every pager is its own type (`QueryItemsPager[T]`, `ReadManyItemsPager[T]`, `ChangeFeedPager`, `ManagementPager[T]`) with `More`, `NextPage` and `Close`. `Close` frees the native cursor when stopping early. | **Decided:** keep the custom types as a deliberate exception to the `*runtime.Pager[T]` guideline; see [Queries](#queries-readmany-and-change-feed). |
| Responses | Base `Response` embedded in every response type, with `RawResponse *http.Response`, `RequestCharge float32`, `ActivityID`, `ETag` and `Diagnostics` ([cosmos_response.go:15-26](https://github.com/Azure/azure-sdk-for-go/blob/75d0c5f395eefc3d77e00d4ef1c6356e605482f2/sdk/data/azcosmos/cosmos_response.go#L15-L26)). Any header not modelled could be read from `RawResponse.Header`. | Base `Response` (`Diagnostics *Diagnostics`, `StatusCode`, `SubStatus`, `AttemptCount`, `RequestCharge float64`, `ActivityID`) embedded in each response type ([response.go:12-33](../response.go#L12-L33)). There is no `RawResponse`, and `ETag` moved to the item-level responses. A failed operation returns the zero response; its metadata (charge, activity ID, diagnostics) is on `*Error`. | **Decided:** keep the shape; list the dropped `RawResponse` (unmodelled headers have no replacement) and the type changes in the migration guide, and say in the `Response` godoc that failure metadata is on `*Error`. |
| Session tokens | `SessionToken *string` on item, query and ReadMany options and on `ItemResponse` ([cosmos_item_request_options.go:19-26](https://github.com/Azure/azure-sdk-for-go/blob/75d0c5f395eefc3d77e00d4ef1c6356e605482f2/sdk/data/azcosmos/cosmos_item_request_options.go#L19-L26)). The client did not capture tokens, so read-your-writes needed the caller to pass each token forward by hand, even in the same process. | `type SessionToken string` ([session_token.go:11-23](../session_token.go#L11-L23)) on the options and responses for items, queries, ReadMany, batches and change feed, and on `*Error`. The client captures tokens itself. An empty field uses the captured token; a non-empty one is sent instead of it. | **Decided:** keep the shape. Document the v1 conversion, that in-process forwarding can be dropped, and whether a supplied token replaces or merges with the captured one. |
| Preconditions | **Deferred** past the first preview | Item operations take a `Precondition` built by `IfMatch` / `IfNoneMatch`, both returning `(Precondition, error)` ([`precondition.go:16-37`](../precondition.go)). Batch, container replace and throughput replace take `IfMatchETag *azcore.ETag` (batch read and upsert also `IfNoneMatchETag`). | Two shapes for one concept. Options: `Precondition` everywhere with no constructor error; `azcore.MatchConditions` everywhere; or keep and document. Unifying is a beta-to-beta break, allowed in preview with a CHANGELOG note. ETag conditions in v1 with none in v2: `DatabaseClient.Read`/`Delete` (GA bug, see [Database and container operations](#database-and-container-operations)) and `ReadThroughput`. |
| Diagnostics and logging | **Parked** (logging gap pending the driver log callback) | `Response.Diagnostics` / `Error.Diagnostics`, `ClientOptions.DiagnosticsHandler`, `DiagnosticsVerbosity`, log events `EventDiagnostics` and `EventRouting`. JSON shape is not stable. | Is a non-stable `JSON()` an acceptable public contract for a beta? |
| Availability and routing | `ClientOptions.PreferredRegions []string`, client-wide only. No per-request exclusions, no hedging. | `ClientOptions.Routing` is `PreferredRegions(...Region)` or `ProximityTo(Region)` with a typed `Region`; both order regions, neither restricts them ([`routing_strategy.go:18-47`](../routing_strategy.go)). `OperationOptions` adds `ExcludedRegions` (client or request; if nothing is left, the write hub region can still be used), `HedgingEnabled`, `AvailabilityStrategy`, `MaxFailoverRetryCount`, `MaxSessionRetryCount` and `EndpointUnavailabilityTTL` ([`operation_options.go:24-60`](../operation_options.go)). Hedging has two settings. Hedging is on by default (threshold `min(1s, timeout/2)`). `HedgingEnabled` set at any level, including `AZURE_COSMOS_HEDGING_ENABLED`, overrides `AvailabilityStrategy` at every level, so a client-level `HedgingEnabled=true` beats a request-level `DisabledAvailability()`. `AZURE_COSMOS_HEDGING_ENABLED_OVERRIDE` overrides everything. | **Decided:** keep both hedging settings; document the precedence (`_OVERRIDE` env var, then `HedgingEnabled` resolved request → client → runtime → `AZURE_COSMOS_HEDGING_ENABLED`, then `AvailabilityStrategy`), the on-by-default behavior, and that hedged reads can cost extra RUs. **Proposed:** keep `Routing` and `ExcludedRegions` as they are. **Decided:** keep per-request `EndpointUnavailabilityTTL` for preview, matching Rust. It changes when that request may use a marked endpoint again, not when the driver probes it for recovery. **GA:** document and verify that distinction ([#28230](https://github.com/Azure/azure-sdk-for-go/issues/28230)). The failover and session retry counts are per-operation budgets and stay per request. |
| Custom headers, priority | No general custom-header option. `ClientOptions` and item/change-feed request options expose `PriorityLevel` and `ThroughputBucket`; the bucket is documented as 1–5 ([client](https://github.com/Azure/azure-sdk-for-go/blob/75d0c5f395eefc3d77e00d4ef1c6356e605482f2/sdk/data/azcosmos/cosmos_client_options.go#L24-L33), [item](https://github.com/Azure/azure-sdk-for-go/blob/75d0c5f395eefc3d77e00d4ef1c6356e605482f2/sdk/data/azcosmos/cosmos_item_request_options.go#L40-L46)). | `OperationOptions.CustomHeaders` adds pass-through headers; `ThroughputControl` groups priority and bucket in fields inherited independently at runtime, client and request levels ([`operation_options.go:46-80`](../operation_options.go)). The driver inserts custom headers before SDK headers, so SDK-set headers win conflicts ([Rust pipeline](https://github.com/Azure/azure-sdk-for-rust/blob/8ab5823f421e7d809be21ab6b5539c6b74d2eaf7/sdk/cosmos/azure_data_cosmos_driver/src/driver/pipeline/operation_pipeline.rs#L2695-L2705)); it applies throughput controls afterward ([Rust pipeline](https://github.com/Azure/azure-sdk-for-rust/blob/8ab5823f421e7d809be21ab6b5539c6b74d2eaf7/sdk/cosmos/azure_data_cosmos_driver/src/driver/pipeline/operation_pipeline.rs#L2858-L2872)). | **Decided:** keep the surface; document custom headers as pass-through for headers without a Cosmos-specific typed option, advise using typed settings for Cosmos headers, and state SDK-owned headers take precedence. Mirror Rust's caveat that Gateway V2 may ignore custom headers ([Rust options](https://github.com/Azure/azure-sdk-for-rust/blob/8ab5823f421e7d809be21ab6b5539c6b74d2eaf7/sdk/cosmos/azure_data_cosmos_driver/src/options/operation_options.rs#L168-L176)). **Open for GA:** v2's `*uint32` bucket allows explicit zero, unlike v1's documented 1–5 range; confirm service semantics before documenting zero as supported. |

### Error handling and azcore compatibility

**Decided (team review): keep `*azcosmos.Error`; do not also unwrap to `*azcore.ResponseError`.**
v2 has no azcore HTTP pipeline or `*http.Response` to put in a `ResponseError`, and the fields callers
need (`Code`, `SubStatus`, `FromWire`, `RetryAfter`, `Diagnostics`) have no place on azcore's type
([`errors.go:126-197`](../errors.go#L126-L197)). Every planned change below stays within this type.

**Migrating a v1 handler.** v1 returned `*azcore.ResponseError`, with `ErrorCode` set to the status
line such as `"404 Not Found"` ([v1 `cosmos_client.go`](https://github.com/Azure/azure-sdk-for-go/blob/75d0c5f395eefc3d77e00d4ef1c6356e605482f2/sdk/data/azcosmos/cosmos_client.go#L601-L635)); substatus,
RU charge and activity ID were [response headers](https://github.com/Azure/azure-sdk-for-go/blob/75d0c5f395eefc3d77e00d4ef1c6356e605482f2/sdk/data/azcosmos/cosmos_http_constants.go#L15-L18).
In v2 a v1 `errors.As(err, &respErr)` still compiles but never matches. A failed call returns a
[zero response](../container_client_item.go#L408-L419); everything is on the error.

```go
// v1
var respErr *azcore.ResponseError
if errors.As(err, &respErr) && respErr.StatusCode == http.StatusNotFound { ... }

// v2
var ce *azcosmos.Error
if errors.As(err, &ce) && ce.Code == azcosmos.CodeNotFound { ... }
```

#### How a service status reaches you

The driver retries first. What you see is the final outcome, and for three service failures the
driver converts the status before returning it
([Rust driver `into_public_error`](https://github.com/Azure/azure-sdk-for-rust/blob/8ab5823f421e7d809be21ab6b5539c6b74d2eaf7/sdk/cosmos/azure_data_cosmos_driver/src/error/mod.rs#L157-L182)).
Everything else, including every 410, is returned as-is.

| Service's final reply | You get (`StatusCode`/`SubStatus`) | `Code` | `FromWire` | |
| --- | --- | --- | --- | --- |
| 403/3, write forbidden in this region | 503/20311 | `CodeServiceUnavailable` | false | **Converted** |
| 403/1008, database account not found | 503/20312 | `CodeServiceUnavailable` | false | **Converted** |
| 404/1002, read session not available | 503/20310 | `CodeServiceUnavailable` | false | **Converted** |
| 403, any other substatus | 403, unchanged | `CodeForbidden` | true | As-is |
| 410/1002, partition key range gone | 410/1002 | `CodePartitionKeyRangeGone` | true | As-is |
| 410, any other substatus | 410, unchanged | `CodeGone` | true | As-is |
| 503 from the service | 503, unchanged | `CodeServiceUnavailable` | true | As-is |

The conversion arrived in native driver 0.3.0 and is unchanged in 0.4.0; earlier drivers returned
these three as-is. Go does not convert anything itself: it copies the driver's status and classifies
it ([`codeForSyntheticSubStatus`](../errors.go#L376-L392)).

#### Telling a real 503 from a converted one

Both carry `CodeServiceUnavailable`. `FromWire` and `SubStatus` tell them apart:

```go
var ce *azcosmos.Error
if errors.As(err, &ce) && ce.Code == azcosmos.CodeServiceUnavailable {
	if !ce.FromWire && ce.SubStatus == 20311 {
		// The service returned 403/3: no region would accept the write.
	} else if ce.FromWire {
		// The service itself returned 503.
	}
}
```

The substatus identifies the original pair. The service's own status is also in
`ce.Diagnostics.Attempts[i].StatusCode`/`SubStatus` when diagnostics are present. The
`x-ms-substatus` header holds 2031x, not the original.

#### Planned changes within this model

1. **Proposed:** export the 20310, 20311 and 20312 substatus constants (unexported today,
   [`errors.go:365-367`](../errors.go#L365-L367)), so the check above needs no magic numbers.
2. **Proposed:** classify 503/20310 as `CodeSessionUnavailable`, which callers already handle for a
   lagging replica. **Open:** whether 20311 and 20312 keep `CodeServiceUnavailable`.
3. **Proposed:** fix the `Body` godoc. It says `Body` is nil for client-produced failures, but the
   converted 503s keep the service's body ([`errors.go:178-180`](../errors.go#L178-L180)).
4. **Proposed:** simplify the internal
   [`driverStatus` mapping](../errors.go#L281-L327) without changing public codes.

#### Codes callers act on

| Final status/substatus | `Code` | Caller use |
| --- | --- | --- |
| Wire 404/0; 404/1003 | `CodeNotFound` | Missing item; 404/1003 can mean a missing parent |
| Wire 409/0; 412/0 | `CodeConflict`; `CodePreconditionFailed` | Report the duplicate; re-read and reconcile |
| Wire 429/3200 | `CodeThrottled` | Back off for `RetryAfter` |
| Wire 401/0 vs. synthetic 401/20402 | `CodeUnauthorized` vs. `CodeAuthenticationFailed` | Service rejection vs. token acquisition |
| Wire 503/0 vs. synthetic 503/20003, 503/20012 | `CodeServiceUnavailable` vs. `CodeTransportFailure` | Service unavailable vs. connectivity |
| Wire 408/0 vs. synthetic 408/20008 | `CodeRequestTimeout` vs. `CodeClientOperationTimeout` | Service latency vs. the driver's time budget |

`Code` is not a retry instruction or proof that a write did not commit. `Error()` text is not a
stable contract; branch on `Code`.

## Client setup and navigation


### Customer scenario

An application starts, authenticates to one account, and obtains a `ContainerClient` for its `orders` container. It keeps the `Client` for the life of the process and closes it on shutdown.

```go
cred, err := azidentity.NewDefaultAzureCredential(nil)
// handle err
client, err := azcosmos.NewClient(ctx, "https://myaccount.documents.azure.com", cred, &azcosmos.ClientOptions{
	Routing: azcosmos.ProximityTo(azcosmos.RegionWestUS2),
})
// handle err
defer client.Close()

container, err := client.NewContainer(ctx, "shop", "orders")
```

### Surface

```go
func NewClient(ctx context.Context, endpoint string, cred azcore.TokenCredential, options *ClientOptions) (*Client, error)
func NewClientWithKey(ctx context.Context, endpoint string, cred KeyCredential, options *ClientOptions) (*Client, error)
func NewKeyCredential(accountKey string) (KeyCredential, error)
func NewRuntime(options *RuntimeOptions) (*Runtime, error)

func (c *Client) NewDatabase(id string) (*DatabaseClient, error)                                  // local, no I/O
func (c *Client) NewContainer(ctx context.Context, databaseID, containerID string) (*ContainerClient, error)
func (c *Client) CreateDatabase(ctx context.Context, properties DatabaseProperties, options *CreateDatabaseOptions) (DatabaseResponse, error)
func (c *Client) Endpoint() string
func (c *Client) Close() error
```

`ClientOptions` ([`client.go:24`](../client.go)):

```go
type ClientOptions struct {
	Runtime              *Runtime            // nil: process-wide runtime
	Operation            OperationOptions    // account-level defaults for item operations and query pages
	Routing              RoutingStrategy     // PreferredRegions(...) or ProximityTo(region)
	DiagnosticsHandler   func(context.Context, OperationDiagnostic)
	DiagnosticsVerbosity DiagnosticsVerbosity
	ResourceNameValidation *bool             // nil: driver default (enabled)
}
```

### What changed from v1

v1 baseline is `main` (`cosmos_client.go`, `cosmos_client_options.go`).

| Area | v1 | v2 | Why / source |
| --- | --- | --- | --- |
| Constructor shape | `NewClient(endpoint, cred, o)` (no I/O) | `NewClient(ctx, endpoint, cred, options)`; probes the account and seeds routing before returning | Eager by design. Failure returns a nil client; the context bounds the wait ([`client.go:95`](../client.go), [README](../README.md#client-initialization)). Proposed: keep it and document why it is eager, that failure returns a nil client, that `ctx` bounds start-up, and that tests need an emulator or a fake. |
| Connection string | `NewClientFromConnectionString` | Not present | Symbol search, README and docs. Callers must parse `AccountEndpoint` and `AccountKey` themselves and call `NewClientWithKey`. Proposed: confirm it is intentionally absent with the owners, and add migration guidance showing the parse-then-`NewClientWithKey` recipe (split on the first `=` because base64 keys end in `=`; never log the string). |
| Options base type | embeds `azcore.ClientOptions` | Does not embed it | Documented as deliberate: operations run through the Cosmos driver, not an azcore pipeline, so transport/retry/policy knobs would be silently ignored ([`client.go:18`](../client.go)). The Rust transport owns network and TLS behavior, so Go HTTP settings do not apply ([design spec](specs/0001-go-v2-ffi-design.md)). Proposed: keep the no-knob surface, and before GA verify and document which proxy and trust-store behavior is supported (for example how to trust a self-signed emulator certificate), since the design spec lists this as a proposed release gate, not a verified result. |
| `EnableContentResponseOnWrite bool` | on `ClientOptions` | `Operation.EnableContentResponseOnWrite *bool` | Moved under `OperationOptions`; pointer so unset differs from `false` ([`operation_options.go:23`](../operation_options.go)). |
| `PriorityLevel *PriorityLevel`, `ThroughputBucket *int32` | on `ClientOptions` | `Operation.ThroughputControl.PriorityLevel`, `.ThroughputBucket *uint32` | Moved, and the bucket type changed from `int32` to `uint32` ([`operation_options.go:76`](../operation_options.go)). v1 sent both on every request; in v2 management calls other than container read, replace and delete drop them (see [Database and container operations](#database-and-container-operations)). |
| `PreferredRegions []string` | on `ClientOptions` | `Routing: PreferredRegions(regions ...Region)` or `ProximityTo(Region)` | Typed `Region` and an ordering-only strategy ([`routing_strategy.go:41`](../routing_strategy.go), [`:46`](../routing_strategy.go)). |
| Resource-name validation | `ClientOptions.EnableResourceNameValidation bool`; opt-in, off by default "for compatibility" | `ClientOptions.ResourceNameValidation *bool`; nil keeps the driver default, which is on | Unsafe database, container and item IDs are now rejected before a request is sent unless the caller opts out ([`client.go:43`](../client.go), [CHANGELOG](../CHANGELOG.md)). Open: confirm default-on is intended, and list it in the migration guidance. |
| `Close()` | `Close()`, no result | `Close() error` | v2 owns driver resources, so `Close` waits for in-flight work and frees them ([`client.go:256`](../client.go)). Proposed: keep `Close() error` (room to report teardown failures later) and document that it waits for in-flight operations with no bound and no `ctx`, and that it returns nil today. |
| `NewContainer` | `NewContainer(databaseId, containerId)` (local) | `NewContainer(ctx, databaseID, containerID)`; resolves metadata, may contact the service | Cache misses can consume RUs; it never creates a resource ([`client.go:313`](../client.go)). Proposed: keep it and document that it does I/O (a container metadata read, cached after the first call), that a missing container fails here with `CodeNotFound` instead of on the first item operation, and that, unlike `NewDatabase`, it is not local. |
| Runtime | none | `Runtime` / `NewRuntime(*RuntimeOptions)` | New concept; clients on one runtime share a connection pool, caches and, today, credentials ([ADR-0002](adrs/0002-share-runtime-caches-and-credentials.md); see Credential sharing below). |
| User-agent suffix | `Telemetry.ApplicationID` through the embedded `azcore.ClientOptions` | `RuntimeOptions.ApplicationID`; `ClientOptions` has no equivalent | The user agent belongs to the native runtime, which is built once in `NewRuntime`, so the suffix is per runtime, not per client ([`runtime.go:14`](../runtime.go), [`runtime_native.go:41`](../runtime_native.go)). Proposed: keep it on `RuntimeOptions` and document that setting a suffix means creating and closing an owned `Runtime` and passing it in `ClientOptions.Runtime`, that the default runtime has no suffix, that clients on one runtime share one suffix, and that supplying a runtime also leaves the shared default runtime's caches and credentials. |
| Credential sharing | each client signs with its own credential | Same-account clients on one runtime can sign with another client's cached credential, including after that client closes | **Decided: reopened as a GA blocker** (previously "keep the shared default and document it"). [Azure/azure-sdk-for-rust#5745](https://github.com/Azure/azure-sdk-for-rust/issues/5745) shows the effect is functional, not only attribution. The driver's container cache key has no credential, and the driver signs with the credential on the cached container reference, so whichever client resolved the container first decides what is sent. Go's key-auth guard checks the calling client ([`client.go:174`](../client.go)), so a key client's `ContainerClient.Delete` can go out with another client's Entra token and fail with 403/5300. Fix direction: keep sharing container metadata but sign with the calling client's credential (a driver change); supersede [ADR-0002](adrs/0002-share-runtime-caches-and-credentials.md) and update `TestEmulatorSameAccountClientsShareCachedCredentials` and `TestEmulatorDefaultRuntimeSharesSameAccountCredentials` ([`operation_options_emulator_test.go:120`](../operation_options_emulator_test.go), [`:152`](../operation_options_emulator_test.go)), which assert today's behavior. Until then, one `NewRuntime` per identity is the workaround. |
| Management auth | not restricted by the SDK | `CreateDatabase`, `DatabaseClient.Delete`, `CreateContainer` and `ContainerClient.Delete` reject a client built with `NewClient` (Entra) | Service accepts master key only for these; the SDK fails early ([`client.go:76`](../client.go), [`management.go:87`](../management.go)). Proposed: keep the early runtime error and document it (which methods need a key-auth client, and that Entra clients fail before any request is sent). |

### Behavior reviewers should know

| Behavior | Source |
| --- | --- |
| The endpoint must be an absolute `http` or `https` URL with a host. The driver, not the SDK, rejects `http://` for non-emulator hosts, before any credential is sent. | [`client.go:149`](../client.go) |
| A nil `*ClientOptions` selects defaults. Options are copied at construction, so mutating a slice or pointer afterwards does not change the client. | [`client.go:174`](../client.go) |
| Initialization failure returns a nil client; teardown continues on a background goroutine so a cancelled context is not delayed. | [`client.go:116`](../client.go) |
| `NewKeyCredential` validates the key up front (non-empty, no whitespace, base64 as the driver decodes it). A zero `KeyCredential` is rejected by `NewClientWithKey`. | [`credential.go:34`](../credential.go), [`client.go:109`](../client.go) |
| Token acquisition has a 60-second timeout per request; custom credentials must honor context cancellation. The scope is requested by the driver (the emulator tests see `https://cosmos.azure.com/.default`). | [`token_credential_native.go`](../token_credential_native.go) |
| `Close` takes the client lifetime lock for write: it waits for in-flight operations, later operations return `CodeClientClosed`, repeated calls return the same result. It always returns nil today. | [`client.go:256`](../client.go) |
| `Runtime.Close` releases the owner's reference and blocks new attachments; attached clients keep it alive until they close. A second `Close` is a no-op (covered by `TestRuntimeOwnerClosePreservesAttachedClients`). | [`runtime.go:84`](../runtime.go), [`runtime_native_test.go:62`](../runtime_native_test.go) |
| The default runtime is created on first use, lives for the process, and cannot be closed by callers. | [`runtime.go:43`](../runtime.go) |
| `RuntimeOptions` carries `ApplicationID` (user-agent suffix) and `CPURefreshInterval` (1-60s). | [`runtime.go:14`](../runtime.go) |

### Go guideline lens

Using this repository's [code-review skill](../../../../.github/skills/code-review/SKILL.md) as the checklist.

| Guideline | v2 | Note |
| --- | --- | --- |
| Constructors take `endpoint, cred, options` with no `ctx` | Adds a leading `ctx` | Intentional (eager I/O) and documented, but a deviation. |
| Options embed `azcore.ClientOptions` | Does not | Documented rationale. |
| Pointer receivers; unexported client state; safe for concurrent use | Yes | `Client` documents concurrency safety. |
| `ctx` first on methods that do I/O | Yes | `NewDatabase` has none because it is local. |
| Options pointer last; `nil` equals zero value | Yes for constructors | `NewDatabase` takes none (local). |
| `Close` and accessors may omit options | `Close() error`, `Endpoint()` | Established exceptions in the skill. |

## Database and container operations


### Customer scenario

A set-up script (or an application's start-up path) makes sure the `shop` database and `orders` container exist, reads them back to check the settings, and a test deletes them afterwards. Creating and deleting needs a client built with `NewClientWithKey`; a client built with `NewClient` (Entra) can read but not create or delete.

```go
client, err := azcosmos.NewClientWithKey(ctx, endpoint, key, nil)
// handle err
defer client.Close()

_, err = client.CreateDatabase(ctx, azcosmos.DatabaseProperties{ID: "shop"}, nil)
// handle err; an existing database comes back as *azcosmos.Error with Code == CodeConflict

database, err := client.NewDatabase("shop") // local, no I/O
// handle err

resp, err := database.CreateContainer(ctx, azcosmos.ContainerProperties{
	ID:                     "orders",
	PartitionKeyDefinition: azcosmos.PartitionKeyDefinition{Paths: []string{"/customerId"}},
}, nil)
// handle err; resp.StatusCode is 201 and resp.ContainerProperties.ResourceID is set

container, err := database.NewContainer(ctx, "orders") // resolves metadata, may contact the service
// handle err; a missing container fails here with CodeNotFound
```

### Surface

```go
func (c *Client) CreateDatabase(ctx context.Context, properties DatabaseProperties, options *CreateDatabaseOptions) (DatabaseResponse, error)
func (c *Client) NewDatabase(id string) (*DatabaseClient, error)                                    // local
func (c *Client) NewContainer(ctx context.Context, databaseID, containerID string) (*ContainerClient, error)

func (d *DatabaseClient) ID() string
func (d *DatabaseClient) Read(ctx context.Context, options *ReadDatabaseOptions) (DatabaseResponse, error)
func (d *DatabaseClient) Delete(ctx context.Context, options *DeleteDatabaseOptions) (DatabaseResponse, error)
func (d *DatabaseClient) CreateContainer(ctx context.Context, properties ContainerProperties, options *CreateContainerOptions) (ContainerResponse, error)
func (d *DatabaseClient) NewContainer(ctx context.Context, id string) (*ContainerClient, error)

func (c *ContainerClient) ID() string
func (c *ContainerClient) Read(ctx context.Context, options *ReadContainerOptions) (ContainerResponse, error)
func (c *ContainerClient) Delete(ctx context.Context, options *DeleteContainerOptions) (ContainerResponse, error)
```

Options (every struct holds only `Operation OperationOptions`; [`management.go:27`](../management.go)):

```go
type CreateDatabaseOptions  struct{ Operation OperationOptions } // EnableContentResponseOnWrite is ignored
type ReadDatabaseOptions    struct{ Operation OperationOptions }
type DeleteDatabaseOptions  struct{ Operation OperationOptions }
type CreateContainerOptions struct{ Operation OperationOptions } // EnableContentResponseOnWrite is ignored
type ReadContainerOptions   struct{ Operation OperationOptions }
type DeleteContainerOptions struct{ Operation OperationOptions }
```

Responses ([`response.go:73`](../response.go), [`:82`](../response.go)). Both embed `Response` and hold the properties by value; a delete returns the properties as a zero value because the service sends no body:

```go
type DatabaseResponse  struct { Response; DatabaseProperties  DatabaseProperties }
type ContainerResponse struct { Response; ContainerProperties ContainerProperties }
```

Properties ([`management_properties.go`](../management_properties.go)):

```go
type DatabaseProperties struct {
	ID           string
	ETag         *azcore.ETag
	SelfLink     string
	ResourceID   string
	LastModified time.Time // decoded from _ts (seconds, UTC); zero when absent
}

type ContainerProperties struct {
	ID                     string
	ETag                   *azcore.ETag
	SelfLink               string
	ResourceID             string
	LastModified           time.Time
	DefaultTimeToLive      *int32
	PartitionKeyDefinition PartitionKeyDefinition // required on create, immutable
	IndexingPolicy         *IndexingPolicy        // nil: service default
	UniqueKeyPolicy        *UniqueKeyPolicy       // create only
}

type PartitionKeyDefinition struct {
	Kind    PartitionKeyKind // empty: Hash for one path, MultiHash for more
	Paths   []string
	Version int              // zero: 2
}

type IndexingPolicy struct {
	Automatic        bool
	IndexingMode     IndexingMode // "consistent" or "none"; empty: service default
	IncludedPaths    []IncludedPath
	ExcludedPaths    []ExcludedPath
	CompositeIndexes [][]CompositeIndex
}
```

The database client is [`database_client.go`](../database_client.go) and the container client is [`container_client.go`](../container_client.go). `ContainerClient` has `ID`, `Read` and `Delete` here, plus the item operations covered in [Item operations](#item-operations). It has no accessor for its parent database or its properties.

### What changed from v1

v1 baseline is `main` (`cosmos_database_client.go`, `cosmos_container.go`, `cosmos_*_options.go`, `cosmos_*_properties.go`, `cosmos_*_response.go`, `indexing_policy.go`).

| Area | v1 | v2 | Why / source |
| --- | --- | --- | --- |
| Throughput on create | `CreateDatabaseOptions.ThroughputProperties`, `CreateContainerOptions.ThroughputProperties` | `CreateDatabaseOptions.Throughput` and `CreateContainerOptions.Throughput` (renamed) | See [Throughput and management additions](#throughput-and-management-additions). |
| Properties in responses | `*DatabaseProperties`, `*ContainerProperties` (pointers) | `DatabaseProperties`, `ContainerProperties` (values) | **Decided:** keep values. A successful response never needs a nil check; `Delete` returns the zero value ([`response.go:73`](../response.go)), and `StatusCode` signals that the response has no body. The migration skill already tells v1 callers to remove nil checks. |
| Conditional read and delete | `ReadDatabaseOptions` and `DeleteDatabaseOptions` have `IfMatchEtag` and `IfNoneMatchEtag` | Not present | **Decided:** Go GA bug; restore conditional read and delete before GA. Without `If-Match`, a caller cannot protect a database delete based on the ETag it observed. No issue filed. |
| `PopulateQuotaInfo` | `ReadContainerOptions.PopulateQuotaInfo` requests quota headers; `Response.RawResponse` exposes `x-ms-resource-quota` and `x-ms-resource-usage` | Not present | **Decided:** Go GA bug; restore quota request and response data through typed v2 fields before GA. No issue filed. |
| Container properties | also `AnalyticalStoreTimeToLiveInSeconds`, `ConflictResolutionPolicy`, `VectorEmbeddingPolicy`, `FullTextPolicy` | Policies, `Replace` and `AnalyticalStoreTimeToLiveInSeconds` are present ([`management_properties.go:210-211`](../management_properties.go#L210-L211)) | **Done** ([#28167](https://github.com/Azure/azure-sdk-for-go/pull/28167)): the v1 name is kept. It keeps the unit in the name, lets v1 code compile unchanged for this field, and matches .NET and Java. The wire field stays `analyticalStorageTtl`. |
| Indexing policy | also `SpatialIndexes`, `VectorIndexes`, `FullTextIndexes` | All three present | The new model shapes are not assessed in this table. |
| Per-call settings | Each v1 options struct has its own fields; `DeleteContainerOptions` is empty | Every struct holds `Operation OperationOptions` | Same embedded struct as the item options, so management calls get the shared knobs ([`operation_options.go:19`](../operation_options.go)). Decided: keep it shared and document which fields apply; see the per-field list below. |
| Query and replace | `NewQueryDatabasesPager`, `NewQueryContainersPager`, `ContainerClient.Replace` | All three, with new option and pager types | See [Throughput and management additions](#throughput-and-management-additions). |

### Behavior reviewers should know

| Behavior | Source / test |
| --- | --- |
| Creates always request the response body, so `Operation.EnableContentResponseOnWrite` is ignored on `CreateDatabase` and `CreateContainer`. The create response carries the server-assigned `ResourceID`, `SelfLink`, `ETag` and `LastModified`. | [`management.go:122`](../management.go); emulator test `TestEmulatorDatabaseAndContainerLifecycle` |
| `CreateDatabase` sends only the `id`. `DatabaseProperties` has no other settable field, and its docs say server-assigned fields are ignored on create. | [`management.go:128`](../management.go) |
| Argument checks run in this order: empty ID, then (`CreateContainer`) no partition key paths, then key-auth, then client closed, then cancelled context. The two empty-argument errors are plain `errors.New` values, not `*Error`. | [`management.go:83`](../management.go), [`:231`](../management.go); `TestCreateDatabaseRejectsEmptyID`, `TestCreateContainerRejectsEmptyID`, `TestCreateContainerRejectsMissingPartitionKeyPaths` |
| Key-auth is checked before the context, so an Entra client gets the "use `NewClientWithKey`" error (an `*Error` with `CodeClientError`) even when the context is already cancelled. Reads work with Entra if the identity has the `Microsoft.DocumentDB/databaseAccounts/readMetadata` data action; a read with an already-cancelled context returns an error that matches `context.Canceled`. | [`management.go:72`](../management.go); `TestManagementMutationsRejectTokenCredentialClient`, `TestManagementReadsAllowTokenCredentialClient` |
| `PartitionKeyDefinition` infers the kind from the number of paths (one is `Hash`, two or more is `MultiHash`) and defaults the version to 2. The inference happens in `MarshalJSON`, because the service expects an explicit kind. | [`management_properties.go:73`](../management_properties.go); `TestPartitionKeyDefinitionMarshalInfersKindFromPathCount`; the emulator test asserts `Hash` and version 2 on the create response |
| `IndexingPolicy.Automatic` has no `omitempty`, so an `IndexingPolicy{ExcludedPaths: ...}` sends `"automatic": false`. `IndexingMode` and the path lists are optional. v1 has the same tag. What the service does with `automatic: false` and no mode has not been checked. | [`management_properties.go:132`](../management_properties.go) |
| `UniqueKeyPolicy` can only be set on create. `PartitionKeyDefinition` is immutable. | `ContainerProperties` and `UniqueKeyPolicy` docs; emulator lifecycle test creates a container with a unique key |
| `Delete` on a database also removes its containers; `Delete` on a container also removes its items. Both return `StatusCode` 204 and zero-value properties. | `DatabaseClient.Delete` and `ContainerClient.Delete` docs; emulator lifecycle test |
| A `ContainerClient` holds only its ID and parent. `Read` and `Delete` ask the driver to resolve the container on every call, so a container deleted and recreated out of band is picked up. In the emulator test, a stale client whose container was deleted elsewhere gets `CodeNotFound` from `Delete`, and works again once the container is recreated. | [`operation_native_management.go`](../operation_native_management.go); `TestEmulatorOutOfBandContainerRecreationResolvesFreshIdentity`, `TestEmulatorDatabaseRecreationResolvesReplacementContainers` |
| A response body that cannot be decoded returns `*Error` with `CodeSerializationFailed`; status, RU charge and activity ID are kept and the raw body is copied into `Error.Body`. | [`management.go:158`](../management.go); `TestManagementResponseDecodeFailurePreservesMetadata` |
| `DatabaseClient.NewContainer` checks the empty ID, then a nil `ctx`, then the client lifetime, then the context, then resolves metadata. It never creates a container. | [`database_client.go:25`](../database_client.go) |

### Findings to discuss

These are things the source shows that look inconsistent. Each is either an open question or a decision we have recorded.

- **Nil context panics in the management methods.** The management methods called `ctx.Err()` without a nil check, unlike `DatabaseClient.NewContainer` and item operations. **Decided:** implementation bug, not API shape. Fixed (`validateManagementContext`).
- **Option validation differs between management methods.** Reads validated only `ConsistencyStrategy` and create/delete validated nothing, while item operations run the full `OperationOptions.validate()` ([`operation_options.go:167`](../operation_options.go)). **Decided:** implementation inconsistency. Fixed; every management path now runs the full validation.
- **Which `OperationOptions` fields make sense for management calls?** The struct is shared, so `PatchStrategy`, `HedgingEnabled`, `AvailabilityStrategy` and `SessionCapturingDisabled` are settable on `CreateDatabaseOptions` and friends. The driver runs management calls on its metadata pipeline and silently disregards settings that don't apply, including ones inherited from client or runtime defaults. Per field:
  - **All management calls:** `EndToEndTimeout`, `MaxFailoverRetryCount`, `EndpointUnavailabilityTTL`, `ExcludedRegions`, `CustomHeaders` (SDK headers win) and `ThrottlingRetry` (metadata defaults when unset). `MaxSessionRetryCount` effectively applies to container calls only.
  - **Some calls:** `ConsistencyStrategy` on reads and queries only (writes use the account default). `ThroughputControl` on container read, replace and delete only. `SessionCapturingDisabled` on container calls only. `HedgingEnabled` and `AvailabilityStrategy` on `ContainerClient.Read` only.
  - **Ignored:** `EnableContentResponseOnWrite` (Go forces content on for creates; [`management.go:37`](../management.go)), `PatchStrategy` and `BinaryEncoding`.

  **Decided:** keep the shared struct and document on each management options type which fields apply. A narrower `ManagementOperationOptions` would only remove fields from the call's own options; inherited client and runtime defaults would still reach the driver and still be dropped. Validating per-call fields has the same limit. For v1 migrators, nothing breaks: v1 management options had no per-call knobs, and a zero `Operation` behaves like v1. Migration note: v1 sent client-level `PriorityLevel` and `ThroughputBucket` on every request, management included (v1 `cosmos_headers_policy.go:65`). In v2 they reach only container read, replace and delete, and the service-side effect on other metadata requests has not been checked.
- **Argument errors are not `*Error`.** The empty-ID and missing-partition-key errors are plain `errors.New` values, and a context cancelled before submission returns the raw context error. This matches the item operations, so it is a shared rule rather than a management one. **Decided:** keep plain errors for argument mistakes, with no exported sentinel. This matches v1 (`errors.New("id is required")` in `cosmos_database.go:42` on `main`), where `*azcore.ResponseError` is only for HTTP responses. `*Error` covers failures from the driver or service and client-state checks such as the key-auth guard and `CodeClientClosed`. `errors.Is(err, context.Canceled)` works both before submission (raw context error) and in flight (`CodeOperationCancelled` unwraps to it). Follow-up: the `Error` docs say it reports "failures produced locally by the client" ([`errors.go:104`](../errors.go)); they should say argument validation errors are plain errors.
- **`IndexingPolicy.Automatic` zero value.** A policy that sets only excluded paths turns automatic indexing off. **Decided:** tracked as a Go GA bug, because the field type cannot change after GA without a breaking change. The fix (for example `*bool` with nil meaning the service default, or documenting the zero value) is for that bug to settle. No issue has been filed yet.
- **Delete placement.** Delete lives on the resource client (`DatabaseClient.Delete`, `ContainerClient.Delete`), not on the parent. **Decided:** keep `ContainerClient.Delete`, matching v1. In v2, obtaining that client with `DatabaseClient.NewContainer` resolves metadata and may contact the service on a cache miss; this is a consequence of the separate constructor-I/O choice, not a reason to move deletion to the parent.
- **Gaps with no replacement.** See [APIs not in this preview](#apis-not-in-this-preview); conditional read/delete and `PopulateQuotaInfo` are GA bugs in the table above.

### Go guideline lens

| Guideline | v2 | Note |
| --- | --- | --- |
| `ctx` first on methods that do I/O | Yes | `NewDatabase` has none because it is local. |
| Options pointer last; `nil` equals the zero value | Yes | Every method documents that `options` may be nil. |
| Options struct per operation | Yes | Six structs, each with one field. They leave room to add fields later without a signature change. |
| Pointer receivers; unexported state | Yes | `DatabaseClient` and `ContainerClient` keep their fields unexported and expose `ID()` as the only accessor. |
| Response types embed a common `Response` | Yes | Properties are values rather than pointers. |
| Acronyms uppercase | Yes | `ID`, `ResourceID`; `ETag` follows the azcore spelling. |
| Enum-like types | Yes | `PartitionKeyKind`, `IndexingMode` and `CompositeIndexOrder` are string types with exported constants. |
| Doc comment on every exported symbol | Mostly | The `Path` fields of `IncludedPath` and `ExcludedPath`, the `CompositeIndex` fields, and the two `CompositeIndexOrder` constants have none ([`management_properties.go:103-125`](../management_properties.go)). Confirm against the repository lint rules. |
| Invalid input fails the same way in every method | Yes | See the nil-context and option-validation findings above. |

### Tests the draft relies on

Unit: [`management_test.go`](../management_test.go), [`operation_native_management_test.go`](../operation_native_management_test.go). Emulator: [`management_emulator_test.go`](../management_emulator_test.go), [`e2e/management_test.go`](../e2e/management_test.go). The emulator lifecycle test covers create, read, delete and recreate of a database and a container with a unique key, and checks `CodeNotFound` once the database is gone.

### Throughput and management additions

> The new `ContainerProperties` and `IndexingPolicy` field shapes remain to be reviewed.

#### Customer scenario

An operator creates a `shop` database and an `orders` container with dedicated manual throughput, reads the throughput back, raises it, and waits for the change to finish. The same code is used for a database with shared throughput, through `DatabaseClient`.

```go
ru := uint64(400)
_, err = database.CreateContainer(ctx, props, &azcosmos.CreateContainerOptions{
	Throughput: &azcosmos.ThroughputProperties{ManualThroughput: &ru},
})
// handle err

container, err := database.NewContainer(ctx, props.ID)
// handle err

current, err := container.ReadThroughput(ctx, nil)
// handle err; current.ThroughputProperties == nil means this container has no dedicated offer

next := uint64(1000)
poller, err := container.BeginReplaceThroughput(ctx,
	azcosmos.ThroughputProperties{ManualThroughput: &next},
	&azcosmos.BeginReplaceThroughputOptions{IfMatchETag: &current.ETag})
// handle err

final, err := poller.PollUntilDone(ctx, nil) // default interval is five seconds
// handle err; final.ThroughputProperties is the new offer
```

#### Surface

```go
type CreateDatabaseOptions  struct { Operation OperationOptions; Throughput *ThroughputProperties }
type CreateContainerOptions struct { Operation OperationOptions; Throughput *ThroughputProperties }

type ThroughputProperties struct {
	ManualThroughput *uint64            // nil selects autoscale
	Autoscale        *AutoscaleSettings // nil selects manual
}
type AutoscaleSettings struct {
	MaxThroughput    uint64
	IncrementPercent *uint32 // nil: no auto-upgrade policy
}

const SubStatusClientNoThroughputOfferForResource = 20301

func (d *DatabaseClient) ReadThroughput(ctx context.Context, options *ReadThroughputOptions) (ThroughputResponse, error)
func (c *ContainerClient) ReadThroughput(ctx context.Context, options *ReadThroughputOptions) (ThroughputResponse, error)
func (d *DatabaseClient) BeginReplaceThroughput(ctx context.Context, properties ThroughputProperties, options *BeginReplaceThroughputOptions) (*ThroughputPoller, error)
func (c *ContainerClient) BeginReplaceThroughput(ctx context.Context, properties ThroughputProperties, options *BeginReplaceThroughputOptions) (*ThroughputPoller, error)

type ReadThroughputOptions struct{ Operation OperationOptions }
type BeginReplaceThroughputOptions struct { Operation OperationOptions; IfMatchETag *azcore.ETag }
type ThroughputResponse struct {
	Response
	ThroughputProperties *ThroughputProperties // nil: this resource has no offer
	ETag                 azcore.ETag
	SessionToken         SessionToken
}

func (p *ThroughputPoller) Done() bool
func (p *ThroughputPoller) Poll(ctx context.Context) (ThroughputResponse, error)
func (p *ThroughputPoller) Result() (ThroughputResponse, error)
func (p *ThroughputPoller) PollUntilDone(ctx context.Context, options *PollUntilDoneOptions) (ThroughputResponse, error) // options.Frequency

// Also in the same PR
func (c *ContainerClient) Replace(ctx context.Context, properties ContainerProperties, options *ReplaceContainerOptions) (ContainerResponse, error)
func (c *Client) NewQueryDatabasesPager(query Query, options *ManagementQueryOptions) *ManagementPager[DatabaseProperties]
func (d *DatabaseClient) NewQueryContainersPager(query Query, options *ManagementQueryOptions) *ManagementPager[ContainerProperties]
```

Sources: [`management_throughput.go:20-84`](../management_throughput.go#L20-L84) (types and validation), [`management_throughput.go:158-168`](../management_throughput.go#L158-L168) (reads), [`management_throughput.go:256-269`](../management_throughput.go#L256-L269) (replace), [`management_throughput.go:371-489`](../management_throughput.go#L371-L489) (poller); [`errors.go:102-105`](../errors.go#L102-L105) (sub-status constant); [`management.go:40`](../management.go#L40), [`management.go:64`](../management.go#L64) (create options), [`management.go:357-367`](../management.go#L357-L367) (container replace); [`management_pager.go:15-47`](../management_pager.go#L15-L47) (pagers).

#### What changed from v1 (throughput)

v1 baseline is `main` (`throughput_properties.go`, `throughput_request_options.go`, `throughput_response.go`, `cosmos_offers.go`, `cosmos_container.go`, `cosmos_database.go`).

| Area | v1 | v2 | Why / source |
| --- | --- | --- | --- |
| Create-time field | `Create*Options.ThroughputProperties` | `Create*Options.Throughput` | Renamed. A caller that sets throughput on create must change the field name. |
| Shape of `ThroughputProperties` | Opaque struct built with `NewManualThroughputProperties(int32)`, `NewAutoscaleThroughputProperties(int32)`, `NewAutoscaleThroughputPropertiesWithIncrement(int32, int32)` and read with `ManualThroughput()`, `AutoscaleMaxThroughput()`, `AutoscaleIncrement()` | Plain struct with exported pointer fields `ManualThroughput` and `Autoscale`; `AutoscaleSettings{MaxThroughput, IncrementPercent *uint32}` | The top-level fields carry the same JSON names as v1's private `offer` type (`offerThroughput`, `offerAutopilotSettings`). `AutoscaleSettings` has custom JSON that maps `IncrementPercent` to the service's nested `autoUpgradePolicy.throughputPolicy` (`management_throughput.go:52-74`). "Exactly one of the two" is now a runtime rule (`:76-84`), not a compile-time one. |
| Number types | `int32` | `uint64` (manual and autoscale maximum), `uint32` (increment percent) | Negative values cannot be expressed; callers holding `int32` need a conversion. v2 already uses `uint32` for `ThroughputBucket` ([`operation_options.go:76`](../operation_options.go)). Zero is rejected client-side ("throughput must be positive"). |
| ETag and last-modified | `ThroughputProperties.ETag *azcore.ETag` and `.LastModified time.Time` | `ThroughputResponse.ETag azcore.ETag` (a value); `LastModified` is not exposed | The ETag moves from the properties to the response, and the type changes from pointer to value. |
| Pending and minimum | `ThroughputResponse.IsReplacePending` and `.MinThroughput *int32` | Not present | Pending is visible only through the poller. There is no replacement for the minimum allowed throughput. A grep finds no `MinThroughput`. |
| Resource without an offer | `ReadThroughput` returns an error with status 404 | `ReadThroughput` succeeds with `ThroughputProperties == nil`; `BeginReplaceThroughput` returns `*Error{Code: CodeClientError, StatusCode: 404, SubStatus: SubStatusClientNoThroughputOfferForResource}` | Behavior change for read callers that treated the 404 as "this container uses shared throughput"; replace still reports 404, now with a named sub-status. v1: `cosmos_offers.go:55-58` (`ReadThroughputIfExists`). v2: `management_throughput.go:170-196`, `:311-313`; `errors.go:102-105`. |
| Replace | `ReplaceThroughput` is synchronous and returns `ThroughputResponse` | `BeginReplaceThroughput` returns a custom `*ThroughputPoller`; the caller polls to a terminal state | Submission is not completion: pending is HTTP 202 or `x-ms-offer-replace-pending` (`operation_native_management.go:121`, `:197-207`). |
| Options | One `ThroughputOptions{IfMatchEtag, IfNoneMatchEtag}` for read and replace | `ReadThroughputOptions{Operation}`; `BeginReplaceThroughputOptions{Operation, IfMatchETag}` | `IfNoneMatchEtag` is gone; the field is respelled `IfMatchETag`. `IfMatchETag` applies to the replace request only, not to the lookup or the polls. |
| Auth | No client-side credential check in `cosmos_offers.go` (the request is sent and the service decides) | All offer operations, reads included, fail before sending on a client built with `NewClient` (Entra) | `management.go:84` (`errKeyCredentialRequired`); checked at `management_throughput.go:178-180` and `:291-293`. Builds on the Entra finding in [Client setup](#client-setup-and-navigation). |
| Create-time headers | Typed field only | Typed native throughput options on every build (native driver `0.4.0`). Inherited custom headers are kept; an inherited throughput header for the same mode is overridden, and one for the opposite mode is rejected before sending | `management_throughput_native.go:18-38`. A request whose own `CustomHeaders` names either header fails with a plain error (`management_throughput.go:94-98`). |

#### Other management additions

| Addition | v1 | v2 | Note |
| --- | --- | --- | --- |
| Container replace | `ContainerClient.Replace(ctx, properties, *ReplaceContainerOptions)` with an empty options struct | Same method name; options gain `Operation` and `IfMatchETag *azcore.ETag` | Requires key auth (`management.go:389`). The caller must read the properties first and send them back whole to keep immutable settings and settings the SDK does not model. |
| Database and container query pagers | `NewQueryDatabasesPager(query string, ...)` and `NewQueryContainersPager(query string, ...)`, both `*runtime.Pager[...]` | Same names; take a `Query` value and `*ManagementQueryOptions{Operation, PageSizeHint int32, ContinuationToken string}`; return `*ManagementPager[T]` with `More`, `NextPage`, `ContinuationToken`, `Close` | The `for pager.More() { pager.NextPage(ctx) }` loop is unchanged, but the page type is `ManagementQueryResponse[T]` (`Items []T`, `SessionToken`) and `Close` is needed when stopping early. Same custom-pager shape as `QueryItemsPager` (see [Queries](#queries-readmany-and-change-feed)). |
| Response metadata | v1 `ContainerResponse` and `DatabaseResponse` carried `Response.ETag` | `DatabaseResponse` and `ContainerResponse` gain `ETag azcore.ETag` and `SessionToken` | The ETag is on these two responses, not on the shared `Response`. |
| Argument and context checks | n/a | Every management path calls `validateManagementContext` | Fixes the nil-context and option-validation findings above. |

#### Behavior reviewers should know

| Behavior | Source / test |
| --- | --- |
| `ReadThroughput` reads the parent resource for its `_rid`, then queries `SELECT * FROM c WHERE c.offerResourceId = @rid`. The response charge is the sum over every call and page. A container read never falls back to its database's shared offer. | `management_throughput.go:170-255`; `management_wire_native_test.go:360` |
| Check order on a read: context and options, then key auth, then client lifetime, then cancelled context. | `management_throughput.go:170-196` |
| `BeginReplaceThroughput` validates the properties, reads the offer, then replaces it with the content response forced on. Replacing a container that has no dedicated offer returns 404 with `SubStatusClientNoThroughputOfferForResource` rather than targeting the database offer. | `management_throughput.go:271-355`, `:311-313`; `management_wire_native_test.go:368-371` |
| The poller keeps no native handles. `Poll` re-reads the same offer by ID and adds its charge to the response. A cancelled or expired context, and a transient failure (500, 502, 504, throttled, service unavailable, transport failure, request timeout, client operation timeout), leave it resumable; any other error ends it and is cached. `Result()` returns a plain "pending" error until done. Stopping polling does not cancel the service-side change. `PollUntilDone` defaults to five seconds; a negative interval is an error. | `management_throughput.go:371-489`; `TestThroughputPollerResumesAfterTransientReadFailure`, `TestThroughputPollerDoesNotResumeOtherServiceErrors`, `TestThroughputPollerTerminalFailureAndCancellation` |
| With native driver `0.4.0`, a create with typed throughput keeps custom headers inherited from the runtime and client. A nil map inherits; an empty, non-nil map clears inheritance. An inherited throughput header for the same mode is overridden by the typed value; one selecting the opposite mode fails before submission with a `*Error` whose `FromWire` is false. | `TestManagementNativeThroughputHeaderInheritance` (`management_wire_native_test.go:408`); `TestManagementNativeThroughputRejectsInheritedOppositeMode` (`management_throughput_native_test.go:58`); [`README.md`](../README.md) lines 453-458 |
| Emulator tests cover lifecycle, replace, pagination, missing offers and dedicated-container manual throughput. The emulator does not provision shared database throughput. Native HTTP tests cover database throughput, shared-container missing offers, autoscale headers, pending polling, errors and RU accounting. **Not validated:** real autoscale and live completion, because the Entra-only live fixtures cannot authorize offers. | [`README.md`](../README.md); `TestEmulatorManagementPaginationReplaceAndThroughput`, `TestManagementCreateThroughputHeadersAndOwnership` |

#### Decisions

- **Autoscale increment.** Flattened to `AutoscaleSettings{MaxThroughput, IncrementPercent *uint32}`; nil sends no `autoUpgradePolicy`, a pointer to 0 sends an explicit 0 percent policy. Wire JSON unchanged (`management_throughput.go:33-74`). **Decided.**
- **Missing offer on replace.** Returns `*Error{Code: CodeClientError, StatusCode: 404, SubStatus: SubStatusClientNoThroughputOfferForResource (20301)}`, `FromWire` false, matching the driver's `CLIENT_NO_THROUGHPUT_OFFER_FOR_RESOURCE`. **Decided.**
- **Missing offer on read.** `ThroughputProperties == nil` with no error means "no dedicated offer". The v1 404 becomes a success; the migration guide must tell callers to swap the 404 check for a nil check. **Decided.**
- **Offer operations need account keys, reads included.** The service grants no RBAC data action for offers ([data plane security reference](https://learn.microsoft.com/azure/cosmos-db/reference-data-plane-security)), so the client fails early and each method documents it. Revisit if the service adds one. **Decided.**
- **Create-time throughput** is typed on every build with native `0.4.0` (`management_throughput_native.go:18-38`). **Decided.**
- **Argument errors** in the throughput paths stay plain `errors.New`, per the shared rule. **Decided.**
- **`ManagementPager[T]`** stays custom, per the [pager decision](#queries-readmany-and-change-feed). **Decided.**
- **Shared `ManagementQueryOptions`, `ManagementPager[T]`, `ManagementQueryResponse[T]`** for database and container queries: kept as a deliberate exception to the per-operation options rule. Docs should say these are data-plane queries, since "Management" usually means ARM. `PageSizeHint` and `ContinuationToken` stay flat. **Decided.**

## Item operations

Customer scenario: an app stores orders in the `orders` container, partitioned by customer.

```go
func (c *ContainerClient) CreateItem[T any](ctx context.Context, partitionKey PartitionKey, id string, item T, options *CreateItemOptions) (ItemResponse, error)
func (c *ContainerClient) ReadItem(ctx context.Context, partitionKey PartitionKey, itemID string, options *ReadItemOptions) (ItemResponse, error)
func (c *ContainerClient) ReplaceItem[T any](ctx context.Context, partitionKey PartitionKey, id string, item T, options *ReplaceItemOptions) (ItemResponse, error)
func (c *ContainerClient) UpsertItem[T any](ctx context.Context, partitionKey PartitionKey, id string, item T, options *UpsertItemOptions) (ItemResponse, error)
func (c *ContainerClient) DeleteItem(ctx context.Context, partitionKey PartitionKey, id string, options *DeleteItemOptions) (ItemResponse, error)
func (c *ContainerClient) PatchItem(ctx context.Context, partitionKey PartitionKey, id string, operations PatchOperations, options *PatchItemOptions) (ItemResponse, error)
func (r ItemResponse) IntoModel[T any]() (T, error)
```

([`container_client_item.go:133-328`](../container_client_item.go).)

| Observation | Source |
| --- | --- |
| `id` is passed separately from the item and is never compared with the body; same for partition key. | `CreateItem` / `ReplaceItem` docs |
| v1 took a pre-encoded `[]byte`; v2 takes a model `T` and encodes it with `encoding/json`. Callers with pre-encoded JSON pass `json.RawMessage`. | `CreateItem` docs |
| `ItemResponse.Value` is text JSON (nil when no content response); `IntoModel[T]` decodes locally. Binary-to-text conversion may reorder properties or change number formatting. | `ItemResponse` docs |
| `PartitionKey` is an immutable value. Hierarchical keys use `Append*`; null and undefined are distinct (`NewPartitionKeyNull`, `NewPartitionKeyUndefined`). | [`partition_key.go:50-77`](../partition_key.go) |
| `PatchItem`, `PatchOperations` and the PATCH options are labeled provisional; client-side patch can add `_azsdkPatchTracking` to the item. | [`README.md`](../README.md#patching-items) |

**Open questions**

- **Explicit `id`. Decided: keep it separate and document caller responsibility.** The driver requires an item reference, and keeping a separate argument avoids imposing a model interface or extracting the ID from serialized JSON. The SDK does not compare the argument with the model's `id`; callers must keep them in sync, since mismatches have undefined service behavior (`container_client_item.go:164-175`). The same mismatch risk applies to the explicit partition key.
- **Delete response. Decided: keep `ItemResponse`.** Delete has no item body, so `Value` is nil; the shared type still carries useful operation metadata such as status, ETag, session token, request charge, and diagnostics (`container_client_item.go:306-314`, `response.go:36-57`).
- **Patch in the first beta. Decided: keep `PatchItem` as provisional.** v1 has shipped `PatchItem` since 0.3.3, so removing it would regress migrating customers. v2 exposes `Strategy`, `MaxAttempts`, `TrackingID`, `TrackingCapacity` and `TrackingRetention` (`container_client_item.go:86-117`), matching Rust's `unstable_patch` options. Follow-ups:
  - *Docs.* `patch_operations.go:37-38` and the README's patching section still say a stable tracking ID "is not exposed yet"; `PatchItemOptions.TrackingID` contradicts that.
  - *Parity gap.* v1 `PatchOperations.SetCondition` and Rust `PatchInstructions::with_filter_predicate` have no v2 equivalent. Go builds the PATCH body (`patch_operations.go:150-154`), so the condition may not need a driver ABI change; not yet verified.

## Queries, ReadMany and change feed

```go
func NewQuery(text string) Query
func (q Query) WithParameter(name string, value any) (Query, error)
func NewFeedScopeForFullContainer() FeedScope
func NewFeedScopeForPartitionKey(partitionKey PartitionKey) FeedScope

func (c *ContainerClient) NewQueryItemsPager[T any](query Query, scope FeedScope, options *QueryOptions) *QueryItemsPager[T]
func (p *QueryItemsPager[T]) NextPage(ctx context.Context) (QueryItemsResponse[T], error)
func (p *QueryItemsPager[T]) More() bool
func (p *QueryItemsPager[T]) ContinuationToken(ctx context.Context) (string, error)
func (p *QueryItemsPager[T]) Close() error

func (c *ContainerClient) NewReadManyItemsPager[T any](selection ReadManySelection, options *ReadManyOptions) *ReadManyItemsPager[T]
func (c *ContainerClient) NewChangeFeedPager(scope FeedScope, startFrom ChangeFeedStartFrom, options *ChangeFeedOptions) *ChangeFeedPager
```

([`container_client_query.go:20`](../container_client_query.go), [`read_many.go:174`](../read_many.go),
[`container_client_change_feed.go:17`](../container_client_change_feed.go).)

| Observation | Source |
| --- | --- |
| Pagers are not `azcore/runtime.Pager`; `Close` is required when stopping early. Iteration and checkpoint calls must not be concurrent. | `QueryItemsPager` docs |
| An empty page or empty continuation token does not signal exhaustion; use `More`. | `QueryItemsPager` docs |
| Scope can be the full container, one logical partition, or a hierarchical-key prefix. | `FeedScope` docs |
| ReadMany decodes items to `T` and has no checkpoint: restart with a new pager and the same selection. Missing items are omitted, order is not guaranteed, and an explicitly empty selection reads nothing. | [`read_many.go`](../read_many.go) |
| Change feed returns raw JSON (`[][]byte`). `DecodeChangeFeedItem[T]` decodes change envelopes; a plain document can be decoded directly. An empty or HTTP 304 page means poll again; it can still be checkpointed. `LatestVersion` supports beginning, now or a point in time; `AllVersionsAndDeletes` starts from now or resumes within retention. | [Reading the change feed](../README.md#reading-the-change-feed) |

**Open questions**

- **Pager shape. Decided: keep custom pagers.** All four types (`QueryItemsPager[T]`, `ReadManyItemsPager[T]`, `ChangeFeedPager` and `ManagementPager[T]`) stay custom, as a deliberate exception to the `*runtime.Pager[T]` guideline. Two reasons: `runtime.Pager` has no `Close`, so a caller who stops early would hold the native cursor until `Client.Close`; and checkpoints are on demand, because for item queries `ContinuationToken(ctx)` is a native call ([`cursor_native.go:156`](../cursor_native.go)) that v1 could read from a header on every page. Generic `Items []T` is not a reason, since `runtime.Pager[QueryItemsResponse[T]]` could carry it. Migration cost: code that stores or passes `*runtime.Pager[...]` (helpers, mocks) must change type.
- **Query checkpoints. Decided: named `Code` at GA (tracked by [#28209](https://github.com/Azure/azure-sdk-for-go/issues/28209)).** For example, a worker reading a buffered query can keep consuming pages even when it cannot save a token for restart. `ContinuationToken(ctx)` already returns an `*Error` in this case. The pager recognizes a driver-generated (not wire) status 400 with substatus 20124 or 20117 and keeps the cursor open; a service 400 alone is not that signal ([implementation](../container_client_query.go), [pager tests](../query_test.go)). Today this surfaces as `CodeClientError`, the same code as checkpoint failures that close the pager. Before GA, give this case a named `azcosmos.Code` on the existing `*Error`; it changes the code beta callers see, so it needs a CHANGELOG Breaking Changes entry. Migration concern: v1 read the token from a response field that never failed, so a migrated loop that treats any `ContinuationToken` error as fatal aborts queries that ran in v1.
- **Item conversion.** `QueryItemsPager[T]` converts each item to `T`; change feed returns raw bytes. Should the two be symmetric?
- **Prefix change feed.** The README notes hierarchical-prefix change-feed reads are unverified against the live service. Should they be public in the first beta?

## Transactional batch

```go
func NewTransactionalBatch(partitionKey PartitionKey) TransactionalBatch
func (c *ContainerClient) NewTransactionalBatch(partitionKey PartitionKey) TransactionalBatch
func (c *ContainerClient) ExecuteTransactionalBatch(ctx context.Context, batch TransactionalBatch, options *TransactionalBatchOptions) (TransactionalBatchResponse, error)

func (b *TransactionalBatch) CreateItem[T any](item T, options *TransactionalBatchCreateItemOptions) error
func (b *TransactionalBatch) ReadItem(itemID string, options *TransactionalBatchReadItemOptions) error
func (b *TransactionalBatch) ReplaceItem[T any](itemID string, item T, options *TransactionalBatchReplaceItemOptions) error
func (b *TransactionalBatch) UpsertItem[T any](item T, options *TransactionalBatchUpsertItemOptions) error
func (b *TransactionalBatch) DeleteItem(itemID string, options *TransactionalBatchDeleteItemOptions) error
```

| Observation | Source |
| --- | --- |
| One complete logical partition key; prefix and cross-partition batches are not supported; transactional PATCH is not supported. | `TransactionalBatch` docs |
| `TransactionalBatchResponse.OperationResults` has one result per operation. The docs say neither the outer status nor per-operation statuses alone are a commit verdict, and v1's `Success` is gone. | `TransactionalBatchResponse` docs |
| On native `0.4.0`, an outer 207 is not a rollback verdict: a create plus a conditional read that returns 304 gives 207 with results [201, 304], and the write commits. A real failure gives 207 with [424, 404] and nothing commits; an all-success batch gives 200. | Verified against the Rust emulator (via the Go driver) and the Windows emulator (raw REST) |
| Several option docs cite live checks against native driver `v0.2.0`. On `0.4.0` with the Rust emulator, conditional reads are no longer inverted; the Windows emulator via raw REST still inverts them. | batch option docs, [`transactional_batch.go:53-79`](../transactional_batch.go) |

**Decided**

- **Commit signal.** Restore `TransactionalBatchResponse.Success`, true when every operation result is 2xx or 304 (not `StatusCode != 207`, which misreports [201, 304]). The godoc keeps v1's "first non-424 result is the cause" recipe.

**Open questions**

- **Option shapes.** Batch options (`IfMatchETag *azcore.ETag`) differ from item `Precondition`. Deferred past the first preview with the shared [Preconditions](#rules-shared-across-apis) row.
- **Stale driver notes.** Update the `v0.2.0` notes for `0.4.0`, and confirm the Windows-emulator inversion against the real service.
- **Batch PATCH.** v1 batch had `PatchItem`; v2 omits it.

## APIs not in this preview

Checked by searching the exported (non-test) Go sources for the names below.
"Present in v1" is taken from the v1 exported symbols on `main`.

| Capability | Present in v1 | In v2 preview | Notes |
| --- | --- | --- | --- |
| Connection-string constructor | `NewClientFromConnectionString` | No | Callers parse it and call `NewClientWithKey` (see Client setup). |
| Feed ranges | `ReadFeedRanges` | Partly ([#28170](https://github.com/Azure/azure-sdk-for-go/pull/28170)): `GetFeedRanges`, `GetFeedRangeForPartitionKey`, `ParseFeedRange` | Not yet reviewed. Range-scoped query and change-feed reads are not available yet ([README](../README.md#feed-ranges)); [#28171](https://github.com/Azure/azure-sdk-for-go/pull/28171) is open. |
| Create-if-not-exists | n/a | No | |
| Session-token merge / latest-token helpers | n/a | No | Only pass-through via options and responses |
| Conflicts, stored procedures, triggers, UDFs, users, permissions | n/a | No | No matching symbols |
| WebAssembly | Yes | No | README: v1 WASM support does not carry over |

> **Open question.** Which of these must land before a first beta review is meaningful, and
> which can be explicitly deferred? The feed-range APIs from #28170 are the largest new surface
> that is not yet reviewed; throughput, query pagers and container replace are assessed in
> [Throughput and management additions](#throughput-and-management-additions).

## Review progress

| Section | State |
| --- | --- |
| Summary for reviewers | Draft |
| Rules shared across APIs | In review: options resolution, timeouts, paging, responses, session tokens and errors decided; preconditions deferred past the first preview; diagnostics parked; availability: hedging decided, per-request TTL kept for preview with GA follow-up; custom headers/priority decided, bucket-zero contract open |
| Client setup and navigation | Decided (pass 1). Credential sharing is a GA blocker |
| Database and container operations | Decided (pass 1 complete), including throughput, query pagers and container replace. Remaining work is tracked GA bugs (conditional read/delete, quota info, `IndexingPolicy.Automatic`), none filed yet |
| Item operations | Decided (pass 1 complete): explicit `id`, delete response, and provisional PATCH. Follow-ups: stale tracking-ID docs and the filter-predicate (`SetCondition`) parity gap |
| Queries, ReadMany and change feed | In review: custom pager shape decided; checkpoint `Code` deferred to GA (#28209); item conversion and prefix change-feed support open |
| Transactional batch | In review: commit signal decided; option shapes, stale driver notes and batch PATCH open |
| APIs not in this preview | Draft (absence checked by symbol search); feed-range APIs from #28170 not yet reviewed |
| Go guideline conformance (naming, options, pagers, errors) | Partial: lens tables in Client setup and Database and container operations; other sections not started |
