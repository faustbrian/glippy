# Unsynchronized Goroutine Read Rule Admission, 2026-12-07

## Candidate

Row B11 of the [survey candidate decisions](survey-candidate-decisions-2026-12-07.md),
from the [strict rules survey](strict-rules-survey-2026-12-03.md): a variable
a goroutine writes and the parent reads without synchronization. The survey
rejected the broad form because static precision is poor: its sampled
writes were all synchronized through a channel close or a wait. This record
admits the narrow form, where nothing between the `go` statement and the
read could synchronize, as `unsynchronized-goroutine-read` in the
suspicious preset.

## Existing Coverage

None. The race detector finds these races at run time when a test exercises
them.

## Contract

For every `go` statement that starts a function literal, the rule collects
the local variables of the spawning function that the literal assigns with
`=`, an assignment operator, `++` or `--` directly, outside nested function
literals, and before its first channel send or receive, `select`, or
`Lock`, `RLock`, `Wait`, `Do`, `Acquire` or atomic `Load` or
`CompareAndSwap` call, since a write after one of those may be ordered after
the parent's read. It then
scans the statements that follow the `go` statement in the same block and
reports the first read of each such variable that happens before anything
that could synchronize with the goroutine:

- simple statements (assignments, expression statements, increments,
  declarations and sends) are scanned in order until one contains a
  synchronizing operation;
- for `return`, `if`, `switch`, type switch, `for` and `range` statements,
  only the header (results, init, condition, tag, range expression) is
  scanned, and the scan stops after it;
- any other statement, such as a block, `select`, `go`, `defer` or a
  labeled statement, stops the scan.

A synchronizing operation is a channel send or receive, or a call other
than a conversion or the builtins `len`, `cap`, `min`, `max`, `real`,
`imag`, `complex`, `append`, `make`, `new`, `copy`, `delete` and `clear`.
Within a statement that contains one, a read is reported only when the
language orders it first: no operation ends before it, and the innermost
operation around it contains no other operation, as in `fmt.Println(count)`
or `fmt.Println(fmt.Sprint(name))`. A read whose order against a call is
unspecified, as in `compute() + result` or `fmt.Println(compute(), result)`,
is not reported, and taking a variable's address, as in `wait(&err)`, is
not a read. The finding names the read and, as a related span, the
goroutine's write.

Positives with fixtures: a `return`, a call argument, a nested call
argument, an assignment, an `if` condition, a send, `switch`, type switch
and `for` headers, a write before a `Lock`, and a builtin argument. Near
misses with fixtures: reads after `WaitGroup.Wait`, after a channel
receive, after or beside an earlier call, a variable local to the
goroutine, a read before the `go` statement, a goroutine that only reads,
a read inside a `range` body, and a read after `defer`.

## Frequency And Classification

A capped, read-only run over 91 golib modules and the eight application
modules of the external application codebase that the run covers reports
no findings. One golib module did not
load because of a type error in its tests. The fixtures are the evidence
for the contract; the rule is preventive.

## Presets

Every reported read races with the goroutine's write on some execution, so
the rule is in the suspicious preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits function declarations and literals. It
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

None. Waiting with a `sync.WaitGroup`, a channel or `errgroup` are all valid
repairs.

## Compatibility

The rule is a new opt-in suspicious rule. Profiles that enable the
suspicious preset gain it.
