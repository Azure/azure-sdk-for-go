---
name: migrate-v1-to-v2
description: Migrates Go code from the Azure Cosmos DB Go SDK v1 (github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos) to the v2 preview (github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/v2, 2.0.0-beta.1). Covers the platform and cgo gate, go.mod and import changes, client construction and options, databases and containers, generic item operations, partition keys, preconditions, queries, ReadMany, change feed, transactional batch, errors and responses. Flags the v1 features that have no v2 equivalent in this preview, and marks where the user must decide, check the docs, or contact the Cosmos SDK team. Use when asked to migrate azcosmos v1 to v2, upgrade or move to the Cosmos DB Go SDK v2, adopt the sdk/data/azcosmos/v2 import path, or fix build errors after switching to it.
---

<!--
Copyright (c) Microsoft Corporation. All rights reserved.
Licensed under the MIT License.
-->
<!-- cSpell:ignore azcosmos azcore GOMODCACHE GOARCH glibc musl Entra westus RUs azsdk -->

# Migrate azcosmos v1 to v2

Move a Go application from `github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos` (v1) to
`github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/v2` (`2.0.0-beta.1`, preview). v2 runs every
operation through a native Cosmos DB driver linked with cgo, so most signatures change. The package
name is still `azcosmos`.

## Call-outs

When you reach a call-out, stop and act on it. Don't guess past it.

- **Decision**: the user must choose. Give the options in a line or two, ask, and wait.
- **Check docs**: read the README and CHANGELOG of the v2 version in the user's `go.mod`
  (`$(go env GOMODCACHE)/github.com/!azure/azure-sdk-for-go/sdk/data/azcosmos/v2@<version>/`)
  before you change code. This preview can change between versions.
- **Reach out**: tell the user to contact the Cosmos SDK team as the module README's "Provide
  Feedback" section describes: [open an issue](https://github.com/Azure/azure-sdk-for-go/issues) and
  assign the `Cosmos` label. Suggest they include the v1 code involved, with secrets removed.

## Workflow

```mermaid
flowchart TD
    A[1. Inventory v1 usage] --> B{2. Every build and deploy target supported?}
    B -- No --> S[Stop: Decision]
    B -- Yes --> C{Uses a feature not in this preview?}
    C -- Yes --> R[Stop: tell the user, Reach out]
    C -- No --> D[3. Update go.mod and imports]
    D --> E[4. Migrate area by area]
    E --> F[5. go mod tidy, build, vet, test]
```

### 1. Inventory v1 usage

From the repository root, find the files that import v1 and the v1 features that need special handling:

```sh
git grep -n '"github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos"' -- '*.go'
git grep -nE 'NewClientFromConnectionString|ThroughputProperties|ReadThroughput|ReplaceThroughput|NewQueryDatabasesPager|NewQueryContainersPager|FeedRange|PopulateQuotaInfo|PreTriggers|PostTriggers|IndexingDirective|DedicatedGateway|SetCondition|ConflictResolutionPolicy|VectorEmbeddingPolicy|FullTextPolicy|AnalyticalStore|SpatialIndexes|VectorIndexes|FullTextIndexes|EnableScanInQuery|QueryEngine|MaxConcurrency|ResponseError|RawResponse|SetEvents' -- '*.go'
```

Also look for calls to `ContainerClient.Replace` and `TransactionalBatch.PatchItem`. Check each hit
against the v2 mapping and [Not in this preview](#not-in-this-preview) before you edit anything.

### 2. Check the platform gate

v2 needs Go 1.27 or later and cgo. Run `go version` and `go env CGO_ENABLED GOOS GOARCH`. Ask where the
app is built and deployed, and check Dockerfile base images and CI runners too.

| Target | Result with v2 |
| --- | --- |
| glibc `linux/amd64` or `darwin/arm64`, `CGO_ENABLED=1`, C compiler on `PATH` | Supported |
| musl (Alpine) `linux/amd64` with cgo | Build fails: "the linux/amd64 driver requires glibc" |
| Windows, `darwin/amd64`, `linux/arm64`, WebAssembly, or any `CGO_ENABLED=0` build | Compiles, but `NewClient` fails: "this build cannot reach the Cosmos driver" |

**Decision**: if any build or deploy target isn't supported, stop. Ask whether to move that target
(for example to a glibc image with cgo) or stay on v1. Tests need a supported host too. The emulator
hasn't been validated with the v2 preview, so test against a live account (**Check docs**).

### 3. Update the module

Run `go get github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/v2@<version-or-commit-sha>`. Use a
version the CHANGELOG lists; if none is published, the README says to pin a commit of the
`feature/azcosmos/v2-next` branch. Make sure `go.mod` declares `go 1.27.0` or later. Change each import
to `.../sdk/data/azcosmos/v2`; qualified identifiers like `azcosmos.Client` stay.

### 4. Migrate area by area

Fix compile errors in this order. Read [references/api-mapping.md](references/api-mapping.md) when
you meet a v1 symbol this file doesn't cover, when you need the longer snippets (owned runtime,
ReadMany, change feed, batch), and before you tell the user something has no equivalent.

#### Client and options

- `NewClient(ctx, endpoint, cred, opts)` and `NewClientWithKey(ctx, endpoint, cred, opts)` connect
  eagerly and return a nil client on failure. Create clients once at start-up with a deadline.
- `Close()` returns an error. It waits for submitted work; later calls fail with `CodeClientClosed`.
- `ClientOptions` doesn't embed `azcore.ClientOptions`. Map the v1 fields:
  - `EnableContentResponseOnWrite`, `PriorityLevel` and `ThroughputBucket` move under `Operation`
    (`OperationOptions`), with pointer or unsigned types; see the mapping file. v1 sent priority and
    bucket on every request. In v2, management calls other than container read, replace and delete
    drop them.
  - `PreferredRegions []string` → `Routing: azcosmos.PreferredRegions(...)` with `Region` short names
    (`azcosmos.RegionWestUS2` or `azcosmos.Region("westus2")`), not display names like `"West US 2"`.
    `ProximityTo(region)` orders regions by estimated proximity to the region the app runs in.
  - `EnableResourceNameValidation` (off by default) → `ResourceNameValidation *bool`. Nil means
    **on**: unsafe resource names and item IDs are rejected before a request is sent. **Decision** if
    existing data might use such IDs: keep validation on, or set `to.Ptr(false)`.
- **Decision**: clients without `ClientOptions.Runtime` share one process-wide runtime, and
  same-account clients on a runtime share caches and cached credentials. Give each identity for one
  account its own `NewRuntime`. To rotate a key or switch identity, create the replacement client
  with a fresh runtime; closing the old client does not clear its cached credential.
  `Telemetry.ApplicationID` → `RuntimeOptions.ApplicationID`.
- **Decision**, then **Reach out** if nothing fits: v2 has no `Transport`, `Retry`, per-call or
  per-retry policies, or azcore logging and telemetry options. Offer the `OperationOptions` controls
  (`ThrottlingRetry`, `EndToEndTimeout`, `MaxFailoverRetryCount`, `ExcludedRegions`, `CustomHeaders`).
- **Decision**: `KeyCredential` has no `Update`. To rotate keys or switch to Microsoft Entra ID,
  create a fresh `Runtime` and build the replacement client on it; a new client on the old or
  process-wide runtime can continue using that runtime's cached credential. After moving work to the
  replacement client, close the old client and its owned runtime.

v2 has no `NewClientFromConnectionString`. Parse the string, and never log it or the key:

```go
func newClientFromConnectionString(ctx context.Context, connectionString string, opts *azcosmos.ClientOptions) (*azcosmos.Client, error) {
	var endpoint, key string
	for _, segment := range strings.Split(connectionString, ";") {
		name, value, found := strings.Cut(segment, "=") // first '=' only; keys end in '='
		if !found {
			continue
		}
		switch {
		case strings.EqualFold(strings.TrimSpace(name), "AccountEndpoint"):
			endpoint = strings.TrimSpace(value)
		case strings.EqualFold(strings.TrimSpace(name), "AccountKey"):
			key = strings.TrimSpace(value)
		}
	}
	if endpoint == "" || key == "" {
		return nil, errors.New("connection string must contain AccountEndpoint and AccountKey")
	}
	cred, err := azcosmos.NewKeyCredential(key)
	if err != nil {
		return nil, err
	}
	return azcosmos.NewClientWithKey(ctx, endpoint, cred, opts)
}
```

#### Databases and containers

- `NewDatabase(id)` is still local. `Client.NewContainer(ctx, databaseID, containerID)` and
  `DatabaseClient.NewContainer(ctx, id)` now take a context and read container metadata, which can
  consume RUs. A missing container fails here with `CodeNotFound`. Neither one creates anything.
- **Decision**: `CreateDatabase`, `CreateContainer` and both `Delete` methods need a `NewClientWithKey`
  client; a `NewClient` (Entra ID) client fails before sending. Use a key-auth client for these, or
  create resources outside the app (Azure CLI, portal, templates). Entra ID reads need an identity
  that can read account metadata.
- `DatabaseResponse.DatabaseProperties` and `ContainerResponse.ContainerProperties` are values, not
  pointers. Remove nil checks.
- **Check docs**, then **Reach out**: v2 doesn't model conditional database read or delete, or
  `ReadContainerOptions.PopulateQuotaInfo`. The current preview does model
  `ConflictResolutionPolicy`, `VectorEmbeddingPolicy`, `FullTextPolicy`,
  `AnalyticalStoreTimeToLiveInSeconds`, and spatial, vector and full-text indexes; these retain
  their v1 field names on `ContainerProperties` and `IndexingPolicy`.

#### Items and partition keys

```go
pk := azcosmos.NewPartitionKeyString("catalog")
item := Product{ID: "item-1", Category: "catalog", Quantity: 3}
if _, err := container.CreateItem(ctx, pk, item.ID, item, nil); err != nil { /* handle */ }
read, err := container.ReadItem(ctx, pk, item.ID, nil)
if err != nil { /* handle */ }
got, err := read.IntoModel[Product]()
if err != nil { /* handle */ }
got.Quantity++
cond, err := azcosmos.IfMatch(read.ETag) // v1: ItemOptions.IfMatchEtag
if err != nil { /* handle */ }
_, err = container.ReplaceItem(ctx, pk, got.ID, got, &azcosmos.ReplaceItemOptions{Precondition: cond})
```

- `CreateItem`, `UpsertItem` and `ReplaceItem` are generic and take `(ctx, partitionKey, id, item,
  options)`; create and upsert now take the `id` too. Remove the `json.Marshal` calls, or pass
  pre-encoded `[]byte` as `json.RawMessage(b)` (plain `[]byte` is base64-encoded and rejected).
- `ItemOptions` is split into per-operation types (`CreateItemOptions`, `ReadItemOptions`, and so on).
  Shared settings sit under `Operation`. `SessionToken` is a `SessionToken` string, not `*string`.
- Preconditions: `IfMatch(etag)` and `IfNoneMatch(etag)` return `(Precondition, error)`, and a failed
  condition returns `CodePreconditionFailed`. Create takes no precondition; patch takes `IfMatch` only.
- If code reads the item from a write response, set `Operation.EnableContentResponseOnWrite` to
  `to.Ptr(true)`. `IntoModel` returns an error when the response has no body.
- Partition keys: `NullPartitionKey` → `NewPartitionKeyNull()`. `NewPartitionKeyUndefined()` is a
  different key. Hierarchical keys still chain `Append*` calls.
- `ConsistencyLevel` → `Operation.ConsistencyStrategy`: `ConsistencyLevelSession` →
  `ReadConsistencyStrategySession`, `ConsistencyLevelEventual` → `ReadConsistencyStrategyEventual`.
  **Decision** and **Check docs** for per-request `Strong`, `BoundedStaleness` or `ConsistentPrefix`.
- **Check docs**: `PatchItem` is provisional. `Append*` methods return an error, `AppendMove` is new,
  and client-side execution can add an `_azsdkPatchTracking` property to the item.
  `SetCondition` has no equivalent (**Reach out**).

#### Queries, ReadMany and change feed

```go
q, err := azcosmos.NewQuery("SELECT * FROM c WHERE c.quantity > @min").WithParameter("@min", 1)
if err != nil { /* handle */ }
scope := azcosmos.NewFeedScopeForPartitionKey(pk) // v1 NewPartitionKey() → NewFeedScopeForFullContainer()
pager := container.NewQueryItemsPager[Product](q, scope, nil)
defer pager.Close()
for pager.More() {
	page, err := pager.NextPage(ctx)
	if err != nil { /* handle */ }
	for _, p := range page.Items { _ = p }
}
```

- `QueryOptions.QueryParameters` → `Query.WithParameter`; names start with `@`. A partition key
  scope can be a hierarchical prefix. Use `json.RawMessage` as `T` for raw results.
- `Close` releases the retained query plan when you stop early. Empty pages don't end the query.
- **Decision**: v2 pagers are their own types (`QueryItemsPager[T]`, `ReadManyItemsPager[T]`,
  `ChangeFeedPager`), not `*runtime.Pager[T]`. Change helper signatures, interfaces and mocks that
  take `*runtime.Pager[...]`, and `defer pager.Close()` wherever a loop can stop early.
- `QueryItemsResponse.ContinuationToken` → `pager.ContinuationToken(ctx)` after a page. Resume with
  `QueryOptions.Feed.ContinuationToken` and the same query and scope. `PageSizeHint` moved to `Feed`.
  **Decision**: v2 tokens aren't the service continuation header, so restart queries from stored v1
  tokens instead of resuming them.
- Cross-partition `COUNT` and `SUM` are supported. Keep the full-container scope when migrating
  these queries; no single-partition or application-side aggregation workaround is needed.
- `ReadManyItems` → `NewReadManyItemsPager[T](azcosmos.NewReadManyItemsSelection(...), opts)`.
  Missing items are omitted, and the order isn't specified.
- `ReadChangeFeed` → `NewChangeFeedPager(scope, startFrom, opts)`. **Decision**: pick the start with
  `NewChangeFeedStartFromBeginning()`, `...FromNow()` or `...FromPointInTime(t)`. Decode items with
  `DecodeChangeFeedItem[T]` and checkpoint with `pager.ContinuationToken(ctx)`. Empty or 304 pages mean
  poll again. Use a complete key or the full container: hierarchical prefixes haven't been verified
  against the live service for change feed.

#### Transactional batch

- Build with `container.NewTransactionalBatch(pk)`. `CreateItem`, `UpsertItem` and `ReplaceItem` take
  models or `json.RawMessage`. Every builder method returns an error; after one, the batch is unusable.
- `TransactionalBatchResponse.Success` is gone. When execution returns a response, treat 2xx and
  304 operation statuses as successful; other statuses indicate an operation-level failure.
  A transport, execution, or decoding error still does not establish whether submitted writes
  committed, so don't treat an error as proof of rollback.
- Batch `PatchItem` isn't available (**Reach out**). For create-only behavior use `CreateItem`, not
  upsert with `IfNoneMatchETag`. Set `Operation.EnableContentResponseOnWrite` when you need read bodies.

#### Errors and cancellation

```go
var cosmosErr *azcosmos.Error // v1: *azcore.ResponseError with StatusCode == 404
if errors.As(err, &cosmosErr) && cosmosErr.Code == azcosmos.CodeNotFound { /* not found */ }
```

- Branch on `Error.Code`, not `StatusCode`. Treat an unrecognized code as `CodeUnknown`.
- Argument mistakes (empty ID, nil context, bad endpoint) return plain errors, not `*Error`, as in
  v1. There is no sentinel to match; fix the call instead of branching on the message.
- A failed operation returns a zero response. The charge, activity ID and diagnostics are on `*Error`.
- `errors.Is(err, context.Canceled)` works. **Decision**: a cancelled write or batch may still commit,
  so make retries idempotent (conditional writes, upsert, read before retry) instead of replaying.

#### Responses, diagnostics and logging

- `Response.RawResponse` is gone, and `RequestCharge` is `float64`. The ETag is on `ItemResponse.ETag`
  and the properties types. `Diagnostics` is `*Diagnostics` with `JSON() (string, error)`.
  `DiagnosticsFromError(err)` → `Error.Diagnostics`.
- **Decision**: v2 doesn't emit v1's `azcore/log` events or azcore OpenTelemetry spans. Log from
  `Response.Diagnostics`, `Error.Diagnostics` or `ClientOptions.DiagnosticsHandler` (item calls only).

### 5. Build and test

On a supported platform with cgo, run `go mod tidy`, `go build ./...`, `go vet ./...` and
`go test ./...`. Re-run the step 1 inventory to confirm no v1 import remains. Then give the user a
list of every **Decision** taken, every **Check docs** item, and every feature that needs **Reach out**.

## Not in this preview

If the code uses any of these, stop. Tell the user the v1 feature has no v2 equivalent in this
preview, point them to the README and CHANGELOG of the v2 version they use, and suggest they
**Reach out**. Don't build a substitute. Recheck the installed version's CHANGELOG: preview APIs
can differ between versions.

| Unavailable v1 feature | v1 symbols |
| --- | --- |
| Transactional batch patch | `TransactionalBatch.PatchItem` |
| Range-scoped change feed | `ChangeFeedOptions.FeedRange`, `ChangeFeedResponse.FeedRange` |
| Item and query options | `PreTriggers`, `PostTriggers`, `IndexingDirective`, `DedicatedGatewayRequestOptions`, `EnableScanInQuery`, `ResponseContinuationTokenLimitInKB`, `QueryOptions.QueryEngine`, `ReadManyItemsOptions.MaxConcurrency`, `PatchOperations.SetCondition` |
| Conditional database operations and quota information | `ReadDatabaseOptions.IfMatchEtag`, `ReadDatabaseOptions.IfNoneMatchEtag`, `DeleteDatabaseOptions.IfMatchEtag`, `DeleteDatabaseOptions.IfNoneMatchEtag`, `ReadContainerOptions.PopulateQuotaInfo` |

## Available in this preview

The current preview includes throughput reads and replacement. A database or container without its
own offer now returns success with `ThroughputProperties == nil` from `ReadThroughput`, where v1
returned a 404 error; replace the 404 check with a nil check. `BeginReplaceThroughput` on such a
resource still fails with `StatusCode` 404 and `SubStatusClientNoThroughputOfferForResource`.
Throughput reads and replaces need a `NewClientWithKey` client; on a `NewClient` (Entra ID) client
they fail before sending (**Decision**: use a key-auth client, or manage throughput outside the app).

| v1 API | v2 preview mapping |
| --- | --- |
| `CreateDatabaseOptions.ThroughputProperties`, `CreateContainerOptions.ThroughputProperties` | `CreateDatabaseOptions.Throughput`, `CreateContainerOptions.Throughput`. |
| `ReadThroughput`, `ReplaceThroughput` | `ReadThroughput`, `BeginReplaceThroughput`; see the no-offer and key-auth behavior above. |
| `Client.NewQueryDatabasesPager`, `DatabaseClient.NewQueryContainersPager` | Same names; return `*ManagementPager[T]`. |
| `ContainerClient.Replace` | Same name; `ReplaceContainerOptions` supports `IfMatchETag`. |
| `ContainerClient.ReadFeedRanges`, `FeedRange` | `ContainerClient.GetFeedRanges`, `GetFeedRangeForPartitionKey`, `ParseFeedRange`; range-scoped query and change-feed reads are not available. |
| `ConflictResolutionPolicy`, `VectorEmbeddingPolicy`, `FullTextPolicy`, `AnalyticalStoreTimeToLiveInSeconds` | Same field names on `ContainerProperties`. |
| `IndexingPolicy.SpatialIndexes`, `VectorIndexes`, `FullTextIndexes` | Same field names on `IndexingPolicy`. |
