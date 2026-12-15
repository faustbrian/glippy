# Shared Unsafe Value In Goroutines Rule Admission, 2026-12-07

## Candidate

Row B7 of the [survey candidate decisions](survey-candidate-decisions-2026-12-07.md),
from the [strict rules survey](strict-rules-survey-2026-12-03.md): a value
that is not safe for concurrent use, shared by goroutines. Rust rejects this
at compile time through `Send` and `Sync`; Go leaves it to the race
detector. This record admits `shared-unsafe-value-in-goroutines` as a
restriction rule.

## Existing Coverage

None. `copied-lock` and `go vet` `copylocks` report copied mutexes, and
`mixed-atomic-access` reports fields read both atomically and plainly; no
rule reports maps, builders, buffers or random sources changed by
concurrent goroutines.

## Contract

The rule tracks local variables and parameters of the function that holds a
`go` statement starting a function literal, whose type is a map, a
`strings.Builder` or `bytes.Buffer` (or a pointer to one), or a
`math/rand` or `math/rand/v2` `Rand` (or a pointer to one). It reports a
change to such a variable inside the literal when the goroutine can run more
than once at a time and the literal calls no `Lock` or `RLock` method:

- the `go` statement is inside a `for` or `range` loop of the function and
  the variable is declared outside that loop; or
- another `go` statement's literal in the same function uses the variable.

A change is a map element assignment, increment, `delete` or `clear`; a call
of any `Rand` method; a call of a builder or buffer method other than
`String`, `Bytes`, `Len`, `Cap`, `Available` and `AvailableBuffer`; or
passing a builder, buffer or random source, or its address, to a function.
Passing a map to a function is not a change, because most callees only read
it. Named map types count as maps. Two `go` statements in different branches
of an `if` or `switch` count as two goroutines even when only one can run. The finding names the change and,
as a related span, the loop's `go` statement or the other goroutine's use.

Positives with fixtures: a builder written in a loop's goroutines, a map
changed by two goroutines (both reported, each pointing at the other), a
random source in a loop, a buffer passed to `fmt.Fprint`, a map `delete`
and `clear`, a named map type, a three-clause loop, a builder passed by
address, and a `math/rand/v2` source. Near misses with fixtures: a literal that locks a mutex, a
builder declared inside the loop body, a single goroutine, map reads only,
builder `Len` only, buffer `Bytes` only, an `RLock`, a map passed to a
function, `sync.Map`, an immediately called literal that is not a
goroutine, a variable declared inside the goroutine, and a `go` statement
that calls a function directly rather than a literal.

## Frequency And Classification

A capped, read-only run over 91 golib modules and the eight application
modules of the external application codebase that the run covers reports
no findings. One golib module did not
load because of a type error in its tests. The fixtures are the evidence
for the contract; the rule is preventive.

## Presets

Goroutines that share such a value can be serialized by something the rule
cannot see, such as a channel handoff that lets only one run at a time, and
then the code is correct. The pattern is still worth a look, so the rule is
in the opt-in restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits function declarations and literals. It
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

None. A mutex, a value per goroutine and a results channel are all valid
repairs, and the choice is a design decision.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
