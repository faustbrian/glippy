# Assertion Library Import Rule Admission, 2026-12-07

## Candidate

DEVELOP-6715 row B16 of the
[survey candidate decisions](survey-candidate-decisions-2026-12-07.md)
admits "no assertion libraries in tests" from the
[expert guidance survey](go-expert-guidance-2026-12-04.md). The survey left
it unenforced because the sources conflict: the Google Go Style Guide asks
tests to compare in plain Go and cmp and to report with `t.Errorf`, while the
Uber guide uses testify in its own examples. A conflict between defensible
styles is the restriction case, so this record admits
`assertion-library-import` as a restriction rule.

## Existing Coverage

The policy rule `architecture/import-boundary` can deny imports by path, but
it never analyzes test files, because go-analysis loads packages without
tests. Assertion libraries are imported only by tests, so no rule reported
them.

## Contract

The rule reports an import, in a file whose base name ends in `_test.go`, of
a path in the `libraries` option or of a package below one. The default list
is `github.com/stretchr/testify/assert`, `github.com/stretchr/testify/require`,
`github.com/onsi/gomega`, `gopkg.in/check.v1` and `github.com/matryer/is`. A
blank, dot or renamed import is reported the same way.

Positives with fixtures: testify `assert` and a renamed `require` in an
internal test file, and a dot import of gomega and its `gstruct` subpackage
in an external test package; with the option set, a local package below a
configured path. Near misses with fixtures: the same import in a non-test
file, a local package named `assert` outside the list, and the default list
when the option replaces it.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the private application monorepo that the run covers, with test
files loaded, reports 70 findings, all in one golib module's test files:
34 imports of testify `assert` and 36 of testify `require`. The applications
import no assertion library. Every finding is an import the contract names,
so none is a false positive; none is a defect either, because the rule
enforces a style. One golib module did not load because of a type error in
its tests.

## Presets

The rule enforces one side of a style the sources disagree on, so it goes to
the opt-in restriction preset, where a codebase that follows the Google
guide enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule reads a file's imports with type information loaded, because
package analysis runs only types-tier rules over test files. It skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

None: rewriting assertions changes how failures are reported.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this is
a minor change.
