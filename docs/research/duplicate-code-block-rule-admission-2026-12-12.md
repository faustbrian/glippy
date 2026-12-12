# Duplicate Code Block Rule Admission, 2026-12-12

## Defect

Copied code has to be fixed in every copy, and the copies drift apart.
golangci-lint's dupl reports blocks whose syntax shape repeats, one of
the checks DEVELOP-6751 ports. No compiler, `go vet`, Staticcheck or
Glippy check looked for copied blocks.

## Contract

`duplicate-code-block`, a package rule, reduces each non-test,
non-generated file to node kinds, ignoring names, literal values,
operators, comments, the package clause and imports; literals and
entries, rows and signs made only of them weigh nothing. In each sibling
list it takes from every start the shortest run reaching `threshold`,
150 by default as in dupl, drops runs that repeat one pattern, also
after one leading sibling, groups runs of the same shape, compared in
full after a rolling hash, and extends each group while the next
siblings match. Groups are reported largest first, naming another copy;
runs inside a reported one and groups whose runs directly follow each
other are left out.

Differences from dupl: dupl matches the token stream with a suffix tree,
so extents and counts differ; it counts literals, so it reports lookup
tables; and it compares test files in the test variant.

## Near Misses

Fixtures cover a different shape, a table of similar statements,
repeating registration calls and handler maps of different lengths, also
after a setup line, alternating statements, a doc comment, copies in
test files, literal tables with irregular signs, a higher threshold, and
the test variant. The positive fixture is two functions in different
files followed by two more, so the match extends to both.

## Boundaries, Preset, Tier And Fix

Same shape does not prove same meaning, and deliberate parallel code
such as redaction methods is reported; copies differing in one node
kind, across packages or in test files are missed. The rule joins
`restriction`, rather than `pedantic`, needs types as package rules do,
skips packages with type errors, supports Go 1.25 and later, honors
suppressions, and offers no fix. Subtrees below the threshold are
skipped and each candidate run costs O(1) to measure and key and time
proportional to its length to check for repetition; key matches are
compared in full, and the containment check grows with the matches in a
file.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules, seven of which did not load, and
nine private application modules reports 1,120 blocks, 295 private and
453 in go-identity, median 193 nodes, such as go-organization's
redaction methods; counting literals and keeping repeating patterns gave
1,376, including go-barcode's lookup tables. As a `restriction` rule
this is a minor change.