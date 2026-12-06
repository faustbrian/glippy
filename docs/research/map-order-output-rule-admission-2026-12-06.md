# Map Order Output Rule Admission, 2026-12-06

## Defect

Go randomizes the iteration order of a map on every `range`. A loop that
writes each entry to a sink declared outside the loop produces different
bytes on every run for the same map:

```go
var key strings.Builder
for name, value := range headers {
	fmt.Fprintf(&key, "%s=%s;", name, value)
}
```

A cache key built this way misses, a golden file or ETag changes, a
signature or checksum does not match, and a serialized payload differs
between replicas. The
[Go specification](https://go.dev/ref/spec#For_range) leaves the order
unspecified, and the runtime randomizes it on purpose. This is
DEVELOP-6607's third candidate, part of DEVELOP-6600. It ships as two
rules: `map-order-hash` for hashes and `map-order-output` for builders,
buffers and encoders.

## Existing Coverage

No Glippy rule reported this.

## Contract

Both rules visit `range` statements over a map, directly or through
`maps.All`, `maps.Keys` or `maps.Values`, and report the range expression.
Writes count only in the loop body outside function literals, and only to
a sink whose root variable is declared outside the range statement or is
another package's variable. A sink is identified by its full path, its root
variable and the fields selected from it, so `s.log` and `s.payload` are
different sinks, and a sink that the loop resets for each entry is skipped:
a `Reset` of a builder, buffer or hash, or an assignment to a `[]byte` of
`x[:0]` or of a value that does not mention it, such as `nil`, a fresh
literal or `make`.

`map-order-output` reports a write, not reset per entry, to a
`*strings.Builder` or `*bytes.Buffer`, through its own methods or `fmt.Fprint`, `Fprintf`,
`Fprintln`, `io.WriteString` or `binary.Write`; `Encode`, `EncodeElement`
or `EncodeToken` on an `encoding/json`, `encoding/gob` or `encoding/xml`
encoder; or `Write` on an `encoding/csv` writer.

`map-order-hash` reports two shapes:

- a hash fed across entries: `Write` or `WriteString` on a value whose
  method set has `Sum`, `Reset` and `BlockSize`, or one of the functions
  above writing to it, unless the hash is an element of a slice, array or
  map (a hash per entry) or the loop calls `Reset` on it (each entry hashed
  on its own, as in sharding or per-entry digests). `Sum`, `Sum32` and
  `Sum64` without `Reset` read a digest of every entry written so far, so a
  loop that folds them, such as `acc ^= h.Sum64()`, is reported;
- a buffer built in map order that the function then digests or signs: a
  builder or buffer written in the loop, or a `[]byte` variable that the
  loop assigns from its own contents, as in `x = append(x, ...)`,
  `x = strconv.AppendInt(x, ...)` or `x, err = encode(x)`, when a call after
  the loop in the same function, before any `Reset` of the sink or
  assignment to it of a value not built from it, passes an expression that
  mentions the sink by its full path to a `Sum` function of `crypto/md5`,
  `crypto/sha1`, `crypto/sha256`, `crypto/sha512` or `crypto/sha3`, to
  `Write` on a hash, or to `ed25519.Sign`, `rsa.SignPKCS1v15`,
  `rsa.SignPSS`, `ecdsa.Sign` or `ecdsa.SignASN1`.

One finding is reported per loop, and the buffer finding names the sink as
written, such as `s.log`. Each rule uses its own ID as its message key.

## Near Misses

Each has a fixture: ranging over sorted keys or a slice, including the
rule's own sorted-keys example feeding `ed25519.Sign`, a builder declared
inside the loop, a builder reset for each entry and stored per key, a write
in a goroutine's function literal, other `io.Writer` values such as a
parameter, an interface literal and `os.Stdout`, a builder returned by a
call, `fmt.Println`, and calls without a sink. For `map-order-hash`: a hash
reset for each entry, a map of hashes indexed per entry, a hash created per
entry, a buffer reset and signed per entry, a `[]byte` truncated per entry
and digested inside the loop,
a buffer digested before the loop, a buffer never digested, a digest of
something else, a buffer reset and rebuilt in sorted order before it is
signed, a `[]byte` replaced before it is digested, and a method that builds `s.log` in map order but
signs `s.payload`. Positives include a `[]byte` rebuilt through a call that
takes it, a canonical form built with `strconv.AppendQuote` and
`strconv.AppendInt` and then hashed, a trailer appended after the loop before
signing, `io.WriteString` and `binary.Write`
into builders, buffers and hashes, ranges over `maps.All`, `maps.Keys` and
`maps.Values`, `acc ^= h.Sum64()` and appending `h.Sum(nil)` without
`Reset`, and `s.log` built in map order and signed.

## False-Positive Boundary

A map that holds at most one entry, or a loop whose writes are guarded so
that only one entry is ever written, is deterministic but still reported.
For `map-order-output`, text meant for people, such as an error message or
a log line, may not care about order; that is why it is opt-in. For
`map-order-hash`, a hash written across entries depends on their order,
but per-entry hashing does not, and the rule skips the per-entry shapes it
can see: a `Reset` of the hash in the loop, or one hash per entry. Per-entry
digests of reset hashes combined afterwards in an order-dependent way, such
as by appending them to a slice, are a missed case, and so is a digest after
the loop of a buffer reset per entry, which sees only the last entry. The buffer flow is
followed only within one function.

## Frequency And Classification

Read-only runs of each rule at the final head over the 263 Go modules
under the application monorepo's `apps` and `~/Developer/golib`, one rule
at a time:

```sh
glippy lint --only=map-order-hash --reporter=short ./...     # in each module directory
glippy lint --only=map-order-output --reporter=short ./...   # in each module directory
```

found no report for either rule. A search for loops that write to
builders or hashes,
`rg -U 'range [^\n]*\{\n[^\n]*(\.WriteString|Fprintf\(&|h\.Write)'`,
found only loops over slices and arrays: these code bases already sort map
keys before writing them. Hit runs with zero results confirm precision
here, not frequency.

## Preset

`map-order-hash` joins the `suspicious` preset, which the `strict` and
`pedantic` profiles enable: feeding a hash in map order is wrong whenever
the map has two or more entries. `map-order-output` joins the opt-in
`restriction` preset, because unordered text for people is legitimate.

## Tier, Generated Files, Versions, And Suppressions

Both rules need types. They visit `range` statements, skip generated files
and packages with type errors, support Go 1.25 and later, and honor
ordinary suppressions.

## Fix

None: the sort order of the keys is a design decision.

## Compatibility

`map-order-hash` is a new rule in the `suspicious` preset; the `strict`
and `pedantic` profiles now include it. `map-order-output` is a new rule in
the `restriction` preset, which no profile enables. Neither changes the
`default` preset or the `default` or `recommended` profiles, so this is a
minor change.
