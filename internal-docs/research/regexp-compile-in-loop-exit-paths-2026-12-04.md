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

A call in the body of a loop that is not itself nested in another loop is now
skipped when every path after it leaves the loop before the next iteration.
Leaving a nested loop does not stop the enclosing loop from running it again,
and the enclosing loop's own walk stops at nested loops, so calls in nested
loops, including loops inside function literals within a loop, keep reporting.
Clippy decides this on the control-flow graph and also skips double-nested
calls followed by `panic` or a function-level `return`; this port stays
conservative there. The rule maps every statement in the body, outside
nested loops and function literals, to whether the loop certainly ends after
it:

- a statement ends the loop when a later statement in the same list is a
  `return`, a built-in `panic`, or an unlabeled `break` that targets the loop,
  and no statement before that terminator contains a `continue` for the loop,
  a `goto`, a `fallthrough`, or a labeled branch;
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
immediately invoked function literal followed by `break`; a call followed by
a nested loop whose `continue` targets that nested loop before `break`; a `go`
statement followed by `break`; an `else if` branch followed by `break`; and a
`select` clause ending in `return`.

These still report: calls with no exit after them; a `continue` before the
exit; a call in an `if` condition or initializer whose body continues or whose
alternative path repeats; `break` inside `switch` or `select`; labeled `break`
and `goto`; a conditional exit; a `continue` nested in an `if` before an
exit; a `fallthrough` into a clause that continues; a call in a loop nested
in another loop and followed by `break`; a call in a loop inside a function
literal within a loop and followed by `return`; and calls in a `for` post
statement.

## Boundary

The analysis is conservative and syntactic. It does not follow labeled breaks,
even when they target the loop, functions that never return, such as `os.Exit`
or `log.Fatal`, or exits from nested loops; those calls keep reporting. A
control-flow-graph version, like clippy's, could remove these limits but would
move the rule from the types tier to the control-flow tier. It cannot add a
report: every skipped call is one the previous version reported, so this is a
precision improvement under the [compatibility
policy](../../docs/compatibility-policy.md) and may ship in a minor release.

## Fixture Change

The shared performance defect fixture used `for { regexp.MatchString(...);
break }` to exercise the rule. That loop now runs the call once, so the fixture
uses `for range data { regexp.MatchString(...) }`, which still reports.

## Frequency And Cost

Our code has no regexp helper call inside a loop, so the change removes no
current finding. The nesting map is built once per file, and a loop's exit map
is built only when a call already matched the helper. The exit map uses one
reverse pass per statement list; each statement's transfer scan walks its
subtree, so a statement nested `d` levels deep is scanned `d` times. Loops
without a matching call pay nothing beyond the existing walk.
