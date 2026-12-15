# Environment Reads Outside Configuration Rule Admission, 2026-12-06

## Decision

Rejected as a new rule. `api/forbidden-call` with path overrides covers
the need, and the recipe is now in
[setup step 6](../../docs/setup.md#keep-environment-reads-in-configuration-code).

This is candidate 1 of DEVELOP-6610, in the
[scaling and stability queue](../../docs/rule-roadmap.md#scaling-and-stability-queue).

## Defect

A service that calls `os.Getenv` wherever it needs a setting reads its
configuration lazily. Nothing validates it at startup, nothing lists every
setting in one place, and a missing or malformed variable shows up as a
failure deep inside a request instead of a refused start. The candidate was
a rule that reports `os.Getenv`, `os.LookupEnv`, `os.Environ` and
`syscall.Getenv` outside packages configured as configuration packages.

## Existing Coverage

`api/forbidden-call` reports direct calls to configured package functions
from every caller package except those its `allowed-packages` lists by
exact import path. It resolves aliases and dot imports through type
information and never analyzes test files. `[[lint.overrides]]` sets a
rule's severity by path glob, and later entries win, which exempts whole
trees such as `cmd/**`.

## Contract Of The Recipe

The recipe forbids `os.Getenv`, `os.LookupEnv`, `os.Environ`,
`os.ExpandEnv`, which reads the environment for every `$name` it expands,
`syscall.Getenv`, `syscall.Environ` and `golang.org/x/sys/unix.Getenv`. It then turns `api/forbidden-call` off for the
entrypoints and the configuration package, `cmd/**` and
`internal/config/**`. Each call elsewhere is reported as forbidden with
"the configuration loaded at startup" as its replacement.

## Near Misses

A `main` package outside `cmd/` is not exempt and needs its own path
entry. Calls in the exempt paths, calls in test files, and references that pass
an environment function without calling it, such as
`os.Expand(text, os.Getenv)` or `lookup := os.LookupEnv`, are not
reported.

## Evidence

A probe module with `cmd/app`, `internal/config` and an
`internal/handler` package, linted with the exact configuration from the
documentation, reported the `os.Getenv`, `syscall.Getenv` and `os.Environ`
calls in the handler and nothing in `cmd/app` or `internal/config`. It did
not report `lookup := os.Getenv` or `os.Expand("$Y", os.Getenv)`.

A read-only search for the direct calls the recipe reports, over the 10
application modules under the codebase's `apps` and the 92 golib `go-*`
modules, outside tests, found:

- in the applications, 19 entrypoints under `cmd/`, all reading configuration at
  startup, which the recipe exempts; three `internal/testpostgres` helpers in
  applications A, B and C that read an external test database URL;
  `internal/bootstrap` in application B, which passes `os.Environ()` to a
  scheduled child command; and `internal/telemetry` in application D, which
  scans `os.Environ()` at startup to reject conflicting OpenTelemetry settings;
  and
- in the libraries, entrypoints of benchmarks, examples and integration
  harnesses, `go-service/platform.go` and `go-library-tools` passing
  `os.Environ()` to child processes, and `go-openapi`'s interoperability
  runner reading its fixture root.

None of these reads a setting lazily inside a request. Every finding the
recipe would add outside the entrypoints is a startup check, a test helper
or a child process environment, which a team either adds to the exempt
paths or suppresses with that reason.

## False-Positive Boundary And Gaps

Every report is a direct environment read in a path the team did not mark
as configuration code. The recipe has two documented gaps:

- the path overrides scope every `forbidden-apis` entry; a team that
  forbids other APIs everywhere leaves the overrides out and lists the
  configuration packages in each entry's `allowed-packages` by exact import
  path; and
- a reference that passes an environment function without calling it is
  not reported. Configuration libraries take `os.LookupEnv` that way, and
  they belong in the configuration package anyway.

A native rule would duplicate `api/forbidden-call`'s symbol resolution and
configuration for the same report, so the evidence does not justify one.

## Preset

None: no rule is added. `api/forbidden-call` stays in the `policy` preset.

## Compatibility

Documentation only; no rule, preset or profile changes.
