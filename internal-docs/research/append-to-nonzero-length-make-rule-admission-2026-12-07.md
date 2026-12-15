# `append-to-nonzero-length-make` Rule Admission, 2026-12-07

## Decision

Admit `append-to-nonzero-length-make` to the `suspicious` preset at
warning severity. The types-tier rule reports an `append` to a local slice
variable that a two-argument `make` created with a length that is not the
constant zero, when the function never fills the slice's zero values. No
fix is offered. It ports makezero's append check (`github.com/ashanbrown/makezero`
v1.2.0), restricted to slices that are never filled.

## Defect And Sources

The Go specification says `make([]T, n)` allocates a slice of length `n`
whose elements are zero values, and `append` adds elements after the
current length. Code that reserves room with `make([]T, n)` and then only
appends ends up with `n` zero values in front of the data, so a list of
IDs starts with zeros, a byte buffer starts with NUL bytes, and every
consumer that ranges over the slice sees the extra elements.
`make([]T, 0, n)`, which reserves capacity without length, was intended.
makezero exists for exactly this mistake.

## Contract

A candidate is a variable declared inside the function, parameters
included, that an assignment (`:=` or `=`) or a `var` declaration sets
from `make` with exactly two arguments, a slice type (named or not) and a
length that is not the constant zero. A non-constant length is followed,
because the slice is wrong whenever the length is positive.

Every use of the variable in the function, function literals included, is
classified, and a use that could fill the zero values drops the candidate
wherever it is written, because a closure defined above the `make` can run
after it. Report sites and reads, though, count only when they can see a
slice one of those `make` calls created: they come after the `make` in
the source, or they sit in a `for` or `range` loop that encloses the
`make` and that was entered with the variable already declared, so a later
iteration runs them after the `make`. Appends and reads of an earlier
value, such as `x = append(x, 1)` before `if clear { x = make([]int, n) }`,
are ignored, except that a read inside a function literal counts as
following every `make`, because the literal can run after it; and a loop
whose range variable or body declares the slice
does not count, because each iteration starts with a fresh variable.

The classification is:

- the first argument of `append` is recorded as a report site;
- `len`, `cap`, a conversion, a range expression, a return, the right-hand
  side of an assignment, a spread argument of another `append`, a
  comparison and any other read keep the candidate;
- an assignment to the variable keeps it only when the value is another
  qualifying `make` or an `append` whose first argument is the variable;
- an index, a slice expression, a selector (a method call or method value),
  the address-of operator, and an argument of any other call drop it,
  because each can fill the zero values before or after the append, as in
  `copy(x, src)`, `r.Read(buf)`, `x[i] = v` or a reserved header written
  after the payload is appended.

A slice that is read before its first `append` is also dropped, because
the read uses the zero values as they are, for example to pass a
slice of exactly `n` entries before checking that `n + 1` are rejected.

When the variable is never dropped, each recorded `append` is reported.

## Fixture

`internal/rulecatalog/slice_slog_rules_test.go` ports makezero's cases:
a reported append after `make([]int, 5)`, a named slice type, and the
multi-declaration `a, b := make([]int, 10), make([]int, 0)`, where only
`a` is reported. It adds a `var` declaration with a computed length read
by `range`, `len`, `cap`, an alias and a spread, a later `=` from `make`
with a parenthesized append, a conversion to string, a short
redeclaration that appends, and a compound assignment that only reads
`len`. Near misses cover indexing, reslicing to `x[:0]`, `Read` into the
buffer, `copy`, taking the address, reassignment from another slice or a
tuple-valued call, a short redeclaration from a literal, constant-zero
lengths (literal and named), a `make` with capacity, a map, a type
parameter, a method call on the slice, a write inside a closure, and a
package variable, a slice stored in a struct before an append
extends it, and appends to a local or a parameter before an `if` that
replaces it with `make`. An append that comes first in a loop body that
later assigns the `make` is reported, because the next iteration appends
to the made slice. A fill inside a closure written above the `make`, a
range variable that is appended to before being replaced by `make`, and a
slice declared inside the loop body are near misses, and so is a closure
written above the `make` that reads the slice before the append. `internal/rules/slice_slog_rules_test.go` covers context
errors, a function without a body and the wrong node.

## False-Positive Boundary

A report means a slice made with zero values is only ever appended to, so
the zero values survive into every reader. A program that keeps
leading zero values on purpose would write `make([]T, n)` and then append
only if it wanted `n` zeros followed by data; that shape is rare and is
better written with an explicit loop or `slices.Repeat`. The guard that
drops any filling use errs toward missing a defect: a slice filled in one
branch and only appended in another is not reported.

The loop rule is positional rather than flow-sensitive: an append earlier
in a loop that keeps the variable and later assigns the `make` is
reported even when the loop always exits right after the `make`, for
example with `break`. The rule stays on the types tier, without a control-flow graph, because the
fills it must see, through closures and aliases, are not ordered by the
control-flow graph either, so reaching definitions would refine only that
loop case.

## Hit Run

One capped, sequential run on 2026-12-07 covered the 10 Go modules of the
external application codebase and the 253 golib module directories, and
every module loaded. The first build reported one site, a golib test that
passes a slice of 128 nil entries to check a limit and then appends one
more to check that 129 are rejected. The zero values were intended, so it
was a false positive: the rule now drops a slice that is read before its
first `append`, and the site is a fixture near miss. With that change the
rule reports nothing on the corpus; the change can only remove reports,
and the one site is confirmed silent. A probe module with an append loop
after `make([]int, n)` is reported through the CLI. A third run after the
flow fixes of the second review round also reports nothing. No defect is
filed.

## Preset

`suspicious`, as the ticket proposed: every report is a slice whose zero
values are never replaced, which is the defect makezero targets, and the
filling guard removes the legitimate reserve-then-fill pattern that makes
plain makezero noisy.

## Compatibility

A new rule in the `suspicious` preset. It adds findings for the strict and
pedantic profiles and ships in a minor release.

## Cost

A types-tier rule on function declarations: one walk to find candidates
and, only when one exists, one walk over the uses with an ancestor stack.

## Revisit Triggers

Revisit if hit runs show slices that are filled through an alias, a field
or a helper reached only after the append, which the guard does not see.
