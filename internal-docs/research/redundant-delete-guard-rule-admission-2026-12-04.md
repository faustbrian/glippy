# Redundant Delete Guard Rule Admission, 2026-12-04

## Defect

Checking that a key is present before deleting it does nothing the delete
would not do:

```go
if _, ok := cache[key]; ok {
	delete(cache, key)
}
```

Deleting a key that a map does not hold, or deleting from a nil map, is a
no-op, so the guard adds a lookup and a branch without changing behavior.

## Existing Coverage

This is Staticcheck S1033, inspected in `honnef.co/go/tools` v0.8.1 at
`simple/s1033`. The compiler and `go vet` accept the form, gofmt's `-s`
simplification does not touch it, and the modernize adapter has no matching
analyzer. No Glippy rule covers it.

## Contract

The rule reports an if statement, at its source range, when:

- its initializer is `_, ok := m[key]`, defining a new variable;
- its condition, after removing parentheses, is that variable;
- it has either no else branch or an empty else block; and
- its block holds exactly one statement, which is a call of the predeclared
  `delete` with arguments that match `m` and `key`.

Expressions match when they are the same after removing parentheses and every
identifier denotes the same object. Staticcheck compares identifiers by name,
so it also reports `if _, ok := m[ok]; ok { delete(m, ok) }`, where the
`ok` in the delete call is the new variable and the outer `ok` in the index
is a different one. The rule does not report that guard, because the two keys
can differ. Staticcheck also looks through a block that wraps the
delete statement; the rule does not report that rare form.

## Near Misses

These do not report, and each has a fixture: `!ok`, a guard that also uses the
value, extra statements, a different map or key, `key+""`, a non-empty else
branch, assignment with `=` instead of `:=`, a condition naming another
variable, a type assertion initializer, a shadowed `delete`, and the shadowed
`ok` key described above. The Staticcheck test data is part of the parity
fixtures.

## False-Positive Boundary

A report is a guard whose removal leaves the deleted key, and the map,
unchanged. A key whose dynamic type is not comparable panics in both the
lookup and the delete, so removing the guard keeps the panic.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the `style`
preset with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to tell the predeclared `delete` from a shadowing
declaration and to compare identifiers by object. It visits if statements,
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

The safe fix `remove-delete-guard` replaces the if statement with the delete
statement, removing the indentation it gained inside the block. It matches
Staticcheck's own fix.

The guard evaluates the map and key expressions twice and the fix once, so the
fix is not offered when either may have side effects: any call, including
conversions and `len` and `cap`, any receive, and any address-of operation,
following Staticcheck's side-effect test without purity facts. Staticcheck
offers its fix in that case. The fix is also withheld when a comment outside
the delete statement would be lost, and not offered when the if statement is
the else branch of another if statement, where Staticcheck's fix produces
invalid source.

## Staticcheck Parity

Staticcheck S1033 and the rule report the same two positives on Staticcheck's
own test data. On an edge-case package, both report guards with calls,
receives and address-of operations in the key or map, parenthesized forms,
index expressions as maps, an else-if branch and an empty else block; the
only difference is the shadowed `ok` key above. Applying the fixes produced
source that builds.

## Frequency, Cost, And Dogfood

A read-only run of the three rules over the 12 modules of the external
application codebase and the 93 reusable `go-*` modules reported nothing. Two
reusable modules did not load: `go-passkey` has a type error in its tests
against the current `go-authentication` API, and `go-scim` needs a dependency
missing from the module cache. The rules are preventive.

Each visited if statement does work proportional to the size of the key and
map expressions.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor change.
