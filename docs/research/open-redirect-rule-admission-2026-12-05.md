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
and its propagation are those of `path-traversal`, through the shared
tracker in `untrusted_input.go`: values read from the `*http.Request`
parameters of the function or of function literals inside it, followed
through assignments, concatenation, `fmt`, `strings`, `path`, and `net/url`
functions, and methods called on them, within one function declaration.

The URL counts as checked when a variable it is built from is passed to
`strings.HasPrefix`, `strings.HasSuffix`, or `strings.EqualFold`, or when
the `Host`, `Hostname`, `IsAbs`, `Scheme`, or `Opaque` of a `*url.URL` read
anywhere in the function; a checked `*url.URL` also checks the variables it
was parsed from. The finding is on the URL argument.

## Near Misses

Each has a fixture: constant targets; a `next` value checked to start with
one slash and not two; a parsed URL whose host is checked against an allow
list; a parsed URL rejected when absolute; the canonical-HTTPS redirect
that copies `r.URL` and sets its scheme; and test files.

## False-Positive Boundary

Whether a check rejects every external URL is not verified. In particular,
`strings.HasPrefix(next, "/")` alone still allows `//example.com`, and the
rule accepts it. A redirect target taken from a stored value, such as a
session or a database row, is not followed.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported nothing. The redirects
found by a text search use constants (`go-queue-control-plane`,
`go-service`), stored state (`go-service` maintenance), or URLs that
`go-identity` and `go-router` build in other functions, which the rule does
not follow. The rule is preventive.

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
