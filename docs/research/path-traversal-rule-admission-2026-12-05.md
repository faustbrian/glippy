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

The rule tracks untrusted values within one function declaration, through
the shared tracker in `untrusted_input.go`, which takes the chain-ending
calls and the checks from each rule's policy:

- **Sources.** Anything read from a `*http.Request` parameter of the
  function or of a function literal inside it, such as `FormValue`,
  `URL.Query().Get`, `Header.Get`, and `Form`, except `Body`, `Method`, and
  `Context`; the request path, `URL.Path`, `URL.EscapedPath()`, and
  `PathValue`, carries its own taint bit; and the `Name` of an
  `archive/zip` entry or the `Name` and `Linkname` of an `archive/tar`
  header. `multipart.FileHeader.Filename` and `(*multipart.Part).FileName`
  are already base names and are not sources.
- **Propagation.** Assignments, range statements, `+`, conversions,
  selectors, methods called on an untrusted value, and the string-building
  functions of `fmt`, `strings`, `path`, `path/filepath`, and `net/url`.
  Numeric and boolean values carry no taint, so neither do range keys over
  a slice, array, string, or integer. An assignment takes effect at the end
  of its statement, so `name = strings.TrimSpace(name)` reads the previous
  value and keeps its taint. At a use, the variable carries the taint of
  the last assignment whose block encloses the use, together with every
  later assignment in a nested block that does not end in `return`, a
  branch statement, or `panic`. So `name = filepath.Base(name)` clears it,
  an assignment inside an `if` adds to it, and an assignment in an
  early-return branch does not reach code after the branch. Loops are not
  followed back to their start.
- **Chain enders.** `filepath.Base` and `path.Base`, which drop every
  directory, and `path.Clean` or `filepath.Clean` of a concatenation whose
  leading constant is exactly `/` or `\`, when the result, possibly through
  `FromSlash` or `ToSlash`, is joined onto an untainted base: the
  `http.Dir` idiom, whose cleaned result cannot climb above the root.
  `Clean("/srv/files/"+name)` is reported, since a name such as
  `../../etc/passwd` still climbs out of `/srv/files`, and so is a bare
  `path.Clean("/"+name)` that is not joined onto a base, since it names a
  file from the filesystem root. `Base` and the multipart names can still
  be `..` or `.`, naming the base directory's parent or the base itself;
  the rule accepts that, and a caller that must not touch them has to
  reject those names.
- **Checks.** A check counts when it sits in a condition, or its result is
  assigned to a variable that a condition reads: `filepath.IsLocal`,
  `filepath.Localize`, `fs.ValidPath`, `filepath.Base(name)` or
  `path.Base(name)` compared with `==` or `!=` against the same `name`,
  `strings.Contains` with a constant containing `..`, and
  `strings.HasPrefix` on a value built by `Join`, `Clean`, `Rel`, `Abs`,
  or `EvalSymlinks`. `filepath.Rel` alone is not a check, because it
  returns a `../` path without an error for a target outside the base, and
  `strings.HasPrefix` of an uncleaned name with a constant `..` is not one
  either, because `a/../../x` passes it. The checked variable and the variables it was built from
  count as checked. `filepath.IsAbs` alone is not a check. An archive
  `Name` counts as checked when it is checked directly or flows into a
  checked variable; a tar `Linkname` needs a direct check, or a check on a
  variable built from it together with `filepath.IsAbs` on it.
- **Sinks.** The string path arguments of `os.Open`, `OpenFile`, `Create`,
  `ReadFile`, `WriteFile`, `ReadDir`, `Remove`, `RemoveAll`, `Mkdir`,
  `MkdirAll`, `Rename`, `Symlink`, `Link`, `Chmod`, `Chown`, `Lchown`,
  `Chtimes`, and `Truncate`, of `io/ioutil` `ReadFile`, `WriteFile`, and
  `ReadDir`, and the name argument of `http.ServeFile`. `ServeFile` itself
  rejects a request whose URL path contains `..`, so a name built only from
  the request path and joined onto an untainted base is not reported there;
  `ServeFile(w, r, r.URL.Path)` names a file from the filesystem root and is
  reported. Methods of `os.Root` confine every path and are not sinks.

The finding is on the sink argument, with message key `request-path` or
`archive-path`.

## Near Misses

Each has a fixture: names checked with `filepath.IsLocal`, `fs.ValidPath`,
`filepath.Base(name) != name`, `strings.Contains(name, "..")`, or
`strings.HasPrefix` of a `filepath.Rel` result; a joined path checked with
`strings.HasPrefix`; `filepath.Base` of the input, directly or by
reassignment; `path.Clean("/"+name)`; `ServeFile` of the request path or a
`PathValue` joined onto a base; a multipart upload's `Filename` and a
part's `FileName()`; a path opened through `os.Root`; `r.Method` and
`r.Context()`; a request the function creates itself as a client; zip and
tar entries checked with `filepath.IsLocal`; a tar symlink whose
`Linkname` is checked with `filepath.IsAbs` and whose resolved target is
checked with `strings.HasPrefix`, as Glippy's release extraction does;
entry names only collected; integers and booleans parsed from the request
and range keys over request values formatted into a path; a variable
assigned from the request only inside an early-return branch; and test
files.

Positives added by the review: a name guarded only by `filepath.IsAbs`; a
`strings.HasPrefix` on an uncleaned concatenation; a zip loop that skips
only `__MACOSX` entries; a tar symlink whose resolved target is checked but
whose `Linkname` is not checked with `IsAbs`; `ServeFile` of a query value
and of the raw `r.URL.Path`; `os.Chown`; and `ioutil.WriteFile`. The
second review added: self-reassignments through `strings.TrimSpace`,
`filepath.Join`, and `strings.TrimPrefix`, which must keep the taint;
`filepath.Clean("/srv/files/"+name)` and a bare `path.Clean("/"+name)`; a
name guarded only by `strings.HasPrefix(name, "..")`; a joined path whose
only check is the error of `filepath.Rel`; and a variable assigned from the
request inside an `if` that falls through to the file call.

## False-Positive Boundary

False positives arise when a check the rule does not know guards the path,
such as a custom allow list, a helper that validates and returns the name,
or a comparison against a set of known files, and when a source the rule
treats as untrusted is constrained elsewhere, such as a `PathValue` checked
by the router's pattern. Each needs a suppression with the reason.

False negatives: the analysis is flow-insensitive about checks, so a check
anywhere in the function counts even when it does not guard the file call,
and a reassignment later in a loop body that reaches the use on the next
iteration is not seen. A `.` or `..` that survives `Base` or a multipart
name is accepted.
Values stored in struct fields, returned from other functions, or read
through a request passed in a struct, a helper, or a context value are not
followed, nor are router parameters such as gorilla `mux.Vars` and
`chi.URLParam`. `Body` is not a path source, so a path decoded from a JSON
body is missed. An untrusted root passed to `os.DirFS` or `http.Dir` is not
seen.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported one finding with the first
version of the rule: Glippy's own `internal/release` extraction, which
creates a symlink from `header.Linkname` after checking it with
`filepath.IsAbs` and checking the resolved target with
`strings.HasPrefix(target, ".."+separator)`. The target comes from
`filepath.Clean`, so that check counts, and together with the direct
`IsAbs` check the `Linkname` counts as checked. A run with the
reviewed rule, per-assignment taint and the stricter checks, reports
nothing; no handler in the scanned code opens a request-supplied path.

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
