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

The rule `http-response-status-not-checked` tracks a response from any call
that returns an `*http.Response` and an `error`, such as `http.Client.Do` or
the `Do` method of a client interface, followed directly by a returning
`err != nil` guard. It reports `json.NewDecoder`, `xml.NewDecoder`,
`io.ReadAll`, `ioutil.ReadAll`, `bytes.Buffer.ReadFrom`, and `io.Copy` or
`io.CopyBuffer` to anything but `io.Discard`, applied to the response's
`Body` on a control-flow path where the function has not read `StatusCode`
or `Status` and has not passed the response to another function.

## Decisions

- Any read of `StatusCode` or `Status` counts as a check, whatever is done
  with it; the rule does not try to prove that error statuses are rejected.
- Helpers. Passing the response itself to a function counts as a check,
  because the helper may validate it, such as an `expectOK(response)`. A
  decode helper that receives only the `Body` is not treated as a read, so
  the rule needs no configured helper list and stays quiet about helpers it
  cannot see into.
- Responses from client interfaces are tracked, not only `http.Client`, since
  our carrier clients call `Do` through an injected doer.
- Reads in deferred calls, goroutines and nested function literals are not
  reported, and draining into `io.Discard` is not a read.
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
response, and `io.ReadAll` on an `http.Get` response.

Near misses: a decoder after a `StatusCode` check, `io.ReadAll` after a switch
on `Status`, a read after the response was passed to a checking helper, a
drain into `io.Discard`, an unguarded acquisition, a read in a deferred
call, and reads in a `_test.go` file.

## False-Positive Boundary

A report is wrong when the status is checked somewhere the rule does not
follow, such as a transport or client wrapper that turns error statuses into
errors before the response is returned. Our `go-http-client` can do that, so
a project whose clients always go through such a wrapper can leave the rule
off; this is why it is a suspicious rule, not a correctness one.

## Frequency, Cost, And Dogfood

A read-only run over the 12 modules in the application monorepo and the 139
golib modules found no reports: our clients check the status before reading,
usually directly after the error check. The rule is preventive. Three golib
modules reported load errors in that checkout because of in-progress
cross-module changes: `go-identity/oauth`, `go-identity/reference` and
`go-passkey`. The flow runs only in functions that acquire a response.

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
