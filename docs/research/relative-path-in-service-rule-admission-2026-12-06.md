# Relative Path In Service Rule Admission, 2026-12-06

## Problem

A relative path is resolved against the process's working directory. In a
container that is the image's `WORKDIR`, or whatever the process manager or
job runner chooses, not the source tree, so `config/rates.yaml` found on a
developer machine is missing in production or names a different file. This
is the relative-path candidate of DEVELOP-6627 under DEVELOP-6600.

## Existing Coverage

No rule looks at the paths passed to file functions.

## Contract

The rule `relative-path-in-service` reports a constant path, including a
named constant, that is not empty, is not `.` or `./`, and does not start
with a slash, when it is the path argument of `os.Open`, `OpenFile`,
`ReadFile`, `WriteFile`, `Create`, `Stat`, `Lstat`, `ReadDir`, `Remove`,
`RemoveAll`, `Mkdir`, `MkdirAll` or `DirFS`, or any argument of `ParseFiles`
or the pattern of `ParseGlob` of `html/template` and `text/template`, called
as a function or as a `Template` method. Packages that the `tool-packages`
option lists are not checked.

## Decisions

- The rule has a package scope through `tool-packages`, a list of import
  paths where a trailing `/...` matches a package and everything below it,
  the same pattern form as the time-zone rules' `packages` option. It lists
  command-line tools and `go:generate` programs, which run from a known
  directory on purpose. An entry that is not an import path fails the
  analysis.
- `.` and `./` name the working directory itself, which a program asks for
  on purpose, such as `os.DirFS(".")` for a `.env` lookup; they are not
  reported. A path below it, such as `./config`, is.
- Only constant paths are read. A path built at run time, such as
  `filepath.Join(dir, "rates.yaml")`, depends on `dir`, which is
  configuration.
- A path is relative when it does not start with a slash, so a Windows drive
  path counts as relative; our images are Linux.
- Methods of `*os.File` and other path helpers, such as `filepath.Base`, are
  not file operations and are not checked.
- Test files are excluded: tests read `testdata` relative to their package
  directory, which `go test` sets.

## Sources

- `os` package documentation: relative paths are interpreted relative to
  the current working directory.
- Dockerfile reference for `WORKDIR`, and Kubernetes `workingDir`: the
  container runtime chooses the working directory.
- `go test` documentation: the test binary runs in the package directory.

## Fixture

`internal/rulecatalog/container_paths_test.go`.

Positives: a named constant `config/rates.yaml` in `os.ReadFile`;
`./data.json`, `../shared/state`, `out.txt`, `tmp/output`, `./config`,
`link`, `assets`, `stale`, `cache`, `dir`, `deep/dir` and `static` through
every listed `os` function; the second argument of `text/template`'s
`ParseFiles`; `html/template`'s `ParseGlob`; and the `ParseFiles` and
`ParseGlob` methods of a `Template`.

Near misses: an absolute path, an empty path, `.` and `./` in `os.DirFS`, a
path from `filepath.Join`, a variable path, a spread argument list,
`(*os.File).Stat`, `filepath.Base`, a relative path in a `_test.go` file,
and a generator in a package listed in `tool-packages`, both by `/...`
pattern and exactly. The same files without the option report the
generator too.

## Fix

No fix is offered. The file can be embedded, located from configuration or
from the executable, and the right one depends on the program.

## False-Positive Boundary

A report is a constant relative path outside the listed tool packages. It is
correct when the program is run from a known directory, which is why the
rule is opt-in and has the `tool-packages` option.

## Frequency, Cost, And Dogfood

A read-only run over the 10 application modules in the monorepo and all 253
golib modules, without `tool-packages`, found 23 reports before `.` was
exempted and 7 after:

- 16 were `os.DirFS(".")` in mono's `forex`, `location`, `rate`, `ship` and
  `track` programs, which look up a `.env` file in the working directory on
  purpose. They led to the `.` exemption.
- 1 is `go-library-tools/internal/securitydocs/cmd/genschemas`, a
  `go:generate` program that writes `security_schemas_generated.go` next to
  its package.
- 6 are `go-openrpc/internal/specification/cmd/specmatrix`, a maintenance
  tool that reads and writes `specification/` from the module root.

All 7 are tools that `tool-packages` would list. None is a defect.

The module load errors are the same as in the `loopback-listen-address`
record, and the modules that did not load make no constant relative file
calls.

## Preset

The rule joins `restriction`: whether a relative path is wrong depends on
how the program is run.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
