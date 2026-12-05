# Unbounded Body Read Rule Admission, 2026-12-05

## Problem

`io.ReadAll`, a JSON or XML decoder, or `io.Copy` keeps reading an HTTP body
until it ends. A client that sends a body of gigabytes, or a server that
returns one, makes the process allocate or write all of it, and a few such
requests exhaust memory. This is the first candidate of DEVELOP-6601 under
DEVELOP-6600, the scaling and long-term stability rule gaps.

## Existing Coverage

`http-response-body-not-closed`, `http-response-body-used-after-close` and
`http-response-before-error` follow response bodies but not their size.
`http/client-timeout` bounds time, not bytes. No rule checks that a body is
limited before it is read.

## Contract

The rule `unbounded-body-read` reports `io.ReadAll`, `ioutil.ReadAll`,
`json.NewDecoder`, `xml.NewDecoder`, `bytes.Buffer.ReadFrom`, and `io.Copy` or
`io.CopyBuffer` to any destination except `io.Discard`, when the reader is the
`Body` field of an `*http.Request` or `*http.Response` variable and the
function has not assigned that variable's `Body` field before the read.

## Decisions

- Wrapping is followed only inside the same function. The idiom
  `request.Body = http.MaxBytesReader(writer, request.Body, limit)` before the
  read is accepted, and so is any other assignment to the same `Body` field
  earlier in the function, because the rule cannot tell a limiting wrapper
  from an unrelated one without deeper value flow. A read wrapped inline, as
  in `io.ReadAll(io.LimitReader(response.Body, limit))`, is not a read of the
  `Body` field and is accepted.
- Middleware, callers and helpers are not followed. A limit applied there is
  invisible, so the rule joins the opt-in `restriction` preset, where a
  project that limits bodies in each handler can enable it, rather than a
  default preset.
- Draining with `io.Copy(io.Discard, body)` before closing is a normal way to
  let the transport reuse a connection; it does not hold the body in memory
  and is not reported.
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
file, a read inside a goroutine's function literal, and a read before a later
`MaxBytesReader` assignment.

Near misses: a body limited with `MaxBytesReader` first, a read through
`io.LimitReader`, a drain into `io.Discard`, a `Body` field of a non-HTTP
type, a string reader, a body reassigned to a limited reader first, and reads
in a `_test.go` file.

## False-Positive Boundary

A report is wrong when a limit applied outside the function already bounds
the body, as in the document service, whose handler wraps the request in its
caller. The rule cannot see that limit, which is why it is opt-in. Within its
contract it reports only unlimited reads of a body field.

## Frequency, Cost, And Dogfood

A read-only run over the 12 modules in the application monorepo and the 139
golib modules, with test files excluded, found three reports:

| Location | Class |
| --- | --- |
| `mono/apps/document/internal/adapter/httpapi/render.go:69` | false positive: the handler's caller applies `MaxBytesReader` |
| `mono/apps/document/internal/adapter/httpapi/unavailable_render.go:28` | false positive: same caller limit |
| `golib/go-jsonrpc/interoperability/runner.go:242` | intended: an interoperability runner reading a local test server |

With test files included, the same corpus had 271 reports, all but those
three in tests. Three golib modules did not load in that checkout because of
in-progress cross-module changes: `go-identity/oauth`,
`go-identity/reference` and `go-passkey`. Each read costs one callee lookup
and a scan of the function's assignments.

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
