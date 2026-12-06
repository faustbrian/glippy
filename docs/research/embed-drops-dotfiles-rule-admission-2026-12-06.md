# Embed Drops Dotfiles Rule Admission, 2026-12-06

## Problem

A `//go:embed` pattern that names a directory, directly or through a glob,
embeds the files below it except those whose names begin with `.` or `_`,
and skips directories whose names do, unless the pattern starts with
`all:`. A `.well-known` file, a `_partial.html` template or an `_assets`
directory is then missing from the binary, which shows up only when the
program asks for it in production. This is the embed candidate of
DEVELOP-6627 under DEVELOP-6600.

## Existing Coverage

`invalid-directive` and the directive placement checks look at where a
`//go:embed` directive sits, not at what it embeds. No rule reads the
embedded file tree.

## Contract

The analysis now gives package rules the package's build facts through
`PackageContext.Build`: for each `//go:embed` pattern without `all:`, as
written, the files and directories below a directory the pattern matches
whose names begin with `.` or `_`. It reads the package directory the way the
go command does: a pattern is a glob, a directory match is walked, an entry
the go command leaves out is recorded and, when it is a directory, not
entered, and a directory holding another module's `go.mod` is not entered.
Like the go command's `isBadEmbedName`, `.git`, `.hg`, `.svn`, `.bzr` and
names that module paths reject, such as `aux` or `con`, are skipped without
being recorded, and a directory with such a name is not entered.

The facts are computed only for rules that declare `RequiresPackageBuild`,
at most once per package for the whole load, and are part of the package's
cache identity only in runs with such a rule, so adding or removing a
left-out file invalidates those runs' cached results. A run without either
rule does not walk embed directories. When the walk fails, the rule abstains
from that package instead of stopping the run.

The rule `embed-drops-dotfiles` reports each pattern of a `//go:embed`
directive, in files that are not tests, that leaves out such an entry other
than `.gitkeep`, `.keep`, `.gitignore` and `.DS_Store`. The message names the
first entry and counts the rest.

## Decisions

- A file that a glob matches directly, such as `assets/.direct` for
  `assets/*`, is embedded by the go command and is not reported; only
  entries below a matched directory are left out.
- `.gitkeep`, `.keep`, `.gitignore` and `.DS_Store` are left out on purpose
  and are not reported.
- Entries left out by one pattern are reported even when another pattern for
  the same variable, such as `all:static` next to `static`, embeds them.
- Patterns are matched to directives by their text; quoted patterns are
  unquoted first.
- Test files are excluded.

## Sources

- `embed` package documentation: a pattern naming a directory embeds the
  files below it except those beginning with `.` or `_`; `all:` includes
  them; files matched explicitly by a glob are included.
- The go command's embed resolution, which skips directories in other
  modules.

## Fixture

`internal/rulecatalog/package_build_rules_test.go`.

Positives: `static` leaving out `static/.well-known`; a quoted `"templates"`
leaving out `templates/.hidden` and `templates/_partial.html`; and `assets/*`
leaving out `assets/css/_draft.css`.

Near misses: a `.git` file and an `aux/_x.css` file inside `static`, which
the go command never considers; `assets/.direct`, which `assets/*` matches directly; an
`all:public` pattern; a directory holding only `.gitkeep` and `.DS_Store`; a
file pattern and a clean directory; a nested module's underscore file; a
`//go:embedded` comment that is not a directive; and a pattern in a
`_test.go` file. An internal test covers the analysis side: a package
without sources, a pattern that is not under the package directory, a bad
glob, a dangling symlink, directories that cannot be listed or searched,
and a rule abstaining from a package whose facts failed.

## Fix

No fix is offered. Prefixing `all:` embeds every left-out entry, which may
also embed files that should stay out.

## False-Positive Boundary

A report is wrong when the left-out file is meant to stay out, such as
editor or linter configuration inside an assets directory. The common
cases are exempt; others are why the rule is opt-in.

## Frequency, Cost, And Dogfood

A read-only run over the 10 application modules in the monorepo and all 253
golib modules found no reports. The 62 `//go:embed` directives without
`all:` there name files, SQL globs and data directories without dotfiles or
underscore files. The rule is preventive.

The directory walk runs once per package that has embed patterns, when the
package's cache identity is computed and when its rules run.

## Preset

The rule joins `restriction`, since some left-out files are intended.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change. Runs that enable it or `local-module-replace` add the
build facts to the package cache identity, so their cache entries are
recomputed once.
