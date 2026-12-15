# Unsynchronized Shared State Rule Admission, 2026-12-09

## Candidate

Rust rejects shared mutable access without synchronization at compile
time. Go accepts it, and the race detector reports it only when a test
happens to run both accesses at once. Two goroutines that each run
`count++` on a captured variable, or write a field reached through a shared
pointer, lose updates and can tear multi-word values. This record admits
`unsynchronized-shared-state` to the nursery preset.

## Existing Coverage

- `unsynchronized-goroutine-read` reports a plain local variable that a
  goroutine started by a `go` statement writes and the starting function
  reads straight afterwards. For each `go` statement the new rule runs
  that rule's own analysis and leaves the race between the goroutine and
  the starting function on every variable it reports to it. A write that
  rule drops, such as one after a call named `Do`, or a variable declared
  in an enclosing function, is still reported here.
- `shared-unsafe-value-in-goroutines` reports changes to maps, builders,
  buffers and random sources held in local variables and parameters by
  goroutines that `go` statements start, in a loop or against another
  `go` statement's goroutine, when the variable belongs to the analyzed
  function and its underlying type is a map. The new rule does not report
  such a map change in those two shapes. It does report local maps changed in
  `WaitGroup.Go` or `errgroup.Group.Go` goroutines, or used by the
  starting function, maps of an enclosing function, maps typed by a type
  parameter, and maps in fields and package variables, none of which that
  rule follows.
- `mixed-atomic-access` reports fields and package variables used both
  atomically and directly. A goroutine that makes any sync/atomic call is
  ignored by the new rule, and so is any field or package variable whose
  address the package passes to a sync/atomic function.
- `copied-lock` and `check-then-insert-race` cover lock copies and
  check-then-act on maps.

None of them reports a variable, package variable or field written by one
goroutine and used by another goroutine of the same function.

## Contract

The rule visits function declarations and literals. A site is a function
literal that the function starts with a `go` statement or passes to the
`Go` method of `sync.WaitGroup` or `errgroup.Group`, outside nested
function literals. A site is synchronized, and ignored, when its body,
nested literals included, holds a channel send or receive, `select`,
`close`, `range` over a channel, a sync/atomic call, a call of a method
named `Lock`, `RLock`, `TryLock` or `TryRLock`, or a `Wait`, `Do`,
`Acquire` or `TryAcquire` method of a `sync` or `golang.org/x/sync` type.
That covers a mutex held around the accesses, channel handoff, atomics,
`sync.Once` and a goroutine that itself waits.

An access is a use of a variable declared outside the site, a package
variable, or a chain of field selections rooted at one, such as `s.count`
or `s.inner.total`. It is a write when it is the target of `=`, an
assignment operator, `++` or `--`. Taking an address, calling a method on
the value, and writing an element of a slice are not writes; the element
write still reads the slice variable. An assignment, increment, `delete`
or `clear` of a map element is a write of the map. Accesses in nested
literals of the site do not count.

A site's write conflicts with:

- the same site when it sits in a loop, the variable is declared outside
  that loop, and the loop body, outside function literals, makes none of
  the synchronizing operations above, such as `wait.Wait()`. A receive in
  the loop header, as in `for job := range jobs`, does not order goroutines
  of different iterations and does not count;
- an access with the same key in another unsynchronized site of the same
  function, unless the function makes a synchronizing operation between
  the two sites;
- an access with the same key by the starting function in the simple
  statements (assignments, increments, expression statements,
  declarations, and a final `return`) right after the start, before the
  first one holding a call other than a conversion or a quiet builtin, or
  a channel operation. Uses of a variable that
  `unsynchronized-goroutine-read` reports for the same `go` statement are
  left to it, wherever its read is, as in `count++`,
  `results = append(results, v)` or `count = 5` followed by
  `fmt.Println(count)`. A parent that only replaces the variable with `=`
  is reported here.

A site's read conflicts with a write of the same key by another site or by
the starting function under the same conditions. The rule reports the
first conflicting access of each key once per function, with the other
access or the loop as a related span. Accesses to fields and package
variables updated through sync/atomic elsewhere in the package are left to
`mixed-atomic-access`, except a field of a local struct value, which that
rule treats as an unshared copy and does not report.

A goroutine started in a loop is treated as started on every iteration,
even when a `return` or `break` right after the start means it starts at
most once. That shape is reported and is a stated limitation.

Positives with fixtures: a captured counter in a `WaitGroup.Go` loop, a
field written and read by two goroutines, a package variable written by a
goroutine and the starting function, a nested field read by the starting
function, a goroutine read against a parent write, an append to a field in
a `go` loop, and two goroutines writing one field when a third, nested
literal also writes it in a deferred call, a parent replacing a counter
with `=`, a parent read after a goroutine that calls `http.Client.Do`, a
variable of an enclosing function, a loop over a channel, a three-clause
loop, two starts inside a `select` case, an `errgroup.Group.Go` loop, a
package map written in a loop, and a field map changed with `delete`
against a parent read, two goroutines incrementing a field of a local
struct value that another method updates atomically, a local map in a
`WaitGroup.Go` loop, and a parent `len` of a local map a goroutine
writes. Near misses with fixtures: a mutex around every
access, a channel handoff, sync/atomic functions and types, a
`WaitGroup.Wait` between two starts and inside a loop, `sync.Once`, a
variable declared per iteration, slice element writes, variables local to
the goroutine, a plain local read left to the other rule, parent accesses
after a call or inside a block, readers only, a goroutine that receives
from a context or ranges over a channel, `go f()`, other `Go` methods, and
a parent scan stopped by a receive, a local map in a `go` loop left
to `shared-unsafe-value-in-goroutines`, a parent increment that
`unsynchronized-goroutine-read` reports, a field updated atomically in
another method, a range over a generic channel, an `errgroup` wait between
two starts, a goroutine that waits on a group, and a cross-rule fixture asserting
that an append collector, `count = count + 1`, `count++`, a plain
replacement, a read after `http.Client.Do`, a local map in a `go` loop,
a local map shared by two `go` statements, a local map in a `WaitGroup.Go`
loop, a parent `len` of a local map, and a replacement followed by a
read in a call or an `if` condition, a map of an enclosing function
written from a `go` loop inside `t.Run`, and a type-parameter map written
from a `go` loop each get exactly one finding from the three neighboring
rules together. A goroutine that writes two variables in one statement,
where the starting function reads one and replaces the other, gets one
finding per variable: the read from `unsynchronized-goroutine-read` and
the replacement from this rule, because the hand-off maps each finding
back to the identifier it reports.

## Frequency And Classification

A read-only run over 259 modules, the golib modules, glippy itself and
the ten application modules of the external application codebase, reports
no findings, so no false positives were recorded. Seven golib modules did
not load because of type errors in their own code. A probe module with a
counter incremented by goroutines started in a `WaitGroup.Go` loop is
reported by the same binary and invocation, so the empty result is a
measurement and not a disabled rule. The fixtures are the evidence for the
contract; the rule is preventive.

Recall was measured by seeding five races into copies of two golib
modules, `go-hedge` and `go-bulkhead`, each using the module's own types:

| Seed | Shape | Reported | `go test -race` |
| --- | --- | --- | --- |
| S1 | a captured counter that two goroutines add to, joined by a `WaitGroup` | yes, against the other goroutine | race |
| S2 | a field incremented through a shared `*Report` in a `WaitGroup.Go` loop | yes, against the loop | race |
| S3 | a package-level map incremented from goroutines in a `WaitGroup.Go` loop | yes, against the loop | race |
| S4 | a plain captured counter incremented by `go` statements in a loop with `wait.Add` and `defer wait.Done()` | yes, against the loop | race |
| S5 | a package variable a goroutine writes and the caller returns straight away | yes, against the caller's read | race |

All five are caught, and the race detector reports each of them when a
test runs the seeded function, so recall on these shapes is five of five.
The run found S3 only after map element changes became writes; before
that change the rule missed it.

## Presets

The rule follows only syntactic synchronization in the starting function
and its goroutines. A wait inside another function, or two starts in
branches that cannot both run, is not seen, and such code is reported.
That makes it correct but possibly noisy, so it starts in the nursery
preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits function declarations and literals. It
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

None. A mutex, a channel, an atomic type or a join are all valid repairs.

## Compatibility

The rule is a new nursery rule. Profiles that enable the nursery preset
gain it.
