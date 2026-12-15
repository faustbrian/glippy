# Go Frontend Capability Audit

Date: 2026-08-09

Audited Go 1.26.5 at
[`c19862e`](https://github.com/golang/go/commit/c19862e5f8415b4f24b189d065ed739517c548ba)
and `golang.org/x/tools` v0.48.0 at
[`05f9cb5`](https://github.com/golang/tools/commit/05f9cb5d358503005bd6f82b17916d226ca7b210).
The latter requires Go 1.25.

## Conclusion

The standard Go frontend satisfies Glippy syntax and semantic requirements.
Glippy needs a thin concrete-source ledger over immutable bytes and a second
`go/scanner` pass; no competing parser is justified.

`go/parser` does not expose its scanner stream. The scanner uniquely reports
explicit semicolons as `";"` and inserted semicolons as `"\n"`, while the
parser consumes ordinary separators. Original bytes remain authoritative
because whitespace, BOM presence, newline style, token gaps, and raw carriage
returns are not preserved. Scanner and AST values remove carriage returns from
raw strings and comments, and `CommentGroup.Text` performs further
normalization.

Physical edits use source identity and byte offsets from `token.File.Offset`
or unadjusted `PositionFor(pos, false)`. They never use adjusted positions or
raw `token.Pos` ordering: `//line` changes logical locations and concurrent
`go/packages` parsing does not guarantee ordered file bases.

## v0.5 Pre-Release Refresh

The frontend boundary was refreshed on 2026-08-21 against Go 1.26.7 at tag
[`e3336a2`](https://go.googlesource.com/go/+/e3336a22ad3f0a90bd252c95d8b5544e02674205)
and the still-selected `golang.org/x/tools` v0.48.0 at
[`05f9cb5`](https://go.googlesource.com/tools/+/05f9cb5d358503005bd6f82b17916d226ca7b210).

The current `go/parser`, `go/ast`, `go/token`, and `go/scanner` contracts retain
the same concrete-source limitations: partial ASTs do not own whitespace,
semicolon origin, exact comment bytes, or formatter attachment policy. Current
`go/packages` still supplies concurrent-safe parse hooks, overlays, build
selection, tests, types, and package diagnostics. `go/analysis` still lacks
Glippy's rule tier, severity, generated-file, node-interest, and fix-safety
metadata. CFG construction remains an explicit per-function operation.

The current SSA API exposes `Program.SetNoReturn`; Glippy supplies its proven
standard-library, project-contract, and selected-module no-return predicate at
`internal/analysis/ssa.go`. This improves semantic fidelity without replacing
the standard frontend. No Go 1.26.7 or x/tools v0.48.0 evidence requires a new
parser, type checker, CFG, SSA implementation, or broader analyzer adapter.

## v0.8 Go 1.27 Refresh

The frontend boundary was refreshed on 2026-08-25 against Go 1.27.0 at tag
[`8af2175`](https://go.googlesource.com/go/+/8af21751f066eced273ca3ce49506b366847c623)
and `golang.org/x/tools` v0.49.0 at
[`18332fe`](https://go.googlesource.com/tools/+/18332fec72972efbb8ab9881984fec2d8cfc2b58).

Go 1.27 adds generic methods and promoted-field keys in struct literals.
The standard parser, AST, token, scanner, types, package loader, and SSA layers
represent both forms without a competing frontend. Glippy fixtures exercise
formatting, reparsing, idempotency, typed loading, and SSA construction for
these forms. The original-source and trivia requirements remain unchanged:
neither new AST shape owns whitespace, semicolon origin, exact comment bytes,
or formatter attachment policy.

x/tools v0.49.0 retains the package-loading, analyzer, CFG, SSA, and fact
boundaries Glippy uses. Its analyzer updates are covered by the adapted-rule
contract tests and the refreshed Go vet compatibility inventory. No Go 1.27.0
or x/tools v0.49.0 evidence requires replacing the standard frontend or
expanding the external analyzer boundary.

## Go 1.27.2 Toolchain Refresh

Date: 2026-10-13

The last supported frontend was Go 1.27.0, admitted in `bdda612`; Go 1.26.7
was the preceding baseline. The latest stable Go 1.27 patch is
[Go 1.27.2](https://go.dev/dl/), at
[`022c863`](https://github.com/golang/go/commit/022c8636110ebac86a9b88724cda168ed713c21f).

The complete [Go 1.27.0 to Go 1.27.2 comparison](https://github.com/golang/go/compare/go1.27.0...go1.27.2)
contains no changes under `src/go/printer`, `src/go/format`, `src/cmd/gofmt`,
`src/text/tabwriter`, `src/go/parser`, `src/go/scanner`, `src/go/ast`, or
`src/go/token`. The patch update therefore requires no port of upstream
formatter or concrete-source frontend logic.

The preceding Go 1.26.7 to Go 1.27.0 printer comparison does contain changes:

- Composite-literal key/value alignment uses deterministic `log2ish` and
  `exp2ish` approximations instead of architecture-sensitive `math.Log` and
  `math.Exp`. The [Go 1.27 release notes](https://go.dev/doc/go1.27#gofmt)
  describe the resulting small whitespace changes. See the
  [alignment decision](https://github.com/golang/go/blob/go1.27.0/src/go/printer/nodes.go)
  and [approximation helpers](https://github.com/golang/go/blob/go1.27.0/src/go/printer/math.go).
- Return-list indentation excludes composite literals and their address forms
  when counting multiline elements, avoiding redundant indentation. This is
  also implemented in `go/printer/nodes.go` and reflected in upstream
  `testdata/statements.golden`.
- Documentation-comment rewriting skips the next-token-identifier case in
  [`go/printer/printer.go`](https://github.com/golang/go/blob/go1.27.0/src/go/printer/printer.go).
- The gofmt command uses `parser.SkipObjectResolution` and always truncates the
  output file after a successful write; see
  [`cmd/gofmt/gofmt.go`](https://github.com/golang/go/blob/go1.27.0/src/cmd/gofmt/gofmt.go).
- `go/format/format.go`, `go/printer/comment.go`, `go/printer/gobuild.go`, and
  `text/tabwriter/tabwriter.go` are unchanged between those two tags.

These changes do not require copying gofmt's layout into Glippy. The production
formatter lowers syntax into its own document model, does not use go/format
as a post-pass, emits structural indentation without tabular alignment, and
preserves original comment text. The source parser already skips object
resolution, and filesystem writes use Glippy's validated replacement boundary.
The existing generic-method and promoted-field fixtures cover the Go 1.27
syntax admitted during the earlier refresh.

This refresh updates build, CI, corpus, fuzz, and release toolchain selection
to Go 1.27.2 while retaining the Go 1.27.0 module minimum and Go 1.25 through
Go 1.27 source range. Typed linting also requires an analysis dependency update:
Go's [V5 export encoding change](https://github.com/golang/go/commit/359bec41aec1c7d2a58048a125cd8c8c206cf7b6)
preserves the declaration order of generic and nongeneric methods. The old
x/tools v0.49.0 reader rejects these exports before typed rules can run.
The existing `TestRunTypesSharesTypedPackageAndExactSource` and
`TestRunExposesBuiltInErrorsIsArgumentsThroughLintAndExplain` reproduce the
failure with real standard-library imports; the latter reports a package
prerequisite error instead of its expected `errors-is-arguments` finding.

x/tools v0.50.0 at
[`265dd1a`](https://github.com/golang/tools/commit/265dd1a6ecf0ee85548c7a8d1787d25fc5675e06)
is the first subsequent tagged release with
[V5 reader support](https://github.com/golang/tools/blob/v0.50.0/internal/pkgbits/version.go).
Its required module closure updates x/mod to v0.41.0, x/sync to v0.23.0,
and x/sys to v0.48.0. This is a compatibility repair rather than an unrelated
upgrade of every dependency to its latest release.

The adapted-analyzer changes include a guard for multi-valued hostport call
arguments, Go-1.27-aware printf pointer diagnostics, and suppression of
unused-result reports for direct `testing.B.Loop` body calls. The upstream
[dependency comparison](https://github.com/golang/tools/compare/v0.49.0...v0.50.0)
also contains SSA/importer fixes. These require the existing adapted-vet,
fact-runner, typed, SSA, and CLI regressions, not a formatter-policy change.

Historical release receipts retain their original toolchain. Existing
formatter, source-fidelity, source-version, typed-analysis,
CLI, release-builder, and gofmt compatibility tests are the local verification
boundary; no aggregate external corpus campaign or native release matrix is
implied by this source audit.

## x/tools v0.53.0 Refresh

Date: 2026-12-03

Glippy will host the go-analysis organization policy rules
([ADR 0023](../decisions/0023-organization-policy-rules.md)), whose v1.4.0
release is built with x/tools v0.53.0. Two of those rules build SSA programs
from pass state, so Glippy moves to the same x/tools release before they are
ported. The required module closure updates x/mod to v0.43.0, x/sync to
v0.25.0, and x/sys to v0.50.0. The Go toolchain is unchanged.

The [dependency comparison](https://github.com/golang/tools/compare/v0.50.0...v0.53.0)
changes these adapted analyzers outside tests:

- `copylock`, `shift`, `nilness`, and `printf` iterate type-parameter type
  sets through `typeparams.TypeSetOf` instead of structural or normal terms.
  `nilness` now treats a type parameter as nillable only when every type in
  its type set is, and reports index dereferences for type sets that mix
  pointers to arrays and slices.
- `printf` treats a wrapper that forwards to both a `Printf`-style and an
  `Errorf`-style function as `Errorf`-like regardless of call order, so `%w`
  in it is no longer reported. Previously the result depended on call order.
- `stringintconv` moved into the shared `intconv` package. Its diagnostic text
  is unchanged. The decimal fix is renamed "Format number as decimal (changes
  behavior)" and uses `fmt.Sprintf("%d", x)`. The rune fix is now offered only
  for types of at most 32 bits and constants in the int32 range. Wider
  integers instead get "Convert single rune to string (preserves behavior)",
  which uses `fmt.Sprintf("%c", x)` and which Glippy maps to the new suggestion
  `format-code-point`. When neither behavior-preserving fix applies, as for a
  wide type with methods, a wide or mixed type parameter, or a wide untyped
  constant, the diagnostic now has no fix where it previously offered the rune
  fix. `suspicious-string-conversion` keeps its ID, preset, severity, and
  suggestion-only fix safety.
- `httpresponse`, `slog`, `tests`, and `unmarshal` change only internal
  receiver and field helpers.

`go/ssa`, `go/packages`, `unitchecker`, `objectpath`, and `typeutil` also
change. The existing adapted-vet, fact-runner, typed, SSA, and CLI tests are the
regression boundary for them.

Corpus evidence: the pre- and post-upgrade binaries ran `glippy lint
--reporter=json ./...` with every selectable group over 14 local modules
(Glippy, go-analysis, go-jsonrpc, go-idempotency, go-log, go-math, go-cache,
go-http-client, go-kafka, go-config, go-cli, go-event-sourcing, go-money, and
go-identifier) with `GOWORK=off` and read-only module mode. All 14 reports,
468 diagnostics in total, and their exit statuses were byte-identical. Four
modules report the same unresolved-dependency package problems under both
binaries.

## Go 1.27.4 Toolchain Refresh

Date: 2026-12-03

The latest Go release is [Go 1.27.4](https://go.dev/dl/), at
[`go1.27.4`](https://github.com/golang/go/releases/tag/go1.27.4). No Go 1.28
beta or release candidate exists; the release list at
`https://go.dev/dl/?mode=json&include=all` ends at go1.27.4, go1.27.3,
go1.27.2, go1.27.1, go1.27.0, and the go1.27 release candidates.

The complete [Go 1.27.2 to Go 1.27.4 comparison](https://github.com/golang/go/compare/go1.27.2...go1.27.4)
contains 28 commits. None touches `src/go/printer`, `src/go/format`,
`src/cmd/gofmt`, `src/text/tabwriter`, `src/go/parser`, `src/go/scanner`,
`src/go/ast`, `src/go/token`, `src/go/doc/comment`, or `doc/go_spec.html`.
Go 1.27.3 changes only `crypto/x509`; Go 1.27.4 changes the compiler, linker,
cgo flag validation, `crypto`, `net`, `net/http`, and the runtime. The patch
update therefore requires no formatter or frontend port and admits no new
syntax.

The upstream development branch has changes for the unreleased Go 1.28:
untyped composite literals in the parser and spec, printer parenthesization of
composite literals and function types, and a symlink truncation fix in
`cmd/gofmt`. They are not applicable until Go 1.28 is released and admitted
as a new source-language family.

### Gofmt Corpus Audit

Glippy formatted every selected file of the Go 1.27.4 standard library
(`GOROOT/src`, 5,845 files) and of a private Go monorepo (4,738 files)
through `glippy fmt --stdin-filepath`, reformatted each result to check byte
idempotency, and ran Go 1.27.4 `gofmt -l` on the output. Standard-library
modules whose `go.mod` selects Go 1.24 or older were excluded as unsupported
source. Glippy reported no parse, validation, or idempotency failure. Gofmt
accepted every output as valid Go.

Gofmt rewrites most outputs because of the divergence classes in
[ADR 0004](../decisions/0004-gofmt-compatibility.md). Each rewrite was
classified by comparing the scanner token streams and lines of Glippy's output
and gofmt's output. No rewrite changes a token other than through those
classes. The audit found these defects, now corrected with fixtures in
`TestFormatGofmtFixedPointRegressions`:

- A comment group before a label moved to the label's outdented column.
  Gofmt keeps it at body indentation, and Glippy now does too.
- A multiline block comment between case or communication clauses that was
  indented deeper than the next clause keyword moved its opener to the
  keyword column while its byte-preserved continuation lines kept the body
  indentation. It now stays at body indentation, which is also gofmt's
  placement.
- An empty `if`, `else`, `for`, `switch`, type switch, or plain block rendered
  as `{}`. It now closes on the next line, as gofmt prints it.
  `select {}` keeps `{}`; empty function bodies follow the rule below.
- A trailing comment made the renderer treat the line as full, so the last
  breakable construct of the statement broke even when it fit. A trailing
  comment no longer narrows the line.
- An over-width assignment target without a break opportunity gave the
  right-hand side an extra continuation level, leaving the closing delimiter
  indented past its statement. The extra level now applies only when the
  target can break.
- Comments after the last case or communication clause took the clause
  keyword column, and an empty function body after a broken signature
  rendered as `) {}`. Both now follow gofmt: the comments take body
  indentation and the body closes on the next line.
- A block comment that ended a case-list line after a comma, or began a line
  before the next case expression, was joined into a flat list where it led
  the wrong expression and gofmt moved the comma across it. The case list now
  keeps those source line breaks.

Remaining rewrites are recorded divergence classes, not defects. ADR 0004 now
names the ones this audit added. Line-structure rewrites are class 1 header
breaks that gofmt joins: after an `if`, `switch`, or `for` semicolon, after
`range`, and after a send arrow whose value breaks. Same-line rewrites are
class 5 alignment, class 7 operator spacing, and class 8 and 9 indentation.
No rewrite was left unclassified.

## Fidelity Matrix

| Concern | Standard frontend | Required Glippy state |
| --- | --- | --- |
| Tokens | Scanner kind, start, and literal | Raw start/end slice, delimiter ledger, semicolon origin |
| Whitespace | Token positions only | Every gap, tabs, blank lines, trailing bytes |
| Newlines/BOM | Line table; initial BOM skipped | Exact BOM, CRLF/LF policy, final newline |
| Parentheses | Usually `ast.ParenExpr` | Exact token accounting and source-order identity |
| Literals | Usually spelling; Go 1.26 `ValueEnd` | Original byte slice, including removed CR bytes |
| Comments | Lexical list and selected AST links | Raw bytes/end, identity, gap, ownership, directive class |
| Directives | Mostly ordinary comments | Exact text, class, adjacency, scope, build effect |
| Errors | Partial AST and `ast.Bad*` | Raw malformed region and bounded diagnostic state |

Primary evidence includes scanner semicolon handling
([source](https://github.com/golang/go/blob/c19862e5f8415b4f24b189d065ed739517c548ba/src/go/scanner/scanner.go#L780-L888)),
parser separator consumption
([source](https://github.com/golang/go/blob/c19862e5f8415b4f24b189d065ed739517c548ba/src/go/parser/parser.go#L352-L370)),
raw-string CR removal
([source](https://github.com/golang/go/blob/c19862e5f8415b4f24b189d065ed739517c548ba/src/go/scanner/scanner.go#L703-L729)),
comment normalization
([source](https://github.com/golang/go/blob/c19862e5f8415b4f24b189d065ed739517c548ba/src/go/ast/ast.go#L62-L130)),
and heuristic comment maps
([source](https://github.com/golang/go/blob/c19862e5f8415b4f24b189d065ed739517c548ba/src/go/ast/commentmap.go#L112-L127)).

## Analysis Tiers

- **Lexical:** immutable bytes, scanner tokens, gaps, comments, directives,
  physical positions. No subprocess.
- **Syntax:** `parser.ParseFile` with `ParseComments | SkipObjectResolution`.
  Partial ASTs are diagnostic-only for the stable formatter.
- **Types:** one `go/packages` load per explicit build configuration, starting
  from `LoadSyntax | NeedModule`. Package errors are read from each
  `Package.Errors`; objects from separate loads are never mixed.
- **CFG:** lazily construct `cfg.New` per required function. It omits
  short-circuit edge semantics, conditional predicates, and panic flow.
- **SSA:** build only for well-typed required packages. `ssautil.AllPackages`
  and `LoadAllSyntax` are whole-program costs and require rule-specific proof.

`CompiledGoFiles` may contain synthesized cgo files and must never become a
write target. `Tests=true` creates multiple package variants, so canonical
physical diagnostics require deduplication. A custom concurrent-safe
`packages.Config.ParseFile` can capture source and use
`SkipObjectResolution`.

`ast/inspector` pays one full indexing traversal and becomes favorable only
when repeated filtered queries amortize that index. Glippy performs one union
node-interest dispatch, so the Phase 3 benchmark compared direct shared
`ast.Inspect`, one inspector union query, and naive per-rule walks at 1, 3, 5,
10, and 25 rules. One naive walk had a 1.81-microsecond lower median at one
rule; direct dispatch had lower medians from three through 25 rules and used
456-1,896 bytes per operation versus 28,672-30,160 for inspector indexing.
Glippy keeps one direct shared traversal path until a representative workload
with repeated queries or a material one-rule regression provides contrary
evidence.

## `go/analysis` Boundary

The native rule API remains primary because `analysis.Analyzer` has no Glippy
requirement tier, severity/preset metadata, generated-file policy, fix safety,
typed configuration schema, or node-interest declaration. Imported suggested
fixes default to suggestion-only, carry a source digest through the Glippy
adapter, and pass through the same conflict and validation coordinator.

The Phase 3 adapter therefore accepts only analyzers without prerequisites,
facts, result types, or flags. It reparses one isolated AST and matching file
set per analyzer and file, supplies a package-name shell without type
information, and restricts `Pass.ReadFile` to the exact immutable source. A
run-local analyzer descriptor prevents mutation through `Pass.Analyzer` from
escaping into later runs. Diagnostic, related, and edit positions must belong
to the adapted file; panics, foreign positions, undeclared fixes, and unexpected
results fail the run. Diagnostic help follows the upstream category and
relative-URL resolution contract; a category with no analyzer or
diagnostic URL gives no help link. Safe imported fixes require an explicit audit
assertion.

The driver checks cancellation before and after `Analyzer.Run`, discarding
findings when cancellation is observed. The upstream callback has no context
parameter, so it cannot be preempted safely if it does not return. Typed
prerequisites, facts, configuration-backed flags, results, and broader file
access remain Phase 4 compatibility work rather than hidden syntax-tier costs.
Because a function value does not reveal whether it reads deprecated
`ast.Object` links or silently assumes absent pass fields, suitability for this
syntax-only contract requires a maintainer audit before registration.

## Printer And Formatter Boundary

`go/printer` and `go/format` remain differential references. They expose no
document grouping API; `go/format` sorts imports and normalizes literals; the
printer can relocate or synthesize build constraints. Glippy must not use them
as a post-pass or fidelity validator. `go/format` also documents that output
can change across Go releases, so all compatibility evidence records the exact
toolchain.
