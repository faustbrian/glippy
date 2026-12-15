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
literals inside it, the rule reports `bufio.NewReader`, `NewReaderSize`
and `NewScanner` inside the body of a `for` or `range` loop when the
reader argument is a variable or field chain, possibly dereferenced, that
the loop does not change, or a package-level variable such as `os.Stdin`.
The loop changes the reader by declaring, assigning or taking the address
of its root, by a `Seek` or `Reset` call on it, by a pointer-receiver
method of a struct that holds the reader as a field, such as a
reconnecting `c.dial()`, or by passing a pointer rooted at it to a call.
Other calls, such as `conn.Write`, `conn.SetReadDeadline` or
`fmt.Fprintf(conn, ...)` in an echo loop, do not change it. A reader
built by a call in the argument, such as `strings.NewReader(line)`, is
fresh on every iteration and not reported. `NewReader` and
`NewReaderSize` of an argument whose static type is `*bufio.Reader` are
not reported, because they return a large enough reader unchanged, and
neither is a constructor assigned under `if x == nil { x = ... }` to a
variable declared outside the loop, which runs once.

## Near Misses

Each has a fixture: a file opened per iteration, a connection accepted per
iteration, `strings.NewReader` of each line, a reader reassigned in the
loop, a reader whose address is passed to a call in the loop, a reader
reconnected by a pointer-receiver `dial`, rewound by `Seek`, reset by
`strings.Reader.Reset` or passed as a pointer to a refresh function, a
`*bufio.Reader`
argument, a lazy initialization of a variable declared outside the loop,
a reader created once before the loop, a reader
created in a goroutine literal from its parameter, and `bufio.NewWriter`
in a loop.

Positives: `bufio.NewReader(os.Stdin)` in an endless loop, a scanner over
a parameter in a counted loop, `NewReaderSize` over a struct field, a
reader over a dereferenced pointer, an echo loop that writes replies,
sets deadlines and formats to the same connection, a nil-guarded
initialization of a
variable declared inside the loop, and a loop inside a returned function
literal.

## False-Positive Boundary

A loop that runs once, or that leaves right after the first read, is
still reported. A package-level reader such as `os.Stdin` is taken as
unchanged without looking at the loop, so `os.Stdin.Seek` before
`bufio.NewScanner(os.Stdin)` is still reported. `NewReaderSize` of a
`*bufio.Reader` is skipped for any size, although a size larger than the
reader's buffer wraps it and can lose data, which the rule then misses.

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
