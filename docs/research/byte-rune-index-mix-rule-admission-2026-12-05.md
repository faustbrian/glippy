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
Index function of `s` or `len(s)`, plus or minus a constant, a constant plus
the offset, or the offset plus the byte length of a string, as in
`strings.Index(s, sep)+len(sep)`. It also reports an index or slice bound on
`s` itself whose value counts the characters of `s`:
`utf8.RuneCountInString(s)`, `len([]rune(s))` or the length of a rune slice
converted from `s`, plus or minus a constant, when `s` is written at most
once in the function and not between the count and the bound. A local
variable is followed only when it is written exactly once: a second
assignment, an increment, a range assignment, or taking its address,
including inside a function literal, stops it.

## Near Misses

Each has a fixture: a rune slice indexed by its own length, a string indexed
by a byte offset into itself, an offset into a different string, an offset
variable assigned twice, an offset variable reassigned by `for i = range`,
a `bytes.Index` offset, a parallel assignment whose other value is used, a
rune count compared with a constant, a count of one string used on another,
a count assigned twice, a shadowed string, a count whose address is taken, a
count reassigned in a closure, and a count used on a string reassigned to
`strings.Repeat("=", count)` after it was taken. `strings.LastIndex`,
`strings.IndexByte` plus a constant, `len(s)` as a third slice bound, a
constant plus an offset, and an offset plus `len(sep)` are positives.

## False-Positive Boundary

A string known to be ASCII, such as a validated identifier, is still
reported; the mix is then harmless today but breaks if the validation
changes. Values passed through fields or calls are not followed.

## Frequency And Dogfood

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy found no reports before and after the changes above, so
the rule is preventive.

## Preset

The rule joins the `suspicious` preset, which the `strict` and `pedantic`
profiles enable: mixing the two counts on one string is a mistake unless the
string is ASCII.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for conversions and string variables. It reads whole
files, skips generated files and packages with type errors, supports Go 1.25
and later, and honors ordinary suppressions.

## Fix

None. Whether to count bytes or characters is a program decision.
