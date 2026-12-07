# Test And Tooling Survey Candidates, 2026-12-07

DEVELOP-6714 admits the survey candidates that were dropped for noise,
zero hits, low value or conflicting sources as opt-in restriction rules,
or closes them with evidence that no sound rule is needed. This note
covers the test and tooling rows of the
[expert guidance survey](go-expert-guidance-2026-12-04.md): B28 (flags,
global loggers and cgo build constraints), B35, B37, B38, B39 and B40.
The `Get` prefix in B28 is a naming question and is decided with the
other naming rows.

## Admitted

| Row | Candidate | Rule | Preset |
| --- | --- | --- | --- |
| B28 | Flags only in `main` | [`flag-outside-main`](flag-outside-main-rule-admission-2026-12-07.md) | restriction |
| B28 | No global logger in libraries | [`global-logger-in-library`](global-logger-in-library-rule-admission-2026-12-07.md) | restriction |
| B35 | Test helpers call `t.Helper()` | [`missing-test-helper-call`](missing-test-helper-call-rule-admission-2026-12-07.md) | restriction |
| B37 | `math/rand/v2` over `math/rand` | [`math-rand-v1-import`](math-rand-v1-import-rule-admission-2026-12-07.md) | restriction |
| B38 | `t.Setenv`, `t.Chdir` and `t.TempDir` in tests | [`test-os-call-not-t-method`](test-os-call-not-t-method-rule-admission-2026-12-07.md) | restriction |
| B39 | `b.N` inside a `b.Loop()` loop | [`benchmark-n-in-loop`](benchmark-n-in-loop-rule-admission-2026-12-07.md) | suspicious |
| B40 | No `afero.NewOsFs()` in tests | [`os-filesystem-in-test`](os-filesystem-in-test-rule-admission-2026-12-07.md) | restriction |
| B40 | Factory-built Cobra commands | [`package-level-cobra-command`](package-level-cobra-command-rule-admission-2026-12-07.md) | restriction |
| B40 | No Viper singleton | [`viper-global-instance`](viper-global-instance-rule-admission-2026-12-07.md) | restriction |

## Covered Without A New Rule

**B40, `tools.go` blank imports.** A tool-pin file is a package of blank
imports guarded by `//go:build tools`, conventionally `package tools`.
`blank-import-in-library` (restriction) reports every blank import outside
package main and tests, does not evaluate build constraints, and already
names the case: its known limitations say such a file is reported and that
Go 1.24 and later record tool dependencies with the go.mod `tool`
directive. A second rule would report the same imports twice.

**B28, cgo files carry a build constraint.** The go command treats the
special import `"C"` as if the file said `//go:build cgo` (`go doc
cmd/cgo`: "The special import "C" implies the "cgo" build constraint"),
so a file that imports `"C"` without the line builds exactly as one with
it. A rule that required the line would report files whose behavior is
already the one the line asks for: it would report correct code. The
defect the Go Proverbs guidance guards against, a package that does not
build when cgo is disabled because other files use what the cgo files
define, is a type error in that build. Linting with a target that has
cgo disabled, `--target=<goos>/<goarch>` without `+cgo`, reports it.

The B40 candidate names the Cobra and Viper factory rules, which the two
rules above implement. The rest of the survey row, `RunE`, `Args`
validators and `cmd.OutOrStdout()`, is not part of the candidate, and
keeping Cobra and Viper out of domain packages is already configurable
through `architecture/import-boundary`.
