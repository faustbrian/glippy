# New Map Instead Of Clear Rule Admission, 2026-12-07

## Candidate

DEVELOP-6713 reopens clippy's `new_instead_of_clear`, which the
[clippy catch-up review](clippy-catch-up-2026-12-03.md) marked not
applicable because no prototype site qualified and the alias analysis
seemed not worth building. Zero hits and cost are not rejection reasons
under the rule policy, so this record defines a Go shape and admits it as
`new-map-instead-of-clear`.

## Existing Coverage

None. `modernize` suggests `clear` only for a loop that deletes every key.

## The Go Shape

Replacing a map with `make(map[K]V)` and emptying it with `clear(m)`
differ whenever another variable, field, callee, or goroutine holds the
old map: the replacement leaves it its contents and `clear` empties it for
everyone. Clippy gets the proof that nothing else holds it from ownership;
Go needs an alias analysis. The rule uses the narrowest one that is sound
inside one function. It reports `m = make(map[K]V)`, with or without a
size, or `m = map[K]V{}`, when:

- `m` is a local variable declared in the function body with a new map,
  made or written as a composite literal, so it is never nil, and every
  assignment to it is a single assignment of a new map;
- no function literal refers to `m` and its address is never taken;
- every other use indexes it, ranges over it, passes it as the first
  argument of `len`, `delete`, or `clear`, or compares it with nil;
- the assignment does not run inside a `range` over `m`, where `clear`
  would stop the iteration from producing the keys it has not reached.

Under those conditions the old map is unreachable after the assignment, so
emptying it in place is equivalent and reuses its buckets. Fields, package
variables, and parameters are never reported, and neither is a map passed
to any other function, returned, stored, sent, or used as a method
receiver, even when the callee only reads it.

The catch-up's 55 prototype sites were first initializations of nil maps
or replacements of a map still held elsewhere; both are near misses of this
shape.

Positives with fixtures: a map made before a loop and replaced at the top
of each iteration, compared with nil on both sides; a literal map counted,
ranged over, measured, and deleted from before its replacement; a `var`
declaration with a size; and a function where `clear` names a local
variable (reported, fix withheld). Near misses with fixtures: a map that
starts nil, one passed to a function, returned, copied to another variable,
captured by a closure, whose address is taken, replaced inside a `range`
over itself, a field, a package variable, a parameter, a map assigned from
a call or another map, a non-empty literal, a method receiver, a composite
literal element, a channel send, a tuple assignment, a slice, and a
literal of a different named type.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports no
finding. A text search found 32 single assignments of `make(map...)` to a
plain variable outside the excluded applications; the sampled ones are
first initializations of a nil map or a parameter, which the rule leaves
out because `clear` would not be equivalent. One golib module did not load
because of a type error in its tests.

## Presets

The fix is safe and every finding is a real reuse opportunity, but
reallocating to release the memory of a large map is a legitimate reason to
keep the new map. The rule is a performance improvement, so it goes to the
opt-in performance preset, as clippy places `new_instead_of_clear` in its
perf group. Zero hits are not a reason to leave it out.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information and visits assignments. It skips generated
files and packages with type errors, supports Go 1.25 and later, where
`clear` is available, and honors ordinary suppressions.

## Fix

`use-clear` replaces the assignment with `clear(m)`. It is safe under the
conditions above: nothing can observe the difference between the old map
emptied and a new empty map, because nothing else refers to the old map.
It is withheld when `clear` does not name the builtin at the assignment, or
when the assignment contains a comment.

## Compatibility

The rule is a new opt-in rule. It changes no profile, so this is a minor
change.
