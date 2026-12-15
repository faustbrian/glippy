# Global Logger In Library Rule Admission, 2026-12-07

## Candidate

DEVELOP-6714 admits the survey candidates that were dropped for noise,
zero hits, low value or conflicting sources as opt-in restriction rules.
This record admits `global-logger-in-library`, row B28 in part: the
[expert guidance survey](go-expert-guidance-2026-12-04.md) rows "Library
packages do not call the global logger" ([Peter
Bourgon](https://peter.bourgon.org/go-best-practices-2016/)) and
"`slog.Default()` only in `main`" (go-skills' `go/references/logging.md`).
The survey found no `log.Print*` or package-level `slog` calls outside
`main`, and 4 production and 1 test use of `slog.Default()` outside
`main`, and treated it as configuration through `api/forbidden-call`.

## Existing Coverage

`api/forbidden-call` can forbid each function by name where a project
configures it.

## Contract

In non-test files of packages other than `main`, the rule reports
references to every top-level function of `log` except `log.New`, and to
the `log/slog` functions that log through, return or replace the default
logger: `Debug`, `Info`, `Warn`, `Error` and their `Context` forms, `Log`,
`LogAttrs`, `Default`, `SetDefault`, `SetLogLoggerLevel` and `With`. The
finding underlines the qualified name. Fixtures: `log.Printf`,
`slog.Info`, `slog.Default` and `log.SetFlags` in a library are reported;
`log.New`, `slog.New`, handler and attribute constructors, a level
constant, calls on a logger value, another package's function, a test
file, and package `main` are not.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers, test
files included, in which one golib module did not load because of a type
error in its own tests, reports 4 findings: 3 `slog.Default` calls in one
application's bootstrap package, which assembles the program's runtime and
configures its logging, and 1 in a golib module that falls back to
`slog.Default` when the caller passes a nil logger. All are deliberate and
correct code that matches; none is a defect.

## Presets

The findings are correct code that matches the pattern, and the pattern
has legitimate uses, so the rule goes to the opt-in restriction preset,
where a codebase that wants the guidance enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits selector expressions. It skips generated
files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

None: taking a logger changes the library's API.

## Compatibility

The rule is new and opt-in. It changes no profile, so this is a minor
change.
