# Unused Type Parameters Option Admission, 2026-12-06

## Defect

A type parameter that nothing names adds a type argument every caller must
supply or have inferred, without constraining anything. It is often left
over from a refactor that removed its last use. `unused-identifier` follows
Staticcheck's U1000 and treats every type parameter as used, so these were
never reported. Part of DEVELOP-6711.

## Existing Coverage

Staticcheck's U1000 marks type parameters used unconditionally, and so did
`unused-identifier`. Nothing else in Glippy looks at type parameters for
use.

## Contract

`unused-identifier` gains the boolean option `report-type-parameters`, off
by default, so existing configurations report exactly what they did. With
it on, the rule also reports:

- a type parameter of a function that nothing in the declaration names: not
  a parameter or result type, the body, or another type parameter's
  constraint;
- a type parameter of a generic type that neither the type definition nor
  the receiver type parameter at the same index of any of its methods
  names.

Uses come from the in-package test variant when tests are loaded, as for
the rest of the rule, so a method declared in a `_test.go` file counts, and
the plain package and the variant are matched by declaration position. A
function or type that the rule already reports as unused gets no further
report for its type parameters. Receiver type parameters are never
reported, because a method must repeat
its type's parameters whether it uses them or not. A parameter named `_` is
never reported. go/types records a receiver's type parameters as uses at
their own declaration, so the rule ignores a use whose position is the
declaration's. The message is `type parameter T of F is unused`, and the
help suggests removing it or naming it `_` when callers must still supply
it.

The option is off by default because a parameter that nothing names can be
deliberate: a phantom type parameter such as `type ID[T any] string`
separates otherwise identical types, and a function may take a parameter
only so callers state a type argument. Those projects leave the option off
or suppress the declaration.

## Near Misses

Each has a fixture: a parameter used in the signature, one used only in the
body, one used only in another parameter's constraint, a `_` parameter, a
generic type whose parameter is used by a method's receiver parameter, a
type parameter used in a slice type definition, non-generic types and
methods, a `var` declaration, and every fixture with the option off. A
loaded test file is analyzed like any other target file, as the rule
already does for unused identifiers. A generic type whose only method using
its parameter is in a test file is not reported, and an unused generic
function or type is reported once, as unused, not again for its type
parameters. Positives: a function parameter that
nothing names, a phantom type parameter, the second parameter of a type
whose method names it `_`, and a parameter of a type whose single-parameter
method receiver does not use it.

## False-Positive Boundary

With the option on, a phantom type parameter used on purpose is reported;
that is the intended opt-in trade. A parameter used only through
reflection on its type argument is still a use in source and is not
reported.

## Frequency And Classification

A read-only run with the option on, over the external application
codebase's applications and the reusable `go-*` modules (256 modules, 7 of
which did not load because their local dependencies are out of step), found
no unused type parameter. The run used `glippy lint --config=<file>
--only=unused-identifier --reporter=short ./...` in each module with:

```toml
version = 1

[lint]
profile = "default"

[lint.rules]
"unused-identifier" = "warn"

[lint.rule-options."unused-identifier"]
report-type-parameters = true
```

The option is preventive. A smoke module with `func Phantom[T any]() int`
confirmed that the configuration reaches the rule.

## Preset

`unused-identifier` stays in `restriction`. The option adds reports only
when a project turns it on.

## Tier, Generated Files, Versions, And Suppressions

Unchanged from the rule: package tier with types, generated files count as
uses, packages with type errors are skipped, Go 1.25 and later, ordinary
suppressions.

## Fix

None, as for the rule: removing a type parameter changes every explicit
instantiation.

## Compatibility

A new option that defaults to the previous behavior. This is a minor
change.
