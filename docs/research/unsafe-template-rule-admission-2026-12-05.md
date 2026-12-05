# Unsafe Template Rule Admission, 2026-12-05

## Defect

`html/template` escapes every value for the context it lands in, except
values of its `HTML`, `HTMLAttr`, `JS`, `JSStr`, `CSS`, `URL`, and `Srcset`
types, which it inserts unchanged because the program vouches for them (the
package documentation calls these "known safe" content). Converting a
non-constant string to one of them switches the escaping off for that
value, and `text/template` never escapes at all. Either way a value with
markup or script reaches the page: cross-site scripting. Part of
DEVELOP-6618.

This record admits two rules, one per form of the candidate.

## Existing Coverage

`invalid-template` checks constant template text. Nothing checks the
trusted types or the template package used for responses.

## `unsafe-template-conversion`

The rule reports a conversion to one of the seven `html/template` types
whose operand is not a constant. Near misses with fixtures: constant
operands, a local type named `HTML`, `HTMLEscapeString`, and test files. A
value already escaped before the conversion is still reported; the rule
cannot tell an escaped value from a raw one, and such a conversion deserves
a suppression that names the escaping.

## `text-template-response`

The rule reports `Execute` and `ExecuteTemplate` of `text/template`'s
`*Template` when the writer argument has the static type
`http.ResponseWriter`. Near misses with fixtures: a `bytes.Buffer`, an
`io.Writer` variable, and `html/template` writing to the response. A
response deliberately served as `text/plain` is still reported and needs a
suppression.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported nothing for either rule.
The two `text/template` imports, in `go-identity`'s i18n catalog and
delivery renderer, do not execute templates into a response. The rules are
preventive.

## Preset

`suspicious`, with the safety and suspicious categories, for both.

## Tier, Generated Files, Versions, And Suppressions

Both rules need types. They visit calls, skip test files, generated files,
and packages with type errors, support Go 1.25 and later, and honor
ordinary suppressions.

## Fix

None. Switching `text/template` to `html/template` changes the output of
every value, and removing a trusted conversion may double-escape content
that was escaped on purpose.

## Compatibility

New rules in the `suspicious` preset. They do not change the `default` or
`recommended` profiles, so this is a minor change; `strict` and `pedantic`
include them.
