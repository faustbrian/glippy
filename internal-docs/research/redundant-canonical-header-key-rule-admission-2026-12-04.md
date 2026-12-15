# Redundant Canonical Header Key Rule Admission, 2026-12-04

## Defect

Canonicalizing a header name before passing it to an `http.Header` method
does nothing:

```go
request.Header.Set(http.CanonicalHeaderKey("x-request-id"), id)
```

`Header.Add`, `Del`, `Get` and `Set` canonicalize their key with
`textproto.CanonicalMIMEHeaderKey`, the function `http.CanonicalHeaderKey`
calls, and canonicalizing a canonical key returns it unchanged. The extra
call suggests the methods are case-sensitive, which leads readers to
distrust correct calls that pass a lowercase key.

## Existing Coverage

Staticcheck S1035 reports this shape, inspected at
`honnef.co/go/tools@v0.8.1/simple/s1035`. The compiler and `go vet` accept
it, gofmt's `-s` simplification does not rewrite calls, and the `modernize`
adapter has no analyzer for header keys. Glippy's existing
`http-canonical-header-key` rule covers the opposite case, direct map access
such as `header["content-type"]`, which does not canonicalize. It visits index
expressions only, so its findings are unchanged, and a fixture runs both rules
over a file containing both shapes.

## Contract

The rule reports the `http.CanonicalHeaderKey` call, at its source range,
when:

- the outer call is a method value call whose method is `Add`, `Del`, `Get`
  or `Set` of `net/http.Header`, through a value, a pointer, an alias or an
  embedded field; and
- its first argument, after parentheses, is a direct call to
  `net/http.CanonicalHeaderKey`.

## Near Misses

Each has a fixture: every Staticcheck negative (plain keys, the call in the
value argument, the call inside a concatenation or another function call),
`Header.Values`, the method expression `http.Header.Get(h, key)`, a method
value stored in a variable, `http.CanonicalHeaderKey`
called through a function value, a defined type based on `http.Header` with
its own `Set`, another type's `Get`, an interface whose `Get` is satisfied by
`http.Header`, a bare `http.CanonicalHeaderKey` call and direct map writes.
Positive fixtures cover the four Staticcheck positives and a renamed import,
a request's `Header` field, an alias, an embedded `http.Header`, a pointer
receiver, a parenthesized callee, a parenthesized key, a computed key and a
multi-line call.

## False-Positive Boundary

A report is a call whose removal keeps the program's behavior.
`CanonicalHeaderKey` has no side effects and is idempotent: a key with a
character outside the token set is returned unchanged by both it and the
method, and any other key is canonicalized once by either. The key expression
is evaluated exactly once in both forms.

## Staticcheck Parity

On Staticcheck's S1035 testdata, `staticcheck -checks S1035` and this rule
report the same four calls at the same positions, and the fixed file matches
Staticcheck's golden output apart from Glippy's formatting and builds. Both
also report a parenthesized key and leave the method expression form alone:
Staticcheck's pattern looks at the first argument, which in that form is the
header. The deliberate difference is the fix: Staticcheck always offers one,
while this rule offers none when removing the call could change when the key
is read.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the `style`
preset with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the `http.Header` methods and
`http.CanonicalHeaderKey`. It visits call expressions, skips generated files
and packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

The safe fix `remove-canonical-header-key` replaces the
`http.CanonicalHeaderKey(key)` call with the key's source text. The key is
already an argument expression, so it needs no parentheses. When the removed
call was the last use of its import name, the fix coordinator removes that
import, and a fixture shows the fixed package type-checks.

Go evaluates a call's operands before the call and calls in lexical order, so
in `h.Set(http.CanonicalHeaderKey(key), next(&key))` the key is read before
`next` runs. Once the key is a plain operand of `Set`, the specification no
longer orders that read against `next`, and gc reads it later. No fix is
offered when the key is not a constant and the receiver or a later argument
contains a call or a channel receive, and a fixture covers each form.

No fix is offered when `CanonicalHeaderKey` is called through a dot import,
because the coordinator does not remove dot imports and the file could stop
compiling. The fix is withheld when a comment inside the call but outside the
key would be lost.

## Frequency, Cost, And Dogfood

A read-only run over the external application codebase's modules and the
reusable `go-*` modules reported nothing in the 266 modules (12 in the
monorepo, 254 reusable); 201 loaded with full type information, and 65 were
skipped because their packages did not load, mostly through missing sibling
modules. A source search of all of them, skipped modules included, found no
instance of the shape either. The rule is preventive.

Each call node does constant work. The focused benchmark is
`BenchmarkRedundantCanonicalHeaderKeyPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
