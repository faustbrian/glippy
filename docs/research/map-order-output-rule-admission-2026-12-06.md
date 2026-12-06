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

Both rules visit `range` statements over a map and report the range
expression when the loop body, outside function literals, writes to a sink
whose root variable is declared outside the range statement, or is a
package-level variable of another package:

- `map-order-hash`: `Write` or `WriteString` on a value whose method set
  has `Sum`, `Reset` and `BlockSize`, such as a `hash.Hash`, a
  `*sha256.digest` or a type of the package's own, and `fmt.Fprint`,
  `Fprintf` and `Fprintln` to one;
- `map-order-output`: writes to a `*strings.Builder` or `*bytes.Buffer`,
  `fmt.Fprint`, `Fprintf` and `Fprintln` to one, `Encode`,
  `EncodeElement` and `EncodeToken` on `encoding/json`, `encoding/gob` and
  `encoding/xml` encoders, and `Write` on an `encoding/csv` writer.

One finding is reported per loop, naming the first sink found.

## Near Misses

Each has a fixture: ranging over sorted keys or a slice, a builder
declared inside the loop, a write in a goroutine's function literal, other
`io.Writer` values such as a parameter, an interface literal and
`os.Stdout`, a builder returned by a call, `fmt.Println`, calls without a
sink and non-writing methods such as `Reset` and `Len`.

## False-Positive Boundary

A map that holds at most one entry, or a loop whose writes are guarded so
that only one entry is ever written, is deterministic but still reported.
For `map-order-output`, text meant for people, such as an error message or
a log line, may not care about order; that is why it is opt-in. A hash
never ignores order, so `map-order-hash` keeps no such boundary.

## Frequency And Classification

A read-only run of the first, combined version of the rule over the 263 Go
modules under the application monorepo's `apps` and `~/Developer/golib`:

```sh
glippy lint --only=map-order-output --reporter=short ./...   # in each module directory
```

found no report. A search for loops that write to builders or hashes,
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
