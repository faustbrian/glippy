# Mixed Atomic Access Rule Admission, 2026-12-04

## Defect

A field updated with `sync/atomic` must be read and written only through
`sync/atomic`:

```go
func (s *stats) hit() { atomic.AddInt64(&s.hits, 1) }

func (s *stats) snapshot() int64 { return s.hits }
```

The plain read races with the atomic add. It can observe a stale or torn
value, and the race detector reports it only when a test runs both at once.
Rust rejects the equivalent through `Send` and `Sync`; in Go, the
`sync/atomic` types such as `atomic.Int64` make the plain access impossible.
This ranks fifth in the [strict rules survey](strict-rules-survey-2026-12-03.md).

## Existing Coverage

The compiler and `go vet` accept the mix; vet's `atomic` analyzer only
reports `x = atomic.AddInt64(&x, 1)`, which Glippy covers as
`atomic-update-assignment`. Staticcheck does not compare accesses across a
package. No Glippy rule does.

## Contract

The rule is package-wide. It records every struct field and package-level
variable whose address is passed directly, as `&x.f` or `&v`, to a
package-level function of `sync/atomic`, however the package is imported. It
then reports every other selector or identifier in the package that reads or
writes the same field or variable, except:

- the operand of an address-of expression, including the atomic calls'
  operands, because the address hands the variable to code that may use
  atomic operations; reads inside that operand, such as an index, and inside
  an addressed composite literal are still reported;
- arguments of `unsafe.Offsetof`, `unsafe.Sizeof`, and `unsafe.Alignof`;
- struct literal keys, which name a field without reading it; and
- field reads that reach the field through struct values only, starting at a
  call result, a composite literal, a map element, or a local variable,
  parameter, or receiver that is not a pointer. Those read a private copy,
  such as a snapshot filled with an atomic load. The copy itself, made by
  assignment or a by-value call, is not reported either. Reads rooted at a
  local, value parameter, or value receiver are not checked even when that
  local's address is shared with another goroutine; a fixture pins this
  limitation.

The package's test variant reports only its `_test.go` files, so an atomic use
that only a test makes does not mark production accesses.

Local variables are not tracked, because a local shared across goroutines is
captured by a closure that the race detector already watches closely, and
atomic use on a local is usually a test helper.

## Near Misses

These do not report, and each has a fixture: atomic loads of the same field;
`sync/atomic` typed fields; plain access to fields that are never used
atomically, including a same-named field of another type; struct literal
keys; returning the field's address; `unsafe.Offsetof`, `Sizeof`, and
`Alignof`; value receivers, value parameters, and local snapshots; reads
through a call result such as `s.snapshot().hits`, a composite literal, and a
map element; a local whose address is shared; and local variables. Positive fixtures also cover reads inside an addressed composite
literal and an addressed index, promoted embedded fields, fields of an
instantiated generic type, a dot-imported `sync/atomic`, a plain read in
another file, and a plain read in a `_test.go` file reported once.

## False-Positive Boundary

A report is a plain access, through a pointer or a package-level variable, to
a field or variable the package also accesses atomically. It is safe only
when no other goroutine can run at that moment, such as
initialization before the value is shared or a test that reads after every
worker stopped. Those sites need a reasoned suppression or an atomic access,
which costs little.

## Preset

The defect is a data race, but adding a rule to the default `correctness`
preset is an adoption-affecting change under the
[compatibility policy](../../docs/compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve fields, package-level variables, and
`sync/atomic` functions across every file of a package, so it is a
package-wide types rule. It skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Converting the field to a `sync/atomic` type changes its
API, and wrapping each access is a program decision.

## Frequency, Cost, And Dogfood

Over the external application codebase's applications and the reusable `go-*`
modules, the rule reports nothing in production code and four sites in
`go-queue` tests, matching the survey's estimate. Three read `stopFlag` in a
failure message after the queue stopped, and one sets it in a single-goroutine
test helper. None is a race in practice.

Each package costs two walks over its syntax, the second only when an atomic
call exists. The focused benchmark is
`BenchmarkMixedAtomicAccessPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
