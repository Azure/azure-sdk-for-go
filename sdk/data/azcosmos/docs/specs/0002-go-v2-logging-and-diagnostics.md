<!--
Copyright (c) Microsoft Corporation. All rights reserved.
Licensed under the MIT License.
-->

# Go Cosmos V2 logging and diagnostics emission

<!-- cSpell:ignore azcosmos azidentity azlog azotel cgo slog stderr westus -->

**Status:** Proposed, see [ADR-0004][adr-0004]
**Date:** 2026-12-15

This specification describes how the v2 module turns the diagnostics it already copies from the
Rust driver into handler calls, log entries, and spans.

- [1. The design in one picture](#1-the-design-in-one-picture)
- [2. Today and after, by example](#2-today-and-after-by-example)
- [3. Completion path](#3-completion-path)
- [4. Diagnostics handler on every operation](#4-diagnostics-handler-on-every-operation)
- [5. Operation logs](#5-operation-logs)
- [6. Operation spans](#6-operation-spans)
- [7. Defaults, cost, and load testing](#7-defaults-cost-and-load-testing)
- [8. What Go cannot see from outside the driver](#8-what-go-cannot-see-from-outside-the-driver)
- [9. Growing with the driver, and rollout](#9-growing-with-the-driver-and-rollout)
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
    SP["Span<br/>if TracingProvider is set"]
    LG["Log: CosmosOperation (every call)<br/>or CosmosOperationSampled (problem calls)<br/>if an azcore/log listener subscribes"]
    HD["Handler: DiagnosticsHandler<br/>if the application sets one"]
    OP --> DRV --> COPY --> CP
    CP -- "no (default)" --> NOP
    CP -- yes --> SP --> LG --> HD
```

| Part | What it adds | Who turns it on | Needs driver change |
| --- | --- | --- | --- |
| Completion path | One internal hook after every operation | Always present; publishes nothing by default | No |
| Diagnostics handler | `DiagnosticsHandler` called for every operation, not only items | Application sets the handler | No |
| Operation logs | `CosmosOperation` log entry for every call, or rate-limited `CosmosOperationSampled` entries for problem calls | Application subscribes to `azcore/log` and picks the event | No |
| Operation spans | One span per operation or page | Application sets `TracingProvider` | No |
| Driver capabilities | Driver logs, per-attempt spans, metrics, decision reasons | See [section 9](#9-growing-with-the-driver-and-rollout) | Yes |

The diagnostics handler is the smallest change: it moves today's item-only `defer` into the
shared completion path. Release targets for each part are kept in one place,
[Rollout](#rollout), because they change as the work ships.

The outputs answer different needs. None of them limits what diagnostics exist: every response
and error still carries full `Diagnostics`.

| Need | Use |
| --- | --- |
| Inspect diagnostics for one call | `resp.Diagnostics` or `Error.Diagnostics`, as today |
| Act on every call in application code: per-tenant metrics, custom logs, alerts | Diagnostics handler |
| See every call in the logs with no code | `CosmosOperation` log event |
| See only problem calls in the logs with no code: failures, slow, or expensive calls | `CosmosOperationSampled` log event |
| See Cosmos calls inside the application's distributed traces | Operation spans |

### How azcore is used

- **Operation logs** write two `azcore/log` events, so applications keep their existing `log.SetListener`,
  `log.SetEvents`, and `AZURE_SDK_GO_LOGGING` setup and add no Cosmos-specific code.
- **Operation spans** are created through `azcore/tracing.Provider`. Applications pass
  `azotel.NewTracingProvider`, so the module takes no OpenTelemetry dependency.
- **The diagnostics handler** does not use azcore. It is a plain Go callback.
- V2 does not use the azcore HTTP pipeline, so v1's per-request and per-retry log events and
  pipeline spans do not carry over. See [coming from Go v1](#coming-from-go-v1). `azcore/log` has
  events but no levels, and azcore has no metrics API.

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

### With the handler: one handler sees every operation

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

### With operation logs: turn logging on, no code

```bash
AZURE_SDK_GO_LOGGING=all ./checkout-service
```

```text
[CosmosOperation] reason=ok operation=ReadItem database=shop container=orders status=200 elapsed=12ms requestCharge=1 attempts=1 regions=westus2 activityId=0c51e7d9-... diagnostics={...}
[CosmosOperation] reason=failure operation=QueryItems database=shop container=orders status=429 subStatus=3200 elapsed=1.84s requestCharge=0 attempts=4 regions=westus2,eastus2 activityId=7f3a0c2e-... diagnostics={...}
[CosmosOperation] reason=request_charge operation=QueryItems database=shop container=orders status=200 elapsed=410ms requestCharge=2311.4 attempts=1 regions=westus2 activityId=1b9d44a0-... diagnostics={...}
```

`all` writes one line for every operation or page, with `reason` flagging the problem calls. To
write only failures and threshold breaches, capped per client, the application selects the
sampled event:

```go
log.SetListener(func(e log.Event, msg string) { slog.Info(msg, "event", e) })
log.SetEvents(azcosmos.EventOperationSampled)
```

```text
[CosmosOperationSampled] reason=failure operation=QueryItems database=shop container=orders status=429 subStatus=3200 elapsed=1.84s requestCharge=0 attempts=4 regions=westus2,eastus2 activityId=7f3a0c2e-... diagnostics={...}
[CosmosOperationSampled] reason=request_charge operation=QueryItems database=shop container=orders status=200 elapsed=410ms requestCharge=2311.4 attempts=1 regions=westus2 activityId=1b9d44a0-... diagnostics={...}
```

### With spans: one span per operation

```go
client, err := azcosmos.NewClient(endpoint, cred, &azcosmos.ClientOptions{
	TracingProvider: azotel.NewTracingProvider(otel.GetTracerProvider(), nil),
})
```

An `HTTP GET /orders` trace now shows a `QueryItems` child span with status, sub-status, request
charge, and contacted regions as attributes.

### Coming from Go v1

V1 and v2 log through the same `azcore/log` package, so the listener code an application already
has keeps working. What changes is what one entry describes: v1 logs each HTTP attempt from the
azcore pipeline, and v2 logs each operation or page from its diagnostics.

| | Go v1 (`azcosmos`) | Go v2 (`azcosmos/v2`), this design |
| --- | --- | --- |
| Turn logging on | `log.SetListener`, or `AZURE_SDK_GO_LOGGING=all` | Same |
| Choose what is logged | `log.SetEvents(log.EventRequest, log.EventResponse, log.EventRetryPolicy, ...)` | `log.SetEvents(azcosmos.EventOperation)` or `azcosmos.EventOperationSampled` |
| One entry describes | One HTTP attempt: request, response, response error, or retry | One operation or page; its attempts are in the diagnostics summary |
| `all` for a read retried twice | Request, response, and retry lines for each of three attempts | One `CosmosOperation` line with `attempts=3` |
| Log options | `ClientOptions.Logging`: `IncludeBody`, `AllowedHeaders`, `AllowedQueryParams` | None; entries never carry bodies, item IDs, partition-key values, or query text |
| Problem calls only, capped | Not available | `CosmosOperationSampled`, with `DiagnosticsThresholds` |
| Spans | `ClientOptions.ClientOptions.TracingProvider`: one span per SDK call, plus one HTTP span per attempt | `ClientOptions.TracingProvider`: one span per operation or page; no per-attempt spans yet |
| Per-call data in code | None; custom `PerRetryPolicies` see raw HTTP | `resp.Diagnostics`, `Error.Diagnostics`, and `DiagnosticsHandler` |
| Module dependencies for this | `azcore`, plus `azotel` for spans; pure Go | Same `azcore` and `azotel`; nothing new. V2 already needs cgo and the native driver module for every call |

When moving an application from v1 to v2:

- Keep the listener and `AZURE_SDK_GO_LOGGING`. Replace `log.EventRequest`, `log.EventResponse`,
  and `log.EventRetryPolicy` filters with one of the two Cosmos events. Those azcore events still
  appear for other Azure modules in the process, such as `azidentity` token requests.
- Remove `Logging.IncludeBody` and the header and query allow lists; v2 has no HTTP pipeline to
  apply them to.
- Move code in custom pipeline policies that measured or logged Cosmos calls into
  `DiagnosticsHandler`.
- Move `TracingProvider` from the embedded `azcore.ClientOptions` to v2's `ClientOptions`.
  Dashboards built on v1's per-attempt HTTP spans need the per-attempt spans in
  [section 9](#9-growing-with-the-driver-and-rollout).

An application that uses v1 and v2 side by side, for example during migration, sends both to the
same process-wide listener: v1's HTTP events and v2's operation events. Event names keep them
apart.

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
2. **Log:** if `log.Should(EventOperation)` is true, write a `CosmosOperation` entry. Otherwise,
   if `log.Should(EventOperationSampled)` is true, evaluate thresholds and the rate limit and write
   a `CosmosOperationSampled` entry when selected. At most one entry is written per call, so a
   listener that receives both events, as `AZURE_SDK_GO_LOGGING=all` does, gets no duplicates.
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

Pagers are judged one page at a time. Each `NextPage` is its own completion, with its own elapsed
time and request charge, and is compared with the thresholds on its own. Nothing is summed across
the pages of a logical query: a cross-partition query has no bound on its total cost, so a total
threshold would be hard to reason about. A long scan of cheap pages is never flagged; one slow or
expensive page is flagged on its own. Page number and continuation state play no part in the
decision.

One page is not always one backend request. The driver may contact several partitions, or retry,
before it returns a page; those requests appear as attempts in that page's diagnostics. Judging
each backend request separately needs per-request data from the driver
([section 9](#9-growing-with-the-driver-and-rollout)).

## 4. Diagnostics handler on every operation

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

## 5. Operation logs

### API

```go
// EventOperation entries describe every completed operation or page, one entry each. The reason
// field flags failures and threshold breaches. Entries are not rate limited.
const EventOperation log.Event = "CosmosOperation"

// EventOperationSampled entries describe only operations that failed or crossed a
// [DiagnosticsThresholds] bound. Entries are rate limited per client. They are not written when
// EventOperation is also enabled, because those entries already cover every call.
const EventOperationSampled log.Event = "CosmosOperationSampled"

// DiagnosticsThresholds selects which successful operations are problem calls: they are written
// to EventOperationSampled and flagged by reason in EventOperation. It also caps how many
// EventOperationSampled entries a client writes. Zero fields use the default.
type DiagnosticsThresholds struct {
	PointOperationLatency    time.Duration // default 1s
	NonPointOperationLatency time.Duration // default 3s
	RequestCharge            float64       // default 1000
	SampledEntriesPerMinute  int           // default 100; failures have a further reserve of 10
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
| None of the above; written only to `CosmosOperation` | `ok` | INFO, from `TracingLogHandler` on its own |

`azcore/log` has events, not levels; `reason` stands in for Rust's WARN/INFO split. Operations
with nil diagnostics are flagged only on failure.

An operation that succeeds quickly after retries or a region failover is not a problem call
unless it crosses a threshold; its retries are visible only in its diagnostics attempts. Whether
such calls should also be flagged is [open question 1](#11-open-questions).

Operation logs decide only which calls the SDK writes to the log on its own. It does not reduce the
diagnostics on responses, errors, the handler, or spans.

### Choosing an event

Applications choose with `log.SetEvents`, as for any `azcore/log` event:

| Application wants | Setup | Written |
| --- | --- | --- |
| Every call | `AZURE_SDK_GO_LOGGING=all`, a listener with no `SetEvents` filter, or `SetEvents(azcosmos.EventOperation)` | `CosmosOperation`, one per call or page |
| Only problem calls, capped | Listener plus `SetEvents(azcosmos.EventOperationSampled)` | `CosmosOperationSampled`, failures and threshold breaches |
| Both events selected | `all`, or both in `SetEvents` | `CosmosOperation` only; no duplicate lines |

- **Every call is what `all` writes.** `azcore/log` has no levels, so an event cannot be hidden
  from `all`. That is acceptable: v1 under `all` wrote several lines for every HTTP attempt, so
  one line per operation is less than v1 users already see. It also matches Python, which logs
  every call when logging is on.
- **Problem calls follow the cross-SDK guidance** and Rust's `SamplingLogHandler`: thresholds, a
  rate limit, and a suppression notice.
- **Unlike Rust, enabling both does not duplicate lines.** Rust runs every registered handler, so
  registering `SamplingLogHandler` and `TracingLogHandler` together logs failures twice.
- A `ClientOptions` switch between the two modes was rejected: `azcore/log` already selects
  output by event, and a second switch could disagree with the listener's filter.

### Setting the thresholds

Thresholds are set once per client:

```go
client, err := azcosmos.NewClient(endpoint, cred, &azcosmos.ClientOptions{
	DiagnosticsThresholds: &azcosmos.DiagnosticsThresholds{
		PointOperationLatency: 200 * time.Millisecond,
		RequestCharge:         500,
		// NonPointOperationLatency and SampledEntriesPerMinute are zero, so they keep their defaults.
	},
})

// Nothing is written until a listener subscribes.
log.SetListener(func(e log.Event, msg string) { slog.Info(msg, "event", e) })
log.SetEvents(azcosmos.EventOperationSampled)
```

- A nil `DiagnosticsThresholds` uses the defaults. A zero field keeps its own default.
- The point or non-point latency threshold is chosen by the call site's `point` flag in
  [section 3](#3-completion-path). The charge threshold applies to every operation. Pagers are
  judged per page, never per logical query.
- Failures are always problem calls, whatever the thresholds.
- Thresholds also set `reason` on `CosmosOperation` entries, so an application that logs every
  call can still filter for problem calls.
- Current limitations, tracked as open questions:
  - Zero means "default". Rust treats zero as a real threshold; Go applications that want every
    call select `CosmosOperation` instead.
  - Thresholds are client-wide, so a slow analytics query and a latency-sensitive point read
    share them. A per-request override can be added later without breaking the API
    ([open question 5](#11-open-questions)).
  - There is no environment variable for thresholds, unlike `AZURE_SDK_GO_LOGGING`.

### Comparison with Go v1, Python, and Rust

"Sampled" here means tail-based sampling: the decision is made after the operation completes,
from its outcome. It is not random sampling.

| | Go v1 | Go v2, as proposed | Rust | Python vNext |
| --- | --- | --- | --- | --- |
| How logging is turned on | `azcore/log` listener, or `AZURE_SDK_GO_LOGGING=all` | Same as v1 | Register a log handler on the client builder; none by default. Output also passes the app's `tracing` subscriber filter, such as `RUST_LOG` | `enable_diagnostics_logging=True` or `logging_enable=True` |
| One entry describes | One HTTP attempt: request, response, error, or retry | One operation or page | One operation or page | One operation or page |
| Every call | Yes, several entries per attempt | `CosmosOperation` | `TracingLogHandler` on its own | Yes, always when logging is on |
| Only problem calls | No | `CosmosOperationSampled` | `SamplingLogHandler` | No |
| Volume control | Event filter; body and header allow lists | Event choice; thresholds; configurable rate limit on the sampled event | Handler choice; thresholds and rate limit configurable; WARN for failures, INFO otherwise | Log level: INFO with `enable_diagnostics_logging`, DEBUG with `logging_enable` |
| Both modes enabled | Not applicable | One entry per call | Both handlers write, so failures appear twice | Not applicable |
| Destination | `azcore/log` | `azcore/log` | `tracing` crate | Logger passed to the client, or `azure.cosmos.diagnostics` |
| Spans | One per SDK call, plus one HTTP span per attempt | One per operation or page; the app's sampler controls volume ([section 6](#6-operation-spans)) | Tail-sampled and rate limited, with one child span per attempt | One per call, plus a `cosmosdb.request` span per attempt |
| New dependency for logging or spans | None beyond `azcore`; `azotel` for spans | Same as v1 | None beyond `tracing` | None |

Sources: v1 at `sdk/data/azcosmos/v1.5.0`, the [Python vNext API review][python-logging], and
Rust's [sampled logging handler][rust-logging].

Go v2 and Python made the same move away from their previous major version: one summary per
operation instead of one entry per HTTP request and response. Go v2 offers both of Rust's logging
modes, and adds Python's every-call behavior as the `all` default.

### Rate limit

The rate limit applies only to `CosmosOperationSampled`. `CosmosOperation` is not limited,
because an application that selects it has asked for every call.

Each client uses a fixed 60-second window of 100 entries for any reason, set by
`DiagnosticsThresholds.SampledEntriesPerMinute`. After those, up to 10 more failures are written
from a reserve, so an outage that starts late in a busy window is still visible. Later entries in
the window are dropped, and the next window starts with one `reason=suppressed` entry carrying the
dropped count. Under sustained impact the volume is therefore predictable, and every window still
carries a sample of the problem calls. The defaults match Rust's `DEFAULT_MAX_PER_WINDOW`,
`DEFAULT_FAILURE_RESERVE`, and `DEFAULT_WINDOW`, and the approach matches the Spark connector's
logger, which allows a fixed number of diagnostics per interval. Rust also lets applications change
the window and reserve through `RateLimiterConfig`; Go keeps those fixed.

### Format and privacy

One line of `key=value` fields followed by summary diagnostics JSON, as in
[section 2](#with-operation-logs-turn-logging-on-no-code). Summary verbosity is always used so lines stay
bounded. Entries never contain item IDs, partition-key values, query text, or document bodies.
Database and container names are included, as in Rust's span attributes.

## 6. Operation spans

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
OpenTelemetry module in [section 9](#9-growing-with-the-driver-and-rollout).

## 7. Defaults, cost, and load testing

### Default

With default options, the completion path publishes nothing: no handler, no tracing provider, and
no `azcore/log` listener. Each operation pays only the checks that decide this. Diagnostics are
copied either way, as they are today ([specification 0001][spec-0001-diagnostics]).

| Configuration | Added work per operation |
| --- | --- |
| Default: nothing enabled | Three nil or boolean checks; the observer is a stack value |
| `CosmosOperationSampled` listener | Threshold comparisons and one atomic; formatting and JSON render only for written entries |
| `CosmosOperation` listener, including `AZURE_SDK_GO_LOGGING=all` | One line formatted and one summary JSON rendered for every operation or page |
| `TracingProvider` | One span start and end, about ten attributes |
| `DiagnosticsHandler` | Whatever the handler does, on the caller's goroutine |

### Load testing

The cost above is an estimate. Before release, the v2 load-test harness measures it
against the current branch at the same request rate:

| Scenario | Purpose | Proposed gate |
| --- | --- | --- |
| Default options, point reads and queries | Cost when nothing is enabled | Throughput, p99 latency, and allocations per operation within run-to-run noise |
| `CosmosOperationSampled` listener, healthy traffic | Cost of threshold checks when little is written | Recorded; no gate |
| `CosmosOperationSampled` listener, injected 429 storm | Rate limit holds under failure | At most 110 entries per client per minute, plus one suppression entry |
| `CosmosOperation` listener writing to a discarding sink | Cost of logging every call, as under `AZURE_SDK_GO_LOGGING=all` | Recorded and documented, so applications can choose between the two events |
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

The first four are the most useful for support and are the focus of [section 9](#9-growing-with-the-driver-and-rollout).

Until the driver exposes reasons, a sampled entry for a retried or failed-over call shows the attempt count,
the regions contacted, the final status and sub-status, and the activity ID. It does not say why
the driver retried or moved regions. Retry and failover reasons are therefore the first driver
request ([section 9](#9-growing-with-the-driver-and-rollout)).

## 9. Growing with the driver, and rollout

Go's completion path and public options are designed to stay stable as the driver grows. Each
driver capability is picked up inside the completion path without changing the public API.

```mermaid
flowchart LR
    subgraph Today["Today: Go only"]
        A["Completion path"] --> B["Handler, operation logs, spans"]
    end
    subgraph Driver["Driver and native API grow"]
        C["Log to stderr or file<br/>via environment variable"]
        D["Attempt start offsets<br/>and per-attempt activity IDs"]
        E["Decision reasons<br/>retry, failover, hedge"]
        F["Driver-computed emit reason"]
    end
    subgraph Later["With driver support"]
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
| Decision reasons per attempt | Add them to log lines, handler data, and span events | New `DiagnosticAttempt` fields |
| Native library writes its own logs when an environment variable is set | None; document the variables for support | None |
| Attempt start offsets and per-attempt activity IDs | Copy them into `DiagnosticAttempt`; build per-attempt child spans | New `DiagnosticAttempt` fields; new opt-in OpenTelemetry module, because `azcore/tracing` cannot backdate spans |
| Operation metrics | Implement `db.client.operation.duration` and related instruments as a handler in the opt-in module | New module; core API unchanged |
| Driver-computed emit reason and thresholds | Completion path uses the driver's reason instead of evaluating thresholds in Go | `DiagnosticsThresholds` is passed to the driver; behavior matches other language SDKs |
| Azure SDK guidance on `log/slog` | Add a slog adapter or option | To be decided |

### Per-attempt spans

Turning on OpenTelemetry inside the driver would not, by itself, give a Go application
per-attempt spans. The native library would need its own exporter, sampler, and configuration,
separate from the application's tracer provider. Its spans would also not nest under the Go
operation span unless trace context crossed the native boundary on every call.

Instead, the driver records each attempt's start time, duration, and activity ID and returns them
with the completion. Go builds the attempt spans as children of its own operation span, so they go
through the application's tracer provider and sampler and land in one trace. This needs driver
and native API changes in addition to the Go work.

Timing needs care. The operation span is live: azcore starts it before the call and ends it after.
Attempt spans are built afterward from driver-reported times, which azcore cannot backdate, so
they come from the opt-in OpenTelemetry module. Driver times must also be expressed as offsets
from the start of the operation so that they line up with the Go span's clock.

### Rollout

This is the only part of the specification that tracks release timing. Update or remove it as
each part ships.

| Part | Target | Status |
| --- | --- | --- |
| Completion path and diagnostics handler | First preview | Implemented in [#28254][handler-pr] |
| Operation logs | First preview, so failures, slow calls, and expensive calls are visible to support from the first release | Proposed |
| Operation spans | A later preview, before GA, so applications validate spans before the API is stable | Proposed |
| Driver capabilities | As the driver and native API ship them; retry and failover reasons first | Not started |

GA readiness for this area means:

- The diagnostics handler and operation logs shipped, with load-test results recorded.
- Operation spans shipped in a preview before GA.
- Driver log file support documented once the native library ships it.
- The open questions in section 11 resolved.

## 10. Tests

| Test | Kind |
| --- | --- |
| Handler fires once per query, read-many, change-feed, and management page, and for batch and management calls | Unit, with the driver stub |
| Handler sees error diagnostics and an empty `ContainerID` for database operations | Unit |
| Nothing is formatted, rendered, or allocated when no output is enabled | Unit and benchmark |
| Failures always log; latency and charge thresholds log; values under every threshold do not | Unit, table-driven |
| `CosmosOperation` writes every call with the right `reason`, including `ok`; with both events enabled, no `CosmosOperationSampled` entry is written | Unit |
| Rate limiter: 100 entries by default or the configured `SampledEntriesPerMinute`, 10 reserve failures, one suppression entry with the dropped count, reset per window | Unit, with a fake clock |
| A query whose pages are each under the thresholds is never flagged, however many pages it has; one slow or expensive page is flagged on its own | Unit |
| Span attributes and error status | Unit, with a recording `tracing.Provider` |
| Injected 429 on a query appears in both log events and the handler | Emulator, extending [the handler test][handler-test] |
| Load-test scenarios in section 7 | Load test |

## 11. Open questions

1. Should an operation that succeeds after retries or a region failover be flagged, for example
   `reason=retried`, even when it is under every threshold? Today such calls are logged only when
   they fail or cross a threshold.
2. Should `CosmosOperationSampled` be on by default? `azcore/log` writes nothing
   until the application sets a listener, so on-by-default would need a fallback such as stderr.
3. Should `DiagnosticsHandler` stay one function or become a slice, like Rust's handler chain?
4. Names: `DiagnosticsThresholds` versus `LogThresholds`, and `CosmosOperation` and
   `CosmosOperationSampled` versus other event names.
5. Should thresholds have a per-request override, an environment variable, or both?
6. Which driver capabilities in section 9 should we request first? The proposed order is retry
   and failover reasons, then attempt timing and activity IDs, then the driver log file.
7. Python builds per-attempt `cosmosdb.request` spans from a per-attempt summary the driver
   returns. What does that summary contain, such as start time and activity ID, and can the Go
   native API expose the same data for per-attempt spans?

[handler-pr]: https://github.com/Azure/azure-sdk-for-go/pull/28254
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
