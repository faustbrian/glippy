# Unused Struct Write Rule Admission, 2026-12-07

## Decision

Admit the golang.org/x/tools `unusedwrite` analyzer as the `suspicious`
rule `unused-struct-write`, for the cases Glippy did not cover. Writing a
field of a struct value, or an element of an array value, changes only
that copy; when nothing reads the copy afterwards the write has no effect,
which usually means the code meant to update a pointer, a slice element or
a map entry. golangci-lint's `govet` runs the analyzer with `enable-all`;
plain `go vet` does not. Part of DEVELOP-6744.

## Existing Coverage

`suspicious-range` reports writes to a range value variable, and
`ineffective-value-receiver-assignment` reports field writes through a value
receiver. The general case, a write to a local struct or array copy or a
value parameter that nothing reads, was not covered.

## Boundary

The rule runs the upstream analyzer unchanged and drops a report that
lies inside a written expression, in an assignment or an increment, whose
base is a value receiver, or a range value variable written inside the
body of a loop that assigns it, in the `:=` or the `=` form, so those
cases keep their existing rules and are never reported twice. Their
narrower scopes decide what is reported for them: a write through a value
receiver in a method with results, for example, is reported by neither.
The upstream analysis follows simple control flow only, skips a package
that imports `unsafe`, and counts a read of any array element as reading the
written one.

The preset is `suspicious` rather than `correctness`, because a dead write
can be harmless leftover code.

## Fixtures

The fixture follows the upstream testdata: a dead field write on a local
struct, a dead array element write, and a dead write to a value
parameter are reported, as are a dead write next to a receiver write in
one assignment, `t.x, local.y = 1, 2`, and a dead write after a `for _,
v = range` loop that reuses an outer `v`, which pins that ownership
stops at the loop body. Not reported: the range-variable writes and the
value-receiver write that the two existing rules own, including their
`++` forms and a write inside a `for _, v = range` loop; a later write
to the same field of that `v`, because upstream counts any other access
to the field anywhere in the function as a use, so the two writes keep
each other alive; without `include-tests`, a dead write in a `_test.go`
file, which a second run with the option reports, with a check that the
test file was analyzed; a write followed by a read, a map update, an
array write followed by a read of another element, pointer receivers and
parameters, and a variable assigned on two paths.

## Frequency And Classification

A read-only run of `glippy check -W unused-struct-write --reporter=short
./...` over the external application codebase's applications and the
reusable `go-*` modules (258 modules; 7 did not load because their local
dependencies are out of step) found 19 reports, all in `_test.go` files
and none in other code. 18 change a value returned by an accessor and then
check that the original is unchanged, which is how a test proves that an
accessor returns a copy; the write is dead by design. One is a test that
sets a configuration field it never passes on, which is harmless leftover
setup. None is a defect, so the rule does not check test files by default;
with that, the corpus gives no report. The boolean option `include-tests`,
off by default, checks them too, for projects that want to find dead test
setup like the last case.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and SSA. It skips test files unless `include-tests`
is set, and skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None, as upstream: whether to remove the write or update the original is
the author's decision.

## Compatibility

A new rule in the `suspicious` preset. This is a minor change.
