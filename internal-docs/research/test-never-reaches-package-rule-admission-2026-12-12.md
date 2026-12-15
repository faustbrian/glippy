# Test Never Reaches Package Rule Admission, 2026-12-12

## Defect

A test that never calls, references or builds anything declared in the
non-test files of its package exercises only literals, test doubles and
other packages, so it passes whatever the package does:

```go
func TestTrim(t *testing.T) {
	if strings.TrimSpace(" a ") != "a" {
		t.Fatal("trim")
	}
}
```

It is often a test left behind after the code it covered moved, or a test
of the standard library or of a sibling package placed in the wrong
package. This is candidate 9 of the
[test-quality survey](test-quality-rules-survey-2026-12-07.md).

## Existing Coverage

No compiler, `go vet` or Staticcheck check relates a test to the package
it tests, and no Glippy rule does. The survey's syntax prototype, which
looked only at the names written in the test body, reported 1,646 Golib
and 470 private tests, mostly tests that reach the package through helpers
or from external test packages.

## What Counts As Reaching The Package

The rule follows each `Test` function through its typed reference graph,
which contains its call graph apart from the limits below. Every identifier is resolved through
go/types to the object it names, and every expression has its type
checked. The test reaches its package when anything it follows:

- names a function, method, variable, constant or type declared in the
  package's non-test files, or, from an external `_test` package,
  anything of the package it tests, such as a helper in `export_test.go`;
- has an expression whose type mentions a type declared there, itself or
  as an element, key, field, parameter, result or type argument, so a
  value of a package type that another package returns counts even when
  no package name is written;
- names anything of another package that imports the package under test,
  directly or indirectly, such as a shared test helper package, whatever
  that callee does.

It follows every function and method declared in the package's test files
that it names, including generic functions and method values, the
initializer of every test-file package variable and constant it reads,
and every method of a test-file type it has a value of, including the
methods and field types of the types it embeds or holds, since an
interface call, such as `io.ReadAll` calling a fake reader's `Read`, or
reflection, such as `json.Marshal` calling a field's `MarshalJSON`, may
run any of them.

Building a value counts: a bare constructor call or a struct literal of a
package type reaches the package, since its methods, such as
`MarshalJSON`, may run through reflection. Testing a mock of a package
interface counts too, because the interface type is the package's.

Only `Test` functions in `_test.go` files of a package with non-test files
are checked. A package counts as an external test package when its path
ends in `_test` and it has no non-test files. An external test package
that does not import its package by name, and tests that start with an
unconditional skip, are not checked.

## Why Not SSA

The first prototype walked SSA from each test, following function
operands, globals and value types. SSA folds constants away and drops
dead code, so `_ = MaxSize` and `var c Config; _ = c` lost their only
reference, and every SSA call edge already appears as a resolved
reference in go/types, which over-approximates it. The reference graph
runs in the types tier, which is cheaper, and reported 51 fewer tests
over the same corpus and none the SSA walk did not; the sampled
differences reach the package through references SSA had dropped, such
as function values assigned to the blank identifier, or through types and
test-file methods the reference graph follows.

## Near Misses

Each has a fixture: a direct call, a call through a test helper, a call in
a subtest, a method value, an interface call on a package constructor's
result, a test-file mock of a package interface, a test-file fake reader
whose `Read` calls the package and is used only through `io.Reader`, a
local variable of a package type, a package variable and constant, a
package function passed to a generic test helper, an instantiation of a
package generic function, test-file globals initialized from package code
directly, through a helper and through a call that initializes two
variables, values of package types returned by another package as a
slice, map key, channel element, array, struct field, function result,
second result and type argument, an external test using a constructor and
a constant, an external test reaching the package through a helper
package and through a helper in `export_test.go`, a fake reader whose
`Read` is promoted from an embedded test-file type, a test-file struct
with a package-typed field passed to `json.Marshal`, a mock embedding a
package interface, a test-file constant derived from a package constant,
a generic test helper whose body is its only reach, a skipped test, a
package with only test files, a package whose non-test files declare
`init`, an external test package that imports its package only blank or
not at all, and a regular package whose path ends in `_test`.

Positive fixtures cover tests of the standard library, a test-file global
table, a local literal, a test-file global of function literals, a local
constant, a test of another package that does not import this one, a fake
of a foreign interface, a test-file interface method call, a test that
uses only another package from a regular package whose path ends in
`_test`, and an external test that uses nothing.

## False-Positive Boundary

The claim is conservative within its stated limits: anything a test can
call is a reference the rule follows, apart from reflection, plugins,
separate processes and registries. A package whose non-test files declare
an `init` function, and an external test package that imports its
package only for its side effects, are not checked, because `init` may
register the package's code, such as a database driver or an image
format, where a test reaches it through another package without naming
it. An external test package that imports its package by name is
checked even when the package declares `init`, so a test in it that
reaches the package only through what `init` registers is reported. A
registry filled by a package-level variable initializer is not seen, and a test-file variable or constant is followed through its
initializer only, not through values `init`, `TestMain` or another test
store in it later. Whether that is a
defect is not exact: many such tests check repository files, architecture
or a dependency on purpose.

## Preset

The rule joins `restriction`, as the survey proposed: the hits below are
correct and mostly deliberate.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve references. It indexes each package's
test-file declarations once, walks each test with its own visited set,
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

No fix is offered. Whether to exercise the package, move the test or keep
it is a test decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the
external application codebase, apart from two applications under rework,
reports 273 tests: 233 in Golib, 92 of them in go-library-tools, and 40
in the external application codebase. Seven go-identity and go-passkey
modules did not load because of in-progress work and were not analyzed.

All 273 were classified by the operations in each test body, and about
60 were read in full: every subprocess hit and a sample across the other
groups.

- 144 check repository files: workflows, documentation, manifests,
  `go.mod`, evidence files or source trees.
- 17 run a subprocess that is not the package, such as `go list`, `git`,
  a script or another command.
- 5 run the package itself as a separate process: three `go run .` tests
  of a command, a test that builds a fixture command from the package,
  and a test that re-runs the test binary to exercise the package in a
  child. These are false positives against the defect, since a change to
  the package fails them, and are the known limitation for separate
  processes; suppress them with the reason.
- 107 exercise other code: a sibling or internal package from a parent
  package's tests, a standard library behaviour the package relies on, a
  test-file harness or model, or a dependency.

The other 268 claims hold: those tests use nothing of their package
in-process, and none was a defect in the sense of a test whose name
promises a check of the package it never makes; the closest are tests of
a sibling package that belong beside it. About 2% false positives and a
correct but mostly deliberate remainder fit the restriction preset.

The whole corpus run took 51 seconds with a warm build cache, about the
time the types tier takes to load the same modules for any rule. An
earlier build panicked on a method of an interface declared in a test
file, which has no declaration to follow, and skipped five modules; the
counts above are from the fixed build, which a fixture pins.

## Compatibility

This is a new rule in the `restriction` preset, which only exact rule
selection enables; it does not change any profile or existing rule, so it
is a minor change.
