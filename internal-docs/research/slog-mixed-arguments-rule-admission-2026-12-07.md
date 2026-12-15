# `slog-mixed-arguments` Rule Admission, 2026-12-07

## Decision

Admit `slog-mixed-arguments` to the `style` preset at warning severity.
The types-tier rule reports a `log/slog` call whose structured arguments
mix string keys and `slog.Attr` values. No fix is offered. It ports
sloglint's default `no-mixed-args` check (`go-simpler.org/sloglint`
v0.12.0).

## Defect And Sources

`log/slog` documents two ways to pass attributes: alternating keys and
values, or `slog.Attr` values, and accepts any mix. A mixed call is valid,
so this is a consistency rule: one style per call keeps argument lists
readable, and a key-value pair placed after an `Attr` is easy to
misalign when the list is edited. sloglint enables this check by default.

## Contract

The rule follows sloglint's table of `log/slog` functions and
`*slog.Logger` methods with key-value arguments (`Log`, `Debug`, `Info`,
`Warn`, `Error` and their `Context` forms, `With`, and `slog.Group`), from
the argument position sloglint uses. Arguments are classified as sloglint
does: an argument of type exactly `string` is a key and skips the next
argument as its value, an argument of type `slog.Attr` is an attribute, and
anything else is ignored. A call is reported when it has at least one key
and at least one attribute that is not a `slog.Group` call, at the first
such attribute. `LogAttrs` only takes attributes and is not checked.

## Fixture

`internal/rulecatalog/slice_slog_rules_test.go` ports sloglint's
`no_mixed_args` testdata for every listed function and method, and adds an
attribute before a key, a composite `slog.Attr{}` literal, and a
parenthesized `slog.Group` followed by another attribute. Near misses
cover a spread `[]any`, keys only, attributes only, a `slog.Group` among
pairs, a key of a named string type, an attribute in value position,
`LogAttrs`, calls with no structured arguments, `slog.NewJSONHandler`, an
attribute constructor alone, and a call through a function value.
sloglint's `customLog` case, which needs its custom-function option, is
not ported. `internal/rules/slice_slog_rules_test.go` covers context
errors and the wrong node.

## False-Positive Boundary

Every report is a call that mixes the two styles, which is what the rule
forbids; whether that matters is a style choice, so the rule is opt-in.
Wrappers around `log/slog` are not followed, as in sloglint without its
custom-function option.

## Hit Run

One capped, sequential run on 2026-12-07 covered the 10 Go modules of the
external application codebase and the 253 golib module directories, and
every module loaded. The rule reports nothing: every structured slog call
in the corpus uses one style. A probe module with a mixed call is reported
through the CLI. No defect is filed.

## Preset

`style`, as the ticket proposed: the call is correct, and the rule only
enforces one argument style.

## Compatibility

A new rule in the opt-in `style` preset. It adds findings only for
projects that enable it and ships in a minor release.

## Cost

A types-tier rule on call expressions; only calls that resolve to a listed
`log/slog` function or method classify their arguments.

## Revisit Triggers

Revisit if projects ask for named wrappers, which sloglint configures with
its custom-function option.
