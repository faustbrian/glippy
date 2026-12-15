# Sprintf For Conversion Rule Admission, 2026-12-07

## Candidate

DEVELOP-6748 asked for the perfsprint v0.10.1 checks that a golangci-lint
configuration runs and Glippy lacks. This record covers perfsprint's
integer-format, bool-format and hex-format checks and admits
`sprintf-for-conversion` as a performance rule.

## Existing Coverage

`unnecessary-sprintf` reports `fmt.Sprintf("%s", s)` of a string, and
`sprint-of-literal` reports `fmt.Sprint` of a string literal. No rule
reported fmt calls that format one integer, boolean or byte value.

## Contract

The rule reports `fmt.Sprintf` with a constant format and one argument,
and `fmt.Sprint` with one argument, which formats it as `%v`. A leading
explicit index `%[1]` is dropped, as perfsprint does. The verb and the
argument's type choose the replacement:

| Verb | Type | Replacement |
| --- | --- | --- |
| `%d`, `%v` | `int` | `strconv.Itoa(x)` |
| `%d`, `%v` | `int8`, `int16`, `int32` | `strconv.Itoa(int(x))` |
| `%d`, `%v` | `int64` | `strconv.FormatInt(x, 10)` |
| `%d`, `%v`, `%x` | `uint`, `uint8`, `uint16`, `uint32` | `strconv.FormatUint(uint64(x), 10)` or base 16 |
| `%d`, `%v`, `%x` | `uint64` | `strconv.FormatUint(x, 10)` or base 16 |
| `%t`, `%v` | `bool` | `strconv.FormatBool(x)` |
| `%x` | `[]byte` | `hex.EncodeToString(x)` |
| `%x` | `[N]byte` | `hex.EncodeToString(x[:])` |

Each replacement produces the same text as fmt for every value: fmt
formats these types with `strconv`'s algorithms, and `%x` of bytes writes
two lowercase hex digits per byte, as `hex.EncodeToString` does, including
the empty string for a nil slice. The argument's type must be the
predeclared type itself or an alias of it. A defined type, such as
`type ID int`, can implement `fmt.Stringer` or `fmt.Formatter`, which fmt
calls instead, so it is left alone, as perfsprint leaves it. A type
parameter is left alone for the same reason. `rune` and `byte` are aliases
and count.

Positives with fixtures cover every row, `fmt.Sprint` of an integer and a
boolean, `%[1]d`, an alias of `int`, arithmetic arguments, and an array
literal, which is reported without a fix because it cannot be sliced.
Near misses with fixtures: a defined integer type with a `String` method,
a defined boolean type, a defined byte slice type, a slice of a defined
byte type, `float64`, `uintptr`, `[]rune`, flags and widths such as `%5d`
and `%+d`, `%x` of a signed integer and of a string, `%X`, `%v` and `%d`
of bytes, `%s` of an integer, two directives, `%[2]d`, a non-constant
format, extra arguments, `fmt.Sprint` with two arguments or a string,
`fmt.Sprintln`, a spread argument list, and a generic function.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
104 findings, 19 of them in the applications and 66 in test files. One
golib module did not load because of a type error in its tests. Every
inspected finding, a fifth of them spread over all modules, is a correct
rewrite. Most are `fmt.Sprint(index)` in subtest names, integer IDs and
ports formatted with `%d`, and `%x` of a digest. A digest from
`sha256.Sum256` is an array returned by a call, so those findings carry
no fix. No finding was a false positive.

## Presets

The ticket places the rule in performance, and the evidence agrees: every
finding is a correct, behavior-preserving rewrite that avoids format
parsing and an interface conversion, and the replacement is as clear as
the original. The performance preset is enabled by the strict and
pedantic profiles.

## Tier, Generated Files, Versions, And Suppressions

The rule visits call expressions with type information. It skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

`call-conversion-function` replaces the call with the conversion, as a
suggestion. It adds the `strconv` or `encoding/hex` import, keeps an
existing alias, and lets the fix engine remove a `fmt` import that is no
longer used. It is withheld when the package name is shadowed or bound to
another package, when the value is an array that is not a variable, and
when the replacement would remove comments.

## Compatibility

The rule is new in the performance preset, which the strict and pedantic
profiles enable, so those profiles report more. This is a minor change.
