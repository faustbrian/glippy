# `variadic-any-slice-not-spread` Rule Admission, 2026-12-07

## Decision

Admit `variadic-any-slice-not-spread` to the `suspicious` preset at
warning severity. The types-tier rule reports a `[]any` passed without
`...` as the only variadic argument of a `...any` parameter, when the
callee is declared in the same package and forwards that parameter with
`args...` into another call that is not a print, format or logging
function. No fix is offered. It ports asasalint
(`github.com/alingse/asasalint` v0.0.11), narrowed to callees whose
forwarding is visible.

## Defect And Sources

The Go specification says that when the final argument of a variadic call
is not followed by `...`, it becomes one element of the variadic slice.
Passing a `[]any` to `args ...any` therefore gives the function a
one-element slice that holds the caller's whole slice. A function that
forwards its arguments, such as a query helper that calls
`db.Exec(query, args...)` or a collector that calls
`append(items, args...)`, then hands one value to the next call instead
of the elements the caller collected. A query receives one parameter of
slice type and fails, a collector stores a nested slice, and the bug only
shows at run time. asasalint reports the same call shape for every callee.

## Contract

The call must:

- not use `...`, and pass exactly as many arguments as the callee has
  parameters, so the slice is the only variadic argument, as in asasalint;
- pass an argument whose type is exactly the unnamed `[]any`, and a callee
  whose final parameter is `...any`;
- resolve statically to a function or method declared in the analysed
  package.

The callee must spread its variadic parameter, as the final argument with
`...`, into a call that counts:

- the `append` builtin, a function value, or an interface method counts;
- a `log/slog` function or `slog.Logger` method that reads key-value
  pairs, such as `slog.Info` or `Logger.With`, counts, because slog logs a
  nested slice in key position as `!BADKEY`;
- any other function or method in `fmt`, `log`, `log/slog` or `testing`,
  any function or method whose name matches asasalint's print and logging
  pattern (`Print`, `Fprint`, `Sprint`, `Fatal`, `Panic`, `Error`, `Warn`,
  `Warning`, `Info`, `Debug` or `Log`, with an optional `f` or `ln`), and
  any function whose name ends in `f` and whose parameter before the
  variadic one is a string, such as `Wrapf(err, format, args...)`, does
  not count, because printing the slice as one value may be intended, and
  `printf-arguments` checks formatted calls;
- another function declared in the package counts when it forwards in turn,
  checked recursively with a visited set, so a cycle does not count; the
  printf-wrapper name test applies only to functions outside the package,
  whose bodies are not visible;
- any other function counts.

## Fixture

`internal/rulecatalog/slice_slog_rules_test.go` reports forwards into a
`database/sql` method, through a second same-package method, into
`append`, through a function-valued field, through an interface method,
from a generic function, from a function that also prints, into
`slog.Info`, and into an interface method whose name ends in `f` but whose
parameter before the variadic one is an int, and through a same-package
`notef(note string, args ...any)` that appends its arguments. Near misses
cover a spread call, an extra argument, a named slice type, an `any`
value, a call with no variadic argument, forwards into an interface
`Infof`, an interface `Wrapf` that takes a format string, `fmt.Sprint`
and a printing wrapper, a function that
returns or indexes its arguments, an unnamed variadic parameter, a
self-recursive forward, a function whose spread passes another slice,
direct calls to `fmt.Sprint` and `sql.DB.Exec`, and a call through a
function value. `internal/rules/slice_slog_rules_test.go` covers context
errors and the wrong node.

## False-Positive Boundary

A report means the collected slice reaches a call that spreads it, as one
element, which is a defect unless the callee deliberately treats its first
argument as a list. That shape does not occur in the fixtures or the hit
run. asasalint also reports callees in other packages; those are left out,
because without their bodies a single `[]any` value may be what the callee
expects, for example a value encoder.

## Hit Run

One capped, sequential run on 2026-12-07 covered the 10 Go modules of the
external application codebase and the 253 golib module directories, and
every module loaded. The rule reports nothing. A probe module with a
same-package query helper that forwards to `append`, called with a
`[]any`, is reported through the CLI, so the empty result is real. A
second capped run over the same 263 modules, after slog key-value
forwards were counted and printf-style wrappers excluded, and a third
after same-package targets were followed first, also report nothing. No defect is filed.

## Preset

`suspicious`, as the ticket proposed: limiting reports to visible
forwarding into a non-formatting call leaves only the double-wrapping
defect.

## Compatibility

A new rule in the `suspicious` preset. It adds findings for the strict and
pedantic profiles and ships in a minor release.

## Cost

A types-tier rule on call expressions. Only calls whose last argument is a
`[]any` to a same-package `...any` callee walk that callee's body, and the
function declarations of the package are indexed once.

## Revisit Triggers

Revisit if cross-package helpers that forward `...any` prove common, which
would justify a fact for forwarding parameters.
