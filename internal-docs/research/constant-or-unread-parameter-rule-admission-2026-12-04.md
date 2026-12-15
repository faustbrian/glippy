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

Since 2026-12-07 the rule also checks unexported methods and exported
functions; see the section on them below.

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

These do not report, and each has a fixture: exported functions and
methods, as amended in the section below,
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
on the ten applications under the codebase's `apps` directory and all 139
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

## Methods And Exported Functions, 2026-12-07

DEVELOP-6747 closes the remaining unparam and revive `unused-parameter`
gaps that the golangci-lint overlays of the external application codebase
leave open.

unparam, at the version the overlays use, checks methods too, and skips a
method only when values of its type are converted to an interface that
requires it, or a `var _ I = T{}` line names one. The rule now checks an
unexported method with a body when no interface of its package, declared
or used, including type parameter constraints and embedded interfaces,
has a method of the same name. An unexported method can satisfy only an
interface declared in its own package, so that is a sound test without
conversion tracking; it is stricter than unparam, which reports a method
whose interface is declared but never converted to. A method call through
a selector counts as a direct call, including a promoted call through an
embedded field and a call on a generic type's instance. A method value,
such as `callback := f.method`, and a method expression, such as
`file.method(f, 1)`, whose arguments are shifted by the receiver, make
the method escape, so it is not checked. Exported methods are not
checked, because they may satisfy interfaces of other packages. An
interface declared only in a file the build selection excludes, such as
`var _ closer = file{}` in `file_windows.go` when analysing for Linux, is
not seen, so a method it requires can be reported unless
`analysis.targets` adds that platform.

revive's `unused-parameter` reports an unread parameter of any function
or method. For an exported function outside package main the rule now
reports only a parameter its body never reads: callers in other packages
are unknown, so constant arguments and unused results are not judged,
and the function needs no caller in its package. An exported function
used as a value in its package keeps its signature, and exported
functions declared in test files, where test, benchmark, fuzz, and
example functions have fixed signatures, are not checked. In package
main every function is checked in full, as in unparam. revive also
reports methods that implement interfaces, functions used as values,
and test functions; those differences are deliberate, since the rule's
reports must be removable.

The fixture in `constant_or_unread_parameter_methods_test.go` reports a
pointer-receiver method's unread parameter, a value-receiver method's
constant argument through direct and promoted calls, a method's unused
result, a generic type's method, and an exported function's unread
parameter, and leaves alone methods named by declared interfaces, by an
embedded interface, and by an inline type parameter constraint while the
method is also called directly, an exported method, a method value, a method expression, an exported function used
as a value, an exported stub, constant arguments to an exported function, an
exported function's result that two callers ignore,
and test and benchmark functions. A package main fixture checks an
exported function in full. The earlier negative fixture now gives its
exported function a value use and its method an interface.

A read-only run of all seven new and changed rules together, one module at a
time, over the Go modules of the external application codebase, apart from two
applications under rework, and all 256 golib modules reports 37
new findings, all correct for the loaded configuration:

- 36 on unexported methods: 32 in golib production code, 3 in golib tests,
  and 1 in a private application. Sampled reports include results of a
  conversion context's `divide`, `add`, and `multiply` in go-measurement
  that only tests call, and they discard them; JSON-pointer parameters of
  go-openapi converter methods that always receive the same pointer; and a
  secret writer method in the private application whose `stagePrefix`
  parameter is never read. One report shows the build-selection
  limitation: a go-identity receipt store method is reported as always
  receiving `"user-a"`, because the only caller passing a variable sits in
  a test file behind the `integration` build tag.
- 1 on an exported function: go-http-signature's `Sign` keeps an
  `io.Reader` parameter it documents as ignored for source compatibility.

None is a behaviour defect, and the rule stays in `restriction`.
Seven golib modules, six in go-identity and go-passkey, reported load errors
from in-progress work and were not fully analyzed.
The interface method names cost one pass over the package's type
information per package.
