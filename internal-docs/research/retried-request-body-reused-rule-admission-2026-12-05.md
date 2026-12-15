# Retried Request Body Reused Rule Admission, 2026-12-05

## Defect

Sending an `*http.Request` reads its `Body` to the end and closes it. When
the same request value is sent again, as in a retry loop, the second send
reads the drained body: the server receives an empty or truncated body, or
the send fails. This holds for every body type. `http.NewRequest` sets
`GetBody` for `*bytes.Buffer`, `*bytes.Reader`, and `*strings.Reader`
bodies, but `Client.Do` calls `GetBody` only to replay the body on a
redirect, never for a new `Do`, so a bytes reader body is drained on the
second `Do` too. A retry must rebuild the request or reset its body with
`request.Body, err = request.GetBody()`. Part of DEVELOP-6617.

The rule was first drafted as `retried-request-without-getbody`, with
replayable bodies and a `GetBody` assignment as exemptions. Review showed
that exemption model was wrong, and the rule was renamed before it shipped.

## Existing Coverage

`http/client-timeout` and `http/no-default-client` cover client setup, and
`http-response-body-not-closed` covers responses. None covers request
bodies.

## Contract

The rule reports `(*http.Client).Do`, and `RoundTrip` on `http.RoundTripper`
or `*http.Transport`, called inside a `for` or `range` loop with a local
request variable, or a `WithContext` or `Clone` of one passed inline, whose
last assignment before the send is `http.NewRequest` or
`http.NewRequestWithContext` with a body other than `nil` or
`http.NoBody`, possibly through `WithContext` or `Clone` assignments, which
copy the request and share its body rather than rebuilding it.

Each enclosing loop is checked from the innermost outwards, and the send is
reported when one of them does not reset the body. A loop resets the body
when, anywhere inside it, before or after the send, the sent request, or a
request it is derived from inside that loop, is created or rebuilt, or gets
a new `Body`, from a body built inside the loop: a `GetBody` call, `nil`,
`http.NoBody`, or a call such as `bytes.NewReader(payload)` none of whose
arguments is a reader from outside the loop. A `Body` reset on a request
that the sent request was derived from before the loop does not count,
because the derived copy keeps the drained body. A reader without a
`Close` method that the loop rewinds with `Seek` also counts as reset,
since the transport wraps it without closing it; a file rewound the same
way is still reported, because the first send closes it.

The finding is on the send call.

## Near Misses

Each has a fixture: a request rebuilt inside the loop, including one
rebuilt in an inner retry loop per item; a body reset with `GetBody` before
each send, and one after the send that runs before the next attempt; a
fresh reader wrapped and assigned to `Body` in the loop and sent through
`WithContext`; a base request reset with `GetBody` and derived again inside
the loop; `nil` and `http.NoBody` bodies, including rebuilds with them; a
request copied from a parameter; a request with a body sent once outside
any loop; and test files. Positives include bytes and strings reader
bodies, a request derived with `WithContext` before the loop, a request
whose last assignment before the loop has a body although an earlier one
did not, a per-attempt `WithContext` or `Clone` of a request created before
the loop, a retry loop nested in a loop over items that creates the request
outside the retry loop, a request rebuilt in the loop around a reader
created outside it, a `Body` reset to a reader from outside the loop, a
`Body` reset on the base of a copy derived before the loop, and a request
reassigned to another request after the send.

## False-Positive Boundary

A loop that always returns after the first send is reported, because the
rule does not prove the loop repeats. A request built by a helper function
or passed as a parameter is not followed.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported nothing with the first
version of the rule. With the reviewed contract, which also reports bytes and strings reader
bodies, the rule still reports nothing; it is preventive.

Eight golib modules did not load because their local dependencies are out
of step and were not checked: `go-identity/apikey/postgres`,
`go-identity/http/scim`, `go-identity/http/session`, `go-identity/oauth`,
`go-identity/reference`, `go-identity/risk/postgres`,
`go-library-tools/release/compatibility-consumer`, and `go-passkey`.

## Preset

`suspicious`, with the correctness and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the client methods and body types. It visits
function declarations, skips test files, generated files, and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Whether to buffer the body or rebuild the request depends on its size.

## Compatibility

New rule in the `suspicious` preset. It does not change the `default` or
`recommended` profiles, so it is a minor change; `strict` and `pedantic`
include it.
