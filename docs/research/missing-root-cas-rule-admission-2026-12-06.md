# Missing Root CAs Rule Admission, 2026-12-06

## Defect

A TLS client verifies the server against the system's root certificates
unless its `tls.Config` names other roots. The
[crypto/x509 documentation](https://pkg.go.dev/crypto/x509#SystemCertPool)
reads them from the host, such as `/etc/ssl/certs`, or from `SSL_CERT_FILE`
and `SSL_CERT_DIR`. An image built `FROM scratch`, or another minimal image
without a CA certificates package, has none, so every HTTPS call and every
verified database TLS connection fails with `x509: certificate signed by
unknown authority`, while the program works on a developer machine.
Importing `golang.org/x/crypto/x509roots/fallback` embeds a root bundle that
crypto/x509 uses when the system has none.

This is the missing-root-CAs candidate of DEVELOP-6627, the TLS counterpart
of `missing-tzdata` from DEVELOP-6614.

## Existing Coverage

No Glippy rule, Staticcheck check or go vet analyzer checks whether a
program can verify the servers it connects to.

## Contract

`missing-root-cas` reports the `main` function of a main package when:

- the package imports `crypto/tls` directly or transitively, and neither it
  nor anything it imports imports `golang.org/x/crypto/x509roots/fallback`;
  and
- rapid type analysis from the main package's `init` and `main` functions,
  the analysis `missing-tzdata` uses, reaches net/http's `(*Client).do`,
  which `http.Client` requests go through, or a net/http `RoundTrip`
  method called from outside net/http and its internal packages, such as
  by `httputil.ReverseProxy` or through `http.DefaultTransport.RoundTrip`;
  net/http's own server code reaches its transports' `RoundTrip` in rapid
  type analysis without sending anything; or reaches
  crypto/tls's `Client`, `Dial`, `DialWithDialer`, `QUICClient`,
  `(*Dialer).Dial` or `(*Dialer).DialContext` from code outside crypto/tls
  and net/http. A call from a synthetic wrapper, such as a
  synthetic wrapper without a package, such as a bound method value, a
pointer or promotion wrapper, or a method expression thunk, is judged by
its own callers.

net/http's HTTP/2 transport dials crypto/tls through its own configuration,
and rapid type analysis reaches that in any program that serves HTTP, so a
server alone is not reported. A net/http client request counts whatever the
URL scheme, which is decided at run time.

The rule shares `programMainFunction`, `selectProgramPackages` and
`mainProgramAnalysis` with `missing-tzdata`, which now uses them too.

## Near Misses

Not reported: programs that import the fallback bundle directly or through a
dependency, an HTTPS server without client calls, a program without network
code, a client function the program never calls, a package named `main`
without a `main` function, test files, and programs with type errors. The
fixtures in `internal/rulecatalog/missing_root_cas_test.go` pin each case.
Positives: a net/http client request through a library, a direct
`tls.Dial`, `(*tls.Dialer).DialContext` called through a bound method
value, `(*tls.Dialer).Dial`, `tls.QUICClient`, a struct embedding `*tls.Dialer`
passed to a library as a context dialer, a `(*tls.Dialer).DialContext`
method expression, an
`httputil.NewSingleHostReverseProxy` to an https URL, and
`http.DefaultTransport.RoundTrip`.

## False-Positive Boundary

The rule cannot see the image. distroless/static, Alpine and Debian images
with `ca-certificates`, and images that set `SSL_CERT_FILE` or
`SSL_CERT_DIR` verify servers without the bundle. A program that sets
`tls.Config.RootCAs` on every connection, such as a client of an internal
service with a private CA, or one that only connects with verification
disabled, does not use the system roots and is still reported. A gateway
on a scratch image that only proxies to plain-http services through
`httputil.ReverseProxy` is reported too, because the target scheme is
decided at run time. A function
value that is created but never called counts as reached once the program
imports `reflect.Value.Call`, as in rapid type analysis generally. These
are why the rule is opt-in.

## Preset

`restriction`. Whether a report is a defect depends on the image, which the
analysis cannot see; teams that ship scratch images enable it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and dependency syntax. It runs once per main package,
skips loads with type errors in non-test packages, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

None is offered. Adding `import _ "golang.org/x/crypto/x509roots/fallback"`
is a one-line change, but whether to embed the bundle or ship certificates
in the image is a deployment decision, and the import adds a module
requirement.

## Frequency, Cost, And Dogfood

A read-only run over the 10 application modules in the monorepo and all 253
golib modules reported 52 main packages. None is a defect today.

- 28 are monorepo programs in `checkout`, `document`, `forex`,
  `location`, `mcp`, `postal`, `rate`, `ship` and `track`. They reach a
  client through HTTP calls to carriers and services or through pgx's TLS
  connections to PostgreSQL. Their images all have root certificates:
  `checkout`, `forex`, `mcp`, `postal`, `rate`, `ship` and `track` run on
  `distroless/static`, which includes them, `location` copies
  `/etc/ssl/certs/ca-certificates.crt` into its Alpine image, and
  `document`'s scratch image installs `ca-certificates-bundle`. Load
  targets, probes and migration tools among them run where certificates
  exist.
- 24 are golib examples, benchmarks, integration programs and tools, such
  as go-postgres and go-queue examples, go-library-tools' `golib` command
  and go-queue-control-plane's commands. Examples and tools run on
  developer machines and CI runners, which have certificates.

Eight golib modules reported load errors in that checkout because of
in-progress cross-module changes; in five only the test package failed.
`go-identity/reference`, `go-identity/apikey/postgres` and
`go-library-tools/release/compatibility-consumer` did not load and were not
analyzed.

Each main package that imports `crypto/tls` is converted to SSA with its
dependencies, which costs a few seconds per program on the monorepo's
largest applications.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
