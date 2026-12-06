# Bufio Reader In Loop Rule Admission, 2026-12-06

## Defect

`bufio.NewReader` and `bufio.NewScanner` read ahead from the underlying
reader into their own buffer. Creating a new one on every iteration of a
loop over the same reader throws the buffered bytes away with the old one,
so the next iteration starts after data that was read but never returned.
Lines and messages go missing depending on how the bytes arrived. This is
part of DEVELOP-6626 under DEVELOP-6600.

## Sources

The `bufio` package documentation for `NewReader` and `Scanner`, which
buffer input read from the underlying reader.

## Existing Coverage

`unchecked-scanner-error` covers scanner errors; nothing reports a
`bufio` reader created per iteration.

## Contract

Outside test files, within one function declaration and the function
literals inside it, the rule reports `bufio.NewReader`, `NewReaderSize`,
`NewScanner` and `NewReadWriter` inside the body of a `for` or `range`
loop when the reader argument is a variable or field chain, possibly
dereferenced, that the loop neither declares nor assigns, or a
package-level variable such as `os.Stdin`. A reader built by a call in the
argument, such as `strings.NewReader(line)`, is fresh on every iteration
and not reported.

## Near Misses

Each has a fixture: a file opened per iteration, a connection accepted per
iteration, `strings.NewReader` of each line, a reader reassigned in the
loop, a reader whose address is passed to a call in the loop, a reader
created once before the loop, a reader created in a goroutine literal from
its parameter, and `bufio.NewWriter` in a loop.

Positives: `bufio.NewReader(os.Stdin)` in an endless loop, a scanner over
a parameter in a counted loop, `NewReaderSize` over a struct field, a
reader over a dereferenced pointer, and a loop inside a returned function
literal.

## False-Positive Boundary

A loop that runs once, or that leaves right after the first read, is
still reported.

## Frequency And Dogfood

A read-only run on 2026-12-06 over every module in the monorepo and golib at
any depth, 268 modules including Glippy, finds no reports outside test
files, so the rule is preventive.

## Preset

Recreating a read-ahead buffer over the same reader on every iteration
loses whatever the previous one buffered, so every report is a real defect
that larger or faster input exposes. The rule joins the `suspicious`
preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for package functions and variables. It skips
generated files, test files and packages with type errors, supports Go
1.25 and later, and honors ordinary suppressions.

## Fix

None. Where the single reader should live depends on the loop's owner.
