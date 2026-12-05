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

- an `http.Server` composite literal that does not bound header reads: a
  non-zero constant `ReadHeaderTimeout` decides by its sign alone, so a
  negative one is reported even next to a positive `ReadTimeout`; otherwise
  a missing field or a constant zero or negative value of both
  `ReadHeaderTimeout` and `ReadTimeout` is reported. A literal stored in a
  variable or field path, such as `s.srv` or an embedded `http.Server`, is
  not reported when the same function later assigns `ReadHeaderTimeout` or
  `ReadTimeout` through that path;
- a zero `http.Server` declared with `var` or allocated with `new` whose read
  timeouts the same function never assigns, never replaces with a whole
  non-zero server value, and never takes the address of or passes as a
  pointer to a call;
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
`new` server configured only with an `IdleTimeout`, a literal stored in a
field path with a negative constant `ReadHeaderTimeout` and a positive
`ReadTimeout`, and the four package serving functions.

Near misses: literals with `ReadHeaderTimeout`, with `ReadTimeout`, and with a
configured non-constant value; a literal stored in `s.srv` and one in an
embedded `http.Server` whose timeouts are assigned through that path; a
zero server replaced on both branches of an if/else and one replaced through
`*srv`; a zero server whose address is passed to a configuring call, a
`new` server passed to one, and a literal passed to one by address; a literal whose `ReadHeaderTimeout` is assigned
afterwards; `var` and `new` servers whose read timeouts are assigned; a nil
`*http.Server` declaration; method calls `Server.Serve` and
`Server.ListenAndServe`; and a package serving call in a `_test.go` file.

## Fix

No fix is offered. The right timeout depends on the server's clients and
handlers, so a value has to be chosen, usually from configuration.

## False-Positive Boundary

A report is wrong only when a server's read timeout is set in a way the rule
does not follow, such as in another function or on a copy. Within its
contract every report is a server that can wait forever on a client's
headers. Servers on loopback addresses and `net/http/pprof` listeners are
reported deliberately, as gosec G114 does: a local client can hold them open
just the same, and the timeout costs nothing.

## Frequency, Cost, And Dogfood

A read-only run over all 12 modules in the application monorepo and all 256
golib modules, at any depth, found no reports: every production server sets
`ReadHeaderTimeout`, most from configuration, and none uses the package
serving functions. The rule is preventive.

Eight modules reported load errors in that checkout because of in-progress
cross-module changes. In `go-identity/oauth`, `go-identity/http/scim`,
`go-identity/http/session`, `go-identity/risk/postgres` and `go-passkey` only
the test package failed, so production code was analyzed.
`go-identity/reference` loads with `GOWORK=off` and reports nothing. `go-identity/apikey/postgres` and
`go-library-tools/release/compatibility-consumer` do not load; neither
builds an HTTP server or an errgroup.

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
