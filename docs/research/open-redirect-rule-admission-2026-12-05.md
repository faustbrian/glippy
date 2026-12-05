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

The URL counts as checked only through a check that sits in a condition,
or whose result a condition reads, as in `path-traversal`:

- `strings.EqualFold` of a variable it is built from against a constant;
- `strings.HasPrefix` of such a variable against a constant absolute
  same-origin URL, such as `"https://example.com/"`;
- `strings.HasPrefix` against `"/"` only when the function also tests the
  same variable against `"//"` and `"/\"`, because both of those pass a
  plain `"/"` check and redirect off-site; and
- a read of the `Host`, `Hostname`, `IsAbs`, `Scheme`, or `Opaque` of a
  `*url.URL` parsed from it, inside such a condition. A checked `*url.URL`
  also checks the variables it was parsed from.

`strings.HasSuffix` is not a check. The tracker's chain enders and checks
come from this rule's own policy. The finding is on the URL argument.

## Near Misses

Each has a fixture: constant targets; a `next` value checked against `/`,
`//`, and `/\`; a parsed URL whose host is checked against an allow list in
a condition; a parsed URL rejected when absolute; a target checked with
`strings.HasPrefix` against `"https://example.com/"`; an exact
`strings.EqualFold` match; and test files. Positives added by the review: a
target checked only with `strings.HasPrefix(back, "/")`, and a parsed URL
whose `Host` is read outside any condition.

## False-Positive Boundary

Whether a condition rejects every external URL is not verified, so a check
of the right shape with the wrong logic is accepted. Because taint follows
the last assignment in source order, a fallback assigned inside an `if`,
such as `next = "/"` after a failed check, hides the taint on the path where
the check passed; that shape is missed. A redirect target taken from stored
state, such as a session or a database row, is not followed.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported nothing. The redirects
found by a text search use constants (`go-queue-control-plane`,
`go-service`), stored state (`go-service` maintenance), or URLs that
`go-identity` and `go-router` build in other functions, which the rule does
not follow. A run with the reviewed checks also reports nothing, so the
rule is preventive. Eight golib modules did not load because their local
dependencies are out of step and were not checked: `go-identity/apikey/postgres`,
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
