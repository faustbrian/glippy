# ST1021 Coverage Through Exported API Documentation, 2026-12-05

## Convention

An exported type's doc comment should start with the type's name, optionally
after A, An, or The, so `go doc` output reads as sentences about the name:

```go
// Some type // should be "Client ..."
type Client struct{}
```

Staticcheck reports this as ST1021, off by default. This is part of the
[Staticcheck catch-up queue](../../docs/rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

`exported-api-documentation`, in the opt-in `restriction` preset, already
checks the same prefix through its `require-name-prefix` option, including
the A, An, or The article for types. It also reports exported declarations
without any documentation, which ST1021 does not, so enabling it for ST1021
alone would add findings Staticcheck never makes.

## Contract

A new `require-documentation` option, enabled by default, controls the
missing-documentation findings. With it disabled, the rule reports only
existing documentation that does not begin with the declared name. For
exported types that covers ST1021: a doc comment on the spec, or on a single
unparenthesized `type` declaration, must begin with the name or with A, An,
or The followed by it. Grouped comments on several specs or on a
parenthesized group are not checked, empty comments count as no
documentation, directive lines are ignored, and test files are skipped, as
in Staticcheck. Package main is skipped unless `include-main` is enabled;
ST1021 checks it. Disabling both `require-documentation` and
`require-name-prefix` leaves nothing to check and is rejected.

To run ST1021's check, configure:

```toml
[lint.rules]
exported-api-documentation = "warn"

[lint.rule-options."exported-api-documentation"]
require-documentation = false
include-members = false
include-main = true
```

One difference remains. ST1021 needs an ASCII space after the name, while
the rule accepts any whitespace, punctuation other than an underscore, the
end of the comment, or a line break. So `// Client`, `// Client.`,
`// Client's options`, `// Client, the ...`, and `// A Client.` pass here but
are reported by Staticcheck. Making the check stricter would change the
rule's default findings, so the difference is documented instead. An
underscore after the name continues the identifier, so `// Client_v2 is ...`
is reported, as in Staticcheck (DEVELOP-6558).

The prefix check then still applies to exported functions, methods,
constants, and variables. That is close to Staticcheck's ST1020 and ST1022,
which are not part of this ticket and are not claimed here.

## Near Misses

Staticcheck's ST1021 fixture runs with that configuration and reports T2,
T4, and T14, the same three as Staticcheck: unexported types, `T3 is`,
`The T5 type`, grouped comments, empty comments, directive-only comments,
types declared inside functions, and `A does stuff.` for a type named `A`
do not report.

## Preset

Nothing changes: the rule stays in the `restriction` preset, enabled rule by
rule, and the new option defaults to the existing behavior.

## Tier, Generated Files, Versions, And Suppressions

Unchanged: syntax tier, generated files excluded, Go 1.25 and later, ordinary
suppressions.

## Fix

None, as before.

## Frequency, Cost, And Dogfood

A read-only run with the configuration above over the 12 modules in the
application codebase, the 139 golib modules and Glippy itself found no
exported type whose documentation misses its name, so ST1021 itself is
preventive here. The same run reported 83 distinct functions, methods,
constants and variables in golib, such as `(Limits).Valid` in `go-knapsack`,
whose comment still names `validateForSolver`. Those come from the existing
prefix check on other declarations, not from ST1021, and are style findings
in an opt-in rule, so none is filed. Six golib modules did not load in that
checkout because of in-progress cross-module changes: `go-identity/oauth`,
`go-identity/reference`, `go-passkey`, and `go-scim` with its `organization`
and `postgres` modules.

## Compatibility

The new option defaults to the existing behavior, so existing configurations
and findings are unchanged.
