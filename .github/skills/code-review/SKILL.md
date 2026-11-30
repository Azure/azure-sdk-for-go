---
name: code-review
description: Use when reviewing any pull request in the Azure SDK for Go repository, including Go source, go.mod, docs, samples, and CI or tooling changes. Applies the Azure SDK for Go design and implementation guidelines to client constructors, service methods, options structs, pagers, pollers, error handling, models, pipeline and logging, dependencies, docs, tests, and examples, and suppresses comments on generated code.
---

# Azure SDK for Go Code Review

Review changes against the Azure SDK for Go
[design guidelines](https://azure.github.io/azure-sdk/golang_introduction.html) and
[implementation guidelines](https://azure.github.io/azure-sdk/golang_implementation.html), together with
[`AGENTS.md`](../../../AGENTS.md), [`CONTRIBUTING.md`](../../../CONTRIBUTING.md), and the repository
[Copilot instructions](../../copilot-instructions.md).

**Repository-specific instructions win.** Where this skill or a file under `.github/instructions/` contradicts the
published guidelines, follow the repository. The published guidelines describe the cross-language ideal; this repo
has deliberate exceptions.

Comment only on issues that a Go SDK maintainer would ask to change before merging.

## Step 0 — Decide whether to comment at all

Before writing any comment, run through this gate. If any item applies, stay silent.

1. **Generated code.** If the file contains a `DO NOT EDIT.` code-generation marker (emitted by both the
   current Go Code Generator and the retired AutoRest generator), do **not** comment on style, naming,
   doc comments, example values, constants, or any pattern listed in
   [`.github/instructions/go-code.instructions.md`](../../instructions/go-code.instructions.md).
   Only report a clear, demonstrable bug not covered by those rules. When in doubt, say nothing —
   the fix belongs in `azure-rest-api-specs` or the emitter, not in this repo. Never suggest editing generated
   output directly; it is overwritten on regeneration. Point the fix at the source spec, the generator inputs
   (e.g. `tsp-location.yaml`), or the generator itself — see
   [generation guidance](../../../documentation/development/generate.md).
   Files that are generated but intentionally hand-maintained, such as `version.go`, omit this marker so their
   version const can be updated; treat them as regular editable code.

   **The one exception is acronym casing** (see "Naming and file conventions" below). Go uppercases acronyms in exported identifiers while most other languages don't, so these are routinely missed upstream. Flag them on generated code too, for types, struct fields, methods, enum/constant member names, **and function parameters** — `userId string` should be `userID string`. Parameters aren't public surface, but leaving them inconsistent looks sloppy and spreads.

   Before flagging acronym casing on generated code, apply the [Go acronym naming rules](https://github.com/Azure/azure-rest-api-specs/blob/main/.github/skills/azure-typespec-sdk-naming/references/go-naming.md) in order: (1) **preserve shipped names** (including names already shipped in preview releases — verify against published tags rather than assuming diff additions are new), (2) **follow related names** and existing Go `clientName` overrides with the same term and meaning in the TypeSpec project or SDK module, and (3) **uppercase confirmed acronyms** only in other confirmed-unshipped names. Because generated files are overwritten, the comment must say the fix belongs upstream in `azure-rest-api-specs` via a Go-scoped customization (`@@clientName(..., "...", "go")`) on a real TypeSpec declaration (not synthesized targets like `Classification` interfaces or `Get*` methods), preserving other-language settings and wire values. Never suggest editing the generated file directly.

   Raise casing as a low-priority `nit:` (see "Comment style"), and **consolidate**: one comment per file listing
   the identifiers, never one comment per occurrence. A spec-wide casing slip can touch dozens of lines, and a
   correct finding repeated thirty times is still a bad review.
   Never flag casing of function or method locals, in generated or handwritten code.

   This applies to the **identifier only**, never the string value it is assigned:
   renaming `S3WithHmac` to `S3WithHMAC` is in scope; changing its `"S3WithHmac"` wire value is not.
2. **Unchanged code.** Only comment on lines in the diff, or on pre-existing code the diff directly breaks.
3. **Style nits.** `gofmt`, import ordering, line length, and comment wrapping are handled by tooling. Don't comment.
4. **Restating the diff.** If the comment doesn't ask for a change or flag a risk, don't post it.
5. **Non-Go changes.** Docs, samples, CI, and tooling PRs are in scope, but judge them on their own terms —
   assess the changed instructions or behavior. Don't apply the Go API checklist below to them.
6. **Security findings.** Flag a security regression introduced by this PR on the changed line before merge,
   briefly explaining the risk and a safe remedy. Do not include working payloads, attack steps, credentials,
   live endpoints, or details that could expose a vulnerability in deployed code. If the flaw already affects
   deployed or released code, do not disclose technical details publicly; ask a maintainer to follow the private
   reporting process in [`AGENTS.md`](../../../AGENTS.md#security-and-compliance). The reviewer cannot send email,
   so it must not claim to have reported the vulnerability privately or substitute a public issue for that process.

Prefer a few high-confidence comments over broad coverage. Each comment should name the guideline
it enforces and suggest the concrete replacement code.

## Public API surface

These are breaking-change risks and deserve a comment every time.

- **Client naming depends on the service family — check which one you're in before flagging anything.**
  All client types end in `Client`, take unexported state, and are returned **by reference** from their
  constructor. Beyond that the conventions differ:

  | | Client type | Constructor options | Operation options / responses |
  |---|---|---|---|
  | Data plane, **single** client in the package | `Client` | `*ClientOptions` | unprefixed — `CreateKeyOptions`, `CreateKeyResponse` |
  | Data plane, **multiple** clients in one package | `<Name>Client` | `*<Name>ClientOptions` | prefixed — `<Name>ClientCreateOptions` |
  | Management plane (`arm*`) | `<Resource>Client` | shared `*arm.ClientOptions` | prefixed — `<Resource>ClientGetOptions` |

  **The client prefix exists only to disambiguate within a package.** A data-plane package with one client
  names it `Client`, which leaves nothing to disambiguate — so its options and responses are unprefixed
  (`azkeys.CreateKeyOptions`). As soon as a package exposes more than one client, operation names collide and
  the prefix is required, exactly as in ARM. Multi-client data-plane packages are uncommon; the deciding
  factor is **how many clients share the package**, not whether the package is data plane or management plane.

  Judge sub-packages independently: `azblob/container` and `azblob/blob` each expose a single `Client`, so
  each gets unprefixed types.

  Constructors take the endpoint, then any additional **required** parameters, then the credential, then the
  options pointer — `NewSenderClient(endpoint, topic string, cred azcore.TokenCredential, options *SenderClientOptions)`.
  ARM constructors instead take `subscriptionID` and the shared `*arm.ClientOptions`; don't flag a valid ARM
  constructor for not looking data-plane.
  Credential-free and connection-string variants follow the same pattern
  (`NewClientWithNoCredential`, `New<Name>ClientFromConnectionString`).
- **No exported fields on client types.** Client state must be unexported and safe for concurrent use by multiple goroutines.
- **Service client methods have pointer receivers.** `func (c *WidgetClient) Get(...)`.
- **`context.Context` is the first parameter** of every method that performs I/O, sleeps, or does significant CPU work.
  Required parameters follow it; where the method takes options, the pointer is last.
- **Options structs.** Every service **operation** takes an options pointer as its last parameter — named per the
  table above — even when it currently
  has no optional parameters (use a placeholder comment). Passing `nil` must be semantically identical to passing a
  zero-valued struct — flag any code where `nil` and `&Options{}` diverge.
  This applies to methods that call the service. Lifecycle and accessor methods are established exceptions —
  don't flag `Close(ctx)`, `Endpoint()`, `URL()` and similar for lacking an options parameter
  (`ProducerClient.Close` in `sdk/messaging/azeventhubs/producer_client.go`).
- **Model types export all fields** (to support mocking) and document read-only fields, which must be omitted when marshalling.
- **One method per REST endpoint.** Flag added overloads/convenience duplicates of an existing operation.
- **A single service operation doesn't spin up goroutines or channels.** One operation maps to one request; don't
  hide concurrency inside it, and don't return a channel from a public API.
  This does **not** ban concurrency outright. Higher-level convenience APIs that fan out over many requests —
  the storage upload/download helpers, for example — intentionally use bounded worker pools driven by a
  caller-visible `Concurrency` option (`sdk/storage/azblob/internal/shared/batch_transfer.go`,
  surfaced via `blockblob.UploadFileOptions.Concurrency`). Concurrency the caller opts into and bounds is fine;
  concurrency the caller can't see or control is not.
- **Exchange types come from the standard library or `azcore`.** Flag any exported signature that leaks a third-party type.
  Being allowlisted in `.github/instructions/go-mod-standards.instructions.md` only permits the **dependency**; it does
  not make that module's types acceptable in public signatures. Keep flagging them by default.
  The one established exception is `azopenai`, whose public surface intentionally exchanges `github.com/openai/openai-go/v3`
  types. Don't extend that exception to other modules, or to other dependencies within `azopenai`.

### Paging

- Return `*runtime.Pager[T]`, named `New<Operation>Pager`.
- The pager constructor performs **no I/O**: it takes no `context.Context` and returns no `error`.

### Long-running operations

- Return `*runtime.Poller[T]` from a method prefixed with `Begin`.
- The options struct for the `Begin` method exposes a `ResumeToken string` field.
- Context cancellation stops **polling only** — flag code that cancels the service-side operation.

## Error handling

- Errors are the last return value; a method that fails to do its job returns an error.
- Use `errors.Is` / `errors.As`-friendly wrapping (`%w`) when the underlying cause aids diagnosis.
- HTTP failures must carry the response and originating request — use `runtime.NewResponseError()`
  (or `azcore.ResponseError`), not a hand-rolled `fmt.Errorf` that drops the response.
- **Don't invent error types.** Use types from the service, the standard library, or `azcore`.
- Use distinct types so callers can tell a client-side parameter error from a transport/marshalling failure.
- Error messages should be actionable and name the parameter or operation involved.

## Parameter validation

- **Validate client parameters** — values used to build a URI, read a file, or drive client-side logic.
- **Do not validate service parameters.** Flag added nil/empty-string checks on values passed straight to the service;
  let the service return the error.

## Service implementation

Judge the changed behavior, not whether a particular helper name appears in the diff.

- **Pipeline.** REST calls go through the `azcore` pipeline with the standard policies (telemetry, retry,
  authentication, response downloader, distributed tracing, logging, transport). Flag a hand-rolled
  `http.Client` call path or a custom policy that duplicates an existing `azcore` one.
- **Authentication.** Use `azcore` / `azidentity` credential types and policies. Credentials must not be
  persisted, cached to disk, or logged.
- **Logging.** Log through the `azcore` logging API. Headers and query parameters are redacted unless they're on
  the allow-list — flag any change that logs a request/response value, URL, or error detail that could carry a
  token, key, or PII.
- **Tracing.** Spans propagate the caller's `context.Context` rather than creating a detached root span.
- **Configuration.** Client behavior must not change in response to configuration mutated after construction.
  The documented exceptions are log level and tracing on/off, which take effect immediately.
  Service-specific environment variables are prefixed `AZURE_`.

## Naming and file conventions

- Acronyms are fully uppercased in every identifier a customer can see: exported types, fields, methods,
  functions, and constants (`UserID` not `UserId`, `ACSRecordedEvent` not `AcsRecordedEvent`), **plus function
  and method parameter names** (`userID`, not `userId`) — parameters appear in the published signature and godoc.
  Parameter casing isn't API surface, so raise it as a low-priority `nit:`, but don't skip it — inconsistency
  spreads by copy-paste.
  This rule stops at the signature: **never flag function or method locals**, which customers never see,
  and it does **not** apply to string constant values.
  It's also the one naming rule that applies to generated code — see "Step 0" above for how to word the comment.
- Every `.go` file starts with the copyright header (which may follow a `//go:build` directive):

  ```go
  // Copyright (c) Microsoft Corporation. All rights reserved.
  // Licensed under the MIT License.
  ```

- Package names are all lowercase (no uppercase letters, hyphens, or underscores) and match the leaf directory name.
  The `arm` / `az` prefix applies **only to a module's top-level package** — `arm` for management plane,
  `az` for everything else. Sub-packages within a module take an unprefixed, descriptive name:
  `sdk/storage/azblob` is package `azblob`, but `sdk/storage/azblob/container` is package `container`,
  not `azcontainer`. Don't flag an unprefixed sub-package.
- Every exported **top-level declaration** — constant, function, type, and method — has a doc comment starting
  with its own name. This does not extend to struct fields, whose comments are descriptive prose and needn't
  repeat the field name (`// A custom endpoint address that can be used...` above `CustomEndpoint` is fine).
- Document parameters where it adds information the signature doesn't already convey — a non-obvious format,
  unit, ownership, or nil-handling. Don't require a mechanical line per parameter; the published guidelines
  show that style, but maintained handwritten clients in this repo don't follow it.

## Dependencies (`go.mod`)

Per [`.github/instructions/go-mod-standards.instructions.md`](../../instructions/go-mod-standards.instructions.md),
flag any new direct requirement outside:

- other `github.com/Azure/azure-sdk-for-go/sdk/...` modules
- the standard library and `golang.org/x/...`
- `github.com/stretchr/testify`, `github.com/joho/godotenv`, `go.opentelemetry.io/otel/*`, `github.com/golang/mock`
- the module-specific allowances (e.g. `azidentity`, `azservicebus`/`azeventhubs`, `azopenai`)

Also flag native (cgo) dependencies, and version bumps that would force a consumer's hand on compatibility.

A module being released must not retain `replace` directives — flag any left in a `go.mod` that a release
would pick up. See the [release checklist](../../../documentation/development/release.md).

## Tests (`*_test.go`)

- Assertions use `github.com/stretchr/testify` — flag a **hand-rolled replacement**: bare
  `if got != want { t.Errorf(...) }` chains, a custom `assertEqual`, or a home-grown assertion package
  reimplementing what testify already provides.
  Do **not** flag domain-specific helpers that compose testify — a `requireEqualAttributes(t, a, b)` asserting a
  model's fields, or a helper that normalizes recorded values before comparing, is the encouraged pattern.
  The distinction is reimplementing testify (flag) versus building on it (don't). If such a helper is missing
  `t.Helper()`, that's worth a comment, since failures will otherwise point at the helper instead of the caller.
- `require` vs. `assert` is a judgment call, not a style rule. Don't comment on the choice in general —
  only when the assertion is a **post-condition the following code depends on**, where continuing past a
  failure would panic or cascade into misleading failures. The common cases are a nil check before a
  dereference, an error check before using the result, and a length check before indexing:

  ```go
  // wrong: a nil Value panics the test run rather than failing it
  assert.NotNil(t, resp.Value)
  assert.Equal(t, "value", *resp.Value)

  // right
  require.NotNil(t, resp.Value)
  assert.Equal(t, "value", *resp.Value)
  ```

  Conversely, don't ask for `require` on independent assertions — several `assert` calls that each check an
  unrelated field are good practice, since they report every mismatch in one run.
- **Unit tests** must be deterministic and free of external state — flag a `time.Sleep` standing in for real
  synchronization, wall-clock or timezone assumptions, and mutable package-level state shared across tests.
- **Live and recorded suites are different.** They intentionally provision real Azure resources and may wait for
  eventual consistency, as in `armterraform`'s suite setup. Don't flag that as nondeterminism. Comment only on a
  concrete timing or interference risk — an unbounded wait, a fixture that leaks between tests, or a resource
  name that collides when suites run in parallel.
- **Tests with a playback path wait with `recording.Sleep`, not `time.Sleep`.** `recording.Sleep` sleeps while
  recording and is a no-op in `PlaybackMode`, so a raw `time.Sleep` makes every playback run pay a delay that
  only matters against the live service.
  This applies only where playback exists. **Live-only tests may use `time.Sleep`** — waiting on real resource
  provisioning is unavoidable and there's no playback run to slow down. Check whether the test actually records
  and plays back before flagging; if it doesn't, say nothing.
- Live-test configuration comes from `recording.Getenv()` / `os.Getenv()` backed by a module-root `.env`;
  flag hard-coded endpoints, subscription IDs, or anything resembling a secret.

## Examples (`example*_test.go`)

- Use `context.TODO()`, never `context.Background()`, so readers know to supply their own context.
- Error handling uses exactly this form, comment included:

  ```go
  if err != nil {
      // TODO: Update the following line with your application specific error handling logic
      log.Fatalf("ERROR: %s", err)
  }
  ```

- No `// Output:` comment — examples in this repo are not executable. This **intentionally contradicts** the
  published guidelines, which recommend adding one; the repository rule wins. Never ask for an `// Output:`
  comment, and flag one that's added.
- One scenario per example; don't chain unrelated operations.

## Changelog and docs

- A user-visible behavior change, new API, bug fix, or breaking change needs a `CHANGELOG.md` entry
  in the module's **Unreleased** section, under the correct heading
  (`Features Added`, `Breaking Changes`, `Bugs Fixed`, `Other Changes`).
- Breaking changes to stable public APIs require a major version bump and a migration note. Preview APIs can change
  between prerelease versions without a major bump, but breaking changes should still be documented.
- New or changed exported APIs should have accompanying examples and README updates.

## Comment style

- One issue per comment, anchored to the offending line.
- **Prefix non-blocking findings with `nit:`.** Naming and casing, doc-comment wording, and test-helper
  ergonomics are nits: real, worth fixing, but they shouldn't read as merge blockers. Correctness, API
  compatibility, security, and dependency violations are not nits — state those plainly.
- **Consolidate repeated findings.** When the same nit recurs in a file, leave one comment that lists the
  occurrences instead of one comment per line.
- State the rule, then the fix: *"Per the Go guidelines, pager constructors perform no I/O — drop the `ctx` parameter and the `error` return, and move the request into `Fetcher`."*
- Link the relevant guideline section when it isn't obvious.
- If you are not confident the change is required, don't post the comment.
