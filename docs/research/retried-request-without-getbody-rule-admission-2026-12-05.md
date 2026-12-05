# Retried Request Without GetBody Rule Admission, 2026-12-05

## Defect

Sending an `*http.Request` reads its `Body` to the end and closes it. When
the same request value is sent again, as in a retry loop, the body is empty
unless `GetBody` can produce a fresh copy. `http.NewRequest` sets `GetBody`
only for `*bytes.Buffer`, `*bytes.Reader`, and `*strings.Reader` bodies (net
/http documentation of `NewRequestWithContext`). With any other reader, the
retry sends an empty or truncated body, which a server may accept as a
valid empty write. Part of DEVELOP-6617.

## Existing Coverage

`http/client-timeout` and `http/no-default-client` cover client setup, and
`http-response-body-not-closed` covers responses. None covers request
bodies.

## Contract

The rule reports `(*http.Client).Do`, and `RoundTrip` on `http.RoundTripper`
or `*http.Transport`, called inside a `for` or `range` loop with a local
request variable that:

- is assigned before the outermost enclosing loop and not inside it;
- was created in the same function by `http.NewRequest` or
  `http.NewRequestWithContext`; and
- has a body argument that is not `nil`, `http.NoBody`, or one of the three
  replayable types; and
- never has its `GetBody` or `Body` assigned in the function.

The finding is on the send call.

## Near Misses

Each has a fixture: bytes and strings reader bodies; `nil` and
`http.NoBody`; a request whose `GetBody` is set; a request rebuilt inside the
loop; a request with a one-shot body sent once outside any loop; and test
files.

## False-Positive Boundary

A loop that always returns after the first send is reported, because the
rule does not prove the loop repeats. A request built by a helper function
or passed as a parameter is not followed.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported nothing. The rule is
preventive.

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
