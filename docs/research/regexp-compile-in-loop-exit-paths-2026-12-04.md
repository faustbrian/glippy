# Regexp Compile In Loop Exit Paths, 2026-12-04

## Change

`regexp-compile-in-loop` reported every constant-pattern `regexp.Match`,
`regexp.MatchReader`, and `regexp.MatchString` call inside a loop, including
calls that run at most once because the loop always ends right after them:

```go
for _, value := range values {
	if value == "" {
		matched, _ := regexp.MatchString(`^\s*$`, value)
		return matched
	}
}
```

Compiling the pattern once per call is not repeated work there, so the report
is a false positive. Rust clippy made the same correction to
`regex_creation_in_loops` in Rust 1.100 ("do not lint if the regex code path
breaks out of the loop"), recorded in the
[clippy catch-up review](clippy-catch-up-2026-12-03.md).

## Contract

A call in the loop body is now skipped when every path after it leaves the
loop before the next iteration. The rule maps every statement in the body,
outside nested loops and function literals, to whether the loop certainly ends
after it:

- a statement ends the loop when a later statement in the same list is a
  `return`, a built-in `panic`, or an unlabeled `break` that targets the loop,
  and no statement before that terminator contains a `continue` for the loop,
  a `goto`, or a labeled branch;
- inside an `if`, block, or labeled statement, a statement also ends the loop
  when the enclosing statement does and the rest of its own list cannot
  transfer control; and
- inside `switch`, type switch, and `select` clauses, an unlabeled `break`
  leaves the clause, not the loop.

A call is skipped when its innermost statement is a `return` or `panic`, or
when that statement ends the loop and cannot itself transfer control. Calls in
a `for` condition or post statement still always report, and immediately
invoked function literals keep their existing behavior.

## Near Misses

Fixtures pin both sides. These no longer report: a call followed by `break`,
`return`, or `panic`, directly or inside an `if`, `else`, or nested block; a
call inside a `return`; a type switch clause followed by `return`; an
immediately invoked function literal followed by `break`; and a call followed
by a nested loop whose `continue` targets that nested loop before `break`.

These still report: calls with no exit after them; a `continue` before the
exit; a call in an `if` condition or initializer whose body continues or whose
alternative path repeats; `break` inside `switch` or `select`; labeled `break`
and `goto`; a conditional exit; a `continue` nested in an `if` before an
exit; and calls in a `for` post statement.

## Boundary

The analysis is conservative and syntactic. It does not follow labeled
breaks, even when they target the loop, or functions that never return, such
as `os.Exit` or `log.Fatal`; those calls keep reporting. It cannot add a
report: every skipped call is one the previous version reported, so this is a
precision improvement under the
[compatibility policy](../compatibility-policy.md) and may ship in a minor
release.

## Fixture Change

The shared performance defect fixture used `for { regexp.MatchString(...);
break }` to exercise the rule. That loop now runs the call once, so the fixture
uses `for range data { regexp.MatchString(...) }`, which still reports.

## Frequency And Cost

Our code has no regexp helper call inside a loop, so the change removes no
current finding. The exit map is built once per loop with one pass over its
statements plus a transfer scan of each statement list, and the innermost
statement lookup runs only for calls that already matched the helper, so the
cost stays proportional to the loop body.
