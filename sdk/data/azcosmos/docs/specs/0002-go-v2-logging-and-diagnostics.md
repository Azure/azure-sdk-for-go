<!--
Copyright (c) Microsoft Corporation. All rights reserved.
Licensed under the MIT License.
-->

# Go Cosmos V2 logging and diagnostics emission

<!-- cSpell:ignore azcosmos azlog azotel cgo slog stderr westus -->

**Status:** Proposed, see [ADR-0004][adr-0004]
**Date:** 2026-12-15

This specification describes how the v2 module turns the diagnostics it already copies from the
Rust driver into handler calls, log entries, and spans.

- [1. The design in one picture](#1-the-design-in-one-picture)
- [2. Today and after, by example](#2-today-and-after-by-example)
- [3. Completion path](#3-completion-path)
- [4. P0a: diagnostics handler on every operation](#4-p0a-diagnostics-handler-on-every-operation)
- [5. P0b: sampled operation log](#5-p0b-sampled-operation-log)
- [6. P1: operation spans](#6-p1-operation-spans)
- [7. Defaults, cost, and load testing](#7-defaults-cost-and-load-testing)
- [8. What Go cannot see from outside the driver](#8-what-go-cannot-see-from-outside-the-driver)
- [9. Path to general availability](#9-path-to-general-availability)
- [10. Tests](#10-tests)
- [11. Open questions](#11-open-questions)

## 1. The design in one picture

One internal **completion path** runs after every operation. It feeds three **independent
outputs**. Each output is off by default and is turned on separately; none depends on another.

```mermaid
flowchart TD
    OP["Any operation<br/>item, batch, query page, read-many page,<br/>change-feed page, management call or page"]
    DRV["Rust driver<br/>retries, hedging, failover"]
    COPY["Go copies typed Diagnostics<br/>(exists today)"]
    CP{"Completion path<br/>any output enabled?"}
    NOP["Return. Nothing published."]
    SP["P1: span<br/>if TracingProvider is set"]
    LG["P0b: CosmosOperation log<br/>if an azcore/log listener subscribes"]
    HD["P0a: DiagnosticsHandler<br/>if the application sets one"]
    OP --> DRV --> COPY --> CP
    CP -- "no (default)" --> NOP
    CP -- yes --> SP --> LG --> HD
```

| Step | What it adds | Who turns it on | Needs driver change | Phase |
| --- | --- | --- | --- | --- |
| Completion path | One internal hook after every operation | Always present; publishes nothing by default | No | Preview |
| P0a | `DiagnosticsHandler` called for every operation, not only items | Application sets the handler | No | Preview |
| P0b | Sampled, rate-limited `CosmosOperation` log entries | Application subscribes to `azcore/log` | No | Preview |
| P1 | One span per operation or page | Application sets `TracingProvider` | No | Preview or just after |
| Later | Driver logs, per-attempt spans, metrics | See [section 9](#9-path-to-general-availability) | Yes | Before or after GA |

P0a and P0b can ship separately. P0a is the smallest change: it moves today's item-only `defer`
into the shared completion path.

The outputs answer different needs. None of them limits what diagnostics exist: every response
and error still carries full `Diagnostics`.

| Need | Use |
| --- | --- |
| Inspect diagnostics for one call | `resp.Diagnostics` or `Error.Diagnostics`, as today |
| See every call, with application code: per-tenant metrics, custom logs, alerts | P0a handler |
| Get problem calls in the logs with no code: failures, slow, or expensive calls | P0b log |
| See Cosmos calls inside the application's distributed traces | P1 spans |

### How azcore is used

- **P0b** writes through `azcore/log`, so applications keep their existing `log.SetListener` and
  `AZURE_SDK_GO_LOGGING` setup and add no Cosmos-specific code.
- **P1** creates spans through `azcore/tracing.Provider`. Applications pass
  `azotel.NewTracingProvider`, so the module takes no OpenTelemetry dependency.
- **P0a** does not use azcore. It is a plain Go callback.
- V2 does not use the azcore HTTP pipeline, so v1's per-request and per-retry log events and
  pipeline spans do not carry over. `azcore/log` has events but no levels, and azcore has no
  metrics API.

## 2. Today and after, by example

### Today

| Signal | Available today |
| --- | --- |
| `Response.Diagnostics` and `Error.Diagnostics` | Yes, on every operation |
| `DiagnosticsHandler` | Item operations only |
| Operation log | No. Only `CosmosDiagnostics` (diagnostics copy failed) and `CosmosRouting` (unknown region) |
| Span | No |
| Driver-internal log | No. Driver events are dropped |

To see a slow query today, the application inspects every page itself:

```go
pager := container.NewQueryItemsPager("SELECT * FROM c WHERE c.status = 'open'", pk, nil)
for pager.More() {
	page, err := pager.NextPage(ctx)
	var cosmosErr *azcosmos.Error
	switch {
	case errors.As(err, &cosmosErr):
		logDiagnostics(cosmosErr.Diagnostics) // the application's own helper
		return err
	case err != nil:
		return err
	}
	if page.Diagnostics != nil && page.Diagnostics.Elapsed > 3*time.Second {
		logDiagnostics(page.Diagnostics)
	}
	// ...use page...
}
```

The same code is repeated for read-many, change feed, batch, and management calls, and the
application writes its own sampling and rate limiting.

### After P0a: one handler sees every operation

```go
client, err := azcosmos.NewClient(endpoint, cred, &azcosmos.ClientOptions{
	DiagnosticsHandler: func(ctx context.Context, op azcosmos.OperationDiagnostic) {
		d := op.Diagnostics
		if d == nil {
			return
		}
		tenant := tenantFromContext(ctx) // the application's own context value
		ruSpent.WithLabelValues(tenant, op.Operation).Add(d.TotalRequestCharge)
		if d.StatusCode == 429 {
			throttled.WithLabelValues(tenant, op.ContainerID).Inc()
		}
	},
})
```

Query pages, change-feed pages, batches, and management calls now reach this handler without any
per-call code. The application owns what happens to the data: metrics, its own logs, or alerts.

### After P0b: turn logging on, no code

```bash
AZURE_SDK_GO_LOGGING=all ./checkout-service
```

```text
[CosmosOperation] reason=failure operation=QueryItems database=shop container=orders status=429 subStatus=3200 elapsed=1.84s requestCharge=0 attempts=4 regions=westus2,eastus2 activityId=7f3a0c2e-... diagnostics={...}
[CosmosOperation] reason=request_charge operation=QueryItems database=shop container=orders status=200 elapsed=410ms requestCharge=2311.4 attempts=1 regions=westus2 activityId=1b9d44a0-... diagnostics={...}
```

Only failures and threshold breaches are written, capped per client.

### After P1: one span per operation

```go
client, err := azcosmos.NewClient(endpoint, cred, &azcosmos.ClientOptions{
	TracingProvider: azotel.NewTracingProvider(otel.GetTracerProvider(), nil),
})
```

An `HTTP GET /orders` trace now shows a `QueryItems` child span with status, sub-status, request
charge, and contacted regions as attributes.

## 3. Completion path

```go
// observer is created after acquire() and ended exactly once, after release().
type observer struct {
	client      *Client
	operation   string // "ReadItem", "QueryItems", "ExecuteTransactionalBatch", "CreateContainer", ...
	databaseID  string
	containerID string // empty for account and database operations
	point       bool   // selects the latency threshold
	span        tracing.Span
	ctx         context.Context
}

func (c *Client) startObserve(ctx context.Context, op, db, container string, point bool) observer
func (o *observer) end(diagnostics *Diagnostics, activityID string, err error)
```

`end` takes diagnostics from `*Error` when the call failed, otherwise from the response, as
`executeItem` does today. It then checks each output and returns early when none is enabled:

1. **Span:** end it, if `TracingProvider` is set.
2. **Log:** evaluate thresholds and the rate limit, if `log.Should(EventOperation)` is true.
3. **Handler:** call it, if `DiagnosticsHandler` is set.

The span ends first so the handler's own duration is not counted as operation latency. The handler
runs last so it can use the span from `ctx` to correlate its own output.

| Call site | Operation name | `point` |
| --- | --- | --- |
| [`executeItem`][execute-item] | Item kind name, unchanged | true |
| [`ExecuteTransactionalBatch`][batch] | `ExecuteTransactionalBatch` | false |
| [`QueryItemsPager.NextPage`][query-page] | `QueryItems`, per page; the first page includes setup diagnostics | false |
| [`ReadManyItemsPager.NextPage`][read-many-page] | `ReadManyItems`, per page | false |
| [`ChangeFeedPager.NextPage`][change-feed-page] | `ReadChangeFeed`, per page | false |
| [`executeManagement`][management] | Management operation name, such as `CreateContainer` | true |
| [`ManagementPager.NextPage`][management-page] | Feed name, such as `QueryContainers`, per page | false |

A single-resource operation uses the point-operation threshold. Operations that can fan out or
page use the non-point threshold, matching Rust.

## 4. P0a: diagnostics handler on every operation

The API is unchanged. The documentation and behavior widen:

```go
// DiagnosticsHandler observes every completed operation after its client lifetime guard is
// released: item calls, transactional batches, management calls, and each page fetched by a
// query, read-many, change-feed, or management pager. It is not called when validation fails
// before the client is acquired. It runs synchronously on the caller's goroutine, must be safe
// for concurrent calls, and must handle nil Diagnostics. The context carries the operation span
// when ClientOptions.TracingProvider is set.
DiagnosticsHandler func(context.Context, OperationDiagnostic)
```

- `OperationDiagnostic.Operation` gains non-item names; `ContainerID` can be empty.
- Handlers that assumed item-only calls must check `Operation`. The changelog records this.
- The handler is the application's extension point, which Rust provides as a handler chain. One
  function is enough for Go because the application can fan out inside it.
- A panic in the handler propagates to the caller, as it does today and in Rust.

## 5. P0b: sampled operation log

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

`azcore/log` has events, not levels; `reason` stands in for Rust's WARN/INFO split. Operations
with nil diagnostics are logged only on failure.

P0b decides only which calls the SDK writes to the log on its own. It does not reduce the
diagnostics on responses, errors, the handler, or spans.

### Setting the thresholds

Thresholds are set once per client:

```go
client, err := azcosmos.NewClient(endpoint, cred, &azcosmos.ClientOptions{
	DiagnosticsThresholds: &azcosmos.DiagnosticsThresholds{
		PointOperationLatency: 200 * time.Millisecond,
		RequestCharge:         500,
		// NonPointOperationLatency is zero, so it keeps the 3s default.
	},
})

// Nothing is written until a listener subscribes.
log.SetListener(func(e log.Event, msg string) { slog.Info(msg, "event", e) })
log.SetEvents(azcosmos.EventOperation)
```

- A nil `DiagnosticsThresholds` uses the defaults. A zero field keeps its own default.
- The point or non-point latency threshold is chosen by the call site's `point` flag in
  [section 3](#3-completion-path). The charge threshold applies to every operation.
- Failures are always logged, whatever the thresholds.
- Limitations in the preview, tracked as open questions:
  - Zero means "default", so thresholds cannot express "log every call". Rust treats zero as a
    real threshold. See [comparison with Python and Rust](#comparison-with-python-and-rust).
  - Thresholds are client-wide, so a slow analytics query and a latency-sensitive point read
    share them. A per-request override can be added later without breaking the API.
  - There is no environment variable for thresholds, unlike `AZURE_SDK_GO_LOGGING`.

### Comparison with Python and Rust

"Sampled" here means tail-based sampling: the decision is made after the operation completes,
from its outcome. It is not random sampling, and successful operations under every threshold
are never logged.

| | Python vNext | Rust | Go P0b, as proposed |
| --- | --- | --- | --- |
| How logging is turned on | Client options | Register a handler on the client builder; none by default | Subscribe an `azcore/log` listener |
| Which calls are logged | Every call: one summary per call or page; retries are not separate entries | Application chooses: `SamplingLogHandler` logs failures and threshold breaches; `TracingLogHandler` on its own logs every call | Failures and threshold breaches |
| Volume control | Log level: INFO with `enable_diagnostics_logging`, DEBUG with `logging_enable` | Choice of handler; thresholds and rate limit configurable; WARN for failures, INFO otherwise | Thresholds; fixed rate limit |
| Destination | Logger passed to the client, or `azure.cosmos.diagnostics` | `tracing` crate | `azcore/log` |

Sources: the [Python vNext API review][python-logging] and Rust's
[sampled logging handler][rust-logging].

Go P0b matches Rust's `SamplingLogHandler`. Go has no equivalent of logging every call, because
`azcore/log` has no levels: an every-call event would print every operation whenever an
application sets `AZURE_SDK_GO_LOGGING=all`. Applications that want every call today use the P0a
handler.

An option for parity with both SDKs is two events, selected with `log.SetEvents`:

| Event | Writes | Parity |
| --- | --- | --- |
| `CosmosOperationSampled` | Failures and threshold breaches, rate limited | Rust `SamplingLogHandler` |
| `CosmosOperation` | One summary for every call or page; not written unless explicitly selected | Python; Rust `TracingLogHandler` on its own |

This is [open question 2](#11-open-questions).

### Rate limit

Each client uses a fixed 60-second window of 100 entries for any reason. After those, up to 10
more failures are written from a reserve, so an outage that starts late in a busy window is still
visible. Later entries in the window are dropped, and the next window starts with one
`reason=suppressed` entry carrying the dropped count. The limits match Rust's
`DEFAULT_MAX_PER_WINDOW`, `DEFAULT_FAILURE_RESERVE`, and `DEFAULT_WINDOW`. Rust lets
applications change them through `RateLimiterConfig`; Go fixes them in the preview
([open question 3](#11-open-questions)).

### Format and privacy

One line of `key=value` fields followed by summary diagnostics JSON, as in
[section 2](#after-p0b-turn-logging-on-no-code). Summary verbosity is always used so lines stay
bounded. Entries never contain item IDs, partition-key values, query text, or document bodies.
Database and container names are included, as in Rust's span attributes.

## 6. P1: operation spans

```go
type ClientOptions struct {
	// ...existing fields...
	// TracingProvider creates one client span per operation or page. Nil disables tracing.
	TracingProvider tracing.Provider
}
```

V2 needs its own field because it does not embed `azcore.ClientOptions`. The span starts before
the native call and ends in the completion path. Its name is the operation name.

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

Failed operations set `tracing.SpanStatusError`. There are no per-attempt child spans; see
[section 8](#8-what-go-cannot-see-from-outside-the-driver).

This differs from Rust's `CosmosTracingHandler`, which is tail-sampled like its log handler: it
emits only for failed or threshold-breaching operations, rate limited, as a span tree backdated
after completion with one child span per attempt. Go starts a live span for every operation
because `azcore/tracing` cannot backdate spans and the native API has no attempt start times;
applications reduce volume with their OpenTelemetry sampler. Matching Rust needs the opt-in
OpenTelemetry module in [section 9](#9-path-to-general-availability).

## 7. Defaults, cost, and load testing

### Default

With default options, the completion path publishes nothing: no handler, no tracing provider, and
no `azcore/log` listener. Each operation pays only the checks that decide this. Diagnostics are
copied either way, as they are today ([specification 0001][spec-0001-diagnostics]).

| Configuration | Added work per operation |
| --- | --- |
| Default: nothing enabled | Three nil or boolean checks; the observer is a stack value |
| `CosmosOperation` listener | Threshold comparisons and one atomic; formatting and JSON render only for written entries |
| `TracingProvider` | One span start and end, about ten attributes |
| `DiagnosticsHandler` | Whatever the handler does, on the caller's goroutine |

### Load testing

The cost above is an estimate. Before the preview ships, the v2 load-test harness measures it
against the current branch at the same request rate:

| Scenario | Purpose | Proposed gate |
| --- | --- | --- |
| Default options, point reads and queries | Cost when nothing is enabled | Throughput, p99 latency, and allocations per operation within run-to-run noise |
| `CosmosOperation` listener, healthy traffic | Cost of threshold checks when little is written | Recorded; no gate |
| `CosmosOperation` listener, injected 429 storm | Rate limit holds under failure | At most 110 entries per client per minute, plus one suppression entry |
| Handler that increments a counter | Cost of the widened handler | Recorded; no gate |
| `TracingProvider` with `azotel` and a no-op exporter | Cost of spans | Recorded; no gate |

Results are added to this section and to the PR that implements each phase.

## 8. What Go cannot see from outside the driver

All of this design runs in Go **after** the driver returns, using only the fields the native API
copies. Anything the driver decides or observes internally, and does not copy, is invisible to it.

| Gap | Why Go cannot see it | Example of what a customer misses |
| --- | --- | --- |
| Driver-internal events | No log sink across the native boundary | Connection pool churn, DNS or TLS retries, partition map and account metadata refreshes |
| Background work not tied to an operation | The completion path runs only for operations | Region health probes and cache refreshes between requests |
| Why the driver decided something | Diagnostics record outcomes, not reasons | Why it retried, failed over, or started a hedge |
| Attempt timeline | Attempts carry `Latency` but no start time | Whether two attempts overlapped as hedges; per-attempt spans |
| Per-attempt activity IDs | Only the final response's activity ID is copied | Matching each retry to a service-side trace |
| Transport phases | Not in the native API | Connect, time to first byte, and body transfer times |
| Compacted attempts | The driver drops older records | Early attempts of a long retry storm |
| Hanging or canceled operations | The completion path runs at completion | An operation stuck in retries until its context is canceled; canceled calls can have nil diagnostics |

The first four are the most useful for support and are the focus of the GA path below.

## 9. Path to general availability

Go's completion path and public options are designed to stay stable as the driver grows. Each
driver capability is picked up inside the completion path without changing the preview API.

```mermaid
flowchart LR
    subgraph Preview["Preview: Go only"]
        A["Completion path"] --> B["Handler, sampled log, spans"]
    end
    subgraph Driver["Driver and native API grow"]
        C["Log to stderr or file<br/>via environment variable"]
        D["Attempt start offsets<br/>and per-attempt activity IDs"]
        E["Decision reasons<br/>retry, failover, hedge"]
        F["Driver-computed emit reason"]
    end
    subgraph GA["GA"]
        G["Support: driver log file"]
        H["Per-attempt spans and metrics<br/>opt-in OpenTelemetry module"]
        I["Richer log lines and handler data"]
        J["Same selection in every language SDK"]
    end
    C --> G
    D --> H
    E --> I
    F --> J
    B --> H
    B --> I
```

| Driver capability | Go change | Public API impact |
| --- | --- | --- |
| Native library writes its own logs when an environment variable is set | None; document the variables for support | None |
| Attempt start offsets and per-attempt activity IDs | Copy them into `DiagnosticAttempt`; build per-attempt child spans | New `DiagnosticAttempt` fields; new opt-in OpenTelemetry module, because `azcore/tracing` cannot backdate spans |
| Operation metrics | Implement `db.client.operation.duration` and related instruments as a handler in the opt-in module | New module; core API unchanged |
| Decision reasons per attempt | Add them to log lines, handler data, and span events | New `DiagnosticAttempt` fields |
| Driver-computed emit reason and thresholds | Completion path uses the driver's reason instead of evaluating thresholds in Go | `DiagnosticsThresholds` is passed to the driver; behavior matches other language SDKs |
| Azure SDK guidance on `log/slog` | Add a slog adapter or option | To be decided |

GA readiness for this area means:

- P0a and P0b shipped, with load-test results recorded.
- P1 shipped, or explicitly deferred with a dated plan.
- Driver log file support documented once the native library ships it.
- The open questions in section 11 resolved.

## 10. Tests

| Test | Kind |
| --- | --- |
| Handler fires once per query, read-many, change-feed, and management page, and for batch and management calls | Unit, with the driver stub |
| Handler sees error diagnostics and an empty `ContainerID` for database operations | Unit |
| Nothing is formatted, rendered, or allocated when no output is enabled | Unit and benchmark |
| Failures always log; latency and charge thresholds log; values under every threshold do not | Unit, table-driven |
| Rate limiter: 100 entries, 10 reserve failures, one suppression entry with the dropped count, reset per window | Unit, with a fake clock |
| Span attributes and error status | Unit, with a recording `tracing.Provider` |
| Injected 429 on a query appears in `CosmosOperation` and the handler | Emulator, extending [the handler test][handler-test] |
| Load-test scenarios in section 7 | Load test |

## 11. Open questions

1. Should P0a and P0b ship together, or P0a first?
2. Sampled logging only, or also a second event that logs every call, as Python does and as Rust
   allows? See [comparison with Python and Rust](#comparison-with-python-and-rust).
3. Should the rate limit be configurable in the preview?
4. Should `DiagnosticsHandler` stay one function or become a slice, like Rust's handler chain?
5. Should spans ship in the preview or just after?
6. Names: `DiagnosticsThresholds` versus `LogThresholds`, and `CosmosOperation` versus
   `CosmosDiagnosticsSampled`.
7. Which driver capabilities in section 9 should we request first: the log file, or attempt
   start offsets?
8. Should thresholds have a per-request override, an environment variable, or both?
9. Python builds per-attempt `cosmosdb.request` spans from a per-attempt summary the driver
   returns. What does that summary contain, such as start time and activity ID, and can the Go
   native API expose the same data for per-attempt spans?

[adr-0004]: ../adrs/0004-emit-logs-and-spans-from-diagnostics.md
[spec-0001-diagnostics]: 0001-go-v2-ffi-design.md#diagnostics-cost-and-contract
[execute-item]: ../../container_client_item.go
[batch]: ../../container_client_batch.go
[query-page]: ../../container_client_query.go
[read-many-page]: ../../read_many.go
[change-feed-page]: ../../container_client_change_feed.go
[management]: ../../operation_native_management.go
[management-page]: ../../management_pager.go
[handler-test]: ../../diagnostics_handler_emulator_test.go
[python-logging]: https://github.com/Azure/azure-sdk-for-python/blob/f7650d820740a6af5333e5708953a62d3a8efbcd/sdk/cosmos/azure-cosmos/docs/api-review.md#logging
[rust-logging]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos/src/diagnostics/logging/handler.rs
