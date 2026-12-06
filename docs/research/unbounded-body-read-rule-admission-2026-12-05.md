# Unbounded Body Read Rule Admission, 2026-12-05

## Problem

`io.ReadAll`, a JSON or XML decoder, or `io.Copy` keeps reading an HTTP body
until it ends. A client that sends a body of gigabytes, or a server that
returns one, makes the process allocate or write all of it, and a few such
requests exhaust memory or disk. This is the first candidate of DEVELOP-6601 under
DEVELOP-6600, the scaling and long-term stability rule gaps.

## Existing Coverage

`http-response-body-not-closed`, `http-response-body-used-after-close` and
`http-response-before-error` follow response bodies but not their size.
`http/client-timeout` bounds time, not bytes. No rule checks that a body is
limited before it is read.

## Contract

The rule `unbounded-body-read` reports `io.ReadAll`, `ioutil.ReadAll`,
`json.NewDecoder`, `xml.NewDecoder`, `bytes.Buffer.ReadFrom`, and `io.Copy` or
`io.CopyBuffer` to any destination except `io.Discard` and an
`http.ResponseWriter`, when the reader is the `Body` field of an
`*http.Request` or `*http.Response` and no assignment to that same `Body`
field comes before the read. The field is identified by its root variable and
field path, so `request.Body`, `c.Request.Body` and `s.resp.Body` are each
their own key, and a `Body` promoted from an embedded `*http.Request` gets the
same key as its explicit spelling. Readers are looked through `bufio.NewReader`,
`bufio.NewReaderSize`, `io.NopCloser` and `io.TeeReader`; `io.LimitReader`,
`http.MaxBytesReader` and an `&io.LimitedReader{...}` literal are limits.

## Decisions

- Wrapping is followed inside the function, and into function literals: an
  assignment in an enclosing function counts when it comes before the
  literal, so a closure created before the limit is still reported. The
  idiom `request.Body = http.MaxBytesReader(writer, request.Body, limit)` is
  accepted, and so is any other assignment to the same field path, because
  the rule cannot tell a limiting wrapper from an unrelated one without
  deeper value flow.
- Middleware, callers and helpers are not followed. A limit applied there is
  invisible, so the rule joins the opt-in `restriction` preset, where a
  project that limits bodies in each handler can enable it, rather than a
  default preset.
- Draining with `io.Copy(io.Discard, body)` and streaming with
  `io.Copy(writer, body)` into an `http.ResponseWriter` hold nothing in
  memory and are not reported.
- Test files are excluded. Tests read bodies from servers and fixtures they
  control, and the corpus run below shows they would dominate the reports.

## Sources

- `net/http` documentation for `MaxBytesReader`, which also tells the server
  to close the connection after the limit.
- `io` documentation for `LimitReader`.
- gosec G110 for the decompression form, which DEVELOP-6601 admits
  separately as `decompression-without-limit`.

## Fixture

`internal/rulecatalog/unbounded_read_test.go`.

Positives: a JSON decoder on a handler's request body, `io.ReadAll` of a client
response, `ioutil.ReadAll` of a parenthesized request body, an XML decoder and
`bytes.Buffer.ReadFrom` on a response body, `io.Copy` of a request body into a
file, a read inside a goroutine's function literal, a read before a later
`MaxBytesReader` assignment, reads of `c.Request.Body` and `s.resp.Body`
directly and through `bufio`, `NopCloser` and `TeeReader`, a read of one field
path after another was limited, and a closure created before the limit.

Near misses: a body limited with `MaxBytesReader` first, a field path limited
first, a promoted `Body` limited through either spelling, a closure created after its enclosing function's limit, a read through
`io.LimitReader` and an `&io.LimitedReader` literal, a drain into
`io.Discard`, a copy into an `http.ResponseWriter`, a `Body` field of a
non-HTTP type, a string reader, a body reassigned to a limited reader first,
and reads in a `_test.go` file.

## False-Positive Boundary

A report is wrong when a limit applied outside the function already bounds the
body, as in one application's service, whose handler wraps the request in its
caller. The rule cannot see that limit, which is why it is opt-in. Within its
contract it reports only unlimited reads of a body field.

## Frequency, Cost, And Dogfood

A read-only run over all 12 modules in the application monorepo and all 256
golib modules, at any depth, with test files excluded, found three reports:

| Location | Class |
| --- | --- |
| `internal/adapter/httpapi/render.go:69` in application A | false positive: the handler's caller applies `MaxBytesReader` |
| `internal/adapter/httpapi/unavailable_render.go:28` in application A | false positive: same caller limit |
| `golib/go-jsonrpc/interoperability/runner.go:242` | intended: reads the result of an in-process `httptest.ResponseRecorder` |

An earlier run that included test files found hundreds of reports, nearly
all in tests, which is why tests are excluded.

Eight modules reported load errors in that checkout because of in-progress
cross-module changes. In `go-identity/oauth`, `go-identity/http/scim`,
`go-identity/http/session`, `go-identity/risk/postgres` and `go-passkey` only
the test package failed, so production code was analyzed.
`go-identity/apikey/postgres`, `go-identity/reference` and
`go-library-tools/release/compatibility-consumer` did not load; none of them
reads an HTTP body or decompresses.

Each read costs one callee lookup and a scan of the file's `Body`
assignments.

## Preset

The rule joins `restriction`. Its reports are real unlimited reads, but a
limit in middleware or a caller makes many of them safe, so a project opts in
when its handlers own their limits.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits files, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
