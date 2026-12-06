# Sentinel Error Comparison Rule Admission, 2026-12-05

## Defect

An error is compared with a sentinel by identity:

```go
if err == ErrNotFound {
	return nil
}
switch err {
case ErrNotFound:
}
```

Both match only the sentinel itself. Once any layer wraps the error with
`fmt.Errorf("...: %w", err)`, the comparison is false. Nothing fails at
that point: the not-found branch is skipped and the generic error path runs
instead. `errors.Is` follows the wrapping chain and the error's own `Is`
method. The [errors package documentation](https://pkg.go.dev/errors) says
to prefer `errors.Is(err, fs.ErrExist)` to `err == fs.ErrExist` for this
reason. This is DEVELOP-6620's first candidate, part of DEVELOP-6600.

## Existing Coverage

Glippy had no rule for this. golangci-lint's errorlint
([polyfloyd/go-errorlint](https://github.com/polyfloyd/go-errorlint),
v1.8.0) reports it, and the document, ship, checkout and rate apps in the
application monorepo enable errorlint. The `api/backend-error-boundary`
documentation said errorlint stays authoritative for `errors.Is`; it now
names this rule and `error-type-assertion` for errors.Is and errors.As use,
and keeps errorlint for wrapping syntax until DEVELOP-6606 lands.

## Contract

The rule reports:

- an `==` or `!=` comparison where one operand has the static type `error`
  and the other names a package-level variable whose type implements
  `error`;
- each case of a `switch` on a value of static type `error` that names such
  a variable.

It offers the unsafe `use-errors-is` fix for `==` and `!=`, which writes
`errors.Is(value, sentinel)`, negated for `!=`, and adds the `errors` import
when needed.

## Near Misses

These do not report, and each has a fixture:

- comparisons with `nil`, between two package-level variables, between two
  other error values, and between concrete error types;
- comparisons inside an `Is(error) bool` or `As(any) bool` method, which
  implement `errors.Is` and `errors.As`, including in function literals
  there;
- an error that comes straight from a function documented to return the
  sentinel unwrapped: go-errorlint's allow list (for example `io.EOF` from
  `io.Reader.Read`, `sql.ErrNoRows` from `(*sql.Row).Scan`,
  `context.Canceled` from `context.Context.Err`), plus pgx v5's
  `ErrNoRows` from `pgx.Row.Scan`, `io.EOF` from `encoding/xml`'s `Token`
  and `RawToken` and from x/net/html's `Tokenizer.Err`, and
  `bufio.ErrBufferFull` from `(*bufio.Reader).ReadSlice` and `Peek`;
- a local variable whose reaching assignment in straight-line code is such
  a call, even when other assignments to the variable are not, as in a
  reused `err`. When the reaching assignment cannot be determined (a loop,
  a branch between, a closure that assigns it, its address taken, or a
  goto), every assignment must be such a call, as in go-errorlint;
- a local variable that holds only package-level error variables, such as
  `for _, known := range []error{ErrA, ErrB}`;
- test files.

## False-Positive Boundary

Two kinds of code compare errors by identity on purpose. Tests check that
an error is returned unwrapped and fail loudly if it is not, so test files
are skipped; in the first run they held 462 of the 535 comparison hits.
Libraries that own their error contract match only errors they returned
themselves, so that a cause from a caller cannot be promoted into their
contract; golib marks most of these with `//nolint:errorlint`, which Glippy
does not read. The same syntax also hides real defects, such as
DEVELOP-6637, so no narrower form separates the two.

## Frequency And Classification

A read-only run over the 266 modules under the application monorepo's
`apps` and `~/Developer/golib` found 53 reports, all in production code:

- 29 are annotated `//nolint:errorlint` with a reason: exact outcome
  classification in go-rate-limit's postgres and valkey stores, go-config
  and go-measurement, and cancellation-only walks and exact evidence
  lookups in the location and postal apps;
- 22 are unannotated exact matches inside golib libraries on errors the
  same library or its own backend returned: go-organization's authority
  classification (16), go-identity (4), go-kafka and
  go-merkle-patricia-trie. They are correct today and break if a callee
  starts wrapping;
- 2 are a defect: go-resilience classifies an operation's error with
  `err == context.Canceled` and `err == context.DeadlineExceeded`, so an
  operation returning a wrapped cancellation, such as any `net/http` call,
  is counted as an operation failure. Filed as DEVELOP-6637.

The first run reported 20 more production comparisons that this record's
near misses now exclude: reused `err` variables whose reaching assignment
is an allow-listed call, `encoding/xml` and x/net/html `io.EOF`,
`bufio.ErrBufferFull`, and a switch over a range of sentinels in go-sso.

For comparison, golangci-lint v2.14.0's errorlint ran on the root modules
of go-kafka, go-queue, go-rate-limit and go-organization and on the
location, postal, mcp, document and ship apps. Every comparison and
assertion it reported there, 11 in all, is also reported by this rule or by
`error-type-assertion`; the reports it left out all carry
`//nolint:errorlint`. errorlint also reports comparisons between two
non-sentinel error values, which this rule leaves out.

## Preset

The rule joins the opt-in `restriction` preset. Most reports are deliberate
exact matches with the same syntax as the defects, so it does not belong in
a default profile; codebases that want errorlint's policy, such as the
apps that enable errorlint today, turn it on.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits files, skips generated files and packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions. It does not read `//nolint:errorlint`; a codebase moving from
errorlint replaces those with `//glippy:ignore sentinel-error-comparison`.

## Fix

`use-errors-is` is unsafe, because `errors.Is` also matches wrapped errors
and errors whose `Is` method accepts the sentinel; that is the intended
change but a change in behavior. It is withheld for switch cases, when a
comment lies inside the comparison, when `errors` is dot or blank imported
or another package is imported as `errors`, and when the name it would use
means something else at the comparison. A renamed `errors` import is used
as is. A fixture checks the fixed files.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables
`restriction`, so no existing configuration reports anything new; it is a
minor change.
