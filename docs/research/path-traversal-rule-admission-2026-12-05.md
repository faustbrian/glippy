# Path Traversal Rule Admission, 2026-12-05

## Defect

A path taken from an HTTP request, or the name of a zip or tar entry, can
contain `..` elements or be absolute. Joining it to a base directory with
`filepath.Join` and cleaning it with `filepath.Clean` does not keep it
inside the base, so a request can read, overwrite, or delete any file the
process can reach, and an archive can write outside its extraction
directory (zip slip). gosec reports file reads with variable paths as G304
and archive extraction as G305. Part of DEVELOP-6609.

## Existing Coverage

No Glippy rule reports it.

## Contract

The rule tracks untrusted values within one function declaration:

- **Sources.** Anything read from a `*http.Request` parameter of the
  function or of a function literal inside it, such as `FormValue`,
  `PathValue`, `URL.Path`, `URL.Query().Get`, `Header.Get`, and `Form`,
  except `Body`, `Method`, and `Context`; and the `Name` of an `archive/zip`
  entry or the `Name` and `Linkname` of an `archive/tar` header.
- **Propagation.** Assignments, range statements, `+`, conversions,
  selectors, methods called on an untrusted value, and the string-building
  functions of `fmt`, `strings`, `path`, `path/filepath`, and `net/url`.
  `filepath.Base` and `path.Base` end the chain, because they drop every
  directory.
- **Checks.** A variable passed anywhere in the function to
  `filepath.IsLocal`, `filepath.Localize`, `filepath.Rel`, `filepath.IsAbs`,
  `strings.HasPrefix`, or `strings.Contains` is treated as checked, and so
  is an archive entry field passed to one of them or assigned into a checked
  variable.
- **Sinks.** The string path arguments of `os.Open`, `OpenFile`, `Create`,
  `ReadFile`, `WriteFile`, `ReadDir`, `Remove`, `RemoveAll`, `Mkdir`,
  `MkdirAll`, `Rename`, `Symlink`, `Link`, `Chmod`, `Chtimes`, and
  `Truncate`, and the name argument of `http.ServeFile`. Methods of
  `os.Root` confine every path and are not sinks.

The finding is on the sink argument, with message key `request-path` or
`archive-path`. The shared tracker lives in `untrusted_input.go`, so later
rules that need request input can use the same sources and propagation.

## Near Misses

Each has a fixture: names checked with `filepath.IsLocal` or a joined path
checked with `strings.HasPrefix`; `filepath.Base` of the input; a path
opened through `os.Root`; `r.Method` and `r.Context()`; a request the
function creates itself as a client; archive entries checked before use,
including a symlink target resolved and checked through a variable as
Glippy's own release extraction does; entry names only collected; and test
files.

## False-Positive Boundary

A check anywhere in the function counts, even one that does not guard the
file call, and `strings.HasPrefix` against the wrong base counts too, so the
rule misses some broken checks. It does not follow a request passed
through a struct, a helper, or a context value, or a value returned by
another function.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported one finding with the first
version of the rule: Glippy's own `internal/release` extraction creates a
symlink from `header.Linkname` after checking that the target is relative
and resolves inside the snapshot. The check goes through a derived variable,
so the rule now treats an entry field assigned into a checked variable as
checked, and accepts `filepath.IsAbs`. With that change there are no
findings; no handler in the scanned code opens a request-supplied path.

## Preset

`suspicious`, with the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the sources and sinks. It visits function
declarations, skips test files, generated files, and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. The right check depends on whether nested paths are allowed.

## Compatibility

New rule in the `suspicious` preset. It does not change the `default` or
`recommended` profiles, so it is a minor change; `strict` and `pedantic`
include it.
