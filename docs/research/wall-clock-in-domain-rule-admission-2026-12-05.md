# Wall-Clock Reads In Domain Code Rule Admission, 2026-12-05

## Decision

Rejected as a new rule. `api/forbidden-call` with path overrides covers
the need, and the recipe is now in
[setup step 6](../setup.md#keep-wall-clock-reads-out-of-domain-code).

This is candidate 2 of DEVELOP-6604, in the
[scaling and stability queue](../rule-roadmap.md#scaling-and-stability-queue).

## Defect

Domain code that calls `time.Now`, `time.Since` or `time.Until` directly
cannot be tested at a fixed time, and it reads a different clock from the
injected one the rest of a request uses. The candidate was a rule that
reports those calls in packages configured as domain code.

## Existing Coverage

`api/forbidden-call` reports direct calls to configured package functions
from every caller package except those its `allowed-packages` lists by
exact import path. It resolves aliases and dot imports through
type information and never analyzes test files. `[[lint.overrides]]` sets a
rule's severity by path, and later entries win.

## Contract Of The Recipe

The recipe forbids `time.Now`, `time.Since` and `time.Until`, turns
`api/forbidden-call` off for every path, and turns it back on for the
domain paths. Each call is reported as "time.Now is forbidden; use the
injected clock".

## Near Misses

Calls outside the domain paths, calls in test files, method calls such as
`clock.Now()` on an injected clock, and `t.Sub(start)` are not reported.

## Evidence

A probe module with `internal/shop/domain/cart`, `internal/domain/order`,
an adapter package and a `main` package, linted with the exact
configuration from the documentation, reported the one `time.Now` call
under `internal/*/domain/**` and nothing in the adapter, the other tree or
the tests. A variant that forbids the calls everywhere and lists the
adapter in `allowed-packages` reported `time.Now`, `time.Since` and
`time.Until` in the domain package and nothing in the adapter.

A read-only run of the recipe, with `**/domain/**` as the domain path, over
the private application monorepo at `ae64a43e27` reported nothing: its six
Go `domain` trees, in `checkout`, `document`, `forex`, `location`,
`postal` and `track`, already take the time from an injected clock. The
`go-*` modules are libraries without domain packages.

## False-Positive Boundary And Gaps

Every report is a direct wall-clock read in a path the team marked as
domain code, which is the defect. The recipe has two documented gaps:

- the path overrides scope every `forbidden-apis` entry, not only the
  clock functions; a team that forbids other APIs everywhere leaves the
  overrides out and lists, in each entry's `allowed-packages`, the caller
  packages that may read the clock. Those are exact import paths, and a
  trailing `/...` matches nothing, so every such package is listed; and
- a reference that passes `time.Now` without calling it, such as a
  default clock field, is not reported. In domain code that reference is
  the injection point itself, so this does not hide the defect the
  candidate targets.

A native rule would duplicate `api/forbidden-call`'s symbol resolution and
configuration for the same report, so the evidence does not justify one.

## Preset

None: no rule is added. `api/forbidden-call` stays in the `policy` preset.

## Compatibility

Documentation only; no rule, preset or profile changes.
