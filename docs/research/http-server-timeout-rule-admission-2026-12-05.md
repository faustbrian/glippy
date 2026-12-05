# HTTP Server Timeout Rule Admission, 2026-12-05

## Problem

An `http.Server` whose `ReadHeaderTimeout` and `ReadTimeout` are both zero
waits forever for a client to finish sending its headers. A slow or hostile
client can hold connections open that way, a slowloris attack, until the
server runs out of file descriptors or memory. `http.ListenAndServe`,
`http.ListenAndServeTLS`, `http.Serve` and `http.ServeTLS` build such a
server and cannot set a timeout. This is the server-timeout candidate of
DEVELOP-6601 under DEVELOP-6600.

## Existing Coverage

`http/client-timeout` covers `http.Client` only, and its documentation leaves
server timeouts to gosec. gosec reports a server literal without
`ReadHeaderTimeout` as G112 and the package serving functions as G114. No
glippy rule covers either.

## Contract

The rule `http-server-timeout` reports, outside test files:

- an `http.Server` composite literal that does not set `ReadHeaderTimeout` or
  `ReadTimeout`, or sets them only to a constant zero or negative value,
  unless the literal is assigned to a variable whose `ReadHeaderTimeout` or
  `ReadTimeout` the same function assigns later;
- a zero `http.Server` declared with `var` or allocated with `new` whose
  `ReadHeaderTimeout` and `ReadTimeout` the same function never assigns;
- a call to the package functions `http.ListenAndServe`,
  `http.ListenAndServeTLS`, `http.Serve` and `http.ServeTLS`.

## Decisions

- `ReadTimeout` is accepted in place of `ReadHeaderTimeout`, because net/http
  uses `ReadTimeout` for headers when `ReadHeaderTimeout` is zero, as gosec
  G112 also accepts.
- `WriteTimeout` and `IdleTimeout` are not required. A missing `IdleTimeout`
  falls back to `ReadTimeout`, and a streaming or long-polling handler may
  legitimately need no `WriteTimeout`. Requiring them would report correct
  servers.
- A non-constant timeout value is accepted. Our servers take their timeouts
  from configuration, and a configuration that sets zero is a configuration
  defect the rule cannot see.
- Test files are excluded; `httptest` servers and test fixtures do not face
  untrusted clients.

## Sources

- `net/http` documentation for `Server.ReadHeaderTimeout`, `ReadTimeout` and
  `IdleTimeout`, and for `ListenAndServe`.
- gosec G112, potential slowloris attack, and G114, use of net/http serve
  functions without timeouts.

## Fixture

`internal/rulecatalog/server_limits_test.go`.

Positives: a package-level `http.Server` value literal, a pointer literal with
only `Addr` and `Handler`, a literal with a constant zero `ReadHeaderTimeout`
and only a `WriteTimeout`, a `var` server configured only with a handler, a
`new` server configured only with an `IdleTimeout`, and the four package
serving functions.

Near misses: literals with `ReadHeaderTimeout`, with `ReadTimeout`, and with a
configured non-constant value; a literal whose `ReadHeaderTimeout` is assigned
afterwards; `var` and `new` servers whose read timeouts are assigned; a nil
`*http.Server` declaration; method calls `Server.Serve` and
`Server.ListenAndServe`; and a package serving call in a `_test.go` file.

## False-Positive Boundary

A report is wrong only when a server's read timeout is set in a way the rule
does not follow, such as in another function or on a copy. Within its
contract every report is a server that can wait forever on a client's
headers.

## Frequency, Cost, And Dogfood

A read-only run over the 12 modules in the application monorepo and the 139
golib modules found no reports: every production server sets
`ReadHeaderTimeout`, most from configuration, and none uses the package
serving functions. The rule is preventive. Three golib modules did not load
in that checkout because of in-progress cross-module changes:
`go-identity/oauth`, `go-identity/reference` and `go-passkey`.

## Preset

The rule joins `suspicious`, which the `strict` and `pedantic` profiles
enable. A server without read timeouts is almost always a mistake, but a
server on a trusted local socket can be deliberate.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits files, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change.
