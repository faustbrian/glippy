# If As Logical Operator Rule Admission, 2026-12-04

## Behavior

Two if statement shapes return a boolean the condition already expresses:

```go
if ready {
	return valid(input)
}
return false
```

is `return ready && valid(input)`, and

```go
if found {
	return true, nil
}
return false, nil
```

is `return found, nil`. The branch spells out logic the language states in one
expression and adds a path for readers and coverage. The first shape is the Go
form of clippy's `ifs_as_logical_ops` (Rust 1.101, pedantic), which reports
`if c { e } else { false }`. The second is the multi-result form of clippy's
`needless_bool` early-return guard (Rust 1.100). Both were ranked in the
[clippy catch-up review](clippy-catch-up-2026-12-03.md), where this candidate
had the second-most hits.

## Existing Coverage

Staticcheck S1008 reports `if c { return true }; return false` and its
negation, but only with a single result of literal booleans. It does not
report a non-literal branch result or extra results. The compiler and `go vet`
do not report either shape, and no Glippy rule does.

## Contract

The rule inspects consecutive statements in blocks, case clauses, and
communication clauses. An if statement reports when it has no initializer, its
condition is boolean, its body is a single return, and the alternative is
either an else block holding a single return or the return statement
immediately after it. Then:

- **Logical and** (`logical-and`): both returns have one result, the branch
  returns a boolean that is not the literal `true` or `false`, and the
  alternative returns the literal `false`. The help suggests
  `return condition && result`, parenthesizing an `||` condition or result.
  Evaluation order is unchanged because `&&` evaluates the result only when the
  condition holds.
- **Boolean result** (`boolean-result`): both returns have the same number of
  results, at least two, the first results are the literals `true` and `false`
  in either order, and every other result is the same identifier,
  package-qualified identifier, or basic literal on both paths, so evaluating
  it once is the same as before. When the condition calls a function or
  receives from a channel, only constants, `nil`, and basic literals qualify:
  Go orders calls and receives but not variable reads against them, so a
  variable the call might change could be read at a different time. The help
  suggests `return condition, rest`, negating the condition when the branch
  returns `false`. A leading `!` is removed rather than doubled, and an
  unparenthesized binary condition is parenthesized.

In both shapes the condition and a single result must be untyped booleans or
have exactly the type of the result slot, which go/types records on the
literal. A `bool` condition therefore never replaces a named boolean result, a
type parameter, or an interface result, where the rewrite would not compile or
would change the dynamic type of the returned value.

The help text is the replacement built from the source of the condition and
results, with any line breaks inside them joined into single spaces,
carriage returns trimmed, and comments inside them left out. A parenthesized
negation such as `(!x)` is negated to `x`.

`true` and `false` must be the predeclared constants, so shadowed names never
match. The diagnostic range is the condition.

## Near Misses

These do not report, and each has a fixture: literal `true` and `false` alone
(Staticcheck S1008); a `true` alternative; a branch returning `false` with a
non-literal alternative; initializers, longer bodies, statements between the
if and the return, `else if`, and longer else blocks; equal first literals;
different, called, field-selected, or nested-field other results; a
non-literal first result; shadowed `true` or `false`; a shadowed package
name; non-boolean results; bare returns; a `bool` condition beside a named
boolean, a named boolean result slot, a type-parameter slot, or an `any`
result; and a variable result next to a condition that calls a function.

## False-Positive Boundary

Every report's replacement compiles and returns the same values with the same
types, so every report is a true instance of the pattern. Whether one expression reads better than a branch is a readability
judgment: long `||` chains guarded by an early return, such as checks over a
list of `reflect.Kind` values, can read better as a branch. Such sites need a
reasoned suppression, which is why the rule stays in the pedantic preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to prove boolean conditions and results and to resolve
predeclared constants and package names. It skips generated files and packages
with type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Rewriting a long condition into one expression and
preserving comments inside the branch are readability decisions. The help text
gives the replacement built from the source, joined onto one line.

## Frequency, Cost, And Dogfood

The catch-up prototype found 16 logical-and and 2 multi-result shapes over the
external application codebase and the reusable `go-*` modules. Running the
implemented rule on four modules (`go-openapi`, `go-cache`, and applications A
and B) reported 5 diagnostics:

- one `if !found { return false, nil }; return true, nil` in application A,
  which is `return found, nil`;
- one long three-part `||` guard in application A; and
- three identical `reflect.Kind` guards in `go-cache`, where the branch arguably
  reads better.

All 5 are correct instances. The dogfood also caught a doubled negation in the
suggested replacement (`!!found`), fixed before admission and covered by a
fixture.

The rule visits each block once and does constant work per if statement, with
no extra package loading. The focused benchmark is
`BenchmarkIfAsLogicalOperatorPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the pedantic preset and does not change the
default preset or any existing rule, so it is a minor change under the
[compatibility policy](../../docs/compatibility-policy.md).
