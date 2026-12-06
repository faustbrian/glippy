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
opened by `os.Create`, `os.CreateTemp` or `os.OpenFile` with a constant
flag that includes `os.O_WRONLY`, `os.O_RDWR`, `os.O_APPEND` or
`os.O_CREATE`, read from the analyzed platform's `os` package because the
values differ between platforms. The variable may be declared by the
opening `:=` or `var`, or declared first and opened by `f, err =
os.Create(path)`. It is reported when:

- the function writes to the file, by a `Write`, `WriteString`, `WriteAt`
  or `ReadFrom` call, or by passing it to a parameter of an interface type
  with the `io.Writer` `Write` method, such as `io.Copy(file, source)`,
  `bufio.NewWriter(file)` or `fmt.Fprintf(file, ...)`; opening for writing
  alone is not a write;
- no `Close` or `Sync` call on it in the function has its result used;
- the variable is not returned, stored, copied, reassigned after it was
  opened, used as a method value, converted, given to a builtin such as
  `append`, passed to an `*os.File` parameter, which may lock, read, keep
  or close it, or to any other parameter, such as the `io.Reader` of
  `io.ReadAll`, `json.NewDecoder` or the source of `io.Copy`, or passed
  to a call whose result is returned or stored outside a local variable,
  such as `return newSink(file), nil`, or kept in a local that is later
  returned, stored or copied, as in `sink := newSink(file)` followed by
  `return sink, nil`.

A `Close` is discarded when it is deferred, run as a statement or as a
goroutine, or assigned only to blank identifiers, including inside a
deferred function literal. A discarded `Close` in the body of
`if err != nil` or the `else` of `if err == nil`, for any error-typed
expression, is on a failing path and is not reported; this covers a
deferred cleanup that closes the file only when the function fails. A
discarded `Close` in the body or `else` of another `if`, or in a case, is
on a failing path too when a later statement there returns a non-nil last
result from a function whose last result is an `error`, or calls `panic`,
`os.Exit` or a `log` `Fatal` or `Panic` function. A file opened at a
constant path under `/dev/`, such as `/dev/stderr`, is not followed,
because a device buffers nothing that `Close` could fail to write.

## Near Misses

Each has a fixture: an explicit `return file.Close()`, a deferred `Close`
kept as a safety net beside a checked `Close`, a checked `Sync`, a file
opened read-only, a file never written, a file opened with
`os.O_RDWR|os.O_CREATE` and only read by `io.ReadAll`, read by
`json.NewDecoder`, copied out by `io.Copy` or passed to an `*os.File`
locking helper, a file returned, stored in a map, wrapped by `return
newSink(file), nil` or by a local sink that is returned, held in a field
through `bufio.NewWriter` directly or through a local writer, converted
to `io.Writer`, appended to a slice or passed spread in a slice literal, a
non-constant `os.OpenFile` flag, a file reopened into the same variable, a
method value, a copy into another variable, and discarded closes on
failing paths: in the body of `if err != nil`, including a deferred
cleanup after the file was handed to a sink kept in a local variable, in
the `else` of `if err == nil`, before a non-nil return after other
statements in the `else` of another `if` and in a `select` case, inside
a function literal, and before `os.Exit` and `panic`. `/dev/stderr` is
not followed. The flags are checked against linux, darwin and windows
targets.

Positives: a deferred `Close`, a `Close` statement, `_ = file.Close()`, a
deferred function literal over `os.CreateTemp` written through `bufio`, a
`var` declaration, a variable declared first and opened by assignment, two
files in one function, a file passed to a variadic `io.Writer` parameter
or nested inside another call's arguments, a `Close` statement before
`return nil`, before falling off the end and before a bare return, a
`Close` in the `else` of another `if` before `return nil`, or before
`return -1` in a function that returns no error, a `Close` in a `switch`
init, and a deferred `Close` guarded by `file != nil`.

## False-Positive Boundary

A checked `Close` or `Sync` anywhere in the function accepts every
discarded `Close` of that file without checking that it runs on every
successful path. A file passed to an `*os.File` parameter escapes, so a
helper that writes it, such as `writeHeader(file)`, hides a discarded
`Close` elsewhere in the function. A file that only an `io.Writer`
parameter writes counts as written even when the writer is never
flushed.

## Frequency And Dogfood

A read-only run on 2026-12-06 over every module in the monorepo and golib at
any depth, 268 modules including Glippy, finds no reports outside test
files, so the rule is preventive. The first form of the rule reported three
sites, none a defect, and the contract above was narrowed to drop them:

- two `_ = file.Close()` calls in the CSV writers of
  `go-concurrency-limit/benchmarks/comparison/cmd/report/main.go`, each in
  the error branch after a failed write that returns that error, now
  accepted as a failing path, and passed to a helper that also closes it,
  now an escape;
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
