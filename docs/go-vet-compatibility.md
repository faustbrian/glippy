# Go Vet Compatibility

Glippy reuses selected analyzers from `golang.org/x/tools` and integrates them
with one rule registry, preset model, suppression syntax, baseline format,
deterministic reporter, and fix coordinator. It does **not** claim to replace
the complete `go vet` command.

This boundary was refreshed on 2026-12-03 against Go 1.27.2 and x/tools v0.53.0.
It must be revisited when either dependency changes its analyzer catalog or
behavior.

The [toolchain refresh audit](research/go-frontend-audit.md#go-1272-toolchain-refresh)
records the export-data V5 reader repair and adapted-analyzer changes. In
particular, `printf-arguments` now rejects `%d` for pointer-address formatting
in Go 1.27 source (use `%p`), while older source follows its previous semantics.
`unused-result` excludes direct calls in a `testing.B.Loop` body, and
`unsafe-host-port` safely handles multi-valued call arguments. Rule IDs, presets,
and fix-safety classifications are unchanged.

The [x/tools v0.53.0 refresh](research/go-frontend-audit.md#xtools-v0530-refresh)
changes `suspicious-string-conversion` fixes. `convert-single-rune` is now
offered only for types of at most 32 bits and constants in the int32 range.
Wider integers instead get the new `format-code-point` suggestion, which
formats with `%c` and preserves the conversion's result. When neither
behavior-preserving fix applies (a wide type with methods, a wide or mixed type
parameter, or a wide untyped constant), the diagnostic has no fix.
`format-number-decimal` now uses `fmt.Sprintf("%d", x)`. A `printf` wrapper
that forwards to both a `Printf`-style and an `Errorf`-style function is now
`Errorf`-like regardless of call order, so `%w` in it is no longer reported.

## Directly Adapted Analyzers

| Go analyzer | Glippy rule |
| --- | --- |
| `appends` | `append-no-values` |
| `assign` | `self-assignment` |
| `atomic` | `atomic-update-assignment` |
| `buildtag` | `invalid-build-constraint` |
| `copylocks` | `copied-lock` |
| `defers` | `deferred-time-since` |
| `directive` | `invalid-directive` |
| `errorsas` | `errors-as-target` |
| `hostport` | `unsafe-host-port` |
| `httpresponse` | `http-response-before-error` |
| `ifaceassert` | `impossible-type-assertion` |
| `nilfunc` | `nil-function-comparison` |
| `printf` | `printf-arguments` |
| `shift` | `oversized-shift` |
| `sigchanyzer` | `unbuffered-signal-channel` |
| `slog` | `invalid-slog-arguments` |
| `stdmethods` | `standard-method-signature` |
| `stdversion` | `standard-library-version` |
| `stringintconv` | `suspicious-string-conversion` |
| `structtag` | `invalid-struct-tag` |
| `testinggoroutine` | `testing-goroutine-call` |
| `tests` | `invalid-test-signature` |
| `timeformat` | `time-layout` |
| `unmarshal` | `invalid-unmarshal-target` |
| `unusedresult` | `unused-result` |

`bools` is adapted only for its contradictory-condition subset. Glippy owns
other boolean rules under separate contracts and does not expose the complete
analyzer as one rule.

## Native Overlapping Contracts

| Go analyzer | Glippy boundary |
| --- | --- |
| `loopclosure` | `loop-capture` is native and follows Glippy's supported-source-version and range contract. It is not promised to reproduce every `loopclosure` diagnostic. |
| `lostcancel` | `context-cancel-leak` is native and uses shared CFG. Package-local summaries and exact standard-library terminal APIs are shared, but Glippy does not reproduce `lostcancel`'s complete transitive dependency-fact graph. |
| `unreachable` | `unreachable-code` is native and preserves the upstream first-statement and run-despite-errors behavior while using Glippy's shared no-return analysis for selected local-source module helpers. |
| `waitgroup` | `waitgroup-misuse` is native. It preserves the upstream direct positive-`Add` boundary only when an outside `Wait` proves the race, and adds bounded same-package helper tracing when stable exact parameter identity reaches that same waited-on receiver. |

These native rules address the same defect families, but they are documented
differences rather than analyzer-equivalence claims.

## Unsupported Default Vet Analyzers

Glippy does not currently run these Go 1.27 default analyzers:

- `asmdecl` and `framepointer`, which require Go assembly ownership;
- `cgocall` and `unsafeptr`, whose unsafe and cgo boundaries need separate
  admission evidence;
- `composites`, whose unkeyed-literal policy and compatibility exceptions are
  not admitted as a default Glippy rule.

Run `go vet` in addition to Glippy when any unsupported analyzer is required.

## Exact Printf Fact Execution

`printf` is the only adapted analyzer whose dependency facts run through an
audited external boundary. The CLI invokes the same Glippy executable as an
exact upstream unitchecker. For a cached whole run, without an editor overlay or
package session, it starts it once its packages are loaded, never during the
load, so it runs while they are analyzed; otherwise it starts it after
collecting its ordinary typed package graph and returning those pages to the
system. The
unitchecker runs through `go vet -json -p=2 -trimpath=false`, so a result the Go build cache
replays never names another checkout's paths. The command is serialized, cancellation-aware,
offline and read-only under the package-loading policy, and bounded to 64 MiB
stdout plus 1 MiB stderr. Unsaved editor buffers and fix validation reach it
as a go command overlay, so it analyzes the same bytes as the rest of the
run; an unsaved external test file the load did not include is left out,
since `go vet` would otherwise compile it with its package. Temporary overlay
files are task-owned and removed, and are named after a SHA-256 digest of
their original paths, so a result the build cache replays still maps to its
source.

Decoded diagnostics are rebound to Glippy's exact retained source versions.
Dependency and ineligible generated-file diagnostics remain hidden, duplicate
test variants collapse deterministically, and suggested edits remain subject to
the declared Glippy safety class and complete fix coordinator. Internal callers
without the executable runner retain the bounded in-process fact scheduler.

`go vet` vets nothing when any package in the run fails to load, for example an
import whose module is not yet in go.mod, and vets only the test variant of a
package whose test files fail. When the load reported package errors and
`go vet` fails, `printf-arguments` therefore runs in process for that run
instead, so healthy packages keep their findings; that fallback analyzes a
dependency that a test recompiles as the behavioral differences below describe.
As in `go vet`, a package with type errors is skipped and exports no facts; its
load errors are reported on their own.
This is not a generic vettool, runtime plugin, or external-analyzer API. The
decision and resource evidence are in
[`research/v0.5-printf-fact-execution-2026-08-19.md`](research/v0.5-printf-fact-execution-2026-08-19.md).

## Behavioral Differences

- Glippy rule IDs, severities, preset membership, suppressions, baselines,
  generated-file policy, and source-version gates are product-owned contracts.
- `standard-method-signature` remains an exact `stdmethods` adapter but is
  pedantic rather than default correctness because a conventional method name
  alone does not prove intent to implement the corresponding standard
  interface.
- `printf` uses the upstream default formatting-function set; Glippy does not
  expose `-printf.funcs`.
- When an analyzer runs in process, a dependency that a test recompiles, such
  as a helper that imports the package under test and that its external test
  imports, is analyzed once against the package's non-test build. `go vet`
  analyzes it again against the package recompiled with its internal test
  files, so the dependency's facts can differ from `go vet`'s wherever those
  test files change what it sees:
  - An internal test file that assigns a type whose method is a printf
    wrapper to one of the package's interfaces makes that interface method
    a wrapper too, when the file declaring the interface is go1.26 or
    later, and with it a dependency function that forwards to it.
    `printf-arguments` running in process then misses that function's
    format errors in the external test.
  - A method an internal test file adds at a shallower embedding depth
    shadows a promoted method, which can change the wrapper facts of
    `printf` and the never-returning functions of `ctrlflow`, which
    `unused-struct-write` reads.
  - Package-level facts that collect an import's package facts, as the
    `pkgfact` example analyzer does, leave out the internal test files'.

  The CLI runs `printf` through `go vet` itself, so this reaches
  `printf-arguments` only in the in-process fallback described above.
- `unused-result` uses the upstream default function and string-method sets;
  Glippy does not expose `-unusedresult.funcs` or
  `-unusedresult.stringmethods`.
- The experimental `testinggoroutine` subtest flag remains disabled.
- Upstream suggested fixes are never assumed safe. Glippy classifies admitted
  `printf`, `stringintconv`, and `hostport` edits as suggestions. The native
  `unreachable-code` removal is also suggestion-only. Selected edits pass
  through stale-source, overlap, reparse, formatting, validation, and
  atomic-write checks.
- Most adapted typed rules exclude ill-typed packages. `invalid-struct-tag` and
  the native `unreachable-code` rule retain their upstream run-despite-errors
  behavior.
- Generated files are not analyzed by these rules and are never writable by
  default.
- Glippy intentionally strips upstream analyzer flag sets whose storage is
  package-global instead of permitting cross-run mutation.

The canonical metadata and exact limitations for each supported rule are
available through `glippy explain <rule>` and the generated
[lint rule catalog](lint-rules.md).
