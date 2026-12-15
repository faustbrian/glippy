# Exhaustive Enum And Sum-Type Rule Feasibility, 2026-12-03

## Decision

Build both checks into Glippy as three opt-in `restriction` rules, written
from scratch against Glippy's rule contracts rather than copied or adapted
from upstream:

| Rule ID | Replaces | Execution |
| --- | --- | --- |
| `missing-enum-switch-case` | `exhaustive` with `check = switch` | native types-tier rule |
| `missing-enum-map-key` | `exhaustive` with `check = map` | native types-tier rule |
| `missing-sum-type-case` | `gochecksumtype` | Glippy-owned `go/analysis` analyzer with a package fact, run through the typed adapter |

Parity is measured against the versions the monorepo runs today, with the
codebase's settings, before the monorepo drops either linter from its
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
  accepted and have no effect, exactly as upstream with the codebase's flags.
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
them from the imported packages' compiled files. Promote `missing-sum-type-case` toward `correctness` after corpus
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
recorded: an `//exhaustive:ignore` doc comment on a type or constant
declaration now applies to switches and map literals in every package
that imports it, as upstream's facts make it do. Both rules stay native
types-tier rules.

A first version ran both rules through the typed adapter with a package
fact, as `missing-sum-type-case` does. It found the same 1,235 findings
over 248 Golib modules and nine private application modules, but the
run took 133 s against 54 s, and go-identity 0.55 s against 0.26 s.
The added time was the fixed cost of the shared fact pass, paid even
when no package holds the directive: its go list metadata load, the
filter stat-reading every dependency's compiled sources, and the reload
of the roots. The timings above include a fact-only prerequisite
analyzer that dependencies ran alone; it did not reduce that cost.

The rules now read the directives on demand. The types-tier context
gives a rule that declares `ReadsImportSource`, as both do, the text of
the compiled Go files the go command lists for any package in the
analyzed package's import closure, an overlay's text before the disk's.
When a switch or map key uses an enum that another package declares, the
rule reads that package's sources once per analyzed package; a package
that declares no checked enum is never read. It parses only the files
that contain `//exhaustive:ignore` and collects the top-level type and
const declarations whose doc comment carries it. It leaves out those
constants and the constants of those types, including constants declared
with an excluded alias or an alias of one, the same way in the declaring
package and in its importers. Sources it cannot list, read or parse fail
the run. The run cache's key digests the source files of every package
the listing reaches, dependencies included, so changing only the
directive gives a new key; a test changes only the comment text between
cached runs and sees the finding flip end to end. Three timed runs each
on go-identity give 0.26 to 0.36 s for main and 0.27 to 0.65 s for this
change, the slowest being the first, cold run; the other runs are within
0.03 s of each other, and the findings are identical. Two runs over the
whole corpus took 50 s and 50 s on main and 46 s and 49 s with this
change, with the same 1,235 findings.

The declared scope widens from `package` to `closure`, because findings
now depend on what imported packages declare. Fixtures cover a member,
a type, an alias and a whole `type ( ... )` group, a test-only enum seen
from an external test, and an enum that the switch's package reaches
only through another package. The near misses are a trailing or
detached comment, a block comment, an ignore on one type of a grouped
declaration, which leaves its neighbor checked, and a directive in a
file the build excludes. An ignore in a file that imports "C" holds,
because the cgo-processed file the go command lists keeps the doc
comment.

The `ignore-enum-types` and `ignore-enum-members` options remain for
enums whose packages cannot be edited. The selection-dependent members
this section first recorded are resolved below.

## Members Through Export Data, 2026-12-13

DEVELOP-7412 makes an enum's members the same whichever packages a run
selects. Before it, an enum whose package the switch's package reached
only through another package's export data had only the constants that
export data carried, usually none, so `missing-enum-switch-case` and
`missing-enum-map-key` checked the enum when its package was a root and
skipped it otherwise.

The rules now tell the two cases apart by `Complete` on the imported
`*types.Package`: export data marks complete only the package it is read
for, and a package type-checked from source is complete too. A complete
scope still gives the members. For an incomplete one, the rules read the
package's compiled sources through `ImportSources`, which lists only the
files the build compiles, and type-check a reduced copy with go/types:
its const declarations, the type declarations whose type is another
named type, such as `type T int` or `type A = T`, and the imports those
use, each checked the same way from its own sources with the analysis
target's type sizes. Each import path resolves, with its package name,
through the importing package's imports as the load lists them, so a
standard-library import of a vendored package finds its `vendor/`
package. An import the load does not bind fails the run only while a
qualifier the kept declarations use has no import. Members are the
exported constants of each enum type the partial scope holds; a member
the partial scope also holds takes its value from there, so it compares
equal to case values read from export data, and the
`//exhaustive:ignore` directives apply as before. Ordering keeps #629's
value-then-name rule on the `declaredAt` lines. Sources that cannot be
listed, read or parsed fail the run, as directive reads do.

The reduced check leaves out variables, functions, composite types and
`unsafe`, because type-checking whole dependency closures from source
for every analyzed package would cost far more than these rules. A
member whose value needs one of them has no value and is left out when
its package is reached only through export data, unless that export
data carries the constant. `unsafe` is dropped rather than resolved
because go/types gives `unsafe.Sizeof` of a left-out type a wrong size
instead of no value. These members stay a recorded limitation of both
rules.

A fixture declares an enum with iota and a blank, an implicit repeat, a
conversion, an alias, a duplicate value, a constant of a package whose
name differs from its path, a second file, an unexported member, an
ignored member and a member in a file the build excludes. It runs both
rules on `./use` and on `./...` and expects the same finding from each.
The boundary fixture of the previous section now reports `deep.Kept` in
both selections.

Two further fixtures guard the source reading. One reaches net/http's
ConnState through a package that re-exports it, so the reduced check
resolves the vendored golang.org/x/net imports of the standard library
through the load rather than by their written path, which used to fail
the run. The other runs on linux/386 with a member declared as ^Flags(0)
of an unsigned type, so the reduced check uses the target's sizes and
the member keeps its 32-bit value, which used to differ from the value
in export data.

A read-only run of missing-enum-switch-case and missing-enum-map-key
over the Golib modules and nine private application modules on the
merged head finds one finding that main does not:
go-config/yaml/yaml.go:204, a switch on libyaml.Kind missing
DocumentNode and StreamNode. The switch names AliasNode, MappingNode,
SequenceNode and ScalarNode and has a default clause, which does not
count unless default-signifies-exhaustive is enabled. libyaml is an
internal package of go.yaml.in/yaml/v4 that the module reaches only
through export data, so main saw only part of its members. The finding
is correct under the rule's contract. The other 1235 findings are
unchanged.

## Shared Reduced Checks, 2026-12-13

DEVELOP-7449 shares the reduced check of the previous section among the
analyzed packages of a load. Before it, the checker lived in a memo of
each analyzed package, so N packages that switch on one enum reached
only through export data each read, parsed and type-checked the same
closure, and each kept its own checked copy until the run ended.

The types tier now makes one `rules.LoadScope` per run and hands it to
every context of a rule that reads import sources, with a lookup that
identifies the package the load lists under a path in the analyzed
package's closure. The identity is the listed `*packages.Package`, so a
test variant, which the load lists under its package's path, is checked
apart from the package it recompiles. The scope holds one checker per
target `types.Sizes`, and the checker keeps each package's reduced check
and the first error reading its closure's sources by that identity. A
package's identity fixes its compiled files and the packages its imports
bind to, so the result is the same whichever analyzed package asks
first, and an error fails every analyzed package that reaches it, as
before. Nothing outlives the run: a new load gets a new scope.

The fixture module has `base`, with 1,000 constants and 240 functions in
four files; `enum`, which declares `Mode` with 1,000 members derived
from `base` and 240 functions; `wrap`, whose `Get` returns an
`enum.Mode`; and N packages under `use/`, each switching on `wrap.Get()`
with one case. The run lints `./use/...` with only
`missing-enum-switch-case`, so `enum` and `base` are reached only
through export data. Each figure is the median of three runs on one
macOS development machine with `GOMAXPROCS=4` and `nice`, the build
cache warm.
Cold empties the Glippy cache first; warm reruns with it.

| N   | Head   | Cold real | Cold user | Cold RSS | Warm real |
| --- | ------ | --------- | --------- | -------- | --------- |
| 100 | main   | 0.75 s    | 0.71 s    | 167 MB   | 0.16 s    |
| 100 | shared | 0.44 s    | 0.31 s    | 72 MB    | 0.17 s    |
| 400 | main   | 2.06 s    | 1.99 s    | 493 MB   | 0.26 s    |
| 400 | shared | 1.20 s    | 0.83 s    | 168 MB   | 0.32 s    |

A warm run answers from the Glippy cache without type-checking, so
sharing does not change it; the warm differences are noise between
runs. Both heads print the same findings byte for byte at both sizes.

`importedEnumIgnores` still reads and parses the enum package's sources
with comments once per analyzed package to find its directives. That
parse keeps no type information and was not measured as a cost here.
