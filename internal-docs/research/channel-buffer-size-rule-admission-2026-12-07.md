# Channel Buffer Size Rule Admission, 2026-12-07

## Candidate

Audit row B12 of DEVELOP-6714. The
[expert guidance survey](go-expert-guidance-2026-12-04.md) recorded the
Uber style guide's advice that a channel should be unbuffered or have a
buffer of one, and left it out because the sources conflict: Google sets no
limit, and the pipelines post and Dave Cheney size result channels so
senders never block. A conflict between defensible styles is the case the
opt-in restriction preset exists for, so this record admits
`channel-buffer-size` there.

## Existing Coverage

- `abandoned-unbuffered-send` reports the goroutine leak an unbuffered
  result channel can cause, the opposite concern.
- `unbuffered-signal-channel` requires a buffer for `signal.Notify`, where
  a buffer of one is what this rule allows.
- No rule reported buffer sizes.

## Contract

The rule reports a `make` call of the predeclared `make` whose first
argument is a channel type, including a named channel type and a type
parameter whose core type is a channel, and whose size argument is a
constant other than 0 or 1, such as `64`, a named constant or `1 << 4`. The
finding underlines the size and states its value.

A size computed at run time, such as `len(jobs)`, is not reported: sizing
a channel to the number of senders is how the pipelines post keeps senders
from blocking, and the rule enforces only the Uber preference for fixed
sizes. Both styles stay available: a codebase that follows Google's
guidance leaves the rule off, and one that follows Uber's enables it.

Positives with fixtures: literal sizes, a named constant, a named channel
type, a send-only channel, a shifted constant, a constant `len` of a
string, and a type parameter. Near misses with fixtures: no size, sizes 0
and 1 including `1 << 0`, a variable size, slices and maps, and a local
function named `make`.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase reports 364 findings: 92 in
applications A–D and 272 in golib, 349 of them in test files, where small
buffers collect results from a known number of goroutines. The 15
production findings are signal channels with a buffer of two, an input
event queue of 4,096, subscription buffers of 64, a write limiter of 32,
and conformance and example helpers that size result channels to their
sender count. All are correct code: each is the deliberate sizing Uber's
rule asks to justify, and none is a defect. go-passkey did not load
because of a type error in its own tests.

## Presets

Restriction. A larger buffer is sometimes right, and the sources disagree,
so the rule cannot join a curated preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits call expressions. It skips generated files,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered: changing the buffer changes when senders block.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
