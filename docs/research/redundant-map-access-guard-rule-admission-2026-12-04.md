# Redundant Map Access Guard Rule Admission, 2026-12-04

## Defect

A membership check whose two branches do the same update, once on the stored
value and once on the zero value, can be the update alone:

```go
if _, ok := counts[key]; ok {
	counts[key]++
} else {
	counts[key] = 1
}
```

Reading a key that a map does not hold gives the zero value, so `counts[key]++`
already stores 1 for a missing key. The same holds for appending to a slice
entry and for adding to a number or string entry.

## Existing Coverage

This is Staticcheck S1036, inspected in `honnef.co/go/tools` v0.8.1 at
`simple/s1036`. The compiler and `go vet` accept the form, gofmt's `-s`
simplification does not touch it, and the modernize adapter has no matching
analyzer. No Glippy rule covers it.

## Contract

The rule reports an if statement, at its source range, when its initializer is
`_, ok := m[key]`, its condition is that variable, its block and its else
block each hold one statement, `m[key]` may not have side effects, and the two
statements are one of:

- `m[key] = append(m[key], values...)` against `m[key] = T{values...}`, with at
  least one value and no `...` spread;
- `m[key] += value` against `m[key] = value`; or
- `m[key]++` against `m[key] = 1`, where `1` is an integer literal, optionally
  signed, whose value is one.

Expressions match when they are the same after removing parentheses and every
identifier denotes the same object. Side effects follow Staticcheck's test
without purity facts: any call, including conversions and `len` and `cap`, any
receive, and any address-of operation.

## Deliberate Differences From Staticcheck

Staticcheck ignores the `...` in an append and accepts an append without
values. It therefore reports `append(m[k], xs...)` against `[]any{xs}`, which
stores different elements, and `append(m[k])` against `[]string{}`, which
stores a nil slice instead of an empty one for a missing key. The rule reports
neither. It also does not report a guard whose values use the `ok` variable,
because `ok` is true in one branch and false in the other, and it compares
identifiers by object rather than by name. Staticcheck's matcher looks through
a block that wraps either statement, and S1036 does not skip generated files;
the rule reports neither the wrapped form nor generated files, like every
other Glippy rule.

## Near Misses

These do not report, and each has a fixture: an append without values, a
spread append, values that use `ok`, mismatched values, counts or literals,
different keys or maps, a nil or keyed composite literal, a key with a call,
including `len`, `-=` and `--`, `= 2`, a float literal `1.0`, an else-if
branch, an else block with two statements or another target, multiple
assignment, `!ok`, a shadowed `append`, and the shadowed `ok` key. The
Staticcheck test data is part of the parity fixtures.

## False-Positive Boundary

A report is a guard whose two branches store the same entry. Appending values
to a nil slice gives a slice with the same elements as the composite literal,
adding a value to zero or to the empty string gives the value, and
incrementing zero gives one.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the `style`
preset with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to tell predeclared `append` from a shadowing declaration,
to read constant values and to compare identifiers by object. It visits if
statements, skips generated files and packages with type errors, supports Go
1.25 and later, and honors ordinary suppressions.

## Fix

The fix replaces the if statement with the update from the present branch,
removing the indentation it gained inside the block. For the `+=` and `++`
shapes it is the safe fix `remove-map-access-guard`. For the append shape it
is the suggestion `append-without-guard`: on a missing key, appending to the
nil entry can allocate more capacity than the slice literal had, so a later
append to one copy of the entry can overwrite an element another copy sees.
Staticcheck offers the same rewrite as its fix. The rule offers no fix when:

- the appended or added values may have side effects, because a call could
  change the entry and Go does not fix whether `m[key]` is read before or
  after the call;
- `+=` adds a non-constant floating-point or complex value, or a value of type
  parameter type, because adding a negative zero to zero gives a positive
  zero;
- the else statement names an imported package, or a declaration of another
  package, that the update does not, such as the composite literal's type
  through a qualified or dot import, because the import could become unused;
- a comment outside the update would be lost, in which case the fix is
  withheld; or
- the if statement is the else branch of another if statement, where
  Staticcheck's fix produces invalid source.

The appended or added values follow the same side-effect test as the key, so
`len` and `cap` calls there also withhold the fix.

## Staticcheck Parity

Staticcheck S1036 and the rule report the same four positives on Staticcheck's
own test data. On an edge-case package, both report the signed and hexadecimal
literal forms, a non-constant key expression, a float addition and a
multi-line append; the only differences are the empty append, the spread
append and the values that use `ok`, described above. Applying the fixes
produced source that builds.

## Frequency, Cost, And Dogfood

A read-only run of the three rules over the 12 modules of the private
application monorepo and the 93 reusable `go-*` modules reported nothing. Two
reusable modules did not load: `go-passkey` has a type error in its tests
against the current `go-authentication` API, and `go-scim` needs a dependency
missing from the module cache. The rules are preventive.

Each visited if statement does work proportional to the size of its two
statements.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor change.
