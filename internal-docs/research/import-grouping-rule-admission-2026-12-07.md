# Import Grouping Rule Admission, 2026-12-07

## Candidate

Row B14 of the DEVELOP-6707 audit, second part: import grouping. The
[expert guidance survey](go-expert-guidance-2026-12-04.md) left it out
because the sources disagree on two or more groups: Code Review Comments
and the Uber style guide separate the standard library from everything
else, and the Google style guide also separates the project's own
packages. DEVELOP-6714 admits it as a restriction rule with the number of
groups configurable.

## Existing Coverage

The [formatter rules](../../docs/formatter-rules.md) say glippy fmt preserves
import groups and spec order and does not organize imports, so the
formatter does not own this. gofmt sorts imports within a group only.
`duplicate-import` reports a package imported twice. Nothing reports the
grouping.

## Contract

Imports in different import declarations, or separated by a blank line,
are different groups. A standard-library import is one whose first path
element has no dot, as goimports decides. When `local-prefixes` is set,
imports equal to or under one of those paths are local. The classes are
ordered standard library, other (third party when `local-prefixes` is
set), local.

The rule reports:

- `import-group-mixed`: an import whose class differs from the class of
  the first import of its group, with that first import as a related
  location;
- `import-group-order`: the first import of a group whose class comes
  before the class of an earlier group, with that earlier group's first
  import as a related location.

Comments between imports do not split a group; only a blank line does.

Positives with fixtures: a standard-library group with a module import in
it, a standard-library group after a module group, a standard-library
import declaration after a module group, and with `local-prefixes` a
third-party group after a local group and a group mixing local and
third-party imports. An empty `import ()` declaration is skipped, with a
fixture. Near misses with fixtures: separate groups in order,
with an alias, a blank import and a comment line inside a group.

## Fix

None. Moving an import between groups moves its comments too; goimports
or the author does that.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight
application modules of the external application codebase that the run
covers, one module at a time, reports 114 findings, 100 in applications
A–D and 14 in golib, 105 of them in test files. Every finding read is a
group that mixes standard-library and module imports, nearly all in
integration tests whose imports were added in one block; one is a group
that starts with a module import. All are correct by the contract and
none is a defect. One golib module did not load because of a type error
in its own tests.

## Presets

Restriction, because the number of groups is a project choice and gofmt
codebases often keep mixed groups.

## Tier, Generated Files, Versions, And Suppressions

Syntax tier on files. It skips generated files, supports Go 1.25 and
later, and honours ordinary suppressions.

## Compatibility

A new opt-in restriction rule, so a minor change.
