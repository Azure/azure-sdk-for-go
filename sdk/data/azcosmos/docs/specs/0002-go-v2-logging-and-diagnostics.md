<!--
Copyright (c) Microsoft Corporation. All rights reserved.
Licensed under the MIT License.
-->

# Go Cosmos V2 logging and diagnostics emission

<!-- cSpell:ignore azcosmos azlog azotel cgo slog stderr westus -->

**Status:** Proposed, see [ADR-0004][adr-0004]
**Date:** 2026-12-15

This specification describes how the v2 module turns driver diagnostics into Go logs, spans, and
handler calls. Section 2 covers the preview; section 7 covers work that needs the driver or ABI.

## 1. Terms and current state

| Term | Meaning in this module |
| --- | --- |
| Diagnostics | The `*Diagnostics` value copied from the driver for one operation: status, sub-status, elapsed time, request charge, attempt count, contacted regions, and retained attempts. It is data on the response or error, and nothing writes it anywhere by default. |
| Operation log | An `azcore/log` entry describing one operation. It does not exist today. |
| Driver-internal log | A Rust `tracing` event from inside the driver, such as a connection or routing decision. The native library installs no subscriber, so these events are dropped today. |
| Span | An `azcore/tracing` span, usually bridged to OpenTelemetry with `azotel`. V2 creates none today. |
| Handler | `ClientOptions.DiagnosticsHandler`, an application callback that receives an `OperationDiagnostic`. |

Today's flow for a point read:

```mermaid
sequenceDiagram
    participant App
    participant Go as azcosmos (Go)
    participant Drv as Rust driver (native)
    App->>Go: ReadItem(ctx, pk, id)
    Go->>Go: validate, acquire()
    Go->>Drv: cosmos_execute (cgo)
    Drv-->>Drv: retries, hedging, tracing events (dropped)
    Drv-->>Go: completion + diagnostics handle
    Go->>Go: copy typed Diagnostics, release native handle
    Go->>Go: release()
    Go->>App: DiagnosticsHandler(ctx, op)  [item calls only]
    Go-->>App: ItemResponse{Diagnostics} or *Error{Diagnostics}
```

The handler is invoked from a `defer` in [`executeItem`][execute-item]. No other operation has an
equivalent completion point:

| Operation | Entry point | Handler today |
| --- | --- | --- |
| Create, read, upsert, replace, delete, patch item | [`executeItem`][execute-item] | Yes |
| Transactional batch | [`ExecuteTransactionalBatch`][batch], [`executeBatch`][batch-native] | No |
| Query page | [`QueryItemsPager.NextPage`][query-page] | No |
| Read-many page | [`ReadManyItemsPager.NextPage`][read-many-page] | No |
| Change-feed page | [`ChangeFeedPager.NextPage`][change-feed-page] | No |
| Database, container, throughput call | [`executeManagement`][management] | No |
| Management feed page | [`ManagementPager.NextPage`][management-page] | No |

## 2. Design summary

The preview keeps a single rule: emit from the copied diagnostics; never add a driver callback.

```mermaid
flowchart LR
    subgraph Native["Rust driver"]
        DC[DiagnosticsContext]
        TR[tracing events]
    end
    subgraph Go["azcosmos"]
        CP[copy typed Diagnostics]
        OB["observer.end()"]
        LG["sampled CosmosOperation log"]
        SP["operation span"]
        HD["DiagnosticsHandler"]
    end
    DC -->|existing ABI| CP --> OB
    OB --> SP
    OB --> LG
    OB --> HD
    LG --> AZL["azcore/log listener or AZURE_SDK_GO_LOGGING"]
    SP --> TP["tracing.Provider (azotel)"]
    HD --> APP["application code"]
    TR -. "long term: env var to stderr or file" .-> FILE[(stderr / file)]
```

| Item | Horizon | Needs ABI change | Public API |
| --- | --- | --- | --- |
| One observer for every operation; handler on every operation | Preview, P0 | No | Doc and behavior change to `DiagnosticsHandler` |
| Sampled `CosmosOperation` log | Preview, P0 | No | `EventOperation`, `ClientOptions.DiagnosticsThresholds` |
| One span per operation or page | Preview, P1 | No | `ClientOptions.TracingProvider` |
| Driver-internal logs to stderr or a file | Long term | Native release only | None |
| Per-attempt spans and metrics | Long term | Attempt start offsets | Opt-in OpenTelemetry sub-module |
| `log/slog`, driver-computed thresholds | Before GA | Optional | To be decided |

P0 is small: one internal type, seven call sites, one log event, and one options struct. P1 adds one
option and attribute mapping, and is additive if it slips past the preview.

## 3. One completion path

### Observer

```go
// observer is created after acquire() and ended exactly once, after release().
type observer struct {
	client      *Client
	operation   string // "ReadItem", "QueryItems", "ExecuteTransactionalBatch", "ReadContainer", ...
	databaseID  string
	containerID string // empty for account and database operations
	point       bool   // selects the latency threshold
	span        tracing.Span
	ctx         context.Context // carries the span for the handler
}

func (c *Client) startObserve(ctx context.Context, op string, db, container string, point bool) *observer
func (o *observer) end(response *Diagnostics, err error)
```

`end` resolves diagnostics the same way `executeItem` does today: diagnostics from `*Error` when
the call failed, otherwise from the response. It then runs, in order:

1. End the span, with attributes from section 5. Nothing happens without a provider.
2. Evaluate the sampled log. Nothing happens unless `log.Should(EventOperation)` is true.
3. Call `DiagnosticsHandler` with the span-carrying context.

The span ends before the handler runs so the handler's duration does not inflate operation latency.

### Call sites

| Site | Operation name | `point` | Notes |
| --- | --- | --- | --- |
| `executeItem` | Item kind name, unchanged | true | Replaces the current `defer` |
| `ExecuteTransactionalBatch` | `ExecuteTransactionalBatch` | false | |
| `QueryItemsPager.NextPage` | `QueryItems` | false | One call per page. The first page includes setup diagnostics already merged into it. |
| `ReadManyItemsPager.NextPage` | `ReadManyItems` | false | One call per page |
| `ChangeFeedPager.NextPage` | `ReadChangeFeed` | false | One call per page |
| `executeManagement` | Management operation name, such as `CreateContainer` | true | One call per management request |
| `ManagementPager.NextPage` | Feed name, such as `QueryContainers` | false | One call per page |

`point` follows Rust's split: a single-resource operation uses the point-operation threshold, and
everything that can fan out or page uses the non-point threshold.

### Handler contract, revised

```go
// DiagnosticsHandler observes every completed operation after its client lifetime guard is
// released: item calls, transactional batches, management calls, and each page fetched by a
// query, read-many, change-feed, or management pager. It is not called when validation fails
// before the client is acquired. It runs synchronously on the caller's goroutine, must be safe
// for concurrent calls, and must handle nil Diagnostics. The context carries the operation span
// when ClientOptions.TracingProvider is set.
DiagnosticsHandler func(context.Context, OperationDiagnostic)
```

`OperationDiagnostic` is unchanged. `Operation` now includes non-item names, and `ContainerID` can
be empty. This doubles as the extension point for application-defined emission, which the Rust
SDK provides as a handler chain. A single function remains enough in Go because the application
can compose its own fan-out. Whether to accept a slice is an open question.

What the application handler looks like after the change, for an application that wants its own
`slog` output in addition to the built-in sampled log:

```go
client, err := azcosmos.NewClient(endpoint, cred, &azcosmos.ClientOptions{
	DiagnosticsHandler: func(ctx context.Context, op azcosmos.OperationDiagnostic) {
		if op.Error == nil || op.Diagnostics == nil {
			return
		}
		slog.WarnContext(ctx, "cosmos operation failed",
			"operation", op.Operation,
			"status", op.Diagnostics.StatusCode,
			"subStatus", op.Diagnostics.SubStatus)
	},
})
```

It now fires for query pages, batch, and management failures without any change to this code.

## 4. Sampled operation log

### API

```go
// EventOperation entries describe operations that failed or crossed a [DiagnosticsThresholds]
// bound. Entries are rate limited per client.
const EventOperation log.Event = "CosmosOperation"

// DiagnosticsThresholds selects which successful operations the SDK logs. Zero fields use the
// default.
type DiagnosticsThresholds struct {
	PointOperationLatency    time.Duration // default 1s
	NonPointOperationLatency time.Duration // default 3s
	RequestCharge            float64       // default 1000
}

type ClientOptions struct {
	// ...existing fields...
	DiagnosticsThresholds *DiagnosticsThresholds
}
```

### Selection

| Condition, checked in order | `reason` | Rust log level |
| --- | --- | --- |
| The call returned an error, or diagnostics report `Failed` | `failure` | WARN |
| Point operation with `Elapsed` over the point threshold | `point_latency` | INFO |
| Other operation with `Elapsed` over the non-point threshold | `non_point_latency` | INFO |
| `TotalRequestCharge` over the charge threshold | `request_charge` | INFO |

`azcore/log` has events, not levels. The `reason` field takes the place of Rust's WARN/INFO split,
and listeners can filter on it. Operations with nil diagnostics are logged only on failure, with
`elapsed` omitted.

### Rate limit

Each client uses a fixed 60-second window of 100 entries for any reason. After those, up to 10
more failures are written from a reserve, so an outage that starts late in a busy window is still
visible. Later entries in the window are dropped, and the next window starts with one
`reason=suppressed` entry carrying the dropped count. The limits match Rust's
`DEFAULT_MAX_PER_WINDOW`, `DEFAULT_FAILURE_RESERVE`, and `DEFAULT_WINDOW`. They are fixed in the
preview.

### Format

One line of `key=value` fields followed by the summary diagnostics JSON:

```text
[CosmosOperation] reason=failure operation=ReadItem database=app container=orders status=429 subStatus=3200 elapsed=1.84s requestCharge=0 attempts=4 regions=westus2,eastus2 diagnostics={"elapsedMs":1840,...}
```

Entries never contain item IDs, partition-key values, query text, or document bodies. Database
and container names are included, as in Rust's span attributes. Diagnostics JSON uses summary
verbosity regardless of `DiagnosticsVerbosity`, so log lines stay bounded.

### Enabling it

```go
// Option 1: environment variable, prints every azcore event to stderr.
//   AZURE_SDK_GO_LOGGING=all

// Option 2: programmatic, only this event.
azlog.SetEvents(azcosmos.EventOperation)
azlog.SetListener(func(ev azlog.Event, msg string) {
	slog.Warn(msg, "event", ev)
})
```

## 5. Operation spans

```go
type ClientOptions struct {
	// ...existing fields...
	// TracingProvider creates one client span per operation or page. Nil disables tracing.
	TracingProvider tracing.Provider
}
```

V2 needs its own field because it does not embed `azcore.ClientOptions`. Applications bridge to
OpenTelemetry with `azotel.NewTracingProvider(otel.GetTracerProvider(), nil)`.

The span starts in `startObserve`, before the cgo call, and ends in `observer.end`. Its name is the
operation name. Attributes follow the Rust SDK and the OpenTelemetry database conventions:

| Attribute | Source |
| --- | --- |
| `db.system.name` | `azure.cosmosdb` |
| `db.operation.name` | Operation name |
| `db.namespace` | Database ID |
| `db.collection.name` | Container ID, when present |
| `server.address` | Account host |
| `db.response.status_code` | `Diagnostics.StatusCode` |
| `azure.cosmosdb.response.sub_status_code` | `Diagnostics.SubStatus`, when not zero |
| `azure.cosmosdb.operation.request_charge` | `Diagnostics.TotalRequestCharge` |
| `azure.cosmosdb.operation.contacted_regions` | `Diagnostics.RegionsContacted`, comma-joined |
| `error.type` | Status code, or the Go error type when no status is available |

Failed operations set `tracing.SpanStatusError`. There are no per-attempt child spans; see 7.2.

## 6. Cost, ordering, and tests

### Cost

| Configuration | Added work per operation |
| --- | --- |
| No listener, handler, or provider | One observer allocation (removable with a value type), three nil or boolean checks |
| Listener on `CosmosOperation` | Threshold comparisons, a rate-limiter atomic, and string formatting plus JSON render only for written entries |
| Tracing provider | One span start and end, about ten attributes |
| Handler | Whatever the handler does, on the caller's goroutine |

Diagnostics copying is unchanged: it already happens for every completed operation
([specification 0001][spec-0001-diagnostics]).

### Ordering and failure behavior

- `end` runs after `release()`, so the handler can still call `Client.Close`.
- A panic in the handler propagates to the caller, as it does today and in Rust.
- Logging and span failures never change the operation result.
- Pagers that fail before acquiring the client do not report, which matches item validation today.

### Tests

| Test | Kind |
| --- | --- |
| Handler fires once per query, read-many, change-feed, and management page, and for batch and management calls | Unit, with the driver stub |
| Handler sees error diagnostics and an empty `ContainerID` for database operations | Unit |
| Failure always logs; latency and charge thresholds log; values under every threshold do not | Unit, table-driven |
| Rate limiter: 100 entries, 10 reserve failures, one suppression notice with the dropped count, reset per window | Unit, with a fake clock |
| No listener: no formatting or JSON render | Unit or benchmark |
| Span attributes and error status | Unit, with a recording `tracing.Provider` |
| Injected 429 on a query appears in `CosmosOperation` and the handler | Emulator, extending [the handler test][handler-test] |

## 7. Long term

### 7.1 Driver-internal logs

The native library installs a `tracing` subscriber only when an environment variable names a level
and destination, such as `AZURE_COSMOS_DRIVER_LOG=debug` and `AZURE_COSMOS_DRIVER_LOG_FILE=path`.
The Go module adds no API. Support engineers ask customers to set the variables and attach the
file. This needs a native release, not a C ABI change. Today, native libraries write nothing even
with `RUST_LOG=trace`.

### 7.2 Per-attempt spans and metrics

`DiagnosticAttempt` has `Latency` but no start time, so Go cannot place attempts on a timeline.
This needs the ABI to expose attempt start offsets relative to the operation start. Even then:

- `azcore/tracing` cannot backdate a span: `SpanOptions` has no start time and `Span.End` takes no
  timestamp. Either azcore grows those options, or attempt spans come from an opt-in module that
  uses the OpenTelemetry API directly, as Rust's span builder does.
- `azcore` has no metrics abstraction. Operation metrics such as
  `db.client.operation.duration` would come from the same opt-in module, implemented as a
  `DiagnosticsHandler`, so the core module takes no OpenTelemetry dependency.

### 7.3 Before general availability

- Revisit `log/slog` output once azcore states a direction. A `slog` handler can already be built
  from the handler or an `azcore/log` listener.
- Consider driver-computed thresholds and selection exposed through the ABI, so every language SDK
  logs the same operations.
- Revisit configurable rate limits based on preview feedback.

## 8. Open questions

1. Should failures and threshold breaches be one event with `reason`, or two events so
   `SetEvents` can select failures only?
2. Should the rate limit be configurable in the preview, or fixed until there is feedback?
3. Should `DiagnosticsHandler` stay one function or become a slice, as Rust's handler chain is?
4. Should spans ship in the preview, or follow it as an additive change?
5. Names: `DiagnosticsThresholds` versus `LogThresholds`, and `CosmosOperation` versus
   `CosmosDiagnosticsSampled`.
6. Should management pages count as non-point operations, or should only data-plane feeds?

[adr-0004]: ../adrs/0004-emit-logs-and-spans-from-diagnostics.md
[spec-0001-diagnostics]: 0001-go-v2-ffi-design.md#diagnostics-cost-and-contract
[execute-item]: ../../container_client_item.go
[batch]: ../../container_client_batch.go
[batch-native]: ../../batch_native.go
[query-page]: ../../container_client_query.go
[read-many-page]: ../../read_many.go
[change-feed-page]: ../../container_client_change_feed.go
[management]: ../../operation_native_management.go
[management-page]: ../../management_pager.go
[handler-test]: ../../diagnostics_handler_emulator_test.go
