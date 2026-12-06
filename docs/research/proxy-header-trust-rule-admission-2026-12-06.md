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

- `forwarded-for-trusted` (suspicious) follows the value of
  `X-Forwarded-For` or `Forwarded`, read with `Get`, `Values` or an index
  on the `Header` of a `*http.Request` parameter, through the shared tracker
  with `path-traversal-flow`'s propagation, `net` and `net/netip` parsing,
  and string splitting. It reports the value where it is compared with `==`
  or `!=` or used as a switch tag, checked with a `Contains` method or
  `slices.Contains` in a condition, or used as a map index. An element taken
  counted from the right, as in `parts[len(parts)-1]`, is the proxy's and is
  not followed; neither are other request values, interface values such as
  a parse error, logging, or a header read from an `http.Header` parameter.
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
parameter, and test files. Positives: the first split entry in a map allow
list, a lower-case `x-forwarded-for` compared with a constant, a
`netip.ParseAddr` result checked with `Prefix.Contains`, `Forwarded` by
index in `slices.Contains`, a `net.ParseIP` result as a counter key, and a
switch tag. `client-ip-header`: other headers, a variable key, response
headers, and test files are near misses. `host-header-url`: redirects,
another constant host, a token as the host, a non-URL format, `fmt.Sprint`,
a response's request, and test files are near misses.

## Frequency And Classification

HITRUN_PROXY

## Presets

`forwarded-for-trusted` is `suspicious`. `client-ip-header` and
`host-header-url` are `restriction`, enabled only by exact ID. All three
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

`forwarded-for-trusted` is new in the `suspicious` preset and the other
two are new opt-in rules. None changes the `default` or `recommended`
profiles, so this is a minor change; `strict` and `pedantic` include
`forwarded-for-trusted`.
