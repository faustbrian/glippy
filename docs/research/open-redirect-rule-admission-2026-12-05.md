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

Two things are not request input here. The request's `Host` and `URL.Host`
are supplied by the victim's own browser, which sends the host it is
already on, so an HTTPS upgrade such as
`"https://"+r.Host+r.URL.RequestURI()` is not reported, and neither is any
concatenation that starts with a constant `http://` or `https://` followed
by that host, whatever comes after it.

String prefix checks do not count. `strings.HasPrefix(next, "/")` together
with tests for `//` and `/\` was accepted by the first version, but
`/\t/evil.com`, with a tab after the first slash, passes all three:
`url.Parse` rejects the tab, so `http.Redirect` sends the raw value, and
browsers drop the tab and read `//evil.com`. `/a/../\evil.com` passes them too, and `http.Redirect` cleans
it into `/\evil.com` after the check. A prefix against an absolute
same-origin URL is dropped for the same reason. The only checks that count,
each in a condition or in a variable a condition reads:

- an exact allow list: a variable the target is built from compared with
  `==` or `!=` against a constant, or with `strings.EqualFold` against a
  constant, which is an exact match up to case; the key of a map index read
  in a condition; or the tag of a switch whose case lists are all
  constants; and
- a `*url.URL` whose `Host` or `Hostname` is read in a condition, when the
  redirect target is that URL's `String()` or `RequestURI()`. Both escape a
  backslash, so `/\evil.com` cannot slip through. The raw string the URL
  was parsed from, and fields such as `Path`, stay reported after such a
  check. `IsAbs`, `Scheme`, and `Opaque` do not count without a `Host`
  check, because `url.Parse("//evil.com")` has an empty scheme and the host
  `evil.com`.

The finding is on the URL argument.

## Near Misses

Each has a fixture: constant targets; a target compared with `==` against
constants on either side; a map allow list; a switch with constant cases; a
parsed URL whose `Host` and `Scheme` are checked, redirected with
`String()`; one whose `Hostname` is compared with a constant, redirected
with `RequestURI()`; an exact `strings.EqualFold` match; HTTPS upgrades
built on `r.Host` and `r.URL.Host`, directly and through a variable; and
test files.

Positives: a request value; the `Referer` header; a parsed URL with no
host check; `PathValue`; a target checked only with
`strings.HasPrefix(back, "/")`; a parsed URL whose `Host` is read outside
any condition; `r.URL.Path`, since a request for `/%5Cevil.com` has the path
`/\evil.com`; `"/orders/"+id`, since an id of `../\evil.com` is cleaned
into `/\evil.com`; the `/`, `//`, `/\` prefix trio; a raw string redirected
after its parsed host was checked; a parsed URL checked only with `IsAbs`;
a same-origin `https://example.com/` prefix check; a host-checked URL
redirected through its `Path`; a switch with a non-constant case; and
`https://` followed by request input other than the host.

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
