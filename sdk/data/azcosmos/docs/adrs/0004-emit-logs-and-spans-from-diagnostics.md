<!--
Copyright (c) Microsoft Corporation. All rights reserved.
Licensed under the MIT License.
-->

# ADR-0004 — Emit Go logs and spans from driver diagnostics

<!-- cSpell:ignore azcosmos azlog azotel cgo entrancy slog -->

**Status:** Proposed
**Date:** 2026-12-15

## Context

The Rust driver collects a diagnostics context for every operation. The Go binding copies a typed
subset of it onto `Response.Diagnostics` and `Error.Diagnostics`
([specification 0001][spec-diagnostics]). Go emits almost nothing from it today:

- Two `azcore/log` events: `CosmosDiagnostics`, when copying diagnostics fails, and
  `CosmosRouting`, when an application region is not recognized.
- `ClientOptions.DiagnosticsHandler`, which runs only for item operations. Queries, read-many,
  change feed, transactional batch, and management operations never reach it.
- No operation log, no OpenTelemetry span, no metric, and no driver-internal log. The native
  library installs no log subscriber, so driver log events are dropped.

V1 wrote request, response, retry, and query-engine `azcore/log` events and created OpenTelemetry
spans through the azcore pipeline. V2 does not use that pipeline, so none of them carry over.

Rust [ADR-0014][rust-adr-0014] separates collection from emission: the driver collects, and each
language SDK decides what to log, trace, or measure. Cross-SDK guidance for the driver-based SDKs
adds four constraints:

- No per-log-event callback from the driver into the host SDK.
- Log only failed operations or operations that cross latency or request-charge thresholds, capped
  at about 100 entries a minute so an outage cannot flood the application's logs.
- Use the language's own logging infrastructure.
- Build OpenTelemetry in the SDK from the diagnostics context. Driver-internal logs are written by
  the driver itself to stderr or a file when an environment variable enables them.

The Rust SDK implements this as an ordered [`DiagnosticsHandler` chain][rust-handler] that runs
once per operation, including query pages, with opt-in sampled-logging, tracing, and metrics
handlers. The [Python vNext preview][python-logging] logs one summary for every call or page, with
volume controlled by log level, builds per-attempt `cosmosdb.request` spans from per-attempt
summaries the driver returns, and defers metrics.

## Alternatives considered

- **Forward driver log events to Go through a cgo callback.** Rejected: it crosses the ABI on the
  hot path for every event, adds re-entrancy and panic hazards, and conflicts with the cross-SDK
  direction.
- **Keep emission in application code through `DiagnosticsHandler`.** Rejected: every application
  would reimplement sampling and rate limiting, and the handler misses every non-item operation.
- **Log every operation when logging is enabled, as Python does.** Accepted as one of two events,
  not the only behavior. `azcore/log` has no levels, so `AZURE_SDK_GO_LOGGING=all` writes every
  operation; that is less than v1 wrote under `all`, one entry per HTTP attempt.
- **A `ClientOptions` switch between every-call and sampled logging.** Rejected: `azcore/log`
  already selects output by event, and a second switch could disagree with the listener's filter.
- **Make `log/slog` the primary logger now.** Deferred: Azure SDK for Go modules log through
  `azcore/log`, and a slog surface should follow azcore guidance rather than lead it.
- **Depend on OpenTelemetry from the core module.** Deferred: azcore's `tracing.Provider` and the
  `azotel` bridge already connect to OpenTelemetry without adding the dependency.
- **Turn on the driver's own OpenTelemetry export for per-attempt spans.** Rejected: the native
  library would need its own exporter, sampler, and configuration, separate from the Go
  application's tracer provider, and its spans would not nest under the Go operation span without
  passing trace context across the native boundary. Returning attempt timing with each completion
  keeps one tracer, one sampler, and one trace in the application.
- **Have the driver compute thresholds and sampling.** Deferred: it would keep decisions identical
  across SDKs but needs new ABI. Go can apply the same rules to the copied diagnostics now.

## Decision

Go builds one internal **completion path** that runs after every operation, and attaches three
independent outputs to it. Each output is off by default and enabled separately. None needs a
driver or ABI change.

| Output | Enabled by | Phase |
| --- | --- | --- |
| P0a: `DiagnosticsHandler` on every operation | Application sets the handler | First preview |
| P0b: `CosmosOperation` and `CosmosOperationSampled` logs | Application subscribes to `azcore/log` and picks the event | First preview |
| P1: one span per operation or page | Application sets `ClientOptions.TracingProvider` | A later preview; required for GA |

1. **Completion path.** Every native operation, meaning each item call, transactional batch,
   query, read-many, change-feed, or management page, and each management call, reports its
   outcome through one internal observer after the client lifetime guard is released. With
   default options it publishes nothing.
2. **P0a.** `DiagnosticsHandler` is invoked from the completion path, so it covers every
   operation, not only items. Its signature does not change.
3. **P0b.** The completion path writes one of two `azcore/log` events, selected with
   `log.SetEvents`:
   - `CosmosOperation`: one entry for every operation or page, not rate limited, with a `reason`
     that flags failures and threshold breaches. This is what `AZURE_SDK_GO_LOGGING=all` writes,
     and it matches Python and Rust's `TracingLogHandler`.
   - `CosmosOperationSampled`: only operations that fail or cross a
     [`DiagnosticsThresholds`][spec-thresholds] bound. This follows the cross-SDK guidance and
     Rust's `SamplingLogHandler`. Each client allows 100 entries per 60 s by default,
     configurable per client, then up to 10 more failures, and reports dropped entries in one
     suppression notice, so sustained impact produces predictable volume with samples from every
     window.

   When both are enabled, only `CosmosOperation` is written, so no call is logged twice. The
   threshold defaults match Rust: 1 s for point operations, 3 s for other operations, and
   1000 RU. Applications override them per client through `ClientOptions.DiagnosticsThresholds`;
   failures always count. Pagers are judged one page at a time: thresholds are never summed
   across a logical query, whose total cost has no bound. P0b only selects what the SDK writes;
   full diagnostics stay on every response, error, handler call, and span.
4. **P1.** With a tracing provider set, the completion path opens one client span per operation
   or page with Rust's attribute names. There are no per-attempt child spans. Unlike Rust's
   tail-sampled `CosmosTracingHandler`, every operation gets a span; the application's
   OpenTelemetry sampler controls volume. Spans are not required for the first preview, but must
   ship in a preview before general availability so they are validated by real applications.
5. **Load test before preview.** The v2 load-test harness measures each configuration against the
   current branch. With default options, throughput, p99 latency, and allocations must stay within
   run-to-run noise.

**Long term,** as the driver and native API grow, the completion path picks up new data without
changing the preview API:

- **Driver-internal logs** are written by the native library to stderr or a file when an
  environment variable enables them. Go adds no API or callback for them.
- **Per-attempt spans and metrics** need the driver to record attempt timing and return it with
  each completion through the native API. Go then emits the attempt spans under its own operation
  span, from an opt-in OpenTelemetry sub-module, because azcore tracing cannot backdate spans and
  has no metrics.
- **Decision reasons, per-attempt activity IDs, and driver-computed thresholds** are copied when
  the native API exposes them, so every language SDK selects the same operations.
- **`log/slog` output** is revisited before general availability.

[Specification 0002][spec-0002] describes the completion path, examples, costs, load tests, the
limits of working outside the driver, and the path to general availability.

## Consequences and exceptions

- `DiagnosticsHandler` is called more often: once per page for pagers, and for batch and
  management operations. Handlers that assumed item-only calls must check `Operation`. This is a
  preview behavior change and must be noted in the changelog.
- The handler stays synchronous on the caller's goroutine. Slow handlers add latency; applications
  that need asynchronous processing hand off inside the handler.
- With no listener, no handler, and no tracing provider, each operation pays a few nil and boolean
  checks. With `CosmosOperationSampled`, it adds a threshold comparison, and a summary JSON render
  only for the operations that are written. With `CosmosOperation`, including
  `AZURE_SDK_GO_LOGGING=all`, every operation is formatted and written. The load test confirms or
  corrects these estimates.
- Go sees only what the driver copies, after the operation completes. Driver-internal events,
  background work, decision reasons, attempt timelines, and hanging operations stay invisible until
  the driver and native API expose them.
- Logged entries are operation summaries. V1's per-request, per-response, and per-retry events do
  not return; retries are visible as diagnostics attempts. V1 applications keep their listener and
  `AZURE_SDK_GO_LOGGING` setup, replace azcore HTTP event filters with a Cosmos event, and drop
  `Logging` body and header options, which have no v2 equivalent.
- `azcore/log` listeners are process-wide, but rate limits are per client. Many clients in one
  process can together exceed 100 `CosmosOperationSampled` entries a minute.
- Entries never contain item IDs, partition-key values, query text, or document bodies.
- This replaces the "parked pending driver log callback" position for logging: no callback is
  planned, and emission no longer waits on one.
- Changing the event names, thresholds, rate limit, or span attributes after general availability
  requires a new ADR.

## Authoritative references

- [Specification 0002, logging and diagnostics emission][spec-0002]
- [Specification 0001, diagnostics cost and contract][spec-diagnostics]
- Rust [ADR-0014][rust-adr-0014], [diagnostics contract][rust-spec-0018],
  [`DiagnosticsHandler`][rust-handler], and [sampled logging][rust-logging]
- [`azcore/log`][azcore-log] and [`azcore/tracing`][azcore-tracing]

[spec-0002]: ../specs/0002-go-v2-logging-and-diagnostics.md
[spec-thresholds]: ../specs/0002-go-v2-logging-and-diagnostics.md#5-p0b-operation-log
[python-logging]: https://github.com/Azure/azure-sdk-for-python/blob/f7650d820740a6af5333e5708953a62d3a8efbcd/sdk/cosmos/azure-cosmos/docs/api-review.md#logging
[spec-diagnostics]: ../specs/0001-go-v2-ffi-design.md#diagnostics-cost-and-contract
[rust-adr-0014]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/docs/adrs/0014-diagnostics-collection-and-emission.md
[rust-spec-0018]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/docs/specs/0018-diagnostics-contract.md
[rust-handler]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos/src/diagnostics/handler.rs
[rust-logging]: https://github.com/Azure/azure-sdk-for-rust/blob/main/sdk/cosmos/azure_data_cosmos/src/diagnostics/logging/handler.rs
[azcore-log]: ../../../../azcore/log/log.go
[azcore-tracing]: ../../../../azcore/tracing/tracing.go
