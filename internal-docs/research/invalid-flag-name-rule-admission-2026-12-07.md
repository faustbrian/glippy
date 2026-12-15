# Invalid Flag Name Rule Admission, 2026-12-07

## Decision

Admit `invalid-flag-name` to the `suspicious` preset as a types-tier rule. It
ports gocritic's `flagName` check and reports a constant flag name that is
empty, starts with a hyphen, or contains `=` or whitespace. No fix is
offered.

## Defect

`flag.(*FlagSet).Var` panics when a name begins with `-` or contains `=`
(`$GOROOT/src/flag/flag.go`, "Flag must not begin \"-\" or contain \"=\""),
so `flag.Bool("-verbose", ...)` crashes the program at start-up. An empty
name defines a flag no command line can set, and a name with whitespace can
only be set by quoting the argument.

## Source

gocritic v0.15.0, `checkers/flagName_checker.go`, checks the package-level
`Bool`, `Duration`, `Float64`, `Int`, `Int64`, `String`, `Uint` and `Uint64`
functions and their `Var` forms.

## Divergence

The rule also checks `Func`, `BoolFunc`, `TextVar` and `Var`, and the same
functions as `flag.FlagSet` methods, because they validate names the same
way. This only widens the rule.

## Fixture

`internal/rulecatalog/gocritic_defects_test.go` follows gocritic's
`flagName` testdata: positives for each problem, a named constant, a
`FlagSet` method, `Var` and `Func`; near misses for valid names, a hyphen in
the default value or usage, a name computed at run time, a same-named method
on another type, and `flag.Lookup`.

## Hit Run

One capped, sequential run over the applications of the external application
codebase and 253 golib module directories found no reports. Seven golib
module directories failed to load from their local checkouts.

## Preset

`suspicious`: every report is a flag that panics when defined, that no
command line can set, or that needs a quoted argument no user expects.
