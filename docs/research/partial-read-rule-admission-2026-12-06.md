# Partial Read Rule Admission, 2026-12-06

## Defect

`io.Reader.Read` may return fewer bytes than the buffer holds while more
data is still coming: a network connection or pipe returns what has
arrived. Code that drops the byte count and then reads the buffer treats
stale or zero bytes as data. It works on files and in tests and corrupts
messages on a network. This is part of DEVELOP-6626 under DEVELOP-6600.

## Sources

The `io` package documentation for `Reader`: "Read reads up to len(p)
bytes into p. It returns the number of bytes read (0 <= n <= len(p)) and
any error encountered. ... If some data is available but not len(p) bytes,
Read conventionally returns what is available instead of waiting for
more." `io.ReadFull` reads exactly `len(buf)` bytes.

## Existing Coverage

`writer-modifies-buffer` covers `io.Writer` implementations,
`read-before-finalize` covers reading a buffer before its writer is
closed, and `unchecked-scanner-error` covers `bufio.Scanner`. None reports
a dropped `Read` count.

## Contract

Outside test files, within one function declaration and the function
literals inside it, the rule reports a call of a method named `Read` that
takes one `[]byte` and returns an `int` and an `error`, on any type, whose byte
count is discarded or assigned to the blank identifier, when the buffer
variable is used after the call. The `Read` methods of `math/rand` and
`math/rand/v2` generators and of `crypto/rand.Reader`, which always fill
the buffer, are not checked.

## Near Misses

Each has a fixture: a count used to slice the buffer, `io.ReadFull`, a
buffer not used after the read, `math/rand` and `crypto/rand` reads, a
buffer held in a struct field, a `Read` field of function type, `Read`
methods with one result, a string parameter or an `int64` count, a
`Read` that returns only an error, and a test file.

## False-Positive Boundary

A reader documented to fill the buffer, other than the random generators
above, is still reported. A buffer reached through a field, a slice of
another slice, or a helper is not followed.

## Frequency And Dogfood

A read-only run on 2026-12-06 over every module in the monorepo and golib at
any depth, 268 modules including Glippy, finds no reports outside test
files, so the rule is preventive.

## Preset

A dropped count with a buffer read afterwards uses bytes the reader never
promised, so every report is a real defect that short reads expose. The
rule joins the `suspicious` preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for method signatures and buffer variables. It skips
generated files, test files and packages with type errors, supports Go
1.25 and later, and honors ordinary suppressions.

## Fix

None. Whether `io.ReadFull` or `buf[:n]` is right depends on the protocol.
