# Debug Endpoint Import Rule Admission, 2026-12-05

## Defect

Importing `net/http/pprof` registers `/debug/pprof/` handlers on
`http.DefaultServeMux` in its `init` function, and importing `expvar`
registers `/debug/vars` the same way. Any server that serves the default
mux, including one started with `http.ListenAndServe(addr, nil)`, then
exposes CPU and heap profiles, goroutine stacks, the command line, and
memory statistics to anyone who can reach it. gosec reports the pprof import
as G108. Part of DEVELOP-6617.

## Existing Coverage

`blank-import-in-library` reports blank imports outside package main, but
allows them in main, where this import does the damage.

## Two Rules

The import alone is not the vulnerability: a program that never serves the
default mux, or serves it only on localhost as the `net/http/pprof`
documentation shows, exposes nothing. So the import is the opt-in rule, and
the exposure is the default-reachable one.

- `debug-endpoint-import` (restriction) reports every import of
  `net/http/pprof` or `expvar` in a non-test file, blank or named, so a
  codebase can keep the debug handlers in one reviewed package. A dedicated
  debug mux is not exempt, because the registration on the default mux
  happens in `init` as soon as the package is imported.
- `debug-endpoint-exposed` (suspicious) reports, in a package that imports
  either package in any file, `http.ListenAndServe`, `ListenAndServeTLS`,
  `Serve`, and `ServeTLS` with a nil handler or `http.DefaultServeMux`, and
  an `http.Server` literal whose `Handler` is nil or `http.DefaultServeMux`,
  or omitted and not set later through the variable or field chain that
  holds the literal,
  when the address is not loopback. An address is loopback when its host is
  a constant `localhost` or loopback IP: a constant address, a
  concatenation whose leading constant operands spell the host and a colon,
  such as `"localhost:"+port` or `debugHost+":"+port`, `fmt.Sprintf` with a constant
  format such as `"127.0.0.1:%d"`, `net.JoinHostPort` with a constant host or a local assigned one once,
  or a local assigned exactly once from one of these. `:6060` listens on
  every interface and is reported, and so is a host read at run time.
  `Serve` and `ServeTLS` count as loopback only for a listener assigned
  exactly once from `net.Listen` with such an address. A server literal
  whose only serving calls are `Serve` or `ServeTLS` on such a listener is
  not reported, since its `Addr` is never used.

## Near Misses

`debug-endpoint-import`: test files and `runtime/pprof`.
`debug-endpoint-exposed`: the `net/http/pprof` documentation's
`http.ListenAndServe("localhost:6060", nil)`, `127.0.0.1` and `[::1]`
addresses, the configurable-port forms `"localhost:"+port`,
`fmt.Sprintf("127.0.0.1:%d", port)`, `net.JoinHostPort("localhost", port)`
and a local holding one of them, `Serve` on a listener from
`net.Listen("tcp", "127.0.0.1:0")`, a server with its own mux, a server
literal with its own handler, set in the literal or assigned right after
it, and a package that serves the default mux without importing a debug
package. Each has a fixture. Positives include an empty host built at run
time, `Serve` on a parameter listener, on one bound to `:6060`, and on one
assigned twice, an address from a package variable, a field, a call, or a
local whose address is taken, and a server literal that is never assigned.

## False-Positive Boundary

`debug-endpoint-exposed` cannot see a default mux served from another
package than the one that imports the debug package. It reports `Serve` on
a loopback listener that is not a single-assignment `net.Listen` local, and
a loopback host that is not a constant, such as one read from
configuration.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported nothing for the import
form, so neither rule has findings. With the reviewed rules, neither reports anything.

Eight golib modules did not load because their local dependencies are out
of step and were not checked: `go-identity/apikey/postgres`,
`go-identity/http/scim`, `go-identity/http/session`, `go-identity/oauth`,
`go-identity/reference`, `go-identity/risk/postgres`,
`go-library-tools/release/compatibility-consumer`, and `go-passkey`.

## Presets

`debug-endpoint-import` is `restriction`, enabled only by exact ID.
`debug-endpoint-exposed` is `suspicious`. Both carry the safety and
suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule reads imports and runs in the types tier with the other rules of
this batch. It visits files, skips test files, generated files, and packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

None. Moving the handlers to a private listener is a deployment change.

## Compatibility

`debug-endpoint-exposed` is new in the `suspicious` preset and
`debug-endpoint-import` is a new opt-in rule. Neither changes the `default`
or `recommended` profiles, so this is a minor change; `strict` and
`pedantic` include `debug-endpoint-exposed`.
