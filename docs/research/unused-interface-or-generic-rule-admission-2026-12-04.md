# Unused Interface Or Generic Rule Admission, 2026-12-04

## Defect

Code under an `internal` directory can only be used by its own module, so
the module holds every use of it. An exported interface there that no type
in the module implements and no code refers to, or an exported generic
function or type that the module never instantiates, is dead abstraction:

```go
// internal/collections/collections.go
func Map[T, U any](values []T, convert func(T) U) []U { ... } // never called

type Sorter interface{ Sort() } // nothing implements or mentions it
```

This is item 3 of DEVELOP-6496.

## Existing Coverage

`unused-identifier` and Staticcheck U1000 already report unexported
interfaces and generics with no use, and treat every exported identifier as
used. `unreachable-from-main` reports functions and methods that no main
package reaches, but it ignores types and only judges modules with a main
package. No Glippy rule asks whether an exported internal interface or
generic has any use in its module.

## Contract

The rule reports, in non-test files of packages whose import path has an
`internal` element:

- an exported generic function or generic type that nothing in the module
  refers to outside its own declaration and, for a type, its own methods,
  since those references cannot instantiate it with a concrete type; and
- an exported, non-generic interface with at least one method and no type
  terms that nothing in the module refers to outside its declaration and
  that no named type declared in the module, or a pointer to one,
  implements.

Uses are collected from every package of the module in the load, including
in-package and external tests, by declaration position, so a test variant's
copy of a declaration shares its uses. Constraint interfaces, empty
interfaces, aliases, and unexported declarations are out of scope.

## Engine

The rule is a package rule with dependency syntax and reuses the program
view that `unreachable-from-main` added: every loaded package with its
module path, and a memo that builds the module's use index once per run.

## Near Misses

These do not report, and each has a fixture: an interface that a module type
implements, an interface that is only referenced, a generic function used in
`main`, a generic used only from a test, a generic type instantiated with
concrete type arguments, constraint and empty interfaces, unexported
generics, uses from another internal package, and exported declarations
outside `internal`. A generic function that only calls itself, and a generic
type referenced only inside its own methods, still report.

## False-Positive Boundary

A report means no reference exists in the loaded module. It can be wrong
when the load leaves out part of the module or when the only use sits in a
file the current build tags exclude. An interface implemented only by a type
from another module but never mentioned is still reported, because no code
in the module refers to it.

## Preset

Like the other whole-module dead-code rules, it joins the `restriction`
preset, which is enabled rule by rule.

## Tier, Generated Files, Versions, And Suppressions

It is a package rule at the types tier with dependency syntax. Generated
files are not report targets but their references count. It skips packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered; removing an abstraction is a design decision.

## Frequency, Cost, And Dogfood

A read-only run over the ten applications under the monorepo's `apps`
directory and all 139 `golib` modules found one hit: the `track`
application's `CanonicalConsumerClockInterface` in
`internal/bootstrap`, an interface nothing in the module mentions. It is dead
code, not a defect, and was left in place. Every run completed without load
errors, and the fixtures confirm each reporting path, so the low count
reflects code that already removes unused abstractions.

The cost is the whole-program load the dependency-syntax tier needs plus one
pass over each module package's uses, shared across the run.

## Compatibility

This is a new opt-in rule in the restriction preset and changes no existing
rule.
