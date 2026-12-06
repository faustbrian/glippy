# HTTP Response Status Not Checked Rule Admission, 2026-12-05

## Problem

An HTTP client call returns a response for every status the server sends,
including 4xx and 5xx errors. Decoding the body without looking at
`StatusCode` or `Status` treats an error page as success: JSON decodes into
zero values, or fails with a parse error that hides the server's real
answer. Our carrier and payment integrations are HTTP clients, so a carrier
error can turn into a silent empty result. This is the first candidate of
DEVELOP-6628 under DEVELOP-6600.

## Existing Coverage

`http-response-before-error`, `http-response-body-not-closed` and
`http-response-body-used-after-close` cover the error check and closing.
None looks at the status code.

## Contract

The rule `http-response-status-not-checked` tracks a response from a
`net/http` function or method, such as `http.Client.Do` or `http.Get`, or
from a method named `Do` or `RoundTrip` of an interface, such as an injected
doer, followed directly by a returning `err != nil` guard. It reports
`json.NewDecoder`, `xml.NewDecoder`, `io.ReadAll`, `ioutil.ReadAll`,
`bytes.Buffer.ReadFrom`, and `io.Copy` or `io.CopyBuffer` to anything but
`io.Discard`, applied to the response's `Body`, when the function never reads
`StatusCode` or `Status` and never lets the response escape, before or after
the read, outside defer and go statements.

## Decisions

- The premise is a body read in a function where the status is never read.
  Reading the body first and checking the status afterwards is correct, for
  example to include the error body in the returned error, so any status
  read in the function counts as a check, and so does one in the same
  expression as the read.
- Escapes. Returning the response, passing it to a function or storing it
  counts as a check, because another function may check it; this keeps
  pass-through `RoundTripper`s that read and re-wrap the body quiet. A decode
  helper that receives only the `Body` is not a check.
- Tracked calls. Only `net/http` callees and interface methods named `Do` or
  `RoundTrip` are tracked. Methods of concrete wrapper types, such as a
  `go-http-client` client that turns error statuses into errors before it
  returns, are not, because the wrapper may already check the status.
- Reads in defer and go statements are not reported. Draining is not a read:
  a copy into `io.Discard` or `ioutil.Discard`, and an `io.ReadAll` used as
  an expression statement or with every result assigned to blank. An
  `io.Copy` into a real destination, such as a file, stays reported even when
  its results are discarded.
- An acquisition is found only as a statement in a block followed by its
  guard, so acquisitions in `switch` case, `select` comm clause and other
  non-block statement lists are not tracked.
- Test files are excluded; tests decode responses from servers they control.

## Sources

- `net/http` documentation for `Client.Do`: a non-2xx response is not an
  error.
- `encoding/json` documentation: decoding an error document into a struct
  succeeds with zero values for missing fields.

## Fixture

`internal/rulecatalog/http_client_response_test.go`.

Positives: a JSON decoder on a `Client.Do` response, an XML decoder after
only a header check on a response from a doer interface,
`bytes.Buffer.ReadFrom`, `io.Copy` into a file and `io.ReadAll` on the same
response, `io.ReadAll` on an `http.Get` response, `io.ReadAll` after a
decode helper that receives only the body, and `io.Copy` into a file with
blank results.

Near misses: a decoder after a `StatusCode` check, `io.ReadAll` after a switch
on `Status`, a read after the response was passed to a checking helper, a
read followed by a `StatusCode` check, a decode in the same condition as a
status check, a pass-through `RoundTripper` that reads the body and returns
the response, a concrete wrapper type's `Do`, drains into `io.Discard`,
with blank results and with a checked error, into `ioutil.Discard`, and an
`io.ReadAll` with blank results, a response stored in a field, a
status read inside a closure, an unguarded acquisition, a read in a deferred call, and reads in a `_test.go`
file.

## False-Positive Boundary

A report is wrong when the status is checked somewhere the rule does not
follow, such as an interface's implementation that turns error statuses into
errors before the response is returned. Calls on concrete wrapper types are
not tracked for that reason, but a wrapper used through an interface named
`Do` still is; this is why it is a suspicious rule, not a correctness one.

## Frequency, Cost, And Dogfood

A read-only run over all 12 modules in the application monorepo and all 256
golib modules, at any depth, found no reports: our clients check the status,
usually directly after the error check. The rule is preventive.

Eight modules reported load errors in that checkout because of in-progress
cross-module changes. In `go-identity/oauth`, `go-identity/http/scim`,
`go-identity/http/session`, `go-identity/risk/postgres` and `go-passkey` only
the test package failed, so production code was analyzed.
`go-identity/reference` loads with `GOWORK=off` and reports nothing.
`go-identity/apikey/postgres` and
`go-library-tools/release/compatibility-consumer` did not load; neither makes
outbound HTTP calls outside tests.

## Preset

The rule joins `suspicious`, which the `strict` and `pedantic` profiles
enable.

## Tier, Generated Files, Versions, And Suppressions

The rule runs on the control-flow tier. It skips generated files and packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change.
