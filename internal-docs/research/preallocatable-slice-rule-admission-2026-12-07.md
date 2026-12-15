# Preallocatable Slice Rule Admission, 2026-12-07

## Candidate

DEVELOP-6748 asked for the linters that a golangci-lint configuration runs
and Glippy lacks. This record covers prealloc v1.1.0 and admits
`preallocatable-slice` as a performance rule.

## Existing Coverage

`append-to-nonzero-length-make` reports the opposite mistake, a slice made
with a length and then appended to. No rule reported a slice that could be
made with a capacity.

## Contract

The rule reports a slice variable declared empty, as `var s []T`,
`var s []T = nil`, `s := []T{}` or `s := make([]T, 0)` without a capacity,
when the first later statement in the same block or clause that uses it
is a loop with a known iteration count whose body:

- appends exactly one element to it, with a top-level
  `s = append(s, e)` that runs on every iteration;
- uses it nowhere else, in the loop header or the body;
- has no `break`, `continue`, `goto` or `return` outside function
  literals.

The known counts are `len(x)` for a range over a slice, an array, a
pointer to an array or a map; `n` for a range over an integer; and, for a
counted loop with an increment of one, `n` for `i := 0; i < n` and
`i := 1; i <= n`, and `n + 1` for `i := 0; i <= n`. A counted loop counts
only when its counter has an integer type, its bound is an identifier, a
selector, a literal or the builtin `len` of one, and the body does not
assign, increment or take the address of the counter or of anything the
bound reads.

These are prealloc's default simple-mode conditions: prealloc also gives
up on loops with `return`, `break`, `continue` or `goto`, and on appends
at a deeper nesting level. prealloc checks counted loops only with its
`forloops` option, off by default because of the more varied shapes of
`for` loops; the rule includes them, limited to the shapes above. prealloc
accepts several appends and multi-element appends by summing their counts;
the rule leaves those alone, so every finding has exactly one element per
iteration. Ranges over strings, channels and functions have no count and
are left alone, as in prealloc.

The finding is at the declaration, with the loop keyword as a related
location.

Positives with fixtures: a nil `var` slice, an empty composite literal and
`make` with length 0, ranges over a slice, a map, an integer, an array, a
pointer to an array and a selector, the three counted shapes, and
declarations in a `switch` and a `select` clause. Near misses with
fixtures: a conditional append, two appends, a spread, a multi-element
append, `break`, `continue` and `return` in the loop, a read of the slice
in the loop, a use between the declaration and the loop, a non-empty
literal, `make` with a capacity, an append to another slice, ranges over
a string, a channel and an iterator function, an unbounded, stepped,
non-zero-based, reassigned or differently compared counted loop, a
floating-point counter, a bound the body decrements, takes the address of
or computes, a bound calling a shadowed `len`, a nested loop, an append in
a function literal, two labeled loops, a blank name, a declaration group,
and a multi-value declaration.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
37 findings, 20 of them in the applications and 28 in test files; 14
carry a fix. Every finding was inspected and every one is correct: the
loop appends one element on each of a known number of iterations. Three
are the same vendored JavaScript tooling file under `node_modules` in
three golib modules. Most of the rest build test expectations from small
literal ranges such as `range 24` or a four-element slice literal, where
the saving is small; the production findings convert or collect from
slices and maps of unknown size.

One golib module did not load because of a type error in its tests.

## Presets

The ticket suggests performance, or restriction if precision is poor.
Precision is complete in this corpus and the volume is low, so the rule
goes to performance, which the strict and pedantic profiles enable.

## Tier, Generated Files, Versions, And Suppressions

The rule visits blocks and case and select clauses with type information.
It skips generated files and packages with type errors, supports Go 1.25
and later, and honors ordinary suppressions.

## Fix

`make-with-capacity` replaces the declaration with `s := make(T, 0,
count)`, as a suggestion. A loop over a negative count runs zero times,
but `make` panics on a negative capacity, so a count that is not provably
non-negative, such as a signed `n` in `range n` or `i < n`, is written as
`max(n, 0)`; `len` calls, non-negative constants and unsigned values are
written as they are. A slice declared nil stays nil when the loop runs no
iterations, while the fix makes it empty and non-nil, which code comparing
it with nil or encoding it as JSON sees. The fix is withheld when
statements between the declaration and the loop could change the count,
when the count calls a function other than `len`, when `len`, `make` or a
needed `max` is shadowed, when the declaration declares several names, and
when it would remove comments.

## Compatibility

The rule is new in the performance preset, which the strict and pedantic
profiles enable, so those profiles report more. This is a minor change.
