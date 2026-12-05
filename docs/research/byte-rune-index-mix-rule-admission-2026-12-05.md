# Byte Rune Index Mix Rule Admission, 2026-12-05

## Defect

`strings.Index` and `len(s)` count bytes, while `[]rune(s)` and
`utf8.RuneCountInString(s)` count characters. They agree only for ASCII, so

```go
runes := []rune(name)
initial := runes[:strings.Index(name, " ")]
```

gives the wrong characters, or panics, as soon as the name holds `ä`, `ö` or
`å`, which Finnish customer and street names do. The candidate came from a
comment on DEVELOP-6616.

## Sources

The Go specification on string types, conversions to `[]rune`, and `len` of a
string, and the `unicode/utf8` documentation for `RuneCountInString`.

## Existing Coverage

`string-rune-truncation` and `string-range-rune-conversion` report other
byte and rune mix-ups. `go vet` and Staticcheck do not report this shape.

## Contract

Within one top-level function, the rule reports an index or slice bound on a
rune slice converted from a string variable `s`, inline or through a local
variable assigned once, whose value is a byte offset into `s`: a `strings`
Index function of `s` or `len(s)`. It also reports an index or slice bound on
`s` itself whose value counts the characters of `s`:
`utf8.RuneCountInString(s)`, `len([]rune(s))` or the length of a rune slice
converted from `s`. Bounds may add or subtract a constant, and once-assigned
local variables are followed.

## Near Misses

Each has a fixture: a rune slice indexed by its own length, a string indexed
by a byte offset into itself, an offset into a different string, and an
offset variable assigned twice.

## False-Positive Boundary

A string known to be ASCII, such as a validated identifier, is still
reported; the mix is then harmless today but breaks if the validation
changes. Values passed through fields or calls are not followed.

## Frequency And Dogfood

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy found no reports, so the rule is preventive.

## Preset

The rule joins the `suspicious` preset: mixing the two counts on one string
is a mistake unless the string is ASCII.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for conversions and string variables. It reads whole
files, skips generated files and packages with type errors, supports Go 1.25
and later, and honors ordinary suppressions.

## Fix

None. Whether to count bytes or characters is a program decision.
