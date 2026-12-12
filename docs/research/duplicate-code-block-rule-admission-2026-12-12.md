# Duplicate Code Block Rule Admission, 2026-12-12

## Defect

Copied code has to be fixed in every copy, and the copies drift apart.
golangci-lint's dupl reports blocks whose syntax shape repeats, one of
the checks DEVELOP-6751 ports.

## Existing Coverage

No compiler, `go vet` or Staticcheck check looks for copied code, and no
Glippy rule did. `duplicate-condition` and similar rules compare single
expressions, not blocks.

## Contract

`duplicate-code-block` is a package rule. It reduces each non-test,
non-generated file of the package to the shape of its syntax tree: node
kinds in order, ignoring names, literal values, operators, comments, the
package clause and imports. Every node counts toward the size of its
subtree except literal values and entries, rows and signs made only of
them. For each list of sibling nodes, such as the statements of a block
or the declarations of a file, it takes from every start the shortest
run whose size reaches `threshold`, 150 by default as in dupl, leaves
out runs that repeat one pattern, groups runs with the same shape,
comparing them in full after a rolling hash, keeps runs that do not
overlap in one list, and extends a group's runs together while their
next siblings still match. Groups are reported largest first, each run
naming another run of the group; a run inside an already reported one is
not reported again, and a group whose runs directly follow each other in
one list is left out.

Differences from dupl: dupl finds repeated runs with a suffix tree over
the token stream of all files of the package and keeps complete syntax
units, so its extents and counts differ; dupl counts literal values, so
it also reports lookup tables; and test files, which dupl compares in a
package's test variant, are not compared.

## Near Misses

Fixtures cover a function with a different shape, a table of thirteen
similar statements, two registration functions of different lengths made
of one repeating call, two with a setup line before it, two handler maps
of different lengths, a block alternating two statements five times, a
doc comment on one copy, a copy in a test file paired with another test
file, lookup tables of literals, map entries and rows with irregular
signs, a threshold above the match, the package clause and imports, and
the copy in the in-package test variant. The positive fixture covers two
functions in different files followed by two more matching functions, so
the match extends to both.

## False-Positive And False-Negative Boundaries

A reported block has the same shape as another, which does not prove the
same meaning: code with the same structure over different types or calls
matches, and deliberate parallel code such as redaction methods on
several types is reported. Copies that differ in one node kind, copies
in different packages and copies in test files are missed.

## Preset, Tier And Fix

The rule joins `restriction`, rather than `pedantic` as the gap analysis
proposed, because much parallel code is deliberate. It needs types, as
package rules do, skips packages with type errors, supports Go 1.25 and
later, honors ordinary suppressions, and offers no fix. Subtrees smaller
than the threshold are skipped, each candidate run costs O(1) to measure
and key with prefix sums and rolling hashes, a run whose key matches a
group is compared in full, and checking reported runs against earlier
ones grows with the matches in a file.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules, seven of which did not load, and
nine private application modules reports 1,130 blocks, 299 in the
private monorepo and 453 in go-identity, with a median of 193 syntax
nodes, such as go-organization's repeated redaction methods. Counting
literal values and keeping repeating patterns, the run reported 1,376,
including go-barcode's lookup tables.

## Compatibility

The rule is in `restriction`, which only exact rule selection enables,
so this is a minor change.