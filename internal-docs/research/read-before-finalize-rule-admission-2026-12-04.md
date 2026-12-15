# Read Before Finalize Rule Admission, 2026-12-04

## Defect

Go evaluates the function and method calls in a return statement, an
assignment, a declaration, a call's arguments, and a composite literal in
source order:

```go
var buf bytes.Buffer
zw := gzip.NewWriter(&buf)
zw.Write(data)
return buf.Bytes(), zw.Close()
```

`buf.Bytes()` runs before `zw.Close()` writes the gzip footer into `buf`, so
the caller gets a truncated stream. The same happens with a `bufio.Writer`
whose last bytes are still buffered and a `zip.Writer` whose central
directory is written on `Close`. This is the Go form of clippy's
`mixed_read_write_in_expression`, ranked fourth in the
[strict rules survey](strict-rules-survey-2026-12-03.md).

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept the statement. Glippy's
`writer-not-finalized` checks that a writer is finalized at all, not that the
buffer is read afterwards. No Glippy rule compares the order of a read and a
finalize.

## Contract

The rule records local variables assigned, in the same function, the result
of a call that passes a local `bytes.Buffer` or `strings.Builder` variable, a
pointer to one, or its address for a parameter whose type has a `Write`
method, so readers built over a buffer do not count. Each assignment is kept
in source order, and a finalize uses the writer's last assignment before it.
The rule reports a `Bytes`, `String`, or `Len` call on such a buffer when it
appears in an operand of a return statement, an assignment's right-hand side,
a `var` declaration's values, a call's argument list, or a composite
literal's elements, and a later operand of the same list calls `Close` or
`Flush` on a writer of that buffer. Both sides are calls, which Go evaluates
in source order. The diagnostic relates the first such finalize call, and
each read is reported once.

## Near Misses

These do not report, and each has a fixture: closing in an earlier statement;
finalizing before the read in the same list; reading another buffer;
`Close` on an unrelated value; package-level and field buffers; a writer over
an `io.Writer` parameter; a finalize inside a function literal; a read stored
in an earlier statement; a gzip reader and `io.NopCloser` over the buffer;
and a writer reassigned to another buffer before the statement. Positive
fixtures also cover `var` declarations, deferred calls, composite literals,
function literals, two-result constructors, two writers over one buffer, and
a writer read before its later reassignment.

## False-Positive Boundary

A report is a read that runs before the writer's final output reaches the
buffer. A false positive needs a writer whose `Close` or `Flush` writes
nothing more, such as one that was already flushed, or code that deliberately
wants the partial content; both need a reasoned suppression.

## Preset

The defect returns wrong data, but adding a rule to the default `correctness`
preset is an adoption-affecting change under the
[compatibility policy](../../docs/compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify buffer types, local variables, and method
selections. It visits function declarations and literals, skips generated
files and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

No fix is offered. Moving the finalize into an earlier statement changes how
its error is returned, which is a program decision.

## Frequency, Cost, And Dogfood

The survey prototype found no instance. Running the implemented rule over
every module of the external application codebase's applications and the
reusable `go-*` modules reported nothing. The rule is preventive.

Each function costs one walk to record writers and, only when a writer
exists, one walk over its statements comparing operands. The focused
benchmark is `BenchmarkReadBeforeFinalizePackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
