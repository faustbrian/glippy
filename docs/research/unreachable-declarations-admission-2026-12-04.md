# Unreachable Declarations Admission, 2026-12-04

## Defect

`unreachable-from-main` reported exported functions and methods in internal
packages that no main package reaches, but not the rest of a package's
exported surface. An exported sentinel error, type, constant, package
variable, or struct field there that no reachable code refers to is dead in
the same way:

```go
// internal/store/store.go
var ErrRetired = errors.New("retired") // nothing returns or compares it
```

This is item 5 of DEVELOP-6496, which extends the existing rule rather than
adding a new ID.

## Existing Coverage

`unused-identifier` and Staticcheck U1000 treat every exported identifier as
used. `unused-interface-or-generic` reports only interfaces and generics with
no use at all in the load. No rule asks whether reachable code uses an
exported type, constant, variable, or field.

## Contract

After the existing RTA run, the rule computes the declarations reachable
code uses. The roots are the syntax of every reachable function, including
the generic entry points the rule already walks, the initializers of blank
package variables, and the exported declarations of public packages in main
modules. A used declaration then uses what its own syntax refers to: a type
its underlying type, a variable or constant its type and initializer, a field
its type. A method that runs uses its receiver type, an unkeyed struct
literal uses every field, a conversion between struct types uses every field
of both, since the conversion needs them identical, an implicit selection uses the embedded fields it
passes through, and one used constant keeps its whole `const` block. A value
converted to an interface anywhere in reachable code uses every exported and
embedded field of its struct type, through pointers, slices, arrays, maps,
and nested structs, because encoders and other reflection may read them; the
same holds for every type a public API accepts or returns.

The rule then reports, in non-test files of internal packages in main
modules, each exported package-level type, constant, and variable that is not
used, and each exported field of a used struct type that is not used.

## Near Misses

These do not report, and each has a fixture: a sentinel error a reachable
method returns, a constant whose block has a used member, a type used only as
another used type's field, a field set by a keyed literal in reachable code,
the fields of a struct passed to `json.Marshal`, the fields of a struct
converted from another struct type, an interface and type named
by a `var _ I = T{}` assertion, a method receiver type, unexported
declarations and fields, and internal types, fields, and constants that a
public package exposes.

## False-Positive Boundary

A report means no reachable code, used declaration, or reflection boundary
refers to the declaration. It can be wrong for the same reasons as the
function reports: entry points RTA cannot see, other build configurations,
and partial loads. Reflection that starts from a value never converted to an
interface, such as `reflect.TypeFor[T]()` with no value, is not modelled.

## Preset And Compatibility

The rule stays in the `restriction` preset. Widening an opt-in rule's
reporting boundary is allowed in a pre-1.0 minor release with updated
documentation under the [compatibility policy](../compatibility-policy.md).

## Frequency, Cost, And Dogfood

HIT_RESULTS

The extra work is one walk over the syntax of reachable functions and used
declarations, after the RTA run the rule already performs.
