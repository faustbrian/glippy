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

## External Fact Execution

Two adapted analyzers whose facts cross packages run through an audited
external boundary: `printf-arguments` and `unused-struct-write`. The CLI first
releases its ordinary typed package graph, then invokes the same Glippy
executable as an upstream unitchecker for both in one
`go vet -json -p=2 -trimpath=false` command. A `-glippy.selection` flag names
each rule and its resolved options, and the child rebuilds the same analyzer
graphs the in-process adapter runs, without the build-ignored and non-Go files
go vet passes, which the in-process adapter never sees. The Go command
therefore analyzes each package once in dependency order, passes facts between
packages in its own fact files, and caches each package's result in the Go
build cache, keyed by the tool, the selection flag, the package's file contents
and build settings, and its dependencies' results. A repeat run reuses
unchanged packages; a new Glippy binary starts with a cold cache. `-trimpath`
stays off because a cached result names absolute paths.

go vet judges a package's non-test files in its test variant, whose scope also
holds test-only declarations. A `String`, `Error` or `Format` method declared in
a test file can therefore change `printf-arguments`' verdict for a non-test
file, exactly as it does under `go vet`; the in-process fallback judges the
non-test variant. Scope-sensitive analyzers would differ more widely, so
`modernize`, `go-fix-inline` and `missing-sum-type-case` stay in-process.

The command is serialized, cancellation-aware, offline and read-only under the
package-loading policy, and bounded to 64 MiB stdout plus 1 MiB stderr.
Temporary overlay files are task-owned and removed. Each replacement file is
named by a digest of its original path followed by its original base name,
which analyzers may read, and the Go command keys cached results on file
contents rather than names, so a result that names a replacement maps back to
the retained source in any later run. Decoded diagnostics are rebound
to Glippy's exact retained source versions with their categories, related
locations and help links, and with physical positions when a `//line`
directive moves the printed ones. Dependency and ineligible generated-file
diagnostics remain hidden, duplicate test variants collapse
deterministically, and suggested edits remain subject to the declared Glippy
safety class and complete fix coordinator. An exit status other than zero
fails the run unless the package load already reported errors; then the
packages that failed to build report nothing and the others report as usual,
as in-process. Internal callers without the executable runner retain the
bounded in-process fact scheduler, and a test requires both paths to report
the same diagnostics on a fixture without test-only methods. This is not a generic vettool, runtime plugin, or
external-analyzer API. The original decision and resource evidence are in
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
