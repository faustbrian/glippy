# Closed Channel Spin Rule Admission, 2026-12-07

## Candidate

Row B18 of the [survey candidate decisions](survey-candidate-decisions-2026-12-07.md),
from the [expert guidance survey](go-expert-guidance-2026-12-04.md): "set a
closed channel to nil in a `select` so the loop does not spin" (Dave
Cheney, "Curious Channels"; 100 Go Mistakes #66). This record admits
`closed-channel-spin` in the suspicious preset. The other half of the row,
signal channels, is `value-signal-channel`.

## Existing Coverage

`busy-select-loop` reports a conditionless `for` around a `select` with an
empty `default`, a different shape. Nothing reports a receive case that
keeps firing on a closed channel.

## Contract

The rule checks every `select` that is a statement of the body of a `for`
loop without a condition. For a case `v, ok := <-ch` or `v, ok = <-ch` with
a named `ok`, it finds the path taken when `ok` is false:

- the case statements before the first `if !ok`, `if ok == false` or `if
  ok` statement and that statement's init, then the body of the `!ok` test
  or the `else` of the `ok` test, followed by the case statements after the
  `if` unless that branch ends in `continue`;
- the whole case body when `ok` is used any other way;

and then the rest of the loop body after the `select`, unless the path ends
in `continue`, followed by the loop's post statement and the loop body
before the `select`, which run before the case is chosen again. It reports the receive when nothing on that path could end
the loop or change its course: no `return`, `goto`, labeled `break` or
`continue` out of the case, channel operation, `select`, `go` or `defer`
statement, assignment to a variable declared outside the case, and no call
other than conversions, builtins other than `panic` and `close`, and
functions of `fmt`, `log` (other than its `Fatal` and `Panic` functions),
`log/slog`, `strings`, `strconv` and `errors`. The finding names the
receive and, as a related span, the loop's `for` keyword.

Positives with fixtures: a logged `!ok` path ending in `continue`, an `if
ok` without `else`, an assignment receive into outer variables with an
unlabeled `break` that only leaves the `select`, and an empty `!ok` branch.
Near misses with fixtures: setting the channel to nil, `return`, a labeled
`break`, `goto`, `panic`, `os.Exit`, a flag checked after the `select`, a
loop with a condition, a call that could stop the loop, a `select` outside
a loop, a single-value receive, a `go` statement on the path, a receive
before the test, a `return` in an earlier `if` with an init, `log.Fatalf`,
`close`, and a receive before the `select` or in the loop's post statement.

## Frequency And Classification

A capped, read-only run over 91 golib modules and the eight application
modules of the external application codebase that the run covers reports
no findings. One golib module did not
load because of a type error in its tests. The fixtures are the evidence
for the contract; the rule is preventive.

## Presets

Once the channel is closed, the reported case is ready on every iteration
and the loop never blocks on it again, so the rule is in the suspicious
preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits function declarations and literals. It
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

None. Setting the channel to nil and leaving the loop are both valid, and
which one is right depends on the other cases.

## Compatibility

The rule is a new opt-in suspicious rule. Profiles that enable the
suspicious preset gain it.
