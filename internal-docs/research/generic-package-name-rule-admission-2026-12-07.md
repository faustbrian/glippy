# Generic Package Name Rule Admission, 2026-12-07

## Candidate

Row B29 of the DEVELOP-6707 audit. Code Review Comments ("Package Names"),
the Uber style guide ("Package Names": not `common`, `util`, `shared` or
`lib`) and the Google style guide (avoid `util`, `utility`, `common`,
`helper`) ask for package names that say what the package provides. The
[expert guidance survey](go-expert-guidance-2026-12-04.md) found one
production package and called the check low value; low value is not a
reason to reject, so DEVELOP-6714 admits it as a restriction rule.

## Existing Coverage

`identifier-naming` checks the spelling of package names, and
`package-name-stutter` checks exported names against the package name.
Nothing reports the names themselves.

## Contract

The rule reports the package clause of a package whose name is in
`names`, once per package, in its first file in the package's file order
that is neither a test nor generated, so a package whose first file is
generated is still reported. The default list is `base`, `common`, `helper`, `helpers`,
`lib`, `misc`, `shared`, `util`, `utilities`, `utility` and `utils`.
Only exact names match, so `httputil` and `commonpb` are not reported, and
a package of test files only is not reported.

Positives with fixtures: a two-file `util` package reported once, `common`,
`utilities`, a `shared` package whose first file is generated, and a
configured name. Near misses with fixtures: `httputil`,
package main and the test file of a reported package.

## Fix

None. Renaming a package changes every import of it.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight
application modules of the external application codebase that the run
covers, one module at a time, reports no findings. A textual search for
package clauses with any default name over the same files finds none
either, so the result is not a load gap: neither codebase has such a
package. One golib module did not load because of a type error in its
own tests.

## Presets

Restriction: an established package with such a name costs every
importer a rename, and some names, such as `base` in a math package, are
meaningful in context.

## Tier, Generated Files, Versions, And Suppressions

Types tier on files, for the package's file list. It skips generated
files and packages with type errors, supports Go 1.25 and later, and
honours ordinary suppressions.

## Compatibility

A new opt-in restriction rule, so a minor change.
