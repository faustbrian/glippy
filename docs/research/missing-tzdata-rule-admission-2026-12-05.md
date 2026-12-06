# Missing Tzdata Rule Admission, 2026-12-05

## Defect

`time.LoadLocation` reads the zoneinfo database from the host. The
[time package documentation](https://pkg.go.dev/time#LoadLocation) lists
where it looks: the directory or zip file named by `ZONEINFO`, then the
system's zoneinfo directories, then `$GOROOT/lib/time/zoneinfo.zip`, then
the `time/tzdata` package if it was imported. An image built `FROM
scratch`, or another minimal image without a tzdata package, has none of
them, so the call fails with `unknown time zone`, and code that falls back
to UTC silently uses the wrong zone. Importing `time/tzdata`, or building
with `-tags timetzdata`, embeds the database, about 450 KB, in the binary.

This is candidate 4 of DEVELOP-6614, in the
[scaling and stability queue](../rule-roadmap.md#scaling-and-stability-queue).

## Existing Coverage

No Glippy rule, Staticcheck check or go vet analyzer checks whether a
program can load the zones it asks for.

## Contract

`missing-tzdata` reports the `main` function of a main package when:

- neither the package nor anything it imports, directly or transitively,
  imports `time/tzdata` (a load with the `timetzdata` tag includes it
  through package `time`); and
- the program reaches a use of `time.LoadLocation`, other than a call with
  the constant name `UTC`, `Local` or the empty string, which need no
  database. A call in a package-level variable initializer of any imported
  package runs at startup and counts as reached. A call inside a function
  counts when rapid type analysis from the main package's `init` and
  `main` functions reaches the innermost function or closure around it,
  the analysis `unreachable-from-main` and `golang.org/x/tools/cmd/deadcode`
  use. A function value, such as `var load = time.LoadLocation`, counts
  only when the analysis reaches `time.LoadLocation` through a call that is
  not a direct `time.LoadLocation` call, because a direct call is judged at
  its own site. The rule records the SSA position of every direct call,
  exempt or not, and any other call into `time.LoadLocation` reaches the
  function values: a dynamic call, reflection, or a call of a local alias
  such as `load := time.LoadLocation`, which SSA lifts into a static call.
  A call through an alias is therefore reported even with the name `UTC`.

Each main package is converted to SSA on its own, from the package and its
imports. Rapid type analysis treats every function whose address is taken
as called once `reflect.Value.Call` is in the SSA program, so a program
shared by every main package in the load would make one binary's result
depend on what else was loaded. The message names the first reached use as
package path, file and line.

## Near Misses

Not reported: programs importing `time/tzdata` directly or transitively,
programs loaded with the `timetzdata` build tag, programs whose only uses
load `UTC`, `Local` or the empty name, calls in functions or closures the
program never reaches even when the function around the closure is
reached, a `time.LoadLocation` function value that no call other than a
direct one reaches, exempt direct calls made by `go` or `defer`, a closure created in an initializer but never called
when nothing calls that signature dynamically, test files and test
packages, and packages named `main` without a `main` function. The fixtures in
`internal/rulecatalog/missing_tzdata_test.go` pin each case, including a
`time.LoadLocation` function value that is reached and local aliases of
`time.LoadLocation` that `main` calls.

## False-Positive Boundary

A call whose name is not a constant is reported even when the name is
always `UTC` or `Local` at run time. `time.Local`, which the runtime loads
from `TZ` and `/etc/localtime` and which falls back to UTC silently, is out
of scope.

A program whose image ships a zoneinfo database does not need the
embedded copy: distroless images include tzdata, Alpine images can add the
tzdata package, and `ZONEINFO` can point at a copy. The rule cannot see
the image. A program built with `-tags timetzdata` only on the `go build`
command line is reported unless the analysis targets list the tag. Both
are why the rule is opt-in.

## Preset

`restriction`. Whether a report is a defect depends on the image, which
the analysis cannot see; teams that ship scratch or other minimal images
enable it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and dependency syntax. It runs once per main package,
skips loads with type errors in non-test packages, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

None is offered. Adding `import _ "time/tzdata"` is a one-line change, but
whether to embed the database or ship it in the image is a deployment
decision.

## Frequency, Cost, And Dogfood

A read-only run with `--only=missing-tzdata` over every Go module in the
private application monorepo at `ae64a43e27` (12 modules) and every module
under the local `go-*` checkouts (253 modules) reported 22 main packages.
Eight `go-*` modules did not load because their local checkouts reference
packages missing from sibling checkouts; that is checkout drift, not a rule
failure.

- 19 are monorepo programs: 12 in `location`, 3 in `track`, 2 in `forex`,
  and 1 each in `checkout` and `postal`. They reach `time.LoadLocation`
  through runtime configuration, `go-calendar`'s timezone package,
  `go-scheduler`'s registry or the MySQL driver's `loc` parameter. Their
  deployed images all have zoneinfo: `checkout`, `forex`, `postal` and
  `track` run on `distroless/static`, which includes tzdata, and
  `location` copies `/usr/share/zoneinfo` into its Alpine image. The load
  targets, benchmarks and probes among them run on developer machines,
  which have zoneinfo. None is a defect today; each would fail on a
  scratch image.
- 3 are `go-scheduler` examples that reach the scheduler registry's
  `LoadLocation`. Examples run on developer machines.
- A run over Glippy itself reports nothing.
- The `ship` programs and others that already import `time/tzdata`
  through their dependencies were not reported.

The cost is one SSA build and one rapid type analysis per main package that
has a candidate use inside a function; the monorepo's `location` module,
with 12 such programs, took 18 seconds of wall time for this rule alone.

## Compatibility

This is a new opt-in rule in the `restriction` preset. It changes no
preset or profile that is enabled by default, so it is a minor change.
