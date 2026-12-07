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
in a non-test file of an internal package, when exactly one package-level,
non-generic named type of its module, or of a module nested below it,
implements it by value or by pointer. Types declared in test files count,
so an interface kept for a test fake is not reported. The message names the
implementation, and when it is declared in the same file a related span
marks it.

A test variant type-checks its package again, so a fake declared in a test
file refers to copies of the package's types. The rule therefore compares
method names and printed signatures rather than calling `types.Implements`,
which would reject such a fake.

The module-wide scope is the one `unused-interface-or-generic` uses: only
internal packages, nothing when the load lacks test variants, nothing when
any module package has a type error, and nothing in a module whose own path
has an internal element.

Positives with fixtures: an interface whose one implementation has a
pointer receiver in another package, an interface that embeds it, and an
interface implemented in its own file. Near misses with fixtures: two
implementations; no implementation; a production implementation plus a
fake in a test file, also when the signature names a package type; a
struct field with the method's name; a constraint interface; an empty
interface; an unexported interface; a generic interface and a generic type;
an interface outside an internal package; `file=` queries, ill-typed loads
and modules whose path has an internal element.

## Frequency And Classification

HITS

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
