# Exhaustive Enum And Sum-Type Rule Feasibility, 2026-12-03

## Decision

Build both checks into Glippy as three opt-in `restriction` rules, written
from scratch against Glippy's rule contracts rather than copied or adapted
from upstream:

| Rule ID | Replaces | Execution |
| --- | --- | --- |
| `missing-enum-switch-case` | `exhaustive` with `check = switch` | native types-tier rule; superseded on 2026-12-13 by an adapted analyzer, see below |
| `missing-enum-map-key` | `exhaustive` with `check = map` | native types-tier rule; superseded on 2026-12-13 by an adapted analyzer, see below |
| `missing-sum-type-case` | `gochecksumtype` | Glippy-owned `go/analysis` analyzer with a package fact, run through the typed adapter |

Parity is measured against the versions the monorepo runs today, with the
monorepo's settings, before the monorepo drops either linter from its
golangci-lint floor. That switch is a separate monorepo change after Glippy
runs in monorepo CI.

## Reference Versions

The monorepo floor (`tools/go/golangci.yml` at monorepo `69c60b8`) runs
golangci-lint v2.14.0, whose `go.mod` pins:

- `github.com/nishanths/exhaustive` v0.13.0
  (`b59c2136a85ed2ecf489d32366181e98e7739764`);
- `github.com/alecthomas/go-check-sumtype`
  v0.5.1-0.20260828200218-ae6904d28606, the maintained fork of
  `BurntSushi/go-sumtype`.

The monorepo settings are:

```yaml
exhaustive:
  default-signifies-exhaustive: false
  check: ["switch", "map"]
  ignore-enum-types: "^reflect\\.Kind$"
gochecksumtype:
  default-signifies-exhaustive: false
```

golangci-lint passes `check-generated = true` to exhaustive and relies on its
own v2 default generated-file exclusion (`lax`) instead. `run.tests = true`,
so test variants are analyzed.

exhaustive's current upstream head, v0.18.0
(`6806b9661cf4ba5c3b81c824a6efa1184238629d`), split the analyzer into
`enumerated` and `exhaustive` passes and removed or renamed flags,
directives, and exported flag constants. Upstream issue #91 records that
v0.14.0 broke golangci-lint integration. v0.13.0 is therefore the parity
reference; newer upstream behavior is not a goal.

## What Each Tool Does

### exhaustive v0.13.0

An enum type is a defined type whose underlying type is an integer, float,
or string, with at least one constant of that type declared in the same
scope as the type. Members are found per package from `const` declarations
and exported as an object fact on the type name (member names, positions,
and exact constant values), so a switch in another package can import them.
Blank constants are skipped. A type or const declaration carrying
`//exhaustive:ignore` contributes no members.

A `switch` statement with a tag whose type resolves to enum types is
exhaustive when every member is named in a case clause. Only constant
identifiers and `pkg.Const` selectors count, after stripping conversions such
as `T(A)`; literals and calls do not. Members match by constant value, so any
one of several same-valued members suffices. Unexported members are required
only for enums declared in the switch's own package. A tag whose type is a
type parameter is checked when every constraint term is a known enum type and
all terms share one basic kind; the required set is the union of members.

A map composite literal whose key type resolves to enum types is checked the
same way; empty literals and literals with an elided type, such as nested
`{...}` values, are skipped. Directives are read from the switch statement's
comment map entry. For a map literal they are read from every composite
literal, return, index, call, unary, assignment, declaration, and value-spec
node on the path from the file to the literal, including outer composite
literals, because the upstream loop's `break` leaves only its inner `switch`.

Flags relevant to the monorepo:

- `default-signifies-exhaustive` (default false): a `default` clause makes
  an incomplete switch exhaustive. The monorepo keeps it false
  (DEVELOP-6283), so a default never hides a missing member.
- `check` (default `switch`): the monorepo checks `switch` and `map`.
- `ignore-enum-types` and `ignore-enum-members`: regular expressions matched
  against `import/path.Name`.

Unused by the monorepo: `explicit-exhaustive-switch`,
`explicit-exhaustive-map`, `default-case-required`, `package-scope-only`,
`check-generated`, and two deprecated no-op flags.

Diagnostics span the whole statement or literal:

- `missing cases in switch of type pkg.T: pkg.A, pkg.B|pkg.C`
- `missing keys in map of key type pkg.T: pkg.A`
- `missing default case in switch of type pkg.T`
- `failed to parse directives: invalid directive "x"`

Missing members are grouped by value with `|` and ordered by declaration
position.

### go-check-sumtype at ae6904d

A `//sumtype:decl` line in a type declaration's doc comment declares a sum
type. The declared type must be an interface with at least one unexported
method; otherwise the analyzer reports `type 'X' is not an interface` or
`interface 'X' is not sealed`. Variants are every non-generic named type in
the same package, other than one identical to the interface, whose value or
pointer implements it. Each package exports one package fact listing its
declarations and variant names, and a downstream package imports facts only
from its direct imports.

A type switch whose asserted expression's underlying type is identical to a
declared interface must name every variant. Pointers are dereferenced before
comparison, and interface variants are never required. With
`default-signifies-exhaustive` (default true upstream, false in the
monorepo), a default clause satisfies the check unless its whole body is one
`panic(...)` call. `include-shared-interfaces` (default false) lets a case on
another interface cover every variant implementing it.

The diagnostic is
`exhaustiveness check failed for sum type "X" (from /abs/path.go:L:C):
missing cases for A, B` at the `switch` keyword.

Two upstream behaviors are defects for a host linter: a `//sumtype:decl`
comment on a declaration without a type spec makes the run return an error
for the whole package, and a missing asserted-expression type panics.

## Size, Complexity, And Open Issues

| | exhaustive v0.13.0 | go-check-sumtype ae6904d |
| --- | --- | --- |
| Non-test Go | 1,667 lines, 12 files | 699 lines, 8 files |
| Test data | 3,404 lines, 65 files | 14 fixture packages |
| Representation | AST, `go/types`, object facts | AST, `go/types`, package facts |
| CFG or SSA | none | none |
| License | BSD-3-Clause | MIT or Unlicense |

Both analyses are linear walks over switch statements, composite literals,
and declarations with set arithmetic; neither needs control flow. The cost
is fact propagation, not the check. Open upstream issues add no behavior the
monorepo depends on: exhaustive #74 (sealed-interface type switches, which
`missing-sum-type-case` covers), #33 (struct enums), #93 (license
attribution of its test data); go-check-sumtype #5 (native fact export,
already done at ae6904d).

## Copy Or Reimplement

Reimplement both. The checks are small and well specified, and Glippy rules
must use Glippy metadata, ranges, options, and suppression ownership rather
than upstream flag globals and `pass.Reportf`. Copying would add a BSD-3
notice for exhaustive and an MIT notice for go-check-sumtype to
`THIRD_PARTY_LICENSES.txt`, keep upstream's run-time errors and panics, and
still need rewriting at every boundary. Fixtures are re-authored from the
upstream test scenarios (enum kinds, type aliases, type parameters,
duplicate values, cross-package enums, directives, default handling, sealed
and unsealed declarations, nested sum types) rather than copied, so no
third-party notice is needed.

## Adapter Or Native

Neither upstream analyzer can run unchanged through the typed adapter:

- exhaustive v0.13.0 registers its flags on one global `Analyzer` in
  `init` and stores values in package globals, so the adapter cannot build
  the independent flag-bound graph each typed invocation requires. `check`,
  `ignore-enum-types`, and `ignore-enum-members` are custom `flag.Value`
  kinds the adapter rejects. Its object facts would force the fact waves to
  load dependency syntax for every package that declares a constant, which
  is nearly every package including the standard library.
- go-check-sumtype exposes only a global `Analyzer`; its constructor is
  unexported, and its run error and panic would fail the whole analysis.

Enum rules are native types-tier rules. Members of an enum declared in the
current package come from the package syntax, memoized once per package with
its directives. Members of an imported enum come from the imported
`types.Package` scope: export data carries every exported package-level
constant with its exact value and position, and other packages need only
exported members. No facts and no dependency syntax are needed, so the rules
cost one walk of the root package.

The one semantic boundary is that export data has no comments, so an
`//exhaustive:ignore` on an imported package's type or const declaration is
not visible. The monorepo has no `//exhaustive:` directives today; the
`ignore-enum-types` and `ignore-enum-members` options cover that need
explicitly.

The sum-type rule needs the `//sumtype:decl` comment of the declaring
package, which export data also lacks. A Glippy-owned analyzer exports one
package fact per declaring package and runs through `AdaptAnalyzerFactory`
with an audited `DependencyFactFilter` that admits only dependencies whose
compiled sources contain `//sumtype:decl`. The fact waves then load syntax
for declaring packages only. Its two options are boolean flags, which the
adapter binds to native options on a fresh graph per invocation.

## Rule Group

All three rules join `restriction`, selectable only by exact rule ID.
Go has no enum declaration, so the enum rules apply a heuristic to every
defined basic type with constants, including standard-library types such as
`time.Month`, and the strict no-default policy is a project choice; Clippy's
equivalent `wildcard_enum_match_arm` is a restriction lint for the same
reason. Adding a rule to the default `correctness` group needs corpus noise
evidence and an adoption-affecting release. `missing-sum-type-case`
only fires on explicitly annotated interfaces and is the candidate for later
promotion once corpus evidence exists.

## Configuration

Options are per rule. Defaults are the strict monorepo semantics; upstream
exhaustive defaults match them, and upstream go-check-sumtype's
`default-signifies-exhaustive = true` does not.

| Rule | Option | Kind | Default |
| --- | --- | --- | --- |
| `missing-enum-switch-case` | `default-signifies-exhaustive` | boolean | false |
| `missing-enum-switch-case` | `ignore-enum-types` | string | empty |
| `missing-enum-switch-case` | `ignore-enum-members` | string | empty |
| `missing-enum-map-key` | `ignore-enum-types` | string | empty |
| `missing-enum-map-key` | `ignore-enum-members` | string | empty |
| `missing-sum-type-case` | `default-signifies-exhaustive` | boolean | false |
| `missing-sum-type-case` | `include-shared-interfaces` | boolean | false |

The monorepo floor becomes:

```toml
[lint.rules]
missing-enum-switch-case = "error"
missing-enum-map-key = "error"
missing-sum-type-case = "error"

[lint.rule-options."missing-enum-switch-case"]
ignore-enum-types = '^reflect\.Kind$'

[lint.rule-options."missing-enum-map-key"]
ignore-enum-types = '^reflect\.Kind$'
```

The two ignore options hold Go regular expressions. Rule options are checked
only for kind at configuration load, so an invalid pattern fails the
analysis run with an error naming the rule and option rather than being
ignored. The
`explicit-exhaustive-*`, `default-case-required`, and `package-scope-only`
modes were not ported at the time: no consumer used them, and each could be
added later as a backward-compatible option. The three switch modes were
added on 2026-12-06; see the
[exhaustive switch modes record](exhaustive-switch-modes-admission-2026-12-06.md).
Enum discovery always covers every scope, as upstream does by default. Generated files follow Glippy's native policy,
which excludes files with the standard `// Code generated ... DO NOT EDIT.`
marker. golangci-lint's `lax` exclusion also matches looser markers, so the
parity run measures that difference.

## Directives

- `//exhaustive:ignore` on a switch, a map literal or its enclosing
  statement, or a type or const declaration in the same package keeps
  upstream behavior.
- `//exhaustive:enforce-default-case-required` on a switch requires a
  `default` clause even when every member is listed, and reports
  `missing default case in switch of type pkg.T` without one, as upstream
  does regardless of flags.
- `//exhaustive:enforce` and `//exhaustive:ignore-default-case-required` are
  accepted and have no effect, exactly as upstream with the monorepo's flags.
- An unknown or conflicting `//exhaustive:` directive on a switch or map
  literal is reported by the rule that reads it, with upstream's message.
  Upstream reports a bad directive on a type or const declaration once per
  package; `missing-enum-switch-case` alone owns that report so enabling
  both enum rules does not duplicate it.
- `//sumtype:decl` keeps upstream meaning. A declaration that is not an
  interface, not sealed, not declared at package scope, or has no type spec
  is reported as a finding of `missing-sum-type-case` instead of failing the
  run.
- golangci-lint's `//nolint:exhaustive` is not read. The monorepo has 65 in 32
  files at `69c60b8`, six of them in non-test files. Sixty-four trail a map
  literal line, including named map types, and become `//glippy:ignore-line
  missing-enum-map-key -- <reason>`. One sits on its own line before a switch in
  application H's `internal/bootstrap` and becomes `//glippy:ignore
  missing-enum-switch-case -- <reason>`.

## Diagnostics

Enum messages keep upstream text so reviewers recognize them. The sum-type
message drops the absolute declaration path, which would make output
machine-dependent: `missing cases in type switch of sum type pkg.X: A, B`.
Ranges are the `switch` keyword and the map literal's type expression, so
the primary line, and therefore suppression and baseline ownership, matches
upstream's start position. No fix is offered; which branch a new member
needs is not inferable.

## Parity Method

For each monorepo application, extract `origin/main` with `git archive`,
run golangci-lint v2.14.0 with only `exhaustive` and `gochecksumtype`
enabled and the floor settings, and run Glippy with the three rules and the
configuration above. Normalize both to application, relative path, line,
check, and the sorted set of missing names, and require equal sets. Record
the result and every justified difference in this note.

## Parity Result, 2026-12-04

The run used monorepo `origin/main` at `69c60b8` for all ten applications (A to
J). golangci-lint v2.14.0 ran with `uniq-by-line = false` and no issue caps, so
it reported every raw finding. Glippy ran the three rules from pull requests
#20, #21, and the map-key slice, built together.

| Application | Both | golangci-lint only | Glippy only |
| --- | --- | --- | --- |
| C | 0 | 0 | 1 |
| E | 0 | 0 | 5 |
| G | 0 | 0 | 34 |
| H | 76 | 0 | 1 |
| I | 56 | 0 | 0 |
| J | 0 | 0 | 24 |
| A, B, D, F | 0 | 0 | 0 |

Every one of the 132 golangci-lint findings matched a Glippy finding by path,
line, check, and missing-name set. All 65 Glippy-only findings are the 65 sites
that golangci-lint hides with `//nolint:exhaustive`, which Glippy does not read;
the monorepo switch converts them as the Directives section describes. Neither
tool reported a sum-type finding, because both `//sumtype:decl` interfaces are
switched exhaustively. The application H and I findings are real under the floor
settings: those applications do not run the shared floor today, so the monorepo
switch must fix or suppress them.

## Slice Plan

Each slice is one pull request under 800 counted lines including tests.

1. This note.
2. `missing-enum-switch-case`: enum discovery for local and imported enums,
   type-parameter unions, directives including the default-case directive,
   the three options, fixtures, and regenerated rule documentation.
3. `missing-enum-map-key`: map literals on the shared discovery.
4. `missing-sum-type-case`: the analyzer, its package fact and dependency
   filter, adapter registration, fixtures, and documentation.
5. Monorepo parity run and its record in this note, plus any precision
   fixes it requires.

## Revisit Triggers

Port an unported exhaustive mode when a consumer needs it. Move regular
expression validation to configuration load if the rule-option contract
gains per-rule validators. Read imported
enum directives only if a consumer relies on `//exhaustive:ignore` across
packages; superseded on 2026-12-13, when the enum rules began reading
them through package facts. Promote `missing-sum-type-case` toward `correctness` after corpus
evidence shows its findings are defects. NilAway stays out of scope.

## Promotion Of missing-sum-type-case, 2026-12-12

DEVELOP-6724 checks the bar this note sets: corpus evidence that the
rule's findings are defects. A read-only run on 2026-12-12 over 248
Golib modules, seven of which did not load, and nine private application
modules reports nothing; two private application packages declare
`//sumtype:decl` interfaces and the rule reports no type switch on them.
Zero findings show no defect, so the bar is unmet, and the strict
default of `default-signifies-exhaustive`, which reports deliberate
default clauses, remains a project policy choice. The rule stays in
`restriction`.

## Imported Ignore Directives, 2026-12-13

DEVELOP-6723 closes the semantic boundary that "Adapter Or Native"
recorded and supersedes the native execution in the Decision table: an
`//exhaustive:ignore` doc comment on a type or constant declaration now
applies to switches and map literals in every package that imports it,
as upstream's facts make it do.

Native types-tier rules receive no facts; the effect facts that
`OwnedHTTPResponseResult` reads exist only for control-flow and SSA
rules, and moving a restriction rule there would load SSA for its
dependencies. The typed adapter does carry go/analysis package facts
in the types tier, as `missing-sum-type-case` shows, so both enum rules
now run as Glippy-owned analyzers through `AdaptAnalyzer` with a run
binding for their options. Both require one fact-only analyzer that
exports a package fact listing the package-scope type and constant
names its `//exhaustive:ignore` doc comments exclude, including every
constant declared with an ignored alias, since importers see such a
constant under the aliased type. Dependencies run only that analyzer
and skip the rules' checks. A dependency fact filter with identity
`exhaustive-ignore-directive-v1` admits only packages whose compiled
sources contain the directive, so the fact waves load syntax for those
packages alone rather than for every package that declares a constant.
The fact holds exported string fields and round-trips through the
dependency fact cache: a test reads it back with a different root
selected, and another changes only the directive between cached runs
and sees the finding flip.

The tier stays `types` in `testdata/contracts/v1/rules.txt`. The
declared scope widens from `package` to `closure`, because findings
now depend on what imported packages declare. The rule-option error
now names the rule the way every adapted rule's does. The adapter no
longer turns a diagnostic category into a `#category` help link when
neither the analyzer nor the diagnostic has a URL, so these findings,
like those of any adapted rule without a URL, carry no help link.

Fixtures cover a member, a type, an alias and a whole `type ( ... )`
group, a test-only enum seen from an external test, and an enum that
the switch's package reaches only through another package. The near
misses are a trailing or detached comment, a block comment, an ignore
on one type of a grouped declaration, which leaves its neighbor
checked, and a directive in a file the build excludes. A
function-local declaration with the same name as an exported one is
not exported in the fact.

Three boundaries remain. A dependency with type errors exports no
fact. The analyzers see a package's editable files, not its
cgo-processed ones, so an ignore in a file that uses cgo applies only
within its own package. An enum whose package the switch's package
reaches only through another package's export data has only the
constants that export data carries, which is not new here. The
`ignore-enum-types` and `ignore-enum-members` options remain for these
cases and for enums whose packages cannot be edited.

A read-only run of both rules over 248 Golib modules and nine private
application modules gives the same 1,235 findings before and after the
change. The run took 116 s against 48 s before, and two timed runs of
both rules on go-identity took 0.55 s against 0.26 s, both measured
before dependencies ran only the fact-only analyzer. The added time is
the fixed cost of the shared fact pass, which every run that selects
either rule pays even when no package holds the directive: its go list
metadata load, the filter stat-reading every dependency's compiled
sources, and the reload of the roots. Loading packages that hold the
directive is not the cause. Both rules are opt-in restriction rules, so
only configurations that select them pay it.
