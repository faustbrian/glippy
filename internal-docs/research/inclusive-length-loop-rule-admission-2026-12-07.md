# Inclusive Length Loop Rule Admission, 2026-12-07

## Candidate

The [strict rules survey](strict-rules-survey-2026-12-03.md) rejected
inclusive length bounds (row B10) because its three syntactic hits were
correct retry and sentinel loops. The
[survey candidate decisions](survey-candidate-decisions-2026-12-07.md)
admit the shape those loops do not have, an index that runs on every
iteration, to suspicious. This record admits it as
`inclusive-length-loop`.

## Existing Coverage

`index-at-length` reports the literal `x[len(x)]`. A counting loop that
reaches `len(x)` and indexes with the counter is the same panic written
differently, and no rule reported it.

## Contract

`for i := lo; i <= len(s); i++` runs once more than `s` has elements, so
a loop that reaches `i == len(s)` evaluates `s[i]` there and panics.
The rule reports the first `s[i]` in the body that runs on every
iteration when:

- the loop initializes an integer counter with one assignment and
  increments it by exactly one;
- the condition is `i <= len(s)` or `len(s) >= i`, where `s` is a
  variable or a chain of field selections with a slice, string or array
  type;
- the body assigns neither the counter nor the variable at the root of
  `s`, and takes neither address;
- no earlier statement in the body contains a `break`, `continue`,
  `goto`, `return`, a `panic` call, or a call of a function named `Exit`,
  `Fatal`, `Fatalf`, `Fatalln`, `Panic`, `Panicf`, `Panicln`, `FailNow`,
  `SkipNow`, `Skip`, `Skipf` or `Goexit`.

An index runs on every iteration when it is in a statement of the body
itself, including the init and condition of an `if`, `for` or `switch`,
but not inside their blocks, case clauses, `select`, function literals,
or the right operand of `&&` and `||`. The condition is a labelled
related span.

Positives with fixtures: a sum, an assignment through the index with a
start of one and `i += 1`, a string with `len(s) >= i`, a field
selection in an `if` condition with an outer counter, an array, and an
index in a labelled loop's init after nested loops, switches and a
select. Near misses with fixtures: a `break`, `continue`, `goto`,
`return`, `os.Exit`, `panic`, `t.FailNow`, `t.SkipNow`, `t.Skip`,
`t.Skipf` or `runtime.Goexit` before the index when `i == len(s)`, an
index guarded by an `if` or `&&`, strict bounds, slicing, other slices
and offsets, a counter or slice changed in the body, other steps, a
decrementing loop, a function literal, a map, a call operand, a loop
with no init, a non-identifier or float counter, a non-comparison
condition, the counter's address taken, and a nested `range` that
assigns the counter.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports no
findings. One golib module did not load because of a type error in its
tests.

## Presets

Every reported loop panics if it reaches `i == len(s)`, which it does
whenever it runs at all from a start no greater than the length, so the
rule reports only defects and belongs in suspicious.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits `for` statements. It skips generated files
and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

None. Whether the intent is `i < len(s)` or a final sentinel iteration is
a program decision.

## Compatibility

The rule is a new opt-in suspicious rule. It changes no default profile,
so this is a minor change.
