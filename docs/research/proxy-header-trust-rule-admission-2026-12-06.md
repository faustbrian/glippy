# Proxy Header Trust Rule Admission, 2026-12-06

## Defect

Client addresses and hosts that a proxy reports are only as trustworthy as
the proxy. Every proxy appends the address it saw to `X-Forwarded-For` and
`Forwarded`, so the leftmost entries are whatever the client sent.
Comparing them with an allow list, checking them against a network, or
using them as a rate-limit or lockout key lets any client choose its
address. `X-Real-IP`, `True-Client-IP`, `CF-Connecting-IP` and
`X-Client-IP` are trustworthy only behind a proxy that overwrites them. The
`Host` header and `X-Forwarded-Host` are chosen by whoever sends the
request, so an absolute link built from them and sent elsewhere, such as a
password-reset link, points at the attacker's host when the attacker
requests it for a victim (host header injection). RFC 7239 describes
`Forwarded`, and OWASP's host header guidance describes the link attack.
This candidate was added to DEVELOP-6618 in a ticket comment.

## Existing Coverage

`open-redirect` trusts `r.Host` for a redirect back to the same request.
Nothing looked at proxy headers or links built from `Host`.

## Contract

This record admits three rules.

- `forwarded-for-trusted` (restriction) follows the value of
  `X-Forwarded-For` or `Forwarded`, read with `Get`, `Values` or an index
  on the `Header` of a `*http.Request` parameter, through the shared tracker
  with `path-traversal-flow`'s propagation, `net` and `net/netip` parsing,
  and string splitting. It reports the value where it is compared with `==`
  or `!=` against a value that is not constant or a constant that parses
  as an IP address or CIDR prefix, or used as the tag of a switch with
  such a case; checked with a `Contains` method or `slices.Contains` in a
  condition; or used as an index into a map the function does not create
  itself. Comparisons with `nil`, `""`, a zero value such as
  `netip.Addr{}` and placeholders such as `"unknown"` or `"-"` only test
  for a missing value and are not reported. An element indexed as
  `len(x)` minus a constant, as in `parts[len(parts)-1]`, is the proxy's
  and is not followed; neither are other request values, interface values
  such as a parse error, logging, or a header read from an `http.Header`
  parameter or a request that is not a parameter.

  The rule cannot tell other right-to-left walks from reads of the
  client's entries: an index `n-1` after `n := len(x)`, `len(x)-1-offset`,
  `slices.Backward`, a loop counting an index down from `len(x)-1`, and
  slicing at `strings.LastIndex` or `LastIndexByte`. Telling them apart
  soundly needs dataflow over indexes, so the rule was moved from
  `suspicious` to `restriction` during review: a codebase opts in and
  suppresses its reviewed trusted-proxy helper.

  A header the code sets itself is still treated as client input: a
  `r.Header.Set("X-Forwarded-For", trustedIP)` followed by a `Get` and a
  comparison in the same function is reported, and a middleware that
  overwrites the header cannot be linked to the handler that reads it.
- `client-ip-header` (restriction) reports every read of the address and
  host headers above on a request's `Header`, with the key canonicalized.
  A codebase can keep them in one reviewed helper that knows its proxy and
  suppress there.
- `host-header-url` (restriction) reports a concatenation starting with a
  constant `http://` or `https://` followed by `r.Host` or a `Get` of
  `X-Forwarded-Host`, and `fmt.Sprintf` with a constant format starting
  with `http://%s`, `https://%s` or `%s://%s` and such a host, unless the
  URL is the target of `http.Redirect` or `http.RedirectHandler`. Behind a
  proxy that validates `Host` such links are safe, so the rule is opt-in.

## Near Misses

`forwarded-for-trusted`: the rightmost entry in an allow list, logging,
`X-Real-IP` and other request input in comparisons, an `http.Header`
parameter, a request held in a struct field, comparisons with `nil`, `""`
and `netip.Addr{}`, `Forwarded` parsing that switches on the `for` and
`proto` keys and skips `"unknown"`, `"-"` and obfuscated identifiers,
counts compared with a number, maps the function creates with a literal,
`make` or no value, and test files. Positives: the first split entry in a
map allow list, a lower-case `x-forwarded-for` compared with an IP
constant, a constant on the left, a `netip.ParseAddr` result checked with
`Prefix.Contains`, `Forwarded` by index in `slices.Contains`, a
`net.ParseIP` result as a counter key, a comparison with a variable, a
switch with an IP or CIDR case, a map in a struct field or copied from a
package variable, and, as accepted restriction hits, a loop counting down
from `len(x)-1` and slicing at `strings.LastIndexByte`. `client-ip-header`: other headers, a variable key, response
headers, and test files are near misses. `host-header-url`: redirects,
another constant host, a token as the host, a non-URL format, `fmt.Sprint`,
a response's request, and test files are near misses.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, and over Glippy itself, reports
nothing for `forwarded-for-trusted` and `host-header-url`, so both are
preventive. Eight golib modules did not load because their local
dependencies are out of step and were not checked:
`go-identity/apikey/postgres`, `go-identity/http/scim`,
`go-identity/http/session`, `go-identity/oauth`, `go-identity/reference`,
`go-identity/risk/postgres`, `go-library-tools/release/compatibility-consumer`,
and `go-passkey`.

Earlier drafts of `forwarded-for-trusted` reported 121 and then 89
comparisons, all false positives: they tainted the whole `r.Header`, then
`r.URL.EscapedPath()` and checks against the empty string. The rule now
takes taint only from reads of `X-Forwarded-For` and `Forwarded`, and
none of those reach a comparison, switch or map key in these modules.

`client-ip-header` reports 4 reads, all in helpers that take a list of
trusted proxy prefixes and pick the address from the right of the header:
`go-http-middleware/proxy/proxy.go` reads `Forwarded` and
`X-Forwarded-For`, and the `client_ip.go` helpers in
`go-rate-limit/adapters/http` and `go-rate-limit/ratelimithttp` read
`X-Forwarded-For`. These are the reads the restriction rule exists to
show for review, and each is correct, so the rule stays opt-in.

## Presets

All three rules are `restriction`, enabled only by exact ID. All three
carry the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

All three need types. `forwarded-for-trusted` and `host-header-url` visit
function declarations; `client-ip-header` visits calls and index
expressions. They skip test files, generated files and packages with type
errors, support Go 1.25 and later, and honor ordinary suppressions.

## Fix

None. The trusted entry depends on how many proxies sit in front of the
service.

## Compatibility

All three are new opt-in rules. None changes any profile, so this is a
minor change.
