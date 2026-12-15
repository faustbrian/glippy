# Suspicious Map Literal Key Rule Admission, 2026-12-07

## Decision

Admit `suspicious-map-literal-key` to the `suspicious` preset as a
types-tier rule. It ports gocritic's `mapKey` check: in a string-keyed map
literal, it reports the only key with a stray space at one end, and a
non-constant key that repeats an earlier one. Test files are not checked for
stray spaces. No fix is offered.

## Defect

A key such as `"write "` among `"read"` and `"delete"` is a typo: lookups
with `"write"` miss the entry. A repeated non-constant key, such as two
entries keyed by the same field, overwrites the earlier entry; the compiler
rejects repeated constant keys but not repeated variables or fields.

## Source

gocritic v0.15.0, `checkers/mapKey_checker.go`. The whitespace check reports
the single key with one leading or trailing space when no other key contains
a space and no key is a single space; the duplicate check reports a
side-effect-free non-literal key equal to an earlier one.

## Divergence

- A key padded on both ends, such as `" 21 "`, is not reported. The hit run
  found such keys only in tables of input for trimming, where the padding is
  deliberate. gocritic reports them.
- Test files are not checked for stray spaces, because their tables hold
  such inputs on purpose. Repeated keys are still reported in tests.

## Fixture

`internal/rulecatalog/gocritic_defects_test.go` follows gocritic's `mapKey`
testdata: positives for a trailing and a leading stray space, a named string
key type, and a repeated field key; near misses for one-entry literals,
inner spaces, several spaced keys, a single-space key, double padding, both
ends padded, non-string keys, distinct keys, a raw string key, a slice
literal, a type-parameter key, keys built from composite literals, and a test
file, where a repeated key is reported and a stray space is not.

## Hit Run

One capped, sequential run over the applications of the external application
codebase and 253 golib module directories found two reports, both keys padded
on both ends in test tables of inputs for trimming. After the two divergences
above, no reports remain. Seven golib module directories failed to load from
their local checkouts.

## Preset

`suspicious`: outside tests, a key with a stray space at one end, or a
repeated key, loses an entry.
