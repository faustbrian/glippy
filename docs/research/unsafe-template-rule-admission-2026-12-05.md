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

This record admits three rules: `unsafe-template-conversion`, the broad
conversion form, as an opt-in restriction rule; `request-template-conversion`,
its narrow default-reachable form for request input; and
`text-template-response`.

## Existing Coverage

`invalid-template` checks constant template text. Nothing checks the
trusted types or the template package used for responses.

## `unsafe-template-conversion` (restriction)

The rule reports a conversion to one of the seven `html/template` types
whose operand is not a constant. It reports correct code too:
`template.HTML(template.HTMLEscapeString(name))`, which is the fix its own
description recommends, and the output of a sanitizer such as bluemonday's
`Sanitize`. The rule cannot tell an escaped value from a raw one, so it is
opt-in, for a codebase that wants every trusted conversion reviewed, and a
deliberate conversion needs a suppression that names the escaping. Near
misses with fixtures: constant operands, a local type named `HTML`,
`HTMLEscapeString` by itself, an operand that already has the target type,
and test files.

## `request-template-conversion` (suspicious)

The narrow form reports the same conversions only when the operand derives
from request input, through the shared tracker in `untrusted_input.go` with
`path-traversal-flow`'s sources and propagation. A value that passes
through `template.HTMLEscapeString`, a sanitizer method, or any function
outside `fmt`, `strings`, `path`, `path/filepath`, and `net/url` is not
followed further, so the escaped and sanitized forms are near misses.
Positives with fixtures: a form value, a `fmt.Sprintf` around a trimmed
form value, and a query value converted to `template.URL`. Near misses with
fixtures: `HTMLEscapeString` of a form value, directly and inside
`fmt.Sprintf`; a sanitizer method; a struct field; an operand that already
has the target type; a constant; a function without a request; and test
files. Enabling both conversion rules reports a request-derived conversion
twice.

Neither conversion rule reports an operand that already has the target
type, such as `template.HTML(h)` for `h template.HTML`, since the
conversion changes nothing.

## `text-template-response`

The rule reports `Execute` and `ExecuteTemplate` of `text/template`'s
`*Template` when the writer argument has the static type
`http.ResponseWriter`. Without a `Content-Type`, `net/http` sniffs the
output, so markup in it is served as HTML. A response whose `Content-Type`
the same writer variable sets earlier in the function, through
`Header().Set` or `Header().Add`, to a constant without `html`, such as
`text/plain` or a shell script type, is not reported: that is plain text,
email, or a generated file served as such. Near misses with fixtures: a
`bytes.Buffer`, an `io.Writer` variable, `html/template` writing to the
response, a `text/plain` response, and an `application/x-sh` response set
with `Add` and a lower-case key. Positives: plain executes, a `text/html`
`Content-Type`, a plain type set on another writer, a non-constant type,
an unrelated header, and a plain type set only after the execute.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported nothing for the first
versions of the rules.
The two `text/template` imports, in `go-identity`'s i18n catalog and
delivery renderer, do not execute templates into a response. The rules are
preventive.

## Presets

`unsafe-template-conversion` is `restriction`, enabled only by exact ID.
`request-template-conversion` and `text-template-response` are
`suspicious`. All three carry the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

All three rules need types. `unsafe-template-conversion` visits calls; the
other two visit function declarations. They skip test files, generated
files, and packages with type errors, support Go 1.25 and later, and honor
ordinary suppressions.

## Fix

None. Switching `text/template` to `html/template` changes the output of
every value, and removing a trusted conversion may double-escape content
that was escaped on purpose.

## Compatibility

`request-template-conversion` and `text-template-response` are new in the
`suspicious` preset, and `unsafe-template-conversion` is a new opt-in rule.
None changes the `default` or `recommended` profiles, so this is a minor
change; `strict` and `pedantic` include the two suspicious rules.
