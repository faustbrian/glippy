# Package Comment Rule Admission, 2026-12-06

## Convention

Go Code Review Comments asks every package other than main to carry a
package comment, and asks that comment to start with "Package" followed by
the package name, so go doc and pkg.go.dev open with a sentence that
introduces the package:

```go
// Package tracking parses carrier tracking codes.
package tracking
```

Staticcheck reports this as ST1000 and leaves it off by default. This is
part of finishing Staticcheck parity for DEVELOP-6525. The earlier parity
table left ST1000 out of scope as noise, which the preset policy does not
allow: a correct but noisy rule belongs in the opt-in `restriction` preset.

## Existing Coverage

`exported-api-documentation` checks exported declarations, not package
comments; its admission record left the package-level check for a rule
that sees the whole package. Nothing else in Glippy reports it.

## Contract

The rule is a types-tier rule on files, so it sees every file the package
was loaded with. For a package not named main:

- a non-test file whose package comment does not start with
  `Package <name>`, or continues that prefix with an ASCII letter or digit
  such as `Package pkg2` on package pkg, is reported on the comment with
  "package comment should be of the form "Package name..."";
- when no non-test file of the package has a package comment, every
  non-test file is reported on its package clause with "at least one file
  in a package should have a package comment".

Comment text is trimmed, so a `/* */` block with leading spaces counts.
Package comments in test files never count, and test files are never
reported, as in Staticcheck.

## Near Misses

The catalog fixture adapts Staticcheck's six CheckPackageComment fixtures,
one package each, and adds: a package documented in one of two files, a
package documented only in an internal test file (still reported), an
external test package (not reported), package main, a package whose only
other file is generated, and a package documented in a generated file
(not reported).

## Parity With Staticcheck

The rule reports what ST1000 reports on Staticcheck's fixtures. One
difference is recorded as partial in the parity table: Glippy never
reports generated files, for either message, while Staticcheck reports
both a missing and a malformed package comment in generated files. A package comment in a generated file
still counts for the package.

## Preset

`restriction`. The rule is correct, but most internal packages of an
application have no package comment, so it is opt-in. Staticcheck also
leaves ST1000 off by default.

## Tier, Generated Files, Versions, And Suppressions

Types tier, because it needs the package's file list. It skips generated
files, supports Go 1.25 and later, and honours ordinary suppressions and
`//lint:ignore ST1000`.

## Fix

None. The comment's wording has to come from the author.

## Frequency, Cost, And Dogfood

A read-only run over the 10 mono applications (mono at ae64a43e27) and the
93 golib `go-*` modules reports 747 findings:

- 746 files in 133 packages without a package comment: 115 packages in
  mono (64 location, 34 track, 13 postal, 4 ship) and 18 in golib (7
  go-queue, 2 go-idempotency, 2 go-authorization, and one each in go-wire,
  go-verkle-tree, go-search, go-openrpc, go-merkle-patricia-trie, go-math
  and go-jsonrpc). Each is a correct report of a missing package comment.
- 1 malformed comment, in ship's
  `booking/adapter/gls/combined_nomenclature.go`. Its generator header is
  split over two lines, so Go does not recognise the file as generated and
  reads the header as the package comment. The report is correct, because
  the generated marker is split over two lines. Ship is being reworked, so
  nothing is filed for it.

None is a defect in program behaviour, which is why the rule is opt-in.
The cost is one pass over the package's file comments per package, cached
across its files.

## Compatibility

A new rule in the opt-in `restriction` preset. It adds findings only for
projects that enable it and ships in a minor release.
