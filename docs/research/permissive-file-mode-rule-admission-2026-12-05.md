# Permissive File Mode Rule Admission, 2026-12-05

## Candidate

DEVELOP-6609 asked for permissive file modes: files and directories created
world-writable, and secrets created world-readable. gosec reports creation
and permission changes wider than `0o600` for files and `0o750` for
directories as G301, G302, and G306. `world-writable-chmod` covers the
unambiguous case, a `Chmod` that grants others write access. This record
covers gosec's broader contract.

## Why Restriction

Go's convention is to pass `0o666` for files and `0o777` for directories and
let the process umask narrow them; `os.Create` does exactly that. Files that
are meant to be read by others, such as generated source, documentation, and
release artifacts, use `0o644` and `0o755`. A call site does not say whether
the file holds a secret, so no default-reachable rule can report a wide mode
soundly. A service that must keep everything it writes private, because it
shares a host or a volume, can still require owner-only modes everywhere.
That is a policy choice, so the rule is an opt-in `restriction` rule,
enabled only by its exact ID. Detecting secrets specifically by path or
variable name is not sound and is not attempted; requiring owner-only files
everywhere covers that risk for the code that opts in.

## Contract

The rule reports a constant mode that grants group or other users a
permission bit outside:

- `0o600` for `os.WriteFile`, `io/ioutil.WriteFile` (which gosec G306 also
  covers), `os.OpenFile`, `os.Chmod`, `(*os.File).Chmod`, and the
  `(*os.Root)` methods of the same names; and
- `0o750` for `os.Mkdir`, `os.MkdirAll`, and the matching `(*os.Root)`
  methods.

The owner's bits are not compared, so `0o700` for an owner-only executable
is not reported. `Chmod` cannot tell a file from a directory, so it is held
to `0o600` and its message says "mode" rather than "file mode"; a directory
that needs `0o750` needs a suppression. `OpenFile` with a constant flag that
lacks `os.O_CREATE` is not reported, because its mode is used only when it
creates the file. The finding is on the mode argument, with message keys
`permissive-file-mode`, `permissive-directory-mode`, and `permissive-mode`
for `Chmod`.

`world-writable-chmod` reports a `Chmod` whose mode has the others-write
bit, so enabling both rules reports such a call twice.

## Near Misses

Each has a fixture: `0o600`, `0o400`, `0o700` for a file, and `0o750` and
`0o700` for a directory;
modes computed at run time; `os.Create` and `os.CreateTemp`, which take no
mode; `OpenFile` with `os.O_RDONLY` or `os.O_WRONLY|os.O_APPEND`; and test
files.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported 24 findings, none in the
applications. One, `go-library-tools` writing a downloaded link checker as
`0o700`, is owner-only and led to comparing only group and other bits; the
other 23 remain:

| Where | Count | Classification |
| --- | ---: | --- |
| Glippy corpus runner and release tooling | 13 | release artifacts and corpus checkouts meant to be readable, `0o755` directories and an executable |
| Generators: Glippy rule docs, `go-cli` reference, `go-ecma-regexp` Unicode tables, `go-library-tools` schemas, `go-openapi` model generator and spec matrix, `go-service` platform fixture | 8 | generated public files |
| `go-concurrency-limit` benchmark report | 2 | public report |

Every finding is a developer tool writing output meant to be shared, which
is the legitimate use that keeps the rule out of the default-reachable
presets. The applications already write owner-only modes.

## Preset

`restriction`, with the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the callee and the constant mode. It visits calls,
skips test files, generated files, and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Narrowing a mode can break the readers the file was written for.

## Compatibility

New opt-in rule. No profile or default-reachable preset includes it, so it
is a minor change.
