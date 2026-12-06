# Open Redirect Rule Admission, 2026-12-05

## Defect

`http.Redirect` to a URL read from the request, such as a `next` or
`return_to` parameter, lets anyone build a link on this site that sends the
visitor to a site of their choosing. Phishing pages use such links to borrow
the site's name, and a redirect after sign-in can carry tokens to the other
site. OWASP lists unvalidated redirects in its cheat sheets. Part of
DEVELOP-6617.

## Existing Coverage

`http-status-literal` checks `http.Redirect`'s status code, not its target.

## Contract

The rule reports the URL argument of `http.Redirect` and
`http.RedirectHandler` when it derives from request input. Request input
and its propagation are those of `path-traversal-flow`, through the shared
tracker in `untrusted_input.go`: values read from the `*http.Request`
parameters of the function or of function literals inside it, followed
through assignments in source order, concatenation, `fmt`, `strings`,
`path`, and `net/url` functions, and methods called on them, within one
function declaration.

The request's `Host` is not request input here. The victim's own browser
supplies it, sending the host it is already on, so an HTTPS upgrade such as
`"https://"+r.Host+r.URL.RequestURI()` is not reported. The exemption
covers a concatenation that starts with a constant `http://` or
`https://`, then that host, then nothing, a constant starting with `/`,
`?`, or `#`, or the request's own path (`r.URL.Path`,
`r.URL.EscapedPath()`, `r.URL.RequestURI()`, or `r.RequestURI`). Other
input after the host stays reported: `"https://"+r.Host+next` with
`next=@evil.com` or `next=.evil.com` names another host. The request URL's
`Host` is not trusted: it is empty for most server requests, so
`"https://"+r.URL.Host+r.URL.RequestURI()` becomes `https:///evil.com` for
a request path of `/evil.com`.

Most string prefix checks do not count. `strings.HasPrefix(next, "/")`
together with tests for `//` and `/\` was accepted by the first version,
but `/\t/evil.com`, with a tab after the first slash, passes all three:
`url.Parse` rejects the tab, so `http.Redirect` sends the raw value, and
browsers drop the tab and read `//evil.com`. `/a/../\evil.com` passes them
too, and `http.Redirect` cleans it into `/\evil.com` after the check. The
checks that count, each in a condition or in a variable a condition reads:

- an exact allow list: a variable the target is built from compared with
  `==` or `!=` against a non-empty constant or the value of a range over a
  slice, or with `strings.EqualFold` against a non-empty constant, which is
  an exact match up to case; or the key of a map index or the item of
  `slices.Contains`. In each of these the checked value must be a plain
  variable. A variable that only copies a parsed URL's `Host` or `Hostname`
  counts toward that URL's host check below, with the same rules, and never
  marks the string the URL was parsed from as checked; or the tag of a switch whose case lists are all
  constants, at least one of them not empty. A comparison with `""` only
  handles the empty case, so `if next == "" { next = "/" }` leaves every
  other value unchecked and does not count;
- `strings.HasPrefix` against a constant absolute `http` or `https` URL
  whose authority is followed by a slash, such as `https://example.com/`,
  which fixes the host; the form without the slash, which
  `https://example.com.evil.com` passes, does not count; and
- a `*url.URL` whose `Host` or `Hostname` is compared with a non-empty
  constant and never with `""`, or is read in a condition together with its
  `Scheme`, `IsAbs`, or `Opaque`, when the redirect target is that URL's
  `String()` or `RequestURI()`. Both escape a backslash. A `Host` check
  alone does not count: an opaque URL such as `x:../\evil.com` has an empty
  host, and `RequestURI()` writes its opaque part raw, giving `/\evil.com`;
  `http:evil.com` has an empty host too. For the same reason
  `Host != "" && Host != "example.com"` is not an exact check, since it
  lets an empty host through: a comparison with `""` disqualifies the exact
  check when it is `!= ""`, or `== ""` inside an `&&`. A strict reject such
  as `Host == "" || Host != "example.com"` still counts. Fields such as `Path`, and the raw string the
  URL was parsed from, stay reported after any check of the parsed URL: a
  string that fails to parse, for example one with a tab, falls through such
  checks, and `http.Redirect` then sends it unchanged. `IsAbs`, `Scheme`,
  and `Opaque` do not count without a `Host` check, because
  `url.Parse("//evil.com")` has an empty scheme and the host `evil.com`.

The finding is on the URL argument.

## Near Misses

Each has a fixture: constant targets; a target compared with `==` against
constants on either side; a map allow list; `slices.Contains` of an allow
list; a comparison with each value of a range over an allow list; a switch
with constant cases; a `https://example.com/` prefix check; a parsed URL
whose `Host` and `Scheme` are checked, redirected with `String()`; one
whose `Hostname` is compared with a constant, redirected with
`RequestURI()`; an exact `strings.EqualFold` match; HTTPS upgrades built
on `r.Host`, directly and through a variable, followed by a constant path,
the request's path, its escaped path, its request URI, or nothing; and test
files.

Positives: a request value; the `Referer` header; a parsed URL with no
host check; `PathValue`; a target checked only with
`strings.HasPrefix(back, "/")`; a parsed URL whose `Host` is read outside
any condition; `r.URL.Path`, since a request for `/%5Cevil.com` has the path
`/\evil.com`; `"/orders/"+id`, since an id of `../\evil.com` is cleaned
into `/\evil.com`; the `/`, `//`, `/\` prefix trio; a raw string redirected
after its parsed host was read against a map; a parsed URL checked only
with `IsAbs`; a host-checked URL redirected through its `Path`; a switch
with a non-constant case; `https://` followed by request input other than
the host; `"https://"+r.Host` followed by request input; a URL whose only
check is `Host != ""`, redirected with `RequestURI()`, and one whose only
check is `Hostname() != ""`, redirected with `String()`; and comparisons
with the empty string through `==`, `!=`, a `case ""`, and
`strings.EqualFold`. The third review added a raw string whose parsed
`Hostname` is compared with a constant; a URL checked only with
`Host != "" && Host != "example.com"`, redirected through `RequestURI()`,
`String()`, and the raw string; HTTPS upgrades built on `r.URL.Host`; and a
`strings.HasPrefix` check against `https://example.com` without the
trailing slash. The last round added the same empty-host check through a
local copy of `Hostname()`, for all three targets, and a raw string checked
only through such a copy; near misses are a copied host checked with
`strings.EqualFold` together with the scheme, and a strict reject.

The `Referer` header stays reported. The page that links to this one sets
it, so an attacker's page that links here gets the visitor sent back to the
attacker through this site, with this site's name in the chain.

## False-Positive Boundary

Whether a condition rejects every other target is not verified, so a check
of the right shape with the wrong logic is accepted, and the checks are
flow-insensitive: a check anywhere in the function counts for the
variable. Taint follows `path-traversal-flow`'s source-order model, so an
assignment in a case clause that ends in `return` is treated as reaching
code after the switch. A redirect target taken from stored state, such as a
session or a database row, is not followed.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported nothing. The redirects
found by a text search use constants (`go-queue-control-plane`,
`go-service`), stored state (`go-service` maintenance), or URLs that
`go-identity` and `go-router` build in other functions, which the rule does
not follow. Runs with the reviewed checks, and with the exact allow-list
contract, also report nothing, so the rule is preventive. Eight golib
modules did not load because their local dependencies are out of step and
were not checked: `go-identity/apikey/postgres`,
`go-identity/http/scim`, `go-identity/http/session`, `go-identity/oauth`,
`go-identity/reference`, `go-identity/risk/postgres`,
`go-library-tools/release/compatibility-consumer`, and `go-passkey`.

## Preset

`suspicious`, with the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for requests and `net/url`. It visits function
declarations, skips test files, generated files, and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. The allowed targets are an application decision.

## Compatibility

New rule in the `suspicious` preset. It does not change the `default` or
`recommended` profiles, so it is a minor change; `strict` and `pedantic`
include it.
