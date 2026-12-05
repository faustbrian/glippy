# Decompression Without Limit Rule Admission, 2026-12-05

## Problem

A few kilobytes of gzip, zlib, flate, bzip2 or LZW input can expand into
gigabytes. Reading a decompressor to the end with `io.Copy`, `io.ReadAll` or a
decoder lets the input choose how much memory or disk the process uses, a
decompression bomb. A comment on DEVELOP-6601 added this candidate, with
gosec G110 as the comparison.

## Existing Coverage

No glippy rule follows decompressors. gosec G110 reports `io.Copy` and
`io.CopyBuffer` from a decompression reader.

## Contract

The rule `decompression-without-limit` reports `io.Copy` and `io.CopyBuffer`
to any destination except `io.Discard`, `io.ReadAll`, `ioutil.ReadAll`,
`json.NewDecoder`, `xml.NewDecoder` and `bytes.Buffer.ReadFrom` when the
reader is a decompressor: a call to `NewReader` in `compress/gzip`,
`compress/zlib`, `compress/flate`, `compress/bzip2` or `compress/lzw`, or
`NewReaderDict` in `compress/zlib` or `compress/flate`, written inline or
through a local variable assigned once from that call in the same function.

## Decisions

- The source of the compressed data is not checked. A decompressor over a
  network body is the dangerous case, but tracing every reader back to the
  network would need value flow across functions; reporting every
  decompressor read keeps the rule sound and simple, and the opt-in preset
  lets a project decide.
- A variable assigned more than once is not followed, so a decompressor later
  replaced by a limited reader is not reported.
- `io.Discard` as the destination is not reported; it costs CPU but holds no
  memory or disk.
- Readers passed to helpers, stored in fields or wrapped by other readers,
  such as `tar.NewReader`, are not followed.
- Test files are excluded, as in `unbounded-body-read`.

## Sources

- gosec G110, "potential DoS vulnerability via decompression bomb".
- `compress/gzip`, `compress/zlib`, `compress/flate`, `compress/bzip2` and
  `compress/lzw` documentation, none of which bounds output size.

## Fixture

`internal/rulecatalog/unbounded_read_test.go`.

Positives: `io.Copy` from a gzip reader variable into a file, `io.ReadAll` of a
zlib reader, a JSON decoder on a flate reader declared with `var`,
`io.CopyBuffer` from an inline bzip2 reader, and `bytes.Buffer.ReadFrom` of an
inline LZW reader.

Near misses: a read through `io.LimitReader`, a drain into `io.Discard`, a
variable reassigned to a limited reader, a plain string reader, a field read
from the gzip header, and reads in a `_test.go` file.

## False-Positive Boundary

A report is not a defect when the compressed input is trusted, such as an
asset embedded in the binary. Within its contract the rule reports only reads
that consume a decompressor without a limit.

## Frequency, Cost, And Dogfood

A read-only run over the 12 modules in the application monorepo and the 139
golib modules, with test files excluded, found one report:

| Location | Class |
| --- | --- |
| `mono/apps/mcp/internal/commodity/commodity.go:200` | intended: decompresses an embedded data bundle |

`mono/apps/forex` and `golib/go-http-client` already bound their
decompressed reads, through a bounded read helper and a limited decompression
body. With test files included the run found eight more reports, all in
tests. Three golib modules did not load in that checkout because of
in-progress cross-module changes: `go-identity/oauth`,
`go-identity/reference` and `go-passkey`.

## Preset

The rule joins `restriction`, because decompressing trusted data without a
limit is not wrong. A project that decompresses untrusted input enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits files, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
