# Capitalized Local Name Rule Admission, 2026-12-07

## Decision

Admit `capitalized-local-name` to the opt-in `style` preset at warning
severity, without a fix. It ports gocritic's `captLocal`, including its
`paramsOnly` option as `params-only`, which defaults to true as in
gocritic.

## Defect And Sources

A leading capital letter exports a package-level name in Go. A parameter,
result or receiver can never be exported, so a capitalized one reads as
the wrong kind of name. gocritic v0.15.0 (`captLocal_checker.go`) visits
the parameters, results and receiver of each function declaration and,
with `paramsOnly` off, the names declared in its body with `:=`, `var` and
`const`, and reports each name that `ast.IsExported` accepts.

## Contract

The rule visits function declarations on the types tier. It reports each
parameter, named result and receiver whose name starts with an upper-case
letter. With `params-only` set to false it also reports such names
declared in the body with `:=`, counting only names the assignment newly
declares, and with `var` and `const`. The report covers the name. No fix
is offered, because renaming changes every use.

## Fixture

`internal/rulecatalog/gocritic_style_b_test.go` covers gocritic's
parameter, result and receiver cases with the default option, and its
local-variable and constant cases with `params-only` off. Near misses are
gocritic's lower-case names, exported types used as parameter types, a
function literal's capitalized parameter, local types, and redeclared
names in `:=`.

## Divergence From gocritic

With `params-only` off, names declared inside function literals in the
body are reported too; gocritic skips the body of a function literal on
the right of an assignment.

## Overlap

`identifier-naming` (ST1003, restriction) reports names with underscores
or in ALL_CAPS, so a name such as `MAX_SIZE` as a parameter can be
reported by both rules.

## False-Positive Boundary

Every report is a non-exportable name spelled like an exported one. That
is a naming convention, not a defect, so the rule is opt-in.

## Hit Run

A read-only, capped run on 2026-12-07 over the 12 Go modules of the
external application codebase and 253 local golib module directories,
including nested modules, ran the six rules ported for DEVELOP-6746
together. Seven golib module directories had packages that failed to
load from their local checkouts, all go-identity submodules and
go-passkey whose tests no longer match a changed dependency; their other
packages were analysed. A probe module confirmed that each rule reports
through the command line. With the default params-only, the rule
reported nothing.

## Preset

A naming convention, so the opt-in `style` preset.

## Compatibility

A new rule in an opt-in preset. Default output does not change. It ships
in a minor release.

## Cost

One walk of each function declaration's signature, and of its body when
`params-only` is off.
