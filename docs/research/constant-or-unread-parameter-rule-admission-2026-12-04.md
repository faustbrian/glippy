# Constant Or Unread Parameter Rule Admission, 2026-12-04

## Defect

An unexported function is called only from its own package and that
package's tests, so its call sites are every caller it will ever have. A
parameter the body never reads, a parameter every call passes the same
constant, or a result every caller ignores is dead weight in the signature:

```go
func render(name string, pretty bool) string { ... }

render("a", true)
render("b", true)
render("c", true)
render("d", true)
```

Callers keep supplying `true`, and readers assume `pretty` can vary. This is
item 4 of DEVELOP-6496 and the Go form of the `unparam` linter.

## Existing Coverage

The compiler and `go vet` accept unused parameters and ignored results.
`unused-identifier` treats parameters as used. `unused-result` and
`must-use-result` report the opposite problem, a result that must not be
discarded. No Glippy rule reports dead parameters or results. Staticcheck
does not either; `mvdan.cc/unparam` does and is the reference here.

## Contract

The rule checks unexported package-level functions with a body whose every
reference is a direct call, including through parentheses and explicit
instantiation, and that something other than their own body calls. Calls
from in-package tests count, through the package's test variant. Packages
that use cgo are skipped: their cgo files are type-checked only in generated
form and left out of the analyzed syntax, so calls there are invisible. For
each such function it reports:

- a named parameter the body never reads;
- a parameter that at least four call sites all pass the same constant of
  the same type; and
- a non-error result that no call site uses, when at least two call sites
  ignore it by discarding the call, passing it to `go` or `defer`, or
  assigning it to `_`.

The thresholds and the error exemption follow `unparam`: fewer calls agree on
a constant by coincidence too often, one ignoring caller is weak evidence,
and an ignored error is the business of `blank-error-discard`, which asks the
caller to handle it instead of removing it.

## Near Misses

These do not report, and each has a fixture: exported functions, methods,
functions used as values, single-caller or mixed constants, constants of
different types passed to an `any` parameter, variadic parameters,
underscore-named and zero-sized parameters, stub bodies that only panic,
recursion-only callers, results returned from or assigned by a caller,
functions named by `go:linkname`, and functions in build-constrained files,
by `//go:build` line or GOOS file-name suffix, which may have other
implementations that read the parameter.

## False-Positive Boundary

A report is exact for the loaded configuration: every caller in the package
and its tests either does not need the parameter or result or passes the
same constant. It can be wrong when a caller is invisible to Go, such as
assembly or another package's `go:linkname` pull, or sits in a file the
current build tags exclude.

## Preset

Removing a parameter is a refactor, not a defect fix, and the rule reports
in volume on existing code, so it joins the `restriction` preset, which is
enabled rule by rule.

## Tier, Generated Files, Versions, And Suppressions

It is a package rule at the types tier and reads the in-package test variant
the engine already exposes. Generated files are not report targets but their
calls count. It skips packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

No fix is offered; changing a signature changes every call site.

## Frequency, Cost, And Dogfood

A read-only run compared the rule with `unparam -tests` at its current version
on the ten applications under the monorepo's `apps` directory and all 139
`golib` modules. The rule reports 203 positions and `unparam` 239; 188 are
shared. Of the 51 `unparam`-only reports, most concern methods, exported
functions, and results that always return the same value, such as an error that
is always nil, which this rule's contract leaves out. The 15 rule-only reports
were sampled and are true: for example, `boolPointer` in application A's carrier
mapper always receives `true` at eight call sites, and `loadCommit` in
application B's policy command has a first result that every caller discards.
The applications account for 92 reports, led by application B with 30,
application C with 25, and application A with 23.

The hits are dead signature parts rather than defects, and none was filed;
removing them is ordinary cleanup for each owner.

The rule walks each package's syntax once. The focused benchmark is
`BenchmarkConstantOrUnreadParameterPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the restriction preset and changes no existing
rule.
