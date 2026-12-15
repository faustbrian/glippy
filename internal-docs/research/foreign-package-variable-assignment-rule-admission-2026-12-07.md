# Foreign Package Variable Assignment Rule Admission, 2026-12-07

## Defect

A package-level variable such as `io.EOF` or a sentinel error is shared
by every package in the program. Assigning to it from another package
changes what every caller compares against: `errors.Is(err, io.EOF)`
stops matching what `io.Reader` implementations return, and a sentinel
set to nil makes a failure look like success. The reassign linter
reports such assignments. This ports it for DEVELOP-6745.

## Existing Coverage

No glippy rule reports assignment to another package's variables.
`parallel-test-assigns-package-variable` covers parallel tests writing
package state, which is a different defect.

## Contract

The types-tier rule reports each target of a plain or compound
assignment, `:=` excluded, that names a package-level variable of
another package, through its package name (`io.EOF`) or a dot import
(`EOF`), when the variable's name or its import path and name joined
with a dot matches the `pattern` option. The default pattern is the
reassign linter's, `^(Err.*|EOF)$`, so it covers sentinel errors and
`io.EOF`. While the pattern is the default pattern text, only variables
whose type implements
error are reported, so a logger setting such as zerolog's
`ErrorFieldName` string or `ErrorStackMarshaler` function, which is
documented as meant to be set, is left alone. Any other pattern
applies to variables of any type. A pattern that does not compile fails the run with the
pattern in the error, as reassign does. Test files are not checked:
the hit run below found tests that replace a sentinel on purpose to
exercise a documented replacement contract, and restore it afterwards.

## Fixture

The catalog fixture runs reassign v0.3.0's `defaults` testdata, with its
packages placed under the fixture module, including an aliased import,
nested packages, a dot import and a shadowed package name, and its
`packagepattern` testdata with `pattern` set to `^net/http\.Default.*$`.
Both report exactly reassign's marked lines. Further cases cover a
target in a multiple assignment, a parenthesized target, this
package's own sentinel, a non-matching name, logger settings named
`ErrorFieldName` and `ErrorStackMarshaler` that are not errors, an
error-typed variable in the same package, a field of a struct field,
an index expression, a local that shadows a package name, a test that
replaces and restores a sentinel, and an invalid pattern.

## Differences From reassign

- With the default pattern, the variable's type must implement error;
  reassign matches the default by name alone, so it reports logger
  settings such as `ErrorFieldName`.
- A variable reached through a dot import is matched by its name and by
  its import path and name, as one reached through its package name;
  reassign matches only the name there.
- A parenthesized target is unwrapped before matching; reassign reports
  only the unparenthesized form.
- Test files are skipped, which reassign checks.

Otherwise the rule follows reassign:
increments, taking the address, and writes to fields or elements of the
variable are not reported.

## False-Positive Boundary

Replacing another package's sentinel from production code is a defect:
every other user of that package sees the new value. The one deliberate
use found is a test that replaces a sentinel to exercise a documented
replacement contract and restores it in a cleanup, which is why test
files are skipped.

## Preset

`suspicious`, as the ticket proposes: with test files skipped, a report
is another package's sentinel replaced in production code, which
changes it for every other caller.

## Tier, Generated Files, Versions, And Suppressions

Types tier on assignments. It skips generated files, supports Go 1.25
and later, and honours ordinary suppressions.

## Fix

None. The replacement belongs in a new variable of this package.

## Frequency, Cost, And Dogfood

A capped, read-only run over the ten application modules of the external
application codebase and the 253 golib module directories, 263 modules
in all, with every module loading, found six reports, all in the tests
of one golib module. They replace an exported sentinel to verify a
documented replacement contract and restore it in a cleanup, so they
are intended. Skipping test files removes all six, leaving no reports
in production code; the rule is preventive there.

Each assignment costs one lookup per target and one regular-expression
match, with the pattern compiled once per file context.

## Compatibility

A new rule in the `suspicious` preset, which the strict and pedantic
profiles enable. It ships in a minor release.
