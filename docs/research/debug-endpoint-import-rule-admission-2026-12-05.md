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

## Decision On A Dedicated Debug Mux

The ticket asked whether code that registers the pprof handlers on its own
mux is exempt. It is not: the registration on the default mux happens in
`init` as soon as the package is imported, whether or not the program also
uses `pprof.Index` on another mux. A program that never serves the default
mux is safe, but the rule cannot see every listener, so that program needs a
suppression with the reason. A configured list of allowed packages was also
considered; a suppression on the import line records the same decision next
to the code, so no option is added.

## Contract

The rule reports every import of `net/http/pprof` or `expvar` in a non-test
file, blank or named. The finding is on the import, and the message names
the endpoint it registers.

## Near Misses

Test files, which have a fixture, and `runtime/pprof`, which writes profiles
without registering handlers.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported nothing. The rule is
preventive.

## Preset

`suspicious`, with the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule reads imports and runs in the types tier with the other rules of
this batch. It visits files, skips test files, generated files, and packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

None. Moving the handlers to a private listener is a deployment change.

## Compatibility

New rule in the `suspicious` preset. It does not change the `default` or
`recommended` profiles, so it is a minor change; `strict` and `pedantic`
include it.
