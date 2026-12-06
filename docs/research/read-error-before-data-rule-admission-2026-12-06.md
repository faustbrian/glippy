# Read Error Before Data Rule Admission, 2026-12-06

## Defect

`io.Reader.Read` may return `n > 0` bytes together with a non-nil error,
such as `io.EOF` at the end of a stream. Code that returns, breaks or
continues on the error before using `buf[:n]` drops the last chunk of
every stream whose reader returns data with `io.EOF`. This is part of
DEVELOP-6626 under DEVELOP-6600.

## Sources

The `io` package documentation for `Reader`: "Callers should always
process the n > 0 bytes returned before considering the error err. Doing so
correctly handles I/O errors that happen after reading some bytes and also
both of the allowed EOF behaviors."

## Existing Coverage

No Glippy rule, `go vet` analyzer or Staticcheck check reports it.

## Contract

Outside test files, after `n, err := r.Read(buf)` or the `=` form, where
the receiver's static type is an interface or a type parameter, the rule
scans the statements that follow in the same list until one uses `n` or
the buffer, or assigns `err` again. It reports the first `if` statement
whose condition reads `err` and neither `n` nor the buffer, and whose body
uses neither and ends in a return, continue, goto or panic. A break does
not count, because the code after the loop or switch can still use the
bytes. A condition that is an `&&` chain holding both `err != nil` and
`err != io.EOF` or `!errors.Is(err, io.EOF)` is taken only on a real read
failure, where giving up the bytes is a decision rather than a lost tail,
and is skipped; the scan goes on to the next statement. A bare
`err != io.EOF` is still reported. A read is the same as for
`partial-read`: a method named `Read` that takes one `[]byte` and returns
an `int` and an `error`.

## Near Misses

Each has a fixture: bytes used before the error, a count checked first, a
buffer used inside the branch, a branch that only logs, a blank error, an
`if` with its own init statement, a check of another error, a read inside
a `select` case followed by use, a map comma-ok, a read with nothing
after it, an empty branch, a branch that waits on a channel or increments
a counter, a function value that is not a method, reads on `*os.File`,
`*bytes.Buffer`, `*bytes.Reader`, `*strings.Reader` and `*net.TCPConn`,
a `break` whose loop or switch keeps the bytes for the code after it, an
error replaced before the check, and real-failure checks written with
`!errors.Is(err, io.EOF)` and `err != io.EOF`.

Positives: `err == io.EOF` with a return in a loop, `err != nil` with a
panic, an `errors.Is(err, io.EOF)` return after a real-failure check, a
check that excludes another sentinel such as `io.ErrUnexpectedEOF`, a
bare `err != io.EOF`, a `goto` on a type parameter reader, a
parenthesized method value `(r.Read)(buf)`, and a read in a switch case.

## False-Positive Boundary

Many readers behind an interface never return data together with an
error other than `io.EOF`; a plain `err != nil` check before the data is
still reported, because the `io` contract allows it for any reader. A
concrete reader such as `*os.File`, `*bytes.Buffer`, `*bytes.Reader`,
`*strings.Reader` or `*net.TCPConn` is not checked, even where it can
return data together with an error. A switch on the error, and an error
checked in another function, are not seen.

## Frequency And Dogfood

A read-only run on 2026-12-06 over every module in the monorepo and golib at
any depth, 268 modules including Glippy, found one report outside test
files, in Glippy's `internal/cli/module_mode.go`: a 512-byte prefix read
of `vendor/modules.txt` that returns on `readErr != nil &&
!errors.Is(readErr, io.EOF)`. It is not a defect: only a real read failure
takes the branch, and the function then reports that it could not decide.
The contract now skips such conditions, which leaves no reports, so the
rule is preventive.

## Preset

Returning on an error that may be `io.EOF` before using the bytes that
came with it loses data on readers that return both, so every report is a
real defect for some reader. The rule joins the `suspicious` preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for method signatures and variables. It skips
generated files, test files and packages with type errors, supports Go
1.25 and later, and honors ordinary suppressions.

## Fix

None. Moving the data handling before the check can change the function's
error contract.
