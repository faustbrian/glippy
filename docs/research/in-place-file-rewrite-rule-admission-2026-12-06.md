# In-Place File Rewrite Rule Admission, 2026-12-06

## Defect

`os.WriteFile`, `os.Create` and `os.OpenFile` with `os.O_TRUNC` truncate
the file before writing it. If the process dies, the machine loses power or
the disk fills between the truncation and the last write, a state or
configuration file is left empty or half written, and the next start reads
nothing or garbage. Writing a temporary file in the same directory, syncing
it and renaming it over the original replaces the file atomically, because
`rename(2)` within one file system is atomic. This is part of DEVELOP-6619
under DEVELOP-6600.

## Sources

The `os` package documentation for `WriteFile` ("WriteFile writes data to
the named file, creating it if necessary. If the file does not exist,
WriteFile creates it with permissions perm (before umask); otherwise
WriteFile truncates it before writing"), `Create` and `Rename`, and the
`rename(2)` manual page on atomic replacement.

## Existing Coverage

No Glippy rule, `go vet` analyzer or Staticcheck check reports in-place
rewrites.

## Contract

Outside test files, the rule reports `os.WriteFile`, `os.Create`, and
`os.OpenFile` with a constant flag that includes `os.O_TRUNC`, when any
file of the same package also reads that path with `os.ReadFile`,
`os.Open`, or `os.OpenFile` with a constant flag that is neither
write-only nor truncating, with flag values from the analyzed platform's
`os` package. Two path arguments are the same when both are the same
constant text, name the same variable or constant, or select the same
fields in the same order from the same variable or from receivers of the
same named type. A read-modify-write of one parameter
matches, and so does `s.path` read in one method and written in another,
while `from.Path` and `to.Path`, `p.in.Path` and `p.out.Path`, or
`items[i].Path` and `items[j].Path`, do not.

## Near Misses

Each has a fixture: a write to a path the package never reads, an append
with `os.O_APPEND` and no `os.O_TRUNC`, a write to another function's
parameter of the same name, paths built by `filepath.Join`, a write-only
`os.OpenFile` with no read of its path, a non-constant `os.OpenFile` flag,
a temporary file written and renamed over the original, the same field of
two different variables, the same field reached through two different
fields of one receiver type or one variable, fields of two indexed
elements, and fields of two call results.

Positives: `os.WriteFile` of a constant read with `os.ReadFile`,
`os.Create` of a package variable read with `os.Open`, a truncating
`os.OpenFile` of a struct field read with a read-only `os.OpenFile` in
another method of the same type, a read-modify-write of one parameter, the
same field of one variable read through a dereference, a nested field of
pointer receivers, and the same flags on linux, darwin and windows.

## False-Positive Boundary

A file the program can safely lose or regenerate, such as a cache or a
report, is reported when the package also reads it. A rewrite that first
renames the original away as a backup is still reported. Reads and writes
through `os.Root`, `io/fs` or helper functions, and paths built by
`filepath.Join`, selected through an index, a call or a package-qualified
variable, or passed through other functions, are not matched.
Helpers in the style of renameio write a temporary file and rename it, so
they never call these functions on the original path and are not reported.

## Frequency And Dogfood

A read-only run on 2026-12-06 over every module in the monorepo and golib at
any depth, 268 modules including Glippy, finds no reports outside test
files. The first form of the rule reported one site, the `writeJSON` helper
in `mono/apps/track/cmd/track-rpc-benchmark/main.go`, because its own
truncating `os.OpenFile` counted as a read of the same parameter. Reads now
exclude write-only and truncating opens, which removed it. The rule is
preventive.

## Preset

Many in-place writes are deliberate: reports, caches and files the program
regenerates, so the rule reports code that is not always wrong. Under the
rule admission policy it joins the opt-in `restriction` preset for code
whose state and configuration files must survive a crash.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify `os` functions and path objects, and it
reads the syntax of the whole package to find reads. It skips generated
files, test files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

None. The temporary file's location, permissions and sync policy are
program decisions.
