# Redundant Range Guard Rule Admission, 2026-12-04

## Defect

A nil check whose only statement ranges over the checked slice or map does
nothing the loop would not do:

```go
if values != nil {
	for _, value := range values {
		use(value)
	}
}
```

Ranging over a nil slice or a nil map runs zero iterations, so the check adds a
branch and a level of nesting without changing behavior, and suggests to
readers that a nil value needs special handling.

## Existing Coverage

This is Staticcheck S1031, inspected in `honnef.co/go/tools` v0.8.1 at
`simple/s1031`. The compiler and `go vet` accept the form, gofmt's `-s`
simplification does not touch it, and the modernize adapter has no matching
analyzer. Glippy's `redundant-nil-check` covers only Staticcheck S1009, a nil
check joined to a length comparison; its findings do not change.

## Contract

The rule reports an if statement, at its source range, when:

- it has no initializer and either no else branch or an empty else block;
- its condition, after removing parentheses, is `x != nil` where `x` is an
  identifier and `nil` is the predeclared identifier;
- its block holds exactly one statement, which, after removing any labels, is
  a range statement over `x` itself or over a package-qualified name of the
  same variable; and
- every type in the variable's type set is a slice or a map. For a type
  parameter, every type term its constraint lists must be a slice or a map.

These are the shapes Staticcheck S1031 matches, including its treatment of an
empty else block as absent. Staticcheck's matcher also looks through a block
that wraps the range statement, as in `if x != nil { { for range x {} } }`;
the rule does not report that rare form.

## Near Misses

These do not report, and each has a fixture: `nil != x`, `x == nil`, a range
over another variable, a range over `x[:]` or `matrix[0]`, extra statements
before the loop, a non-empty else branch, an initializer, channels, pointers to
arrays, range-over-func functions, type parameters constrained to channels, and
a condition such as `len(x) != 0`. The Staticcheck test data is part of the
parity fixtures.

## False-Positive Boundary

A report is an if statement whose removal leaves the program unchanged.
Channels block forever on a nil range, a nil pointer to an array panics when
its elements are read, and a nil function panics when called, so all three are
excluded. Type parameters report only when every listed term is a slice or a
map, so no type set reasoning beyond the listed terms is needed.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the `style`
preset with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to tell slices and maps from channels and pointers. It
visits if statements, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

Staticcheck offers no fix for S1031. The safe fix `remove-nil-check` replaces
the if statement with the range statement and its labels, removing the
indentation the statement gained inside the block. Lines that start inside a
raw string literal or a comment keep their bytes. The variable is an
identifier, so dropping the comparison drops no side effect.

The fix is withheld when a comment outside the range statement would be lost.
It is not offered when the if statement is the else branch of another if
statement, where a range statement cannot stand, or when the range names the
variable through a package qualifier while the condition reaches it through a
dot import, because removing the condition could leave the dot import unused.

## Staticcheck Parity

Staticcheck S1031 and the rule report the same five positives on
Staticcheck's own test data, and the same seven positives on an edge-case
package covering parentheses, labels, package variables, empty else blocks,
an else-if branch and type parameters. Applying the fixes to both packages
produced source that builds.

## Frequency, Cost, And Dogfood

A read-only run of the three rules over the 12 modules of the external
application codebase and the 93 reusable `go-*` modules reported nothing. Two
reusable modules did not load: `go-passkey` has a type error in its tests
against the current `go-authentication` API, and `go-scim` needs a dependency
missing from the module cache. The rules are preventive.

Each visited if statement does constant work outside the type-set walk.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor change.
