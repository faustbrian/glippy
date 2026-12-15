# Value Signal Channel Rule Admission, 2026-12-07

## Candidate

Row B18 of the [survey candidate decisions](survey-candidate-decisions-2026-12-07.md),
from the [expert guidance survey](go-expert-guidance-2026-12-04.md): "use
`chan struct{}` and `close` for signals" (Dave Cheney, "Curious Channels";
100 Go Mistakes #65). This record admits `value-signal-channel` as a
restriction rule. The other half of the row is `closed-channel-spin`.

## Existing Coverage

None.

## Contract

The rule tracks local channel variables declared with `:=` or `var` whose
initial value is a `make` call or absent, and unexported struct fields, of
a bidirectional channel type whose element is a boolean or integer type. It
reads every use in the package and reports the declaration when every use
is one of:

- a send of a constant;
- a receive whose value is discarded, as an expression statement or a
  `select` case;
- a `range` without a key;
- `close`, `len` or `cap`;
- an assignment of a `make` call, or a struct literal element, keyed or
  unkeyed, that is one;

and there is at least one receive and at least one send or `close`.

Positives with fixtures: an unexported field sent `true` and received in a
`select`, a local done channel, an `int` channel sent a named constant, a
closed and ranged channel, and a closed and received channel. Near misses
with fixtures: a received value that is returned or assigned, a sent
variable, a channel passed to a function, a `chan struct{}`, a channel that
is never received from, and an exported field.

## Frequency And Classification

A capped, read-only run over 91 golib modules and the eight application
modules of the external application codebase that the run covers reports
no findings. One golib module did not
load because of a type error in its tests. The fixtures are the evidence
for the contract; the rule is preventive.

## Presets

A channel whose constant values are discarded today may be read by later
code, and the change to `chan struct{}` is a readability choice, so the
rule is in the opt-in restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and reads every file of the package once. It skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

None. Changing the element type changes every send and receive and, for a
field, the struct's layout.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
