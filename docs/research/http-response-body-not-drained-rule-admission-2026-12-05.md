# HTTP Response Body Not Drained Rule Admission, 2026-12-05

## Problem

The HTTP transport reuses a connection only when the previous response body
was read to the end before it was closed. Closing a body that was never read,
typically on an early return after a bad status, makes the transport discard
the connection, so under load every such request opens a new TCP and TLS
connection. This is the second candidate of DEVELOP-6628 under DEVELOP-6600.

## Existing Coverage

`http-response-body-not-closed` reports bodies that are never closed and
`http-response-body-used-after-close` reads after closing. Neither looks at
whether a closed body was read.

## Contract

The rule `http-response-body-not-drained` tracks a response as
`http-response-status-not-checked` does and reports, on a control-flow path
where the body has not been read, drained, or passed to another function:

- an explicit `response.Body.Close()`;
- a return statement that runs a `defer response.Body.Close()` registered
  earlier on the path.

## Decisions

- Any use of the body other than `Close` or a nil comparison, including a
  decoder that may stop before the end, counts as reading it. A JSON
  decoder usually reads a small body to its end through its buffer, and
  proving otherwise needs runtime knowledge, so the rule reports only bodies
  never touched before they are closed.
- A deferred call that receives the body, such as a deferred drain helper,
  counts as reading it whatever the order of the deferred calls.
- Passing the response to another function counts as reading the body.
- The flow joins paths, so a deferred `Close` registered on one path and an
  unread body on another can meet at a shared return; the fixture keeps to
  one acquisition per function, and the corpus shows no such case.
- Test files are excluded.

## Sources

- `net/http` documentation for `Response.Body`: if the body is not read to
  completion and closed, the client's transport may not reuse the persistent
  connection.

## Fixture

`internal/rulecatalog/http_client_response_test.go`.

Positives: a return after a bad status with a deferred `Close`, an explicit
`Close` on a `204 No Content` branch, and a `HEAD` request that returns its
status with a deferred `Close`.

Near misses: a body drained through `io.LimitReader` before the error return,
a deferred drain helper, a response passed to a helper, a read followed by an
explicit `Close`, a nil body check before the deferred `Close`, and closes in
a `_test.go` file.

## False-Positive Boundary

Every report is a body closed unread, which costs the connection. It is not a
defect when the path is a rare error path, when the body may be too large to
drain, or when the response is a `HEAD` response or `204`, whose body is
empty and closes without losing the connection. That is why the rule is
opt-in.

## Frequency, Cost, And Dogfood

A read-only run over the 12 modules in the application monorepo and the 139
golib modules found 15 reports, each a body closed unread on a deliberate
path:

| Location | Class |
| --- | --- |
| `golib/go-authentication/oidc/remote.go:969`, `:980` | intended: rejects oversized headers or a bad media type without reading an untrusted body |
| `golib/go-http-client/compression.go:158` | intended: rejects an unsupported content encoding without reading the body |
| `golib/go-identity/oauth/proxy_oidc_exchange_provider.go:153`, `:156` | intended: a `200` returned without reading its body, and an unexpected status rejected unread |
| `golib/go-identity/oauth/revoke_refresh.go:149`, `:152` | intended: the same `200` and unexpected-status paths |
| `golib/go-library-tools/internal/services/opensearch.go:134` | intended: a readiness probe that checks only the status |
| `golib/go-oauth-server/sector.go:240` | intended: header and status rejections before reading an untrusted body |
| `golib/go-sso/domain-verification/https.go:179`, `:182`, `:185`, `:189` | intended: TLS and status rejections before reading an untrusted body |
| `golib/go-sso/saml/idp_metadata_fetch.go:116` | intended: status and header rejections before reading an untrusted body |
| `mono/apps/track/internal/track/carriers/postnord/polling_client.go:121` | intended: a `502` from the poller is treated as an empty batch |

Each costs a connection only on its rejection or error path. Three golib
modules reported load errors in that checkout because of in-progress
cross-module changes: `go-identity/oauth`, `go-identity/reference` and
`go-passkey`.

## Preset

The rule joins `restriction`. Closing an unread body is correct, only slower,
and the corpus shows the pattern used deliberately on rejection paths, so a
project opts in where connection reuse matters on those paths.

## Tier, Generated Files, Versions, And Suppressions

The rule runs on the control-flow tier. It skips generated files and packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
