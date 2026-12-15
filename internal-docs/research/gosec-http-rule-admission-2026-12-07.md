# gosec HTTP Rule Admission, 2026-12-07

## Candidate

DEVELOP-6739 asked for the gosec v2.29.0 rules that a golangci-lint
configuration runs and Glippy lacks. This record covers the HTTP group:
G113, G119, G121, and G124. It admits four rules.

| gosec | Glippy rule | Preset |
| --- | --- | --- |
| G113 | `conflicting-framing-headers` | restriction |
| G119 | `redirect-header-propagation` | suspicious |
| G121 | `cross-origin-bypass-pattern` | suspicious |
| G124 | `insecure-cookie` | restriction |

Each rule was checked against gosec's `testutils` samples for its ID. gosec
implements all four on SSA; the rules here are syntactic, and the
differences are documented below and in each rule's limitations.

## `conflicting-framing-headers` (G113)

A message with both `Transfer-Encoding` and `Content-Length` has two
lengths, which is the root of request smuggling (RFC 9112 section 6.3).
gosec reports a handler that sets both on one response. `net/http` already
protects its own responses: it removes `Content-Length` and logs
"WriteHeader called with both Transfer-Encoding and a Content-Length", so
the effect in a Go server is a dropped header and a log line rather than a
smuggling vector. The finding is still a real mistake, so it is admitted,
but as a restriction rule.

The rule reports the second of `Header().Set` or `Header().Add` calls with
the constant keys `Transfer-Encoding` and `Content-Length`, compared
case-insensitively, on the same `http.ResponseWriter` variable in one
function body, outside nested function literals. Near misses with fixtures:
other headers, a non-constant key, two different writers, a nested function
literal, a stored `http.Header`, a request header, a wrapped writer,
`Del`, `Get`, a struct field named `Set`, `url.Values.Set`, a header
returned by a function, and test files.

## `redirect-header-propagation` (G119)

When a redirect leaves the original domain, `http.Client` drops
`Authorization`, `Cookie`, and the other credential headers, because the new
host must not receive them. A `CheckRedirect` function that copies them back
sends the credentials wherever the redirect points. gosec reports, in a
function with an `*http.Request` and a `[]*http.Request` parameter, a store
to the request's `Header` field and a `Set` or `Add` of `Authorization`,
`Proxy-Authorization`, or `Cookie`. The rule reports the same, and also
`Cookie2`, `WWW-Authenticate`, and `Proxy-Authenticate`, which `net/http`
drops with them; it
follows only direct uses of the first `*http.Request` parameter. Unlike gosec, an assignment of `nil`, an empty
`http.Header{}`, or `make(http.Header)` to the request's `Header` is not
reported, because it strips the headers rather than copying them. Near
misses with fixtures: a handler with an `*http.Request` but no slice, a
function with only the slice, unnamed and blank parameters, a header held
in a local variable, other fields, other headers, a nested function
literal, and test files.

## `cross-origin-bypass-pattern` (G121)

`http.CrossOriginProtection`, new in Go 1.25, rejects cross-origin
state-changing requests, and `AddInsecureBypassPattern` exempts the paths a
`ServeMux` pattern matches. gosec reports the constant patterns `""`,
`"/"`, `"*"`, `"/*"`, `"/**"`, `".*"`, and `"/.*"` as matching every path.
`ServeMux` patterns have no globs, so `"/*"`, `"/**"`, and `"/.*"` match
only those literal paths, and `""`, `"*"`, and `".*"` are invalid and make
the call panic. The real catch-alls gosec misses are a pattern whose path,
after an optional method and host, is `"/"`, such as `"POST /"` and
`"example.com/"`, or a lone remainder wildcard such as `"/{path...}"`.

The rule parses the pattern that way: it reports a catch-all as turning
the protection off, and reports gosec's glob strings with their own
message, that the pattern exempts only the literal path, because the
author meant something else. The invalid patterns panic at startup and are
not reported. As gosec does for request-derived values, it also reports an
argument that uses an `*http.Request` parameter of the enclosing function
or function literal; a value first stored in a variable is not followed.
Near misses with fixtures: specific paths, a path with a single-segment
wildcard, a remainder wildcard under a prefix, a pattern from a
non-request parameter, a request held in a package variable, a look-alike
method, and test files.

## `insecure-cookie` (G124)

A session or authentication cookie needs `Secure`, `HttpOnly`, and a `Lax`
or `Strict` `SameSite`. gosec reports an `http.Cookie` unless all three are
set to those constants. The rule reports an `http.Cookie` composite literal
unless they are, either in the literal or by later assignments, in the same
block, to the variable the literal initializes. An assignment inside a
nested block counts, which keeps a conditionally completed cookie quiet.
Like gosec, a non-constant value counts as unsafe. Unlike gosec, an empty
`http.Cookie{}` literal that no later assignment fills is not reported: it
is the zero value, used as a sentinel return or a comparison operand. An
empty literal whose fields are assigned afterwards is a cookie built field
by field and is judged like any other. Positional literals,
which break whenever `net/http` adds a field, are left alone. Near misses
with fixtures: a fully protected literal, a cookie completed by later
assignments, including one inside an `if`, and test files; package-level
and reassigned cookies are positives.

Many cookies need less on purpose, such as a CSRF token read by
JavaScript, so this is a restriction rule, as the ticket suggests.

## Frequency And Classification

A capped, read-only run of the four rules over the 10 application modules
in the external application codebase and the 248 golib modules, nested
modules included, found no findings for `conflicting-framing-headers`,
`redirect-header-propagation`, or `cross-origin-bypass-pattern`.

`insecure-cookie` first reported 39 findings in two golib modules; 30 were
empty `http.Cookie{}` sentinels and comparison operands, which led to the
exemption above. The remaining 9 are all deliberate:

| Shape | Count | Classification |
| --- | ---: | --- |
| a cookie built only to call `Valid()` on a configured name | 5 | never sent; suppress |
| a CSRF cookie that client script must read, so not `HttpOnly` | 2 | intended; suppress |
| a session cookie whose `SameSite` comes from configuration | 1 | non-constant; suppress |
| a front-channel logout cookie that needs `SameSite=None` | 1 | intended; suppress |

That mix confirms the restriction preset: every report needs review, and
none is a defect here.

## Presets

`redirect-header-propagation` and `cross-origin-bypass-pattern` report code
that defeats a protection `net/http` provides, with narrow contracts, so
they are suspicious. `conflicting-framing-headers` reports a mistake that
`net/http` repairs, and `insecure-cookie` reports cookies that may need less
on purpose, so both are restriction rules. All four carry the safety and
suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

All four rules need types to identify `net/http` types and methods.
`conflicting-framing-headers` and `redirect-header-propagation` visit
function declarations and literals, `cross-origin-bypass-pattern` visits
calls, and `insecure-cookie` visits composite literals. They skip test
files, generated files, and packages with type errors, support Go 1.25 and
later, and honor ordinary suppressions.

## Fix

None. The header to keep, the redirect policy, the bypass paths, and the
cookie attributes depend on the application.

## Compatibility

Two rules are new in the `suspicious` preset and two are new opt-in
restriction rules. None changes the `default` or `recommended` profiles, so
this is a minor change; `strict` and `pedantic` include the suspicious
rules.
