# Unchecked File Close Rule Admission, 2026-12-06

## Defect

A write to an `*os.File` copies data into the kernel. On a network file
system, and on some local file systems once the disk is full or a quota is
reached, the failure can be reported only by `close(2)`, which Go's
`(*os.File).Close` returns. After

```go
file, err := os.Create(path)
if err != nil {
	return err
}
defer file.Close()
_, err = file.Write(data)
return err
```

the function reports success when the data never reached the file. This is
part of DEVELOP-6619 under DEVELOP-6600.

## Sources

The `os` package documentation for `File.Close` and `File.Sync`, and the
`close(2)` manual page: "Not checking the return value of close() is a
common but nevertheless serious programming error. It is quite possible
that errors on a previous write(2) operation are reported only on the
final close() that releases the open file description", with NFS and disk
quota as the examples.

## Existing Coverage

`unchecked-writer-error` covers `Flush` and `Close` of exact standard-library
buffered, compressed, archive, multipart and encoded writers, not
`*os.File`. The opt-in `discarded-error` reports call statements that
discard an error, but not deferred calls. Extending `unchecked-writer-error`
was considered: its contract is about writers whose pending data or framing
only `Flush` or `Close` emits, and its exclusions follow writer chains into
in-memory sinks, none of which applies to a file. A separate rule keeps both
contracts simple.

## Contract

Outside test files, within one top-level function including its function
literals, the rule reports the first discarded `Close` of a local variable
assigned directly from `os.Create`, `os.CreateTemp` or `os.OpenFile` with a
constant flag that includes `os.O_WRONLY`, `os.O_RDWR`, `os.O_APPEND` or
`os.O_CREATE`, when:

- the function writes to the file, by a `Write`, `WriteString`, `WriteAt`
  or `ReadFrom` call or by passing it to another call, such as `io.Copy`,
  `bufio.NewWriter` or `fmt.Fprintf`;
- no `Close` or `Sync` call on it in the function has its result used;
- the variable is not returned, stored, copied, reassigned, used as a
  method value or otherwise let out of the function's sight.

A `Close` is discarded when it is deferred, run as a statement or as a
goroutine, or assigned only to blank identifiers, including inside a
deferred function literal. A discarded `Close` in the body of an `if` or a
case, directly followed by a return whose last result is not `nil`, is on
a failing path that already returns an error and is not reported. A file
opened at a constant path under `/dev/`, such as `/dev/stderr`, is not
followed, because a device buffers nothing that `Close` could fail to
write.

## Near Misses

Each has a fixture: an explicit `return file.Close()`, a deferred `Close`
kept as a safety net beside a checked `Close`, a checked `Sync`, a file
opened read-only, a file never written, a file returned to the caller, a
file stored in a map, a non-constant `os.OpenFile` flag, a reassigned file
variable, a file used through a method value or copied into another
variable, discarded closes before error returns in an `if` body and in a
`select` case, and `/dev/stderr`.

Positives: a deferred `Close`, a `Close` statement, `_ = file.Close()`, a
deferred function literal over `os.CreateTemp` written through `bufio`, a
`var` declaration, two files in one function, a `Close` statement before
`return nil`, before falling off the end, before a bare return, and before
a non-return statement in an error branch, and a deferred `Close` guarded
by `file != nil`.

## False-Positive Boundary

A checked `Close` or `Sync` anywhere in the function accepts every
discarded `Close` of that file without checking that it runs on every
successful path. A file passed to a helper that closes it and returns the
error, such as `return finish(file)`, still counts as written, so a
discarded `Close` elsewhere in the function is reported unless it is on a
failing path.

## Frequency And Dogfood

A read-only run on 2026-12-06 over every module in the monorepo and golib at
any depth, 268 modules including Glippy, finds no reports outside test
files, so the rule is preventive. The first form of the rule reported three
sites, none a defect, and the contract above was narrowed to drop them:

- two `_ = file.Close()` calls in the CSV writers of
  `go-concurrency-limit/benchmarks/comparison/cmd/report/main.go`, each in
  the error branch after a failed write that returns that error, now
  accepted as a failing path;
- a deferred `Close` of `/dev/stderr` reopened in
  `mono/apps/postal/cmd/postal-legacy-migrate/progress.go`, where a device
  buffers nothing, now not followed.

## Preset

A discarded `Close` of a file the function wrote, on a path that returns
success, loses the only report of a failed write, so every report is a
real defect that ordinary disks hide and network file systems and full
disks expose. The rule joins the `suspicious` preset, which the `strict`
and `pedantic` profiles enable.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify `os` functions and file variables. It
reads whole files, skips generated files, test files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Returning the `Close` error from a deferred call needs a named result
or a different function structure.
