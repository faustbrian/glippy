# Error Type Assertion Rule Admission, 2026-12-05

## Defect

An error's concrete type is checked by type assertion:

```go
if notFound, ok := err.(*NotFoundError); ok {
	return notFound.ID
}
switch err.(type) {
case *NotFoundError:
}
```

Both see only the outermost error. Once any layer wraps it with
`fmt.Errorf("...: %w", err)`, the assertion fails and the generic error
path runs instead, silently. `errors.As` follows the wrapping chain and the
error's own `As` method, and the [errors package
documentation](https://pkg.go.dev/errors) recommends it over a type
assertion. This is DEVELOP-6620's second candidate, part of DEVELOP-6600.

## Existing Coverage

Glippy had no rule for this; go vet's `errorsas` analyzer, which Glippy
includes, checks only the target argument of `errors.As`. go-errorlint
v1.8.0 reports type assertions and type switches on errors.

## Contract

The rule reports a type assertion `x.(T)` whose operand has the static type
`error` and whose type `T` implements `error`, and each case type of a type
switch on such an operand that implements `error`. Asserting to an error
interface such as `net.Error` is reported, because `errors.As` accepts an
interface target too.

## Near Misses

These do not report, and each has a fixture: assertions to interfaces
without an `Error` method, such as `interface{ Timeout() bool }` or
`interface{ Unwrap() error }`, which check a behavior of the outermost
error; assertions on operands of other types, such as `any`; `case nil`;
assertions inside an `Is(error) bool` or `As(any) bool` method, including
function literals there; and test files.

## False-Positive Boundary

Code that walks the error tree itself, calling `Unwrap` and asserting each
node, uses assertions correctly, and so does code that must match only an
error it returned itself, so a caller's cause is not promoted into its
contract. Both share the syntax of the defect. Tests that assert an error's
exact type fail loudly when it changes, so test files are skipped; they held
28 of the 117 assertion hits in the first run.

## Frequency And Classification

A read-only run over the 266 modules under the application monorepo's
`apps` and `~/Developer/golib` found 89 reports, all in production code:

- 30 are annotated `//nolint:errorlint` with a reason, on the line or on
  the type switch: go-rate-limit's strict services and stores, go-queue's
  facade and classification, go-config and the mcp app's client, which keep
  exact outer ownership or format a safe outermost error;
- 51 are unannotated exact-ownership checks in golib libraries on errors
  their own stores or services return: go-identity (34), go-kafka (6),
  go-webauthn (4), go-scim (2), glippy's cache exit-code switch over its own
  error types (2), go-resilience, go-transactional-outbox and go-identity's
  organization decoder. Several say so in a comment, such as "preserve an
  owned domain conflict without retaining driver causes";
- 8 walk an error tree node by node and are correct as written: the
  location migration command's polling error classifier and the location
  legacy import's operational error classifier.

None was confirmed as a defect. golangci-lint v2.14.0's errorlint, run on
the root modules of go-kafka, go-queue, go-rate-limit and go-organization
and on the location, postal, mcp, document and ship apps, reported the same
type assertions and type switches there, apart from those carrying
`//nolint:errorlint`.

## Preset

The rule joins the opt-in `restriction` preset, like
`sentinel-error-comparison`. The reports are almost all deliberate, but a
codebase that follows errorlint's policy wants them, and the cost of a
missed `errors.As` is a silent wrong branch.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits files, skips generated files and packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions. It does not read `//nolint:errorlint`.

## Fix

No fix is offered: `errors.As` needs a declared target, and turning a type
switch into a chain of `errors.As` calls changes which case wins when more
than one matches.

## Compatibility

This is a new rule in the `restriction` preset, which no profile enables,
so it is a minor change.
