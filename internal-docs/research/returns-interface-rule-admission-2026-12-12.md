# Returns Interface Rule Admission, 2026-12-12

## Defect

Go code review guidance is to accept interfaces and return concrete
types. A function that returns a named interface hides the concrete
methods a caller could use, forces each new method into the interface,
and keeps the consumer from declaring the small interface it needs.
golangci-lint's ireturn reports such functions, one of the checks
DEVELOP-6751 ports.

## Existing Coverage

`api/interface-placement` owns where configured interfaces are declared;
its overlap note, which named ireturn for return-site policy, now names
this rule. No compiler, `go vet` or Staticcheck check reports interface
results, and no Glippy rule did.

## Contract

`returns-interface` reports, for each function declaration, every
distinct named interface or generic interface instance among its result
types, on the first result that uses it, unless the interface is `error`
or comes from the standard library. `any`, `interface{}` and anonymous
interfaces are not reported, which matches ireturn's default allow list
of `anon`, `error`, `empty` and `stdlib`; a named empty interface is. An
alias counts as the type it names. A package counts
as standard library when the first element of its import path has no
dot and differs from that of the package being checked.

Differences from ireturn: a result whose type is a type parameter is not
reported, since each instantiation returns a concrete type; the allow
and reject lists have no counterpart, and ireturn's default keywords,
matched as regular expressions against the qualified name, also allow
any interface whose name contains `error`, `empty`, `anon` or `stdlib`,
which the rule reports; an instance of a generic interface such as
`I[int]` is reported, which ireturn never does; an alias to a
standard-library or anonymous interface is followed and not reported,
while ireturn reports it under the alias name; the standard library is
judged from import paths rather than from a fixed list; and the finding
is on the result type rather than the function.

## Near Misses

Fixtures cover standard-library interfaces, also dot-imported and
through an alias, `error`, `any`, `interface{}`, an anonymous interface
and an alias to one, concrete pointer and struct results, a type
parameter result, a function without results, and a second result of an
interface or instance already reported. Positive fixtures cover an
interface from the same package, an alias to it, grouped result names,
an interface from another package of the same module, also dot-imported,
a method, two instances of a generic interface, a named empty interface
and a name containing `error`. A table test pins the standard-library
judgement for third-party modules, dotless modules and an external test
package of a dotless module's root.

## False-Positive And False-Negative Boundaries

A reported function does return the interface. Many such functions
must: methods that implement another package's interface, such as test
fakes for pgx's `Row`, `Rows` and `Tx`, constructors behind a plugin
boundary, and functions returning a sum type expressed as an interface.
A module whose path has no dot is treated as the standard library when
imported from another module.

## Preset, Tier And Fix

The rule joins `restriction`, as the gap analysis proposed, because so
many interface results are required by other interfaces. It needs types,
skips generated files and packages with type errors, supports Go 1.25
and later, honors ordinary suppressions, and offers no fix.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules, seven of which did not load, and
nine private application modules reports 2,143 results, 699 in the
private monorepo and 1,145 in test files, led by fakes returning pgx's
`Row`, `Rows` and `Tx` and OpenTelemetry meters and counters; go-audit's
`NewObservedExporter` returning its `Exporter` interface is a typical
constructor case.

## Compatibility

The rule is in `restriction`, which only exact rule selection enables,
so this is a minor change.
