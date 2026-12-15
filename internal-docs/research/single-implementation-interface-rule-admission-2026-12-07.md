# Single Implementation Interface Rule Admission, 2026-12-07

## Candidate

The necessity ladder in spf13's go-skills playbook (`go/SKILL.md`, rung 7)
and the Go proverb "don't design with interfaces, discover them" ask for an
interface only once a second implementation exists. The expert guidance
survey left the check unprototyped because it needs whole-program facts.
The [survey candidate decisions](survey-candidate-decisions-2026-12-07.md)
(row B41) admit it to restriction. This record admits
`single-implementation-interface`.

## Existing Coverage

`unused-interface-or-generic` reports an internal interface with no use and
no implementation. Nothing reported one with exactly one implementation.

## Contract

The rule reports an exported, non-generic interface with methods, declared
in a non-test file of an internal package, when exactly one package-level
named type in the load implements it by value or by pointer. A generic
type counts when each of its methods matches or mentions a type
parameter, because some instantiation may match.
Types of every module the load type-checks count, including dependencies,
because a dependency's type can be the production implementation, and
types declared in test files count, so an interface kept for a test fake
is not reported. The message names the implementation, and when it is
declared in the same file a related span marks it.

A test variant type-checks its package again, so a fake declared in a test
file refers to copies of the package's types. The rule therefore compares
methods by name and by their parameter and result types rather than
calling `types.Implements`, which would reject such a fake. Parameter
names are ignored, every alias, at any depth, is compared as the type it
names, and named types match by package path and name. The load is indexed
once by method name, each interface starts from the types that have its
rarest method, and each method's signature shape is computed once.

The module-wide scope is the one `unused-interface-or-generic` uses: only
internal packages, nothing when the load lacks test variants, nothing when
any module package has a type error, and nothing in a module whose own path
has an internal element.

Positives with fixtures: an interface whose one implementation has a
pointer receiver in another package, an interface whose rarest method only
one type has, an interface that embeds it, and an interface implemented in
its own file. Near misses with fixtures: two implementations, also when
they name parameters differently or write a parameter type through an
alias, also nested, as `[]ID` against `[]string`, and a signature using
pointers, arrays, maps, channels, function, struct, interface and generic
types; a dependency module's type plus a test stub; no implementation; a
production implementation plus a fake in a test file, also when the
signature names a package type; a struct field with the method's name; a
constraint interface; an empty interface; an unexported interface; a
generic interface; a generic implementation beside a test stub and beside
a plain implementation; an interface outside an internal package; `file=`
queries, ill-typed loads and modules whose path has an internal element.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports 10
findings, all in the applications and none in golib. Four name a
production type as the only implementation, and six name a test double:
those interfaces are ports whose production implementation is not in the
load, so the only type that implements them is the recording fake in a
test. Every finding is correct by the contract; none is a defect. The
first run reported 144 findings in the applications and 1 in golib;
reading them found three precision gaps, now fixed with fixtures: an
implementation that named its parameters differently did not count, nor
did one that wrote a parameter type through an alias, nor a dependency
module's type or a generic type, such as a generic poller. One golib
module did not load because of a type error in its tests.

## Presets

An interface with one implementation is correct code. It is often a seam
kept for a later implementation or to break an import cycle, which the
rule cannot see. It goes to the opt-in restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information and the dependency syntax of every module
package in the load. It skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Removing an abstraction is a design decision.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
