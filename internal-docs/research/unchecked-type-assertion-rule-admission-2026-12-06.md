# Unchecked Type Assertion Rule Admission, 2026-12-06

## Defect

A single-result type assertion panics when the value holds another type:

```go
var document map[string]any
_ = json.Unmarshal(body, &document)
total := document["total"].(float64)
```

When the value comes from decoded input, its type is whatever the input
says, so a malformed request crashes the handler instead of being rejected.

## Existing Coverage

This is golangci-lint's forcetypeassert, which four applications in the
external application codebase run (strict-rules survey, DEVELOP-6416, rank
13). The survey found it too
noisy unless limited to untrusted data. Glippy's `failed-type-assertion-value`
reports reading the zero value after a failed comma-ok assertion,
`impossible-type-assertion` an assertion that can never hold, and
`error-type-assertion` assertions on errors.

## Contract

The rule reports a type assertion with one result, outside a type switch,
whose operand is a direct index into a map, slice, array or pointer to an
array whose element type is an empty interface, such as `map[string]any` or
`[]any`, including named types with that underlying type. A container whose
type is a type parameter is skipped. Such containers
are how Go represents decoded JSON, YAML and other untyped documents, which
is the boundary of "untrusted data" this rule draws. An assertion used as
`v, ok := x.(T)`, `v, ok = x.(T)` or `var v, ok = x.(T)`, also in
parentheses, is checked and not reported.

## Near Misses

Each has a fixture: the comma-ok forms with `:=`, `=` and parentheses, a type switch, a map with a
non-empty interface element, an assertion on a plain `any` variable or on an
element first stored in a variable, a call result, and a generic map type
parameter.

## False-Positive Boundary

Every report can panic for some input. Many containers are built by the
same code, or validated against a schema before the assertion, so the
assertion holds in practice; the rule cannot see that.

## Preset

Most hits read documents the code built or validated itself, so the rule
joins the opt-in `restriction` preset, with the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify the containers. It visits files, skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

No fix is offered: the comma-ok form needs a decision about what to do with
the other type.

## Frequency, Cost, And Dogfood

A read-only run over the external application codebase and the reusable
`go-*` modules reported 365 production and 2116 test assertions. The 90
in the external application codebase assert on canonical snapshots, on event
payloads after a JSON schema validation, and on a carrier request document
built a few lines earlier. golib's are almost all go-identity's HTTP wire
decoders, which validate the document first. None was found reachable with an unvalidated type, so no defect is
filed. go-identity's packages with load errors were skipped, as in earlier
runs.

The rule walks each file twice. The focused benchmark is
`BenchmarkUncheckedTypeAssertionPackageAnalysis`.

## Strict Option, 2026-12-07

DEVELOP-6743 adds `strict`, default `false`. With it the rule reports every
single-result type assertion outside a type switch and the comma-ok forms,
except an assertion to `any` or `interface{}`, as golangci-lint's
forcetypeassert does, so a code base can drop that
linter. An assertion on a dynamic container keeps its specific message;
any other says the assertion panics when the value is nil or holds another
type.
Fixtures cover a plain `any` variable, an interface conversion, a dynamic
element, an assertion whose result is a call's receiver, and the comma-ok,
type-switch, `any` and `interface{}` near misses, with the option on and
off.

A read-only run with `strict = true` over the external application codebase
and the reusable `go-*` modules reported 597 production assertions, 144 of
them in the monorepo, and 2843 in tests: the 365 data assertions found
before, and 232 others, mostly on values whose type the code fixed itself,
such as an analyzer's prerequisite result. The option stays off by default
for that reason.

## Compatibility

`restriction` is opt-in, so the rule changes no default output. It is a
minor change.
