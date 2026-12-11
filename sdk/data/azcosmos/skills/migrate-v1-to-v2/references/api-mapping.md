<!--
Copyright (c) Microsoft Corporation. All rights reserved.
Licensed under the MIT License.
-->
<!-- cSpell:ignore azcosmos azcore Entra westus azsdk Println Errorf Unmarshal -->

# azcosmos v1 to v2 API mapping

Symbol-by-symbol mapping for [SKILL.md](../SKILL.md). "None" means v2 has no equivalent in this
preview: stop, tell the user, and follow the **Check docs** and **Reach out** call-outs in SKILL.md.
Don't invent a substitute. All snippets compile against `2.0.0-beta.1`; they assume a `Product`
model with `ID`, `Category` and `Quantity` fields, and imports of `context`, `errors`, `fmt`,
`encoding/json`, `azcore`, `azcore/to` and `azcosmos/v2`.

## Contents

- [Client and credentials](#client-and-credentials)
- [ClientOptions](#clientoptions)
- [Runtime](#runtime)
- [Databases and containers](#databases-and-containers)
- [Items and item options](#items-and-item-options)
- [Partition keys](#partition-keys)
- [Patch](#patch)
- [Query](#query)
- [ReadMany](#readmany)
- [Change feed](#change-feed)
- [Transactional batch](#transactional-batch)
- [Errors](#errors)
- [Responses, diagnostics and logging](#responses-diagnostics-and-logging)

## Client and credentials

| v1 | v2 |
| --- | --- |
| `NewClient(endpoint, cred, o)` | `NewClient(ctx, endpoint, cred, o)`. Connects eagerly; nil client on error. |
| `NewClientWithKey(endpoint, cred, o)` | `NewClientWithKey(ctx, endpoint, cred, o)`. Same. |
| `NewClientFromConnectionString(s, o)` | None. Parse the string; see the recipe in SKILL.md. |
| `NewKeyCredential(key)` | `NewKeyCredential(key)`, unchanged signature. |
| `KeyCredential.Update(key)` | None. **Decision**: create a replacement client on a fresh `Runtime` for a new key or Entra identity; reusing the old/default runtime can reuse its cached credential. |
| `Client.Close()` | `Client.Close() error`. Later calls fail with `CodeClientClosed`. |
| `Client.Endpoint()` | `Client.Endpoint()` |

## ClientOptions

v2 `ClientOptions` has `Runtime`, `Operation`, `Routing`, `DiagnosticsHandler`,
`DiagnosticsVerbosity` and `ResourceNameValidation`. Settings in `Operation` (`OperationOptions`)
can also be set per request; request settings override client settings, which override runtime
settings.

| v1 `ClientOptions` field | v2 |
| --- | --- |
| `EnableContentResponseOnWrite bool` | `Operation.EnableContentResponseOnWrite *bool` |
| `PriorityLevel *PriorityLevel` | `Operation.ThroughputControl.PriorityLevel` (`PriorityLevelHigh`, `PriorityLevelLow`). v1 sent it on every request; in v2, management calls other than container read, replace and delete drop it. |
| `ThroughputBucket *int32` | `Operation.ThroughputControl.ThroughputBucket *uint32`. Same scope change as `PriorityLevel`. |
| `PreferredRegions []string` | `Routing: PreferredRegions(regions ...Region)`, or `ProximityTo(region)`. Use short names such as `RegionEastUS` or `Region("westus2")`. |
| `EnableResourceNameValidation bool` (default off) | `ResourceNameValidation *bool` (nil means on) |
| `ClientOptions.Telemetry.ApplicationID` | `RuntimeOptions.ApplicationID` on an owned runtime. No personal data. |
| `ClientOptions.Transport`, `Retry`, `PerCallPolicies`, `PerRetryPolicies`, `Logging`, `TracingProvider`, `Cloud` | None. **Decision**; see the `OperationOptions` controls below. |
| Per-request `ConsistencyLevel` | `Operation.ConsistencyStrategy`. `ReadConsistencyStrategySession` and `...Eventual` match v1; `Strong`, `BoundedStaleness` and `ConsistentPrefix` have no direct mapping (**Decision**, **Check docs**). |

Other `OperationOptions` controls: `ExcludedRegions` (nil inherits, non-nil empty clears),
`EndToEndTimeout`, `ThrottlingRetry` (`MaxRetryCount`, `MaxRetryWaitTime`), `MaxFailoverRetryCount`,
`MaxSessionRetryCount`, `EndpointUnavailabilityTTL`, `CustomHeaders`, `SessionCapturingDisabled`,
`BinaryEncoding`, `HedgingEnabled`, `AvailabilityStrategy` and `PatchStrategy`.

## Runtime

Clients that don't set `ClientOptions.Runtime` share one process-wide runtime. Same-account clients on
one runtime share caches and cached credentials. Use an owned runtime for an `ApplicationID` or to
isolate identities (**Decision**). To rotate a key or switch identity, use a fresh runtime for the
replacement client; closing the old client does not clear its cached credential. `Runtime.Close`
releases the owner's reference; attached clients keep the runtime alive until they close.

```go
rt, err := azcosmos.NewRuntime(&azcosmos.RuntimeOptions{ApplicationID: "orders-service"})
if err != nil {
	return err
}
defer rt.Close()
client, err := azcosmos.NewClient(ctx, endpoint, cred, &azcosmos.ClientOptions{Runtime: rt})
if err != nil {
	return err
}
defer client.Close()
```

## Databases and containers

| v1 | v2 |
| --- | --- |
| `Client.NewDatabase(id)` | Same. Local, no I/O. |
| `Client.NewContainer(dbID, cID)`, `DatabaseClient.NewContainer(id)` | `Client.NewContainer(ctx, dbID, cID)`, `DatabaseClient.NewContainer(ctx, id)`. Reads metadata; `CodeNotFound` if missing. |
| `CreateDatabase(ctx, props, o)`, `CreateContainer(ctx, props, o)` | Same shape. Key-auth client required. Options hold `Operation` and optional `Throughput`. |
| `DatabaseClient.Delete`, `ContainerClient.Delete` | Same shape. Key-auth client required. |
| `CreateDatabaseOptions.ThroughputProperties`, `CreateContainerOptions.ThroughputProperties` | `CreateDatabaseOptions.Throughput`, `CreateContainerOptions.Throughput`. |
| `ReadThroughput`, `ReplaceThroughput` | `ReadThroughput`, `BeginReplaceThroughput`. No own offer → `ReadThroughput` succeeds with nil `ThroughputProperties` (v1: 404 error); `BeginReplaceThroughput` → 404 with `SubStatusClientNoThroughputOfferForResource`. |
| `NewQueryDatabasesPager`, `NewQueryContainersPager` | Same names; return `*ManagementPager[DatabaseProperties]` and `*ManagementPager[ContainerProperties]`. |
| `ContainerClient.Replace` | Same name; `ReplaceContainerOptions` supports conditional replacement with `IfMatchETag`. |
| `ContainerClient.ReadFeedRanges`, `FeedRange` | `ContainerClient.GetFeedRanges`, `GetFeedRangeForPartitionKey`, and `ParseFeedRange`. Feed-range discovery is available; range-scoped query and change-feed reads are not. |
| `ReadDatabaseOptions`/`DeleteDatabaseOptions` `IfMatchEtag`, `IfNoneMatchEtag` | None. |
| `ReadContainerOptions.PopulateQuotaInfo` | None. |
| `DatabaseResponse.DatabaseProperties *DatabaseProperties` | `DatabaseProperties` value |
| `ContainerResponse.ContainerProperties *ContainerProperties` | `ContainerProperties` value |
| `resp.ETag` on database and container responses | `resp.DatabaseProperties.ETag`, `resp.ContainerProperties.ETag` |
| `ContainerProperties.AnalyticalStoreTimeToLiveInSeconds`, `ConflictResolutionPolicy`, `VectorEmbeddingPolicy`, `FullTextPolicy` | Same field names on `ContainerProperties`. |
| `IndexingPolicy.SpatialIndexes`, `VectorIndexes`, `FullTextIndexes` | Same field names on `IndexingPolicy`; `IncludedPaths`, `ExcludedPaths`, `CompositeIndexes` remain. |
| `PartitionKeyDefinition{Kind, Paths, Version}` | Same fields. `Kind` is inferred when empty (one path is hash, more are hierarchical), and version 0 creates version 2. |

`CreateDatabase`, `CreateContainer` and both `Delete` calls return an error without reaching the
service when the client came from `NewClient`. `DefaultTimeToLive` and `UniqueKeyPolicy` remain on
`ContainerProperties`. Create calls always return properties and ignore
`EnableContentResponseOnWrite`.

## Items and item options

| v1 | v2 |
| --- | --- |
| `CreateItem(ctx, pk, item []byte, o *ItemOptions)` | `CreateItem[T](ctx, pk, id, item T, o *CreateItemOptions)` |
| `UpsertItem(ctx, pk, item []byte, o)` | `UpsertItem[T](ctx, pk, id, item T, o *UpsertItemOptions)` |
| `ReplaceItem(ctx, pk, itemId, item []byte, o)` | `ReplaceItem[T](ctx, pk, id, item T, o *ReplaceItemOptions)` |
| `ReadItem(ctx, pk, itemId, o)` | `ReadItem(ctx, pk, itemID, o *ReadItemOptions)` |
| `DeleteItem(ctx, pk, itemId, o)` | `DeleteItem(ctx, pk, id, o *DeleteItemOptions)` |
| `json.Unmarshal(resp.Value, &v)` | Still works (`Value` is `[]byte`), or `v, err := resp.IntoModel[T]()`, which returns `CodeSerializationFailed` when there is no body. |
| `ItemResponse.SessionToken *string` | `ItemResponse.SessionToken SessionToken` |
| `ItemResponse.ETag` (from `Response`) | `ItemResponse.ETag` |

`id` must match the item's own `id` property. The SDK doesn't compare them. v1 `[]byte` payloads →
`json.RawMessage`.

| v1 `ItemOptions` field | v2 |
| --- | --- |
| `IfMatchEtag *azcore.ETag` | `Precondition` from `IfMatch(etag)` on replace, upsert, delete and patch. On read, `IfNoneMatch(etag)` skips returning an unchanged item. Patch rejects `IfNoneMatch`. `CreateItemOptions` has no precondition. |
| `SessionToken *string` | `SessionToken SessionToken`. Captured automatically; set it only to carry a session across processes. |
| `ConsistencyLevel` | `Operation.ConsistencyStrategy` (see [ClientOptions](#clientoptions)) |
| `EnableContentResponseOnWrite bool` | `Operation.EnableContentResponseOnWrite *bool` |
| `PriorityLevel`, `ThroughputBucket` | `Operation.ThroughputControl` |
| `PreTriggers`, `PostTriggers`, `IndexingDirective`, `DedicatedGatewayRequestOptions` | None. |

## Partition keys

| v1 | v2 |
| --- | --- |
| `NewPartitionKeyString`, `NewPartitionKeyNumber`, `NewPartitionKeyBool` | Same |
| `NullPartitionKey` variable | `NewPartitionKeyNull()` |
| (none) | `NewPartitionKeyUndefined()`, `AppendUndefined()`. Undefined isn't null. |
| `AppendString`, `AppendNumber`, `AppendBool`, `AppendNull` | Same |
| `NewPartitionKey()` as a cross-partition query key | `NewFeedScopeForFullContainer()` |
| (none) | `PartitionKey.Len()` |

## Patch

`PatchItem` is provisional (**Check docs**). v2 signature:
`PatchItem(ctx, pk, id, ops PatchOperations, o *PatchItemOptions)`.

| v1 | v2 |
| --- | --- |
| `AppendAdd`, `AppendSet`, `AppendReplace`, `AppendRemove` | Same names; each returns an `error`. |
| `AppendIncrement(path, int64)` | `AppendIncrement(path, any) error` |
| (none) | `AppendMove(fromPath, path) error` |
| `SetCondition(condition)` | None. |
| `ItemOptions.IfMatchEtag` | `PatchItemOptions.Precondition` from `IfMatch` only |

`PatchItemOptions` also has `Strategy`, `MaxAttempts` and tracking settings. Client-side execution can
add an `_azsdkPatchTracking` property to the stored item.

```go
var ops azcosmos.PatchOperations
if err := ops.AppendIncrement("/quantity", 1); err != nil {
	return err
}
if err := ops.AppendSet("/status", "shipped"); err != nil {
	return err
}
_, err := container.PatchItem(ctx, azcosmos.NewPartitionKeyString("catalog"), "item-1", ops, nil)
```

## Query

| v1 | v2 |
| --- | --- |
| `NewQueryItemsPager(query string, pk, o)` | `NewQueryItemsPager[T](NewQuery(text), scope, o)` |
| `pk` argument | `NewFeedScopeForPartitionKey(pk)` (hierarchical prefix allowed) or `NewFeedScopeForFullContainer()` |
| `*runtime.Pager[QueryItemsResponse]` | `*QueryItemsPager[T]` with `More`, `NextPage`, `Close`, `ContinuationToken(ctx)` |
| `QueryItemsResponse.Items [][]byte` | `Items []T` (use `json.RawMessage` for raw JSON) |
| `QueryItemsResponse.ContinuationToken *string` | `pager.ContinuationToken(ctx)` after a successful `NextPage` |
| `QueryItemsResponse.QueryMetrics`, `IndexMetrics *string` | `string` fields |
| `QueryOptions.QueryParameters []QueryParameter` | `Query.WithParameter("@name", value) (Query, error)` |
| `QueryOptions.ContinuationToken *string` | `QueryOptions.Feed.ContinuationToken string` (v2 tokens only) |
| `QueryOptions.PageSizeHint` | `QueryOptions.Feed.PageSizeHint` |
| `QueryOptions.PopulateIndexMetrics bool` | `PopulateIndexMetrics *bool`; `PopulateQueryMetrics *bool` is new |
| `QueryOptions.SessionToken *string` | `SessionToken SessionToken` |
| `QueryOptions.ConsistencyLevel`, `PriorityLevel`, `ThroughputBucket` | Under `Operation` |
| `EnableCrossPartitionQuery` | None. Use a full-container scope. |
| `EnableScanInQuery`, `ResponseContinuationTokenLimitInKB`, `DedicatedGatewayRequestOptions`, `QueryEngine` | None. |

v2 query tokens are opaque driver planner tokens, not the service `x-ms-continuation` header that v1
returned. Resume only with the same query and scope. Cross-partition `COUNT` and `SUM` are supported;
keep the full-container scope for these queries. New options: `QueryPlanMode`, `Feed.MaxFanOut`.

```go
pager := container.NewQueryItemsPager[Product](q, scope, &azcosmos.QueryOptions{
	Feed: azcosmos.FeedOptions{ContinuationToken: token, PageSizeHint: 100},
})
```

## ReadMany

| v1 | v2 |
| --- | --- |
| `ReadManyItems(ctx, []ItemIdentity, o) (ReadManyItemsResponse, error)` | `NewReadManyItemsPager[T](selection, o *ReadManyOptions) *ReadManyItemsPager[T]`; `NextPage` returns `QueryItemsResponse[T]` |
| `ItemIdentity{ID: id, PartitionKey: pk}` | `NewItemIdentity(pk, id)` |
| `[]ItemIdentity` | `NewReadManyItemsSelection(ids...)` |
| (none) | `NewReadManyPartitionsSelection(pks...)`, `.WithFilter(predicate)`, `.WithParameter(name, v)` |
| `ReadManyItemsResponse.RequestCharge` | Sum `page.RequestCharge` across pages |
| `ReadManyItemsOptions.MaxConcurrency` | None. `ReadManyOptions.MaxFanOut` limits partitions targeted and isn't a concurrency limit. |
| `ReadManyItemsOptions.DedicatedGatewayRequestOptions` | None. |

Missing items are omitted, results aren't ordered, and ReadMany has no continuation token: restart
with a new pager. Empty pages don't mean the read is done; loop on `More`.

```go
pk := azcosmos.NewPartitionKeyString("catalog")
sel := azcosmos.NewReadManyItemsSelection(
	azcosmos.NewItemIdentity(pk, "item-1"),
	azcosmos.NewItemIdentity(pk, "item-2"),
)
pager := container.NewReadManyItemsPager[Product](sel, nil)
defer pager.Close()
for pager.More() {
	page, err := pager.NextPage(ctx)
	if err != nil {
		return err
	}
	_ = page.Items // missing items are omitted; order is not specified
}
```

## Change feed

| v1 | v2 |
| --- | --- |
| `ReadChangeFeed(ctx, o) (ChangeFeedResponse, error)` | `NewChangeFeedPager(scope, startFrom, o) *ChangeFeedPager` with `More`, `NextPage`, `Close`, `ContinuationToken(ctx)` |
| `ChangeFeedOptions.PartitionKey` | `scope`: `NewFeedScopeForPartitionKey(pk)` with a complete key, or `NewFeedScopeForFullContainer()` |
| `ChangeFeedOptions.FeedRange`, `ChangeFeedResponse.FeedRange` | None (not in this preview). |
| `ChangeFeedOptions.StartFrom *time.Time` | `NewChangeFeedStartFromPointInTime(t)`, `...FromBeginning()` or `...FromNow()`. Always explicit. |
| `ChangeFeedOptions.MaxItemCount` | `Feed.PageSizeHint` |
| `ChangeFeedOptions.Continuation` | `Feed.ContinuationToken` from `pager.ContinuationToken(ctx)` |
| `ChangeFeedResponse.ContinuationToken`, `GetContinuation`, `GetCompositeContinuationToken`, `GetContinuationRange` | `pager.ContinuationToken(ctx)` |
| `ChangeFeedResponse.Count` | `len(resp.Items)` |
| `ChangeFeedResponse.Items [][]byte` | Same raw JSON. Decode with `DecodeChangeFeedItem[T]` (`Current`, `Previous`, `Metadata`), or decode a plain document directly. |
| `PriorityLevel`, `ThroughputBucket` | `Operation.ThroughputControl` |
| (none) | `Mode`: `ChangeFeedModeLatestVersion` (default) or `ChangeFeedModeAllVersionsAndDeletes` |

v1 change feed tokens aren't documented as accepted by v2. **Decision**: pick the v2 start position
for the switch to v2. Resume a v2 token with the same container, scope, mode and start position. A token
doesn't acknowledge processing or guarantee exactly-once delivery, so make processing idempotent.
`NextPage` failures after execution starts close the pager; create a new one from the last token.
`AllVersionsAndDeletes` needs a supported account and starts from now or a checkpoint (**Check docs**).

```go
pager := container.NewChangeFeedPager(
	azcosmos.NewFeedScopeForFullContainer(),
	azcosmos.NewChangeFeedStartFromBeginning(),
	&azcosmos.ChangeFeedOptions{Feed: azcosmos.FeedOptions{ContinuationToken: savedToken}},
)
defer pager.Close()
page, err := pager.NextPage(ctx)
if err != nil {
	return err
}
for _, raw := range page.Items {
	change, err := azcosmos.DecodeChangeFeedItem[Product](raw)
	if err != nil {
		return err
	}
	if change.Current != nil {
		fmt.Println(change.Current.ID)
	}
}
token, err := pager.ContinuationToken(ctx) // persist this, then poll again later
```

## Transactional batch

| v1 | v2 |
| --- | --- |
| `container.NewTransactionalBatch(pk)` | Same, or package-level `NewTransactionalBatch(pk)` |
| `CreateItem(item []byte, o)` | `CreateItem[T](item, o *TransactionalBatchCreateItemOptions) error` |
| `UpsertItem(item []byte, o)` | `UpsertItem[T](item, o *TransactionalBatchUpsertItemOptions) error` |
| `ReplaceItem(id, item []byte, o)` | `ReplaceItem[T](id, item, o *TransactionalBatchReplaceItemOptions) error` |
| `ReadItem(id, o)` | `ReadItem(id, o *TransactionalBatchReadItemOptions) error` |
| `DeleteItem(id, o)` | `DeleteItem(id, o *TransactionalBatchDeleteItemOptions) error` |
| `PatchItem(id, ops, o)` | None (not in this preview). |
| `TransactionalBatchItemOptions{IfMatchETag}` | Per-operation options: `IfMatchETag` on read, upsert, replace and delete; `IfNoneMatchETag` on read and upsert |
| `TransactionalBatchOptions{SessionToken, ConsistencyLevel, EnableContentResponseOnWrite, PriorityLevel, ThroughputBucket}` | `{Operation, SessionToken}` |
| `TransactionalBatchResponse.Success` | No direct replacement. Treat 2xx and 304 operation statuses as successful; other statuses indicate operation-level failure. |
| `TransactionalBatchResult.StatusCode int32`, `RequestCharge float32` | `int`, `float64`; `SubStatus` and `RetryAfter` are new |

A batch holds 1 to 100 operations for one complete partition key; prefixes are rejected. After any
builder error the batch is unusable. Don't use batch read conditions to guard other writes, or
upsert `IfNoneMatchETag` to require creation; use `CreateItem` for create-only behavior. Set
`Operation.EnableContentResponseOnWrite` to `to.Ptr(true)` when you need read bodies. A cancelled
or failed batch may still have committed (**Decision**: idempotency).

```go
b := container.NewTransactionalBatch(azcosmos.NewPartitionKeyString("catalog"))
if err := b.CreateItem(Product{ID: "a", Category: "catalog"}, nil); err != nil {
	return err
}
if err := b.DeleteItem("b", nil); err != nil {
	return err
}
resp, err := container.ExecuteTransactionalBatch(ctx, b, nil)
if err != nil {
	return err
}
for i, r := range resp.OperationResults {
	if (r.StatusCode < 200 || r.StatusCode >= 300) && r.StatusCode != 304 {
		return fmt.Errorf("batch operation %d failed with status %d", i, r.StatusCode)
	}
}
```

HTTP 304 is a successful conditional-read result. A transport, execution, or decoding error still
does not establish whether submitted writes committed; do not treat an error as proof of rollback.

## Errors

| v1 check | v2 check |
| --- | --- |
| `errors.As(err, &respErr)` with `*azcore.ResponseError` | `errors.As(err, &cosmosErr)` with `*azcosmos.Error` |
| `StatusCode == 400` | `Code == CodeBadRequest` |
| `StatusCode == 401` / `403` | `CodeUnauthorized` / `CodeForbidden`; token acquisition failure is `CodeAuthenticationFailed` |
| `StatusCode == 404` | Usually `CodeNotFound`. Wire 404/1002 is `CodeSessionUnavailable`; if the driver exhausts retries for that session failure, it converts it to synthetic 503/20310, currently `CodeServiceUnavailable` with `FromWire == false`. |
| `StatusCode == 410` | `CodeGone`, except wire 410/1002 is `CodePartitionKeyRangeGone`. |
| `StatusCode == 409` | `CodeConflict` |
| `StatusCode == 412` | `CodePreconditionFailed` |
| `StatusCode == 429` | `CodeThrottled`; honor `Error.RetryAfter` if you turn off built-in retries |
| `StatusCode == 408` / `503` | `CodeRequestTimeout` / `CodeServiceUnavailable`. Synthetic 503/20310 has the same current code; inspect `FromWire` and `SubStatus`. |
| `DiagnosticsFromError(err)` | `cosmosErr.Diagnostics` |
| `errors.Is(err, context.Canceled)` | Same; the error is `CodeOperationCancelled` and a write may still commit |

`*azcosmos.Error` also has `StatusCode`, `SubStatus`, `Message`, `RequestCharge`, `ActivityID`,
`SessionToken`, `ETag`, `RetryAfter`, `Body`, `AttemptCount` and `Diagnostics`. Treat unknown codes
as `CodeUnknown`. Client-side failures use `CodeClientError`, `CodeTransportFailure`,
`CodeSerializationFailed` and `CodeClientOperationTimeout`.

```go
_, err := container.ReadItem(ctx, azcosmos.NewPartitionKeyString("catalog"), "missing", nil)
var cosmosErr *azcosmos.Error
switch {
case err == nil:
case errors.As(err, &cosmosErr) && cosmosErr.Code == azcosmos.CodeNotFound:
	// v1: responseErr.StatusCode == 404
case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
	// a cancelled write may still have committed
default:
	return err
}
```

## Responses, diagnostics and logging

| v1 | v2 |
| --- | --- |
| `Response.RawResponse *http.Response` | None. Use `StatusCode`, `SubStatus`, `ActivityID`, `Diagnostics`. |
| `Response.RequestCharge float32` | `float64` |
| `Response.ETag` | `ItemResponse.ETag`, `TransactionalBatchResponse.ETag`, `ChangeFeedResponse.ETag`, or the properties `ETag` |
| `Response.Diagnostics Diagnostics` | `*Diagnostics` (check for nil) with `JSON() (string, error)` |
| `Diagnostics.ClientElapsedTime`, `FailedRequestCount`, `StartTimeUTC`, `String` | None. Read `Diagnostics.JSON()`. |
| (none) | `Response.AttemptCount`, `ClientOptions.DiagnosticsHandler` (item calls only), `DiagnosticsVerbosity` |
| `log.EventRequest`, `EventResponse`, `EventResponseError`, `EventRetryPolicy`, `azcosmos.EventQueryEngine` | None. Through `azcore/log`, v2 emits only `azcosmos.EventDiagnostics` (diagnostics copy failures) and `azcosmos.EventRouting` (unrecognized region). |
| azcore OpenTelemetry spans | None. |

```go
resp, err := container.ReadItem(ctx, azcosmos.NewPartitionKeyString("catalog"), "item-1", nil)
if err == nil && resp.Diagnostics != nil {
	if s, err := resp.Diagnostics.JSON(); err == nil {
		fmt.Println(resp.RequestCharge, s)
	}
}
```
