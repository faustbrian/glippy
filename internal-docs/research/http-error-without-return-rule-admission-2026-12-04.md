# HTTP Error Without Return Rule Admission, 2026-12-04

## Defect

`http.Error` writes an error response but does not stop the handler:

```go
if err != nil {
	http.Error(w, err.Error(), http.StatusBadRequest)
}
json.NewEncoder(w).Encode(result)
```

The encoder appends the success body to the error response, and a later
`WriteHeader` only logs "superfluous response.WriteHeader". The client gets a
400 with a success payload glued on. semgrep ships handler rules for this, and
it ranks eighth in the [strict rules survey](strict-rules-survey-2026-12-03.md).

## Existing Coverage

The compiler, `go vet`, Staticcheck, and the application lint floor accept the
handler. Glippy's HTTP rules cover response bodies and header keys, not
writes after an error response.

## Contract

The rule reports an `http.Error` statement, labeled or not, whose writer
argument is a plain variable when a statement that runs next mentions the
same variable, including inside a function literal; reads of the writer's
struct fields, such as a status a recording wrapper keeps, do not count
unless the field's type implements `io.Writer`, such as an embedded
`http.ResponseWriter`. It follows the rest of the statement's block, into the
next case on `fallthrough`, through chained `fallthrough` statements, and out
of the `switch` when that case is empty, out of the innermost loop, `switch`, or `select` or the
labeled statement on `break`, and, when a block ends, after the enclosing
`if`, `switch`, type switch, `select`, or plain block, outward to the function
body. It stops without a report at a `return`, `continue`, or `goto`, at
`panic`, `os.Exit`, and `log.Fatal` calls, and at the end of a loop body,
whose next iteration it does not follow. A compound statement that mentions
the writer in any branch counts as a use. The diagnostic relates the first
later mention.

## Near Misses

These do not report, and each has a fixture: a return after the error; a
write in the `else` branch; a log call after the error; a `continue` in a
loop and the end of a loop body; `os.Exit`, `log.Fatalf`, `panic`, and
`goto`; a writer passed as a field; a status read from a recording wrapper;
another writer; a case that returns; and a `fallthrough` into a case that
returns. Positive fixtures cover a write after an `if`, a direct sequence, an
error in a nested `if` inside a `switch` case, a plain block, a function
literal handler, `fallthrough` into a writing case, `break` out of a loop,
an `else if` chain, `select` and type switch clauses, a labeled error
reached by `goto`, a write through an embedded `http.ResponseWriter` field, a
`fallthrough` into an empty case followed by a write after the `switch`, a
write in a case reached by two chained `fallthrough` statements, a labeled
`break` out of a loop from an inner `switch` followed by a write after the
loop, and a handler literal inside a function declaration, reported once.

## False-Positive Boundary

A report is an error response followed, on a path that does not leave, by
another use of the same writer. A false positive needs that use not to write,
such as reading a header after the error, or a branch that cannot run after
the error; both are rare and need a reasoned suppression or a return.

## Preset

The defect sends a corrupt response, but adding a rule to the default
`correctness` preset is an adoption-affecting change under the
[compatibility policy](../../docs/compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify `net/http.Error` and the writer variable.
Following statement lists outward is enough for its contract, so it does not
request a CFG. It visits function declarations and literals, skips generated
files and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

No fix is offered. Returning is usually right, but some handlers need cleanup
first.

## Frequency, Cost, And Dogfood

The survey prototype matched one test site and no production code. Running
the implemented rule over every module of the external application codebase's
applications and the reusable `go-*` modules reported nothing. The rule is
preventive.

Each function costs one walk over its statements, plus a walk over the
following statements for each `http.Error`. The focused benchmark is
`BenchmarkHTTPErrorWithoutReturnPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
