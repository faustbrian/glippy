# Decompression Without Limit Rule Admission, 2026-12-05

This record covers two rules: the opt-in `decompression-without-limit` and
its narrow suspicious form, `decompressed-request-body-without-limit`.

## Problem

A few kilobytes of gzip, zlib, flate, bzip2, LZW or zip input can expand
into gigabytes. Reading a decompressor to the end with `io.Copy`, `io.ReadAll` or a
decoder lets the input choose how much memory or disk the process uses, a
decompression bomb. A comment on DEVELOP-6601 added this candidate, with
gosec G110 as the comparison.

## Existing Coverage

No glippy rule follows decompressors. gosec G110 reports `io.Copy` and
`io.CopyBuffer` from `compress` readers and from `archive/zip` and
`archive/tar` readers.

## Contract

Both rules look for `io.Copy` and `io.CopyBuffer` to any destination except
`io.Discard` and an `http.ResponseWriter`, `io.ReadAll`, `ioutil.ReadAll`,
`json.NewDecoder`, `xml.NewDecoder` and `bytes.Buffer.ReadFrom` whose reader
is a decompressor: a call to `NewReader` in `compress/gzip`, `compress/zlib`,
`compress/flate`, `compress/bzip2` or `compress/lzw`, `NewReaderDict` in
`compress/zlib` or `compress/flate`, or `archive/zip` `File.Open` or
`Reader.Open`. The decompressor may be written inline, wrapped by `bufio`,
`io.NopCloser` or `io.TeeReader`, or held in a local variable assigned once
in the same function. `io.LimitReader`, `http.MaxBytesReader` and an
`&io.LimitedReader{...}` literal around it are limits.

- `decompressed-request-body-without-limit`, in `suspicious`, reports such a
  read when the decompressor's source is the `Body` field of an
  `*http.Request`, directly or through a local variable assigned once from
  it, looking through every wrapper and limit on the source.
- `decompression-without-limit`, in `restriction`, reports every other such
  read, so a call site is reported by at most one of the two.

## Decisions

- The narrow form. A client controls a request body completely, so a
  decompressed request body read without a limit is a defect, not a
  judgement call. A `MaxBytesReader` on the compressed body does not bound
  the decompressed output, so neither a limit on the source nor a reassigned
  `request.Body` exempts the read.
- Response bodies were considered as a second narrow form and rejected: a
  request-built URL does not make the host untrusted. Only a host the client
  controls, through server-side request forgery, makes a response hostile,
  and proving that needs taint tracking across functions. Response-body
  decompression stays in the opt-in rule.
- The opt-in rule does not check the source, so trusted input such as an
  embedded asset is reported; a project decides whether its decompressed
  inputs are trusted.
- A variable assigned more than once is not followed, so a decompressor later
  replaced by a limited reader is not reported. Assignments inside function
  literals count, and a variable whose address is taken is not followed,
  since code elsewhere may replace it. A declaration without values does not
  count as an assignment.
- `io.Discard` and an `http.ResponseWriter` as the destination are not
  reported; they cost CPU but hold no memory or disk.
- Readers passed to helpers or stored in fields are not followed.
  `archive/tar` readers are not decompressors: a tar entry's size is in its
  header. Third-party decompressors such as `github.com/klauspost/compress`,
  `github.com/andybalholm/brotli` and `github.com/ulikunitz/xz` are not
  recognized.
- Test files are excluded, as in `unbounded-body-read`.

## Sources

- gosec G110, "potential DoS vulnerability via decompression bomb".
- `compress/gzip`, `compress/zlib`, `compress/flate`, `compress/bzip2` and
  `compress/lzw` documentation, none of which bounds output size.

## Fixture

`internal/rulecatalog/unbounded_read_test.go`.

Positives for `decompression-without-limit`: `io.Copy` from a gzip reader
variable into a file, `io.ReadAll` of a zlib reader, a JSON decoder on a flate
reader declared with `var`, `io.CopyBuffer` from an inline bzip2 reader,
`bytes.Buffer.ReadFrom` of an inline LZW reader, `io.Copy` from a zip
`File.Open` entry, `io.ReadAll` of a zip `Reader.Open` file, and a gzip reader
read through a `bufio` reader and through `io.NopCloser`.

Positives for `decompressed-request-body-without-limit`: a JSON decoder on a
gzip reader of `request.Body`, `io.ReadAll` of a zlib reader of a local copy
of the body, and a gzip reader whose source is a `MaxBytesReader` after the
body was reassigned to one.

Near misses: a read through `io.LimitReader`, a drain into `io.Discard`, a
variable reassigned to a limited reader, directly, in a closure or through a
pointer passed to a helper, a plain string reader, a field read
from the gzip header, reads in a `_test.go` file, a limited read of a
decompressed request body, and a decompressed response body, which only the
opt-in rule reports.

## False-Positive Boundary

A report is not a defect when the compressed input is trusted, such as an
asset embedded in the binary. Within its contract the rule reports only reads
that consume a decompressor without a limit.

## Frequency, Cost, And Dogfood

A read-only run over all 12 modules in the application monorepo and all 256
golib modules, at any depth, with test files excluded, found two reports for
`decompression-without-limit`:

| Location | Class |
| --- | --- |
| `mono/apps/mcp/internal/commodity/commodity.go:200` | intended: decompresses an embedded data bundle |
| `golib/go-ecma-regexp/internal/cmd/unicodegen/main.go:186` | intended: a developer-run code generator reads the entries of a Unicode data archive |

`decompressed-request-body-without-limit` found no reports: no handler in the
corpus decompresses a request body, and `mono/apps/document`, whose handlers
read request bodies, rejects any `Content-Encoding` at
`internal/adapter/httpapi/handler.go:220`. `mono/apps/forex` and
`golib/go-http-client` already bound their decompressed reads, through a
bounded read helper and a limited decompression body.

Eight modules reported load errors in that checkout because of in-progress
cross-module changes. In `go-identity/oauth`, `go-identity/http/scim`,
`go-identity/http/session`, `go-identity/risk/postgres` and `go-passkey` only
the test package failed, so production code was analyzed.
`go-identity/apikey/postgres`, `go-identity/reference` and
`go-library-tools/release/compatibility-consumer` did not load; none of them
reads an HTTP body or decompresses.

## Preset

`decompressed-request-body-without-limit` joins `suspicious`, which the
`strict` and `pedantic` profiles enable. `decompression-without-limit` joins
`restriction`, because decompressing trusted data without a limit is not
wrong. A project that decompresses other untrusted input enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits files, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

These are new rules in the `suspicious` and `restriction` presets. Neither
changes the `default` preset or the `default` or `recommended` profiles, so
this is a minor change.
