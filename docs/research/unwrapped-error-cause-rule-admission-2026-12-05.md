# Unwrapped Error Cause Rule Admission, 2026-12-05

## Defect

`fmt.Errorf` wraps one value with `%w` and prints an error cause with
another verb:

```go
return fmt.Errorf("%w: %v", ErrInvalidDocument, err)
```

`errors.Is(result, ErrInvalidDocument)` holds, but `errors.Is` and
`errors.As` cannot reach the cause. Since Go 1.20 `fmt.Errorf` accepts
several `%w` verbs, so `fmt.Errorf("%w: %w", ErrInvalidDocument, err)` keeps
both. go-errorlint v1.8.0 reports this shape as part of its `errorf` check
when multiple wraps are allowed, its default. This is the broad form of
DEVELOP-6606's first candidate.

## Existing Coverage

No Glippy rule reported this. `unwrapped-error-format`, admitted in the same
change, reports calls that wrap nothing.

## Contract

The rule reports each argument of a call to the standard `fmt.Errorf` whose
type implements `error` and that a directive other than `%w` or `%T`
formats, when the constant format has at least one `%w` directive and no
directive wraps that same argument. It shares `unwrapped-error-format`'s
parser, near misses and unsafe `use-wrap-verb` fix.

## Near Misses

These do not report, and each has a fixture: `%w: %w`; an argument wrapped
by one directive and printed again by another, as in `"%w (%[1]v)"`; calls
without `%w`, which belong to `unwrapped-error-format`; and the same
non-error, `err.Error()`, `nil`, `%T` and unparsable cases.

## False-Positive Boundary

This shape is usually deliberate: a package wraps its own sentinel so
callers can classify the failure, and keeps a dependency's error out of its
contract by printing it as text. Wrapping the cause too would widen that
contract. The rule cannot tell this apart from an oversight.

## Frequency And Classification

A read-only run over the 266 modules found 121 reports in production code
and 1 in a test. They follow the deliberate pattern of wrapping a
package-owned error and printing the cause as text. In the calls checked,
the `%w` operand is a package sentinel such as `ErrInvalidResponse` (31),
`ErrDiscoveryInput` (14) or `ErrInvalidClientOptions` (8). By module: the
track app's carrier clients and normalizers (52), the location app's
carrier discovery stores and legacy import mappers (25), and golib's
go-openapi, go-webhook, go-xsd, go-http-signature, go-merkle-patricia-trie,
go-authorization, go-schema-registry, go-verkle-tree, go-http-client,
go-money, go-wsdl and glippy. None was confirmed as a defect.

## Preset

The rule joins the opt-in `restriction` preset: almost every report is a
deliberate contract decision, but a codebase that wants every cause
reachable, as errorlint's default does, can turn it on.

## Tier, Generated Files, Versions, And Suppressions

As `unwrapped-error-format`: types, call nodes, generated files and
ill-typed packages skipped, Go 1.25 and later, ordinary suppressions.

## Fix

`use-wrap-verb` is unsafe, because callers start to find the cause, which
may widen a package's error contract. Turning `%w: %v` into `%w: %w` also
changes the result's `Unwrap` method from `Unwrap() error` to
`Unwrap() []error`, so `errors.Unwrap` on the result returns nil
afterwards, while `errors.Is` and `errors.As` find both errors. A fixture
checks the fixed call.

## Compatibility

This is a new rule in the `restriction` preset, which no profile enables,
so it is a minor change.
