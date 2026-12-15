# Loopback Listen Address Rule Admission, 2026-12-06

## Problem

A server that listens on `localhost`, `127.0.0.1` or `::1` accepts
connections only from inside its own network namespace. In a container that
is the container itself, so the published port, the Kubernetes service and
every other pod see a closed port, while the program works on a developer
machine. This is the loopback-listener candidate of DEVELOP-6627 under
DEVELOP-6600.

## Existing Coverage

`invalid-listen-address` checks that a constant listen address is valid; it
does not judge the host. Nothing reports a loopback listener.

## Contract

The rule `loopback-listen-address` reports a constant address, including a
named constant, whose host is `localhost` in any case, an address in
`127.0.0.0/8`, or `::1`, and whose port is not `0`, when it is:

- the address argument of `net.Listen` or `net.ListenPacket`;
- the address argument of `http.ListenAndServe` or `http.ListenAndServeTLS`;
- the `Addr` of an `http.Server` composite literal; or
- assigned to the `Addr` field of an `http.Server` or `*http.Server`;

in a file of a `main` package.

## Decisions

- Only main packages are checked. A library that listens on loopback, such
  as go-service's default management address, is configured by the program
  that uses it.
- An empty port or port `0`, including `00`, asks the kernel for an
  ephemeral port, which test servers, probes and local helpers use, so it
  is not reported.
- Addresses from configuration, environment variables or struct tag
  defaults are not followed; only constants are.
- Methods such as `net.ListenConfig.Listen` and dials such as `net.Dial` are
  not listeners the rule checks.
- No configuration switch is added for programs that bind loopback on
  purpose, such as an admin port behind a sidecar or a developer tool: the
  rule is opt-in, and a reasoned suppression documents the intent at the
  site.
- Test files are excluded.

## Sources

- `net` package documentation for `Listen`: the host part of the address
  selects the interfaces the listener accepts on.
- Docker and Kubernetes networking documentation: a container has its own
  loopback interface, and published ports and services reach the
  container's other interfaces.

## Fixture

`internal/rulecatalog/container_paths_test.go`.

Positives: `net.Listen` on `127.0.0.1:8080`; `net.ListenPacket` on
`127.0.0.2:53`; `http.ListenAndServe` with a named constant
`localhost:9090`; `http.ListenAndServeTLS` on `[::1]:8443`; an
`http.Server` literal with `Addr: "LOCALHOST:8081"`; and `Addr` assigned on
an `*http.Server` and an `http.Server` value.

Near misses: `:8080`, `0.0.0.0:8080`, `127.0.0.1:0`, `127.0.0.1:`,
`[::1]:00`, a variable address,
`localhost` without a port, a remote host, an environment variable,
`net.ListenConfig.Listen`, `net.Dial`, `http.Server` literals without
`Addr`, a string slice, a different struct's `Addr` in a literal and by
assignment, a two-value definition, a library package, and a loopback
listener in a `_test.go` file.

## Fix

No fix is offered. The usual change is to take the address from
configuration; when loopback is intended, a suppression with a reason
records that.

## False-Positive Boundary

A report is a program that binds loopback on purpose: a pprof or admin
listener, a debug port reached through a sidecar, a local proxy, or a
developer tool. Those are why the rule is opt-in, and a reasoned suppression
documents the intent at the site.

## Frequency, Cost, And Dogfood

A read-only run over the 10 application modules in the monorepo and all 253
golib modules found no reports. Our services take their listen addresses from
configuration; the loopback defaults in go-service and in an application's
configuration are not constants passed to a listener in a main package, and
go-service's examples and benchmarks pass loopback addresses through helpers.

Eight golib modules reported load errors in that checkout because of
in-progress cross-module changes. In `go-identity/oauth`,
`go-identity/http/scim`, `go-identity/http/session`,
`go-identity/risk/postgres` and `go-passkey` only the test package failed,
so production code was analyzed. `go-identity/reference` failed through
`go-identity/apikey/postgres`, which, like
`go-library-tools/release/compatibility-consumer`, does not load; none of
them is a main package that listens on a constant address.

The rule looks at each call, composite literal and assignment once.

## Preset

The rule joins `restriction`, since some programs bind loopback on purpose.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
