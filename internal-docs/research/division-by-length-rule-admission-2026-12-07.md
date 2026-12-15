# Division By Length Rule Admission, 2026-12-07

## Candidate

The [strict rules survey](strict-rules-survey-2026-12-03.md) rejected
division or modulo by a length (row B9) because its 19 syntactic hits
were mostly fixed-size rings. The
[survey candidate decisions](survey-candidate-decisions-2026-12-07.md)
admit it to restriction: a length can be zero, and the reasons it is not
in those rings live in constructors the rule cannot see. This record
admits it as `division-by-length`.

## Existing Coverage

None. `unchecked-split-index` reports the same panic class for split
results, and the compiler rejects only constant zero divisors.

## Contract

Integer division and modulo by zero panic, and `len(s)` is zero for an
empty slice, map or string. The rule reports `/`, `%`, `/=` and `%=` whose
divisor is exactly `len(s)`, possibly parenthesized, when `s` is a
variable, a package-qualified variable, or a chain of field selections
with a slice, map or string type, unless:

- the function mentions `len(s)` anywhere before the division, other than
  as another divisor, or compares a string `s` with `""`;
- the division is inside a `range` loop over `s` whose body neither
  assigns `s` nor passes it to `delete` or `clear`;
  a body that empties `s` through a method or function call instead
  keeps the exemption, because the rule does not follow calls;
- `s` is a local slice variable defined from a composite literal with at
  least one element and never assigned, ranged into, or addressed again.
  A map literal is not exempt, because `delete` and `clear` can empty
  it.

Function literals are checked with the function declaration that
contains them.

Positives with fixtures: an average, a ring index through a field, `/=`
and `%=` on a map and a string, a parenthesized divisor, a package
variable, a closure, a check of another slice, a package-qualified
standard-library variable, slice literals that are emptied, reassigned,
addressed or ranged into, a map literal, a map literal emptied by
`delete`, and range loops whose body deletes from, clears or reassigns
the ranged value. Near misses with fixtures: an early return on an empty
slice, empty-string tests in either order, a positive-length guard, a
saved length, a `range` over the same slice, a counting loop over it,
arrays and pointers to arrays, constant lengths, float division,
channels, a call operand, a divisor that is not `len`, multiplication,
and slice literals with elements.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reported 32
findings with the first version of the rule. Twenty divided by a local
composite literal with elements, mostly in fuzz tests choosing among
fixed options, and the literal exemption above was added for them.

The rule as admitted reports 12 of those findings, 2 in the applications
and 10 in golib, 6 of them in tests. All are correct code by the
contract: ring buffers and round-robin indexes whose constructors reject
an empty size, a column list assigned only when there is something to
place in it, and test inputs that are never empty. None is a defect. A
second run after map literals lost the exemption and the range exemption
was limited to loops that cannot empty the operand reported the same 12
findings. One golib module did not load because of a type error in its
tests.

## Presets

The findings are instances of the pattern, but the invariant that keeps
each length nonzero is outside the function, so the rule is noisy. It
goes to the opt-in restriction preset, where a codebase that wants every
such division guarded or suppressed with a reason enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits function declarations. It skips generated
files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

None. What an empty input should produce is a program decision.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
