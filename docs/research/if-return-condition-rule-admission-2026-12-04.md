# If Return Condition Rule Admission, 2026-12-04

## Defect

An if statement that returns `true` when its condition holds, followed by a
return of `false`, returns the condition itself:

```go
if len(name) > 0 {
	return true
}
return false
```

`return len(name) > 0` states the result once. The reverse form, which
returns `false` first, returns the negated condition. This is Staticcheck's
S1008, part of the S1 simplification port tracked in DEVELOP-6524.

## Existing Coverage

The compiler and `go vet` accept the form. gofmt's `-s` simplification and
the modernize adapter do not rewrite it. Staticcheck S1008 reports it, and
Staticcheck runs through golangci-lint in the checkout, document, forex,
identity, postal, rate and ship applications. Glippy's
`if-as-logical-operator`, in the pedantic preset, reports the neighbouring
shapes: a branch that returns a non-literal boolean next to `false`, results
with more than one value, and else branches. It deliberately leaves the
single-result `true` and `false` form to S1008, and its findings do not
change; a fixture runs both rules on the same input and checks that each
reports only its own shape.

## Contract

The rule reports the if statement, at its source range, when in a block:

- the if statement and a return statement are the last two statements,
  either possibly labeled, and the statement before them, if any, is not an
  if statement;
- the if statement has no initializer and no else, and its body is a single
  return;
- both returns have one result, each the predeclared `true` or `false`,
  possibly parenthesized, and the results differ;
- the condition, after removing parentheses, is not an `&&` or `||`
  expression; and
- no comment starts inside the two statements, on the lines between the
  statement before them and the if statement, or between the final return
  and the closing brace.

These are Staticcheck's conditions; its pattern matcher also looks through
parentheses and labels. Staticcheck decides which comments belong to the
statements with the comment map, and the rule decides by position. The two
agree on every placement tested, including a comment above the if statement
after a blank line, but they can differ on unusual placements.

## Near Misses

These do not report, and each has a fixture: a series of if statements,
equal results, `&&` and `||` conditions with and without parentheses, an
else branch, an initializer, a body with more than one statement, a body
that panics, multiple results, package constants with the values true and
false, a local constant named `true`, integer results, a non-literal result,
a comment inside the condition, above the if statement, between the
statements, after the final return and before the closing brace, comments
inside one-line forms, an if statement in a switch case body, a block that
ends without an if statement, and a block that ends with a panic.

## False-Positive Boundary

Every report returns the condition or its negation on both paths, so the
replacement has the same result. Staticcheck also reports when the condition
does not fit the result type, such as a `bool` condition in a function that
returns a named boolean type; the rule reports those too, with a help text
that names the needed conversion, and offers no fix.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the `style`
preset with the style and complexity categories, like the other S1 ports.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the predeclared booleans and the result
type. It visits block statements, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

The safe fix `return-condition` replaces the if statement and the return
after it with `return` and the condition. When the if statement returns
`false`, the condition is negated as Staticcheck renders it: `==` and `!=`
swap, ordered comparisons flip, `len`, `cap` or `copy` compared with `> 0`
becomes `== 0`, a leading `!` is removed, a primary or unary expression gets
a `!`, and a parenthesized expression gets a `!` before its parentheses.
Ordered comparisons flip only when both operands are integers or strings;
with a floating-point or type-parameter operand the rule writes `!(a < b)`,
because `a >= b` differs from `!(a < b)` when an operand is NaN.

No fix is offered when either statement is labeled, because the label may
be the target of a goto. The fix is offered only when the condition is an
untyped boolean or has
exactly the type of the result slot, mirroring `if-as-logical-operator`'s
check, so the return compiles and an interface result keeps its dynamic
type. The comment condition above means no reported statement holds a
comment, so the fix never drops one. A test applies every fix and type-checks
the result.

## Staticcheck Parity

Staticcheck's S1008 test data, with its `//@ diag` markers removed so they do
not count as comments, gives the same 13 reports from both tools with the
same suggested expressions, and its comment test data gives no report from
either. Fixtures for a named boolean result, an interface result,
parenthesized results, a parenthesized `&&` condition, labeled statements and
a one-line form with a comment inside the condition also match.

## Frequency, Cost, And Dogfood

A read-only run of the three S1 rules over the 261 modules under the private
application monorepo at `ae64a43e27` and the reusable `go-*` modules, with
packages that did not load skipped, reported no instance of the form. The rule
is preventive; Staticcheck already enforces S1008 in seven of the
applications.

Each visited block does constant work. The focused benchmark is
`BenchmarkIfReturnConditionPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change. `if-as-logical-operator`'s known limitation now names this rule.
