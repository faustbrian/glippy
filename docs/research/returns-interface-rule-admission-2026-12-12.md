# Returns Interface Rule Admission, 2026-12-12

## Defect

Go code review guidance is to accept interfaces and return concrete
types. A function that returns a named interface hides the concrete
methods a caller could use, forces each new method into the interface,
and keeps the consumer from declaring the small interface it needs.
golangci-lint's ireturn reports such functions, one of the checks
DEVELOP-6751 ports.

## Existing Coverage

`api/interface-placement` owns where configured interfaces are declared
and notes that return-site policy belongs to ireturn. No rule reported
interface results.

## Contract

`returns-interface` reports, for each function declaration, every
distinct named interface among its result types, on the first result
that uses it, unless the interface is `error` or comes from the standard
library. Empty and anonymous interfaces are not reported, which matches
ireturn's default allow list of `anon`, `error`, `empty` and `stdlib`.
An alias to a named interface counts as that interface. A package counts
as standard library when the first element of its import path has no
dot and differs from that of the package being checked.

Differences from ireturn: a result whose type is a type parameter is not
reported, since each instantiation returns a concrete type; the allow
and reject lists have no counterpart; and the standard library is judged
from import paths rather than from a fixed list.

## Near Misses

Fixtures cover standard-library interfaces, `error`, `any`, an empty and
an anonymous interface, concrete pointer and struct results, a type
parameter result, a function without results, and a second result of an
interface already reported. Positive fixtures cover an interface from
the same package, an alias to it, grouped result names, an interface
from another package of the same module, and a method.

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
