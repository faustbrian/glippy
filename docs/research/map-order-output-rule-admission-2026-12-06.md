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
`x[:0]`, of `append(x[:0], ...)` whose appended values do not mention
it, or of a value that does not mention it, such as `nil`, a fresh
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
  `x = strconv.AppendInt(x, ...)` or `x, err = encode(x)`, when a call
  that can run after the loop in the same function, as the 2026-12-13
  section on reachable digests describes, before any `Reset` of the
  sink or assignment to it of a value not built from it, passes an
  expression that mentions the sink by its full path to a `Sum` function
  of `crypto/md5`, `crypto/sha1`, `crypto/sha256`, `crypto/sha512` or
  `crypto/sha3`, to `Write` on a hash, or to `ed25519.Sign`,
  `rsa.SignPKCS1v15`, `rsa.SignPSS`, `ecdsa.Sign` or `ecdsa.SignASN1`.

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
as by appending them to a slice, are a missed case. A digest after the loop
of a buffer reset per entry is reported since 2026-12-13, as the section of
that date describes. The buffer flow is followed only within one function.
Since 2026-12-13 a digest is followed only where control can reach it
after the loop, not in the function literals of `defer` and `go`
statements, while resets are searched more widely, as the section on
reachable digests describes.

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

## 2026-12-13: Last-Entry Digests And JSON Map Keys

DEVELOP-6723 item C14 listed two missed cases for the map-order rules.

### Digest after a loop that resets its buffer per entry

`map-order-hash` now reports a buffer that the loop resets for each
entry when the function digests or signs it after the loop:

```go
var buf bytes.Buffer
for k, v := range m {
	buf.Reset()
	buf.WriteString(k)
	buf.WriteString(v)
}
sum := sha256.Sum256(buf.Bytes())
```

After the loop the buffer holds only the entry written last, and which
entry that is depends on the iteration order. The message says so: "this
map range resets buf for each entry, so after the loop it holds only the
last entry in iteration order, and sha256.Sum256 then digests it". The
reset is a `Reset` of a builder or buffer, or an assignment to a
`[]byte` of a value not built from it, such as `line = line[:0]`.

It is reported only when what the buffer holds after the loop is
decided by the entry the loop reached last. Each of these conditions
removes a deterministic shape:

- The last reset must be a statement of the loop body itself, not one
  inside an `if`, `switch` or inner block. A reset under a condition
  picks a chosen entry: a loop that runs `best.Reset()` and
  `best.Write(data)` only under `if version > latest` keeps the entry
  with the highest key whatever the order.
- No `continue` aimed at this loop may come before that reset, and no
  labeled `continue` may appear anywhere in the body. A guard such as
  `if version <= top { continue }` before an unconditional reset picks
  the same chosen entry, and a labeled `continue` to an outer loop
  leaves the map loop at a chosen entry. A `continue` after the reset
  still counts as a positive, because an entry that skips its write
  leaves the buffer empty only when it comes last.
- A write to the buffer must follow the last reset in the body. A loop
  that writes and then resets leaves the buffer empty.
- That write must mention the range's key or value, or a variable that
  the loop defines from them with `:=`, `var` or a nested `range`. A
  write of the same text for every entry, such as a local `sep := ","`,
  gives the same buffer whichever entry is last. A key or value assigned
  with `=` to an outer variable counts.
- The body must not leave the loop early: no `goto`, no labeled `break`,
  and no unlabeled `break` outside a nested loop, `switch` or `select`.
  A loop that breaks at a chosen entry, such as
  `if k == "id" { break }`, leaves that entry in the buffer. The rule
  cannot tell a chosen entry from the first one reached, so it skips any
  early exit. A `return` in the loop does not count, because the digest
  after the loop runs only when the loop finished.

These conditions accept some missed cases: a reset under a condition
that holds for every entry, a `continue` guard that never fires, and a
write of a value derived from the entry through an assignment rather
than a definition are not reported.

The existing rules still apply: the digest must come after the loop with
no intervening `Reset` or replacing assignment, and a digest taken
inside the loop, once per entry, is not reported.

Fixtures. Positives: a `bytes.Buffer`; a `strings.Builder` written from
a `var` defined from the key; a `[]byte` reset with `x[:0]`, with `nil`
and with `make`; a range over `maps.Keys` whose write uses a variable
defined in the loop beside nested loops, switches, a type switch, a
select and a function literal that all break; runes from a nested range
over the key; a key assigned to an outer variable; and a `continue`
after the reset, with a `continue` in an inner loop before it. Near
misses: a digest inside the loop, a reset after the write, a range over
a slice, a conditional `break`, a labeled `break` from an inner loop, a
`goto` out of the loop, a `Reset` and a replacing assignment between the
loop and the digest, a constant write, a write of a variable declared
before the loop, the pick-the-best reset inside an `if`, a `continue`
guard before the reset, a `continue` from a `switch` before the reset, a
labeled `continue` to an outer loop, and a local constant separator.
Each condition was removed or widened in turn and the fixtures failed
every time.

### JSON map keys

No map-order record or roadmap entry describes a JSON map key case. The
only recorded JSON map key limitation from DEVELOP-6607 is in the
[persisted-iota-enum](persisted-iota-enum-rule-admission-2026-12-06.md)
record, the other rule that ticket shipped: `encoding/json` writes an
integer map key as its number. That item is closed there; see its
2026-12-13 section.

For the map-order rules there is nothing to add, for these reasons:

- `json.Marshal` and `json.Encoder.Encode` of a map sort its keys, so
  marshalling a whole map is deterministic, and reporting it would
  report correct code.
- A `json.Encoder` fed one value per entry in map order is already
  reported by `map-order-output`, which has fixtures for `Encode` on
  `encoding/json`, `encoding/gob` and `encoding/xml` encoders.
- JSON object keys written by hand in map order to a builder or buffer,
  as in `fmt.Fprintf(&b, "%q:%q,", k, v)`, are writes to that builder or
  buffer and are already reported by `map-order-output`, and by
  `map-order-hash` when the result is digested.

## 2026-12-13: Truncating Appends And Reachable Digests

DEVELOP-7402 reported two false-positive shapes in `map-order-hash`.

### `append(x[:0], ...)` starts the buffer over

A loop that keeps the best entry often rebuilds a `[]byte` only for the
entry it chooses:

```go
var chosen []byte
pick := ""
for version, data := range m {
	if version > pick {
		pick = version
		chosen = append(chosen[:0], data...)
	}
}
sum := sha256.Sum256(chosen)
```

The rule read `append(chosen[:0], data...)` as built from `chosen`, so
it reported a buffer built in map order. An assignment of
`append(x[:0], ...)` now counts as a reset wherever `x[:0]` does: in
the loop, as a reset for each entry, and after the loop, as the end of
the search for a digest. It is a reset only when the appended values do
not mention `x`; `x = append(x[:0], x[1:]...)` keeps what `x` held and
still counts as built from it. The assignment is also the entry's write,
so an unconditional `x = append(x[:0], k...)` followed by a digest is
reported as holding only the last entry, as `x = x[:0]` followed by an
append is. The pick-the-best loop above resets under a condition, so it
is not reported.

### Digests are found by control flow

The search for a digest after the loop used source position, so it
reported calls that cannot see the buffer as the loop left it. It now
follows the statements that can run once the loop completes: those after
it in its block or clause, then those after each enclosing statement in
its block or clause, up to the end of the function. A `break` resumes
after the statement it leaves, and a labeled `break` after its labeled
statement. A `continue` resumes after the loop it continues, once that
loop has been searched for resets as described below. A `return`,
`goto` or `fallthrough` ends the search, after the statement's own calls
are checked, so `return ed25519.Sign(key, buf.Bytes())` is still a
digest. Only a branch statement directly in a searched block or clause
counts; a `break` nested in an `if` after the loop does not end the
search, so a digest after that `if` is still followed.

The search for digests is conservative and leaves out:

- the call of a `defer` or `go` statement and the function literals in
  it, because they run later and may see the buffer after a `Reset`, so
  `defer h.Write(buf.Bytes())` is not a digest. The arguments are
  evaluated at once, so they are searched, and
  `defer log(sha256.Sum256(buf.Bytes()))` is still a digest;
- the `else` branch of an `if` whose `then` branch holds the loop;
- the other clauses of the `switch`, type switch or `select` that holds
  the loop, including the clause a `fallthrough` would reach;
- statements of an enclosing loop that come before the map range and run
  again on the next iteration.

### Resets are searched more widely than digests

A reset that can run before the digest must end the search even where
the digest search does not look. Resets are therefore also searched in:

- the function literals of `defer` and `go` statements, so a goroutine
  that resets the buffer while the function waits for it counts;
- the whole body of each enclosing loop that the search leaves, other
  than the map range itself, including its `else` branches, its other
  clauses and the statements before the map range, because the loop
  may run its body again before control reaches a digest after it.

The map range's own resets are left out, because a buffer reset for
each entry inside an enclosing loop still holds the last entry when the
digest runs.

### Copies of a buffer built across entries

`x = append(x[:0], acc...)` after `acc = append(acc, k...)` resets `x`
for each entry, but copies into it a sink built across entries, so `x`
holds every entry so far in map order. A write that mentions another
sink that the loop writes without a reset for each entry is now treated
as building its own sink in iteration order, whatever its resets. A
copy of a sink that is itself reset for each entry, such as the current
entry copied into the best one under a condition, is not.

`append(y[:0], ...)` counts as a reset and a write of the `[]byte` it is
assigned to for any `y`, not only when `y` is that `[]byte`, as any
assignment of a value that does not mention it does.

### Missed cases and fixtures

These are missed cases where control can in fact reach the digest with
the buffer unchanged: a digest in a deferred function literal with no
`Reset` before the function returns, a `fallthrough` into a digesting
clause, a digest after a `goto`, and a digest earlier in an enclosing
loop's body. A reset in an enclosing loop that cannot in fact run again
before the digest also hides a report.

Fixtures. Near misses: the pick-the-best `[]byte` loop with
`append(chosen[:0], data...)`; a digest in a deferred closure and in a
goroutine before the buffer is reset and rebuilt in sorted order; a
hash's `Write` as the call of a `defer` and of a `go` statement; a
digest in the `else` branch of the `if` that holds the loop, in another
`case` of its `switch` and in the `default` clause of its `select`; a
digest after an `if` whose branch holds the loop and then returns; a
reset in the `else` branch of an enclosing loop; a reset in a goroutine
the function waits for; a reset after an enclosing `if` whose branch
holds the loop and then continues, unlabeled and labeled; a digest
after a `goto`; a `fallthrough` into a digesting `case`; and the current
entry copied into the best one under a condition. Positives: an
unconditional `x = append(x[:0], k...)` digested after the loop, an
`x = append(x[:0], x[1:]...)` that keeps its contents, a loop inside an
`if` signed by the `return` after it, a `break` out of an enclosing
`for` and out of a `switch` case, a labeled `break` out of an enclosing
loop, a `continue` and a labeled `continue` with no reset in the loop, a
digest in a `defer` call's argument, a buffer reset for each entry
inside an enclosing loop, and `x = append(x[:0], acc...)` copying a
buffer built across entries.

Each change was reverted or narrowed in turn, and the fixtures failed
every time: treating `append(x[:0], ...)` as a build, treating
`append(x[:0], x[1:]...)` as a reset, dropping the `x[:0]` reset,
scanning later `switch` cases or `select` clauses, continuing past a
`return` or a `goto`, stopping at a `break` or `continue`, ignoring a
`break` out of a `switch`, skipping the enclosing loop's reset search,
including in it the map range's own resets, skipping it for a
`continue` or a labeled `continue`, not searching `defer` and `go`
literals for resets, searching them for digests, not searching `defer`
arguments, counting the deferred call itself as a digest, and ignoring
copies of a built sink or counting copies of a sink reset for each
entry.

## 2026-12-13: Pointer Hand-Offs, Truncate And Backward Gotos

DEVELOP-7434 reported three shapes in which `map-order-hash` reported a
buffer that the function rebuilds deterministically before the digest.

### A pointer to the buffer may reset it

```go
var buf bytes.Buffer
for k := range m {
	buf.WriteString(k)
}
canonicalize(&buf)
sum := sha256.Sum256(buf.Bytes())
```

`canonicalize` receives the buffer's address, so it may reset or
rewrite it. The search after the loop now ends at any expression that
passes on a pointer to the sink or to a value that holds it: `&buf`, a
`*bytes.Buffer` variable used as a value, `&x` for a `[]byte`, a pointer
to the struct whose field the sink is, as in `rebuild(h)` for `h.log`,
or `alias := &buf`. A value that reaches the sink through a pointer
field counts too: `finalize(s)` passes `s` by value, but when the sink
is `s.log` of type `*bytes.Buffer` the copy shares the buffer. The
arguments of a digest are searched first, so
`sha256.Sum256(canonical(p))` for a `*bytes.Buffer` sink `p` is not a
digest of the built order.

A pointer taken before the loop and used after it, as in
`w := &buf` and then `canonicalize(w)`, is not found by the search
after the loop. A function that takes the address of the sink, or of a
value that holds it, anywhere other than as the writer argument of a
write function is therefore not reported at all. The whole outermost
function declaration is searched, so `w := &buf` outside a function
literal that holds the loop and calls `canonicalize(w)` counts too.

A method call or field selection on the sink or on a value that holds
it, as in `buf.Bytes()`, and a dereference, as in `*p`, do not pass a
pointer on and are not resets. A call that takes the buffer by value,
a `[]byte`, or only `buf.Bytes()` is not a reset either, but it can
still rewrite or reorder the contents in place, because the copy shares
the backing array: `slices.Sort(b)` before the digest makes it
deterministic, but this change still reported it, as before. The
in-place reorders section below stops that report. `fmt.Fprint`,
`Fprintf`,
`Fprintln`, `io.WriteString` and `binary.Write` with the sink as their
writer only append to it, so a trailer written that way after the loop
keeps the order and is still reported.

### `Truncate(0)` is a reset

`buf.Truncate(0)` on a `bytes.Buffer` empties it as `buf.Reset()` does.
It now counts as a reset wherever `Reset` does: in the loop, as a reset
for each entry, and after it, as the end of the search for a digest.
This also applies to `map-order-output`. `Truncate` with a constant
other than zero, or with an argument that is not constant, keeps part
of the buffer and is not a reset.

### A backward `goto` can rerun a reset

```go
pass := 0
retry:
if pass > 0 {
	buf.Reset()
	for _, k := range slices.Sorted(maps.Keys(m)) {
		buf.WriteString(k)
	}
} else {
	for k := range m {
		buf.WriteString(k)
	}
}
pass++
if pass < 2 {
	goto retry
}
sum := sha256.Sum256(buf.Bytes())
```

The search does not follow a `goto`, so it missed the reset that the
jump reruns. A loop in a function that has a `goto` back to a label
before the loop is no longer reported. This is coarse: it drops every
candidate in that function, but gotos are rare and a reset they rerun
cannot be ruled out without following the jump. A `goto` forward, or
back to a label after the loop, does not drop the candidate, and the
labels of function literals belong to their own function.

A `goto` back to a label after the loop forms a cycle that the search
does not follow either:

```go
done := false
again:
if done {
	sum = sha256.Sum256(buf.Bytes())
}
if !done {
	buf.Reset()
	writeSorted(&buf, m)
	done = true
	goto again
}
```

When the span from such a label to its `goto` holds the digest, the
whole span is searched for resets before the digest counts. A span that
does not hold the digest is not searched, because the search already
passes through everything between the loop and the digest.

### Missed cases and fixtures

A pointer passed to a function that only reads it, such as
`io.Copy(h, &buf)` or `json.NewEncoder(&buf)` used for a trailer, now
hides a report. This change still reported a method call on a value
that holds the sink, such as `h.rebuild()` for `h.log`, and an in-place
reorder such as `slices.Sort(b)`. The in-place reorders section below
stops both reports.

Fixtures. Near misses: `canonicalize(&buf)`, a `*bytes.Buffer` passed
on, a pointer alias passed on, taken after or before the loop, `&x` for
a `[]byte`, a pointer to the struct that holds the sink, a struct passed
by value whose sink field is a pointer, `sha256.Sum256(canonical(&buf))`
and `sha256.Sum256(canonical(p))`,
`io.WriteString(writerOf(&buf), ...)`, `Truncate(0)` after the loop and
under a condition in it, `Truncate(0)` of a `*bytes.Buffer` variable,
the backward `goto` above, in a function and in a function literal, and
the cycle after the loop. A `map-order-output` near miss resets with
`Truncate(0)` for each entry. Positives: the buffer passed by value,
only `buf.Bytes()` passed, a dereferenced `*bytes.Buffer` passed by
value, a `[]byte` passed by value, `Truncate(1)`,
`Truncate(len(values))`, an `io.WriteString` trailer, a `goto` back to a
label after the loop, a forward `goto`, a backward `goto` inside a
function literal before the loop, a struct passed by value whose sink
field is not a pointer, an `io.WriteString` header before the loop, an
unconditional `Truncate(0)` before each entry's write, reported as
holding the last entry, a cycle after the digest that resets, and a
cycle in the `else` branch of the `if` that holds the loop.

Each guard was reverted or narrowed in turn, and the fixtures failed
every time: dropping `Truncate`, accepting any `Truncate` argument, not
stopping at a pointer, stopping at any use, descending into a method
receiver or a dereference, matching only the sink and not a value that
holds it, dropping the writer exemption or applying it to any writer,
not searching a digest's arguments first, ignoring backward gotos,
counting gotos to labels after the loop or forward gotos, counting the
gotos of nested function literals, and not searching a function literal
that holds the loop. The review fixes held the same way: ignoring
pointer fields on the path, ignoring addresses taken before the loop or
exempting no writer, not searching a cycle that holds the digest,
searching cycles that do not hold it, searching nodes that only overlap
the cycle, and not setting the found digest aside while the cycle is
searched.

A read-only run of map-order-hash and map-order-output over the Golib
modules and nine private application modules reports no finding, as on
main.

## 2026-12-13: In-Place Reorders And Pointer-Receiver Methods

DEVELOP-7437 reported two shapes in which `map-order-hash` reported a
buffer that becomes deterministic before the digest.

### A sort in place fixes the order

```go
var tags []byte
for k := range m {
	tags = append(tags, k...)
}
slices.Sort(tags)
sum := sha256.Sum256(tags)
```

The sort leaves the bytes in sorted order, whatever order the loop
wrote them in. The search after the loop now ends at a call of
`slices.Sort`, `SortFunc` or `SortStableFunc`, or of `sort.Slice`,
`SliceStable`, `Sort`, `Stable`, `Strings`, `Ints` or `Float64s`, whose
first argument shares the sink's backing array: the sink itself, a
slice of it such as `tags[1:]`, `buf.Bytes()` for a `bytes.Buffer`, a
conversion of one such as `byteOrder(buf.Bytes())`, or a variable that
an assignment or declaration after the loop gives one of these, as in
`view := buf.Bytes()` and then `slices.Sort(view)`. `sort.Strings`,
`Ints` and `Float64s` cannot take a `[]byte`, so they never match one
of today's sinks, but they are listed so that the set stays complete.

A sort of only part of the buffer, such as `slices.Sort(tags[1:])`,
ends the search too, although the rest keeps the iteration order. That
trades a possible missed report for no false one. A sort of a copy,
such as `c := slices.Clone(tags)` and then `slices.Sort(c)`, or
`slices.Reverse(tags)`, which keeps an order that depends on the map,
is still reported. A sort in the loop body itself is not followed. A
variable that takes a view before the loop counts only where the search
passes its assignment before the sort, as it does when it searches the
whole body of an enclosing loop, or a deferred function literal, for
resets. There it only ends the search, so it can hide a report but
never add one; elsewhere a sort of it is not followed and the digest is
still reported.

`slices.Sort[[]byte](tags)` and `slices.SortFunc[[]byte, byte](...)`,
with explicit type arguments, are recognized too, and so is a sort of
`sort.Reverse(byteOrder(tags))`, which wraps its argument. A sort of
another wrapper, such as a function that returns a `sort.Interface`, is
not looked through and is still reported.

### A pointer-receiver method can reset the sink

```go
for k := range m {
	h.log.WriteString(k)
}
h.rebuild()
sum := sha256.Sum256(h.log.Bytes())
```

`rebuild` has a pointer receiver, so it gets `&h` and may reset or
rewrite `h.log`. A method with a pointer receiver selected from a value
that holds the sink, but is not the sink itself, now counts as taking
that value's address, like `&h`. A function that does so anywhere,
before or after the loop, as a call or as a method value such as
`again := h.rebuild`, is not reported. The value may be an addressable
struct or a pointer to one, and a nested holder such as `w.inner` for
the sink `w.inner.log` counts too. A method with a value receiver gets
a copy and is not a reset, so `hv.peek()` is still reported, as is a
method of the sink itself, such as `hv.log.Grow(1)`, other than `Reset`
or `Truncate(0)`.

### Fixtures

Near misses: `slices.Sort`, `slices.SortFunc` over a slice of the sink,
`slices.SortStableFunc`, `sort.Slice`, `sort.SliceStable`, `sort.Sort`
over a conversion, `sort.Stable` over a conversion of a slice of
`buf.Bytes()`, a sort of a `:=` view of `buf.Bytes()` and of a `var`
view of a slice of it, `slices.Sort` and `slices.SortFunc` with explicit
type arguments, `sort.Sort(sort.Reverse(...))`, and `rebuild` on a
pointer holder, on a nested addressable holder, before the loop, and as
a method value. Positives: a sort through a local wrapper function, a
sort of `slices.Clone`, `slices.Reverse`, a sort before the loop, a sort
of a conversion of `b.String()`, a value-receiver method and a pointer
method of the sink itself, and a sort of an unrelated slice. The
positive function also holds after-loop shapes that must not crash or
match: a sort of a call result, a method `Sort` with no arguments,
`error.Error`, multi-value assignments and declarations, a declaration
without values, and a pointer method on an unrelated holder.

Each guard was reverted or narrowed in turn, and the fixtures failed
every time: not stopping at a sort, dropping each function from the
list, dropping the argument count or function checks, not looking
through an index expression, an index list expression, a slice, a
conversion, `sort.Reverse` or `Bytes`, looking through any call,
accepting any method in place of `Bytes`, not recording views from
assignments or declarations, or not checking that values and names line
up, not treating a pointer method as taking the address, accepting a
value receiver, a selection that is not a method, a value that does not
hold the sink, or the sink itself.

## 2026-12-13: Package-Level Sinks Aliased Elsewhere

DEVELOP-7443 reported that `map-order-hash` searched only the outermost
function that holds the loop for an address of the sink. A package-level
buffer can be aliased outside that function:

```go
var buf bytes.Buffer

var w = &buf

func build(m map[string]string) [32]byte {
	for k := range m {
		buf.WriteString(k)
	}
	normalize()
	return sha256.Sum256(buf.Bytes())
}
```

`normalize` can reset `buf` through `w` before the digest, and the same
holds for `w = &buf` in any other function of the package. When the
sink's root is a package-level variable, every file of the package is
now searched for its address, or that of a value that holds it, such as
`&held` for the sink `held.log`, in package-level initializers and in
every function, with the same writer exemption as before:
`fmt.Fprint(&buf, ...)` only appends. If any is found, the loop is not
reported. A local variable can only be aliased in its own function, so
for a local sink only the outermost function is searched, as before.

A package-level buffer can also be reset by name, with no address at
all:

```go
func normalize() {
	buf.Reset()
	writeSorted(&buf, m)
}
```

Every top-level declaration of the package that mentions the sink's
root is therefore also searched for a `Reset` or `Truncate(0)` of the
sink, or an assignment to the sink, or to a value that holds it such as
`whole = state{}` for the sink `whole.log`, of a value not built from
it. A function that only appends, as in `buf.WriteString(...)` or
`x = append(x, ...)`, is not a reset. The outermost function that holds
the loop is skipped, because the search after the loop already follows
its resets in order, so a `Reset` before the loop does not hide the
report. Whether the loop's function calls the resetting function is not
checked: any reset elsewhere drops the candidate, which trades a
possible missed report for no false one.

The address search is the one DEVELOP-7437 extended, so a method with a
pointer receiver on a value that holds the sink, such as
`method.rebuild()` for the sink `method.log`, in any function of the
package also drops the candidate.

The declarations that mention each package-level variable are indexed
once per package and shared by every candidate in it, so the package is
walked once rather than once per candidate. A variable of another
package can be aliased or reset in that package, which is not searched.

### Fixtures

Near misses: a package-level `var w = &shared`, `pointer = &later` in a
function in another file, `_ = &held` in another file for the sink
`held.log`, `cleared.Reset()` in another function, an assignment of
`bytes.Buffer{}` to `replaced` in another function, and an assignment of
`state{}` to `whole` there for the sink `whole.log`, and
`method.rebuild()` in another function for the sink `method.log`.
Positives: a package-level buffer whose address is taken only as the
writer of `fmt.Fprint` in another file, a buffer and a `[]byte` that
another function only appends to, a package-level buffer reset before
the loop in the loop's own function, and a local buffer whose name
another function's local `&local` shares.

Each guard was reverted or narrowed in turn, and the fixtures failed
every time: not searching the package, searching only the first file or
all but the first, not searching for addresses or for resets, dropping
`Reset`, dropping assignments, accepting only assignments to the sink
itself, counting assignments built from the sink, searching the loop's
own function for resets, indexing objects that are not variables, and
indexing only one variable per declaration. Two guards only save work
and do not fail a fixture: indexing only package-level variables, since
a local appears only in its own function, which the search already
covers, and listing each declaration once per variable, since a repeat
only repeats the same search.

## 2026-12-13: Promoted Fields And Embedded Paths

DEVELOP-7450. A sink's path was built from the selected field alone, so
`h.log`, for a `log` promoted from an embedded `Inner`, and
`h.Inner.log` were different sinks. `h.Inner.rebuild()` then did not
hold `h.log`, and a reset, write, address or package-level change
spelled one way missed a sink spelled the other way. Each miss kept a
candidate the search should have dropped, a false positive.

The path now expands each field selection through the embedded fields
its index implies, with the helper `selectedFields` that
test-failure-omits-value already uses, so both spellings give the same
path. An embedded pointer field such as `*Inner` is now on the path, so
passing the holder by value, as in `keep(l)` for the sink `l.log`,
passes on a value that reaches the sink through a pointer and drops the
candidate as it already did for a named pointer field.

### Fixtures

Near misses: a reset through `h.Inner.rebuild()` for the sink `h.log`,
also on an instantiated generic holder; a hash written as
`h.Inner.sum` and reset in the loop as `h.sum`; `h.log.Reset()` after
the loop for the sink written as `h.Inner.log`; `p := &h.Inner` before
the loop for the sink `h.log`; a holder with an embedded `*Inner`
passed by value; and a package-level `held.Inner.log.Reset()` in
another function for the sink `held.log`. Positives: a sink written as
`h.Inner.log` and digested as `h.log`, which the old path also missed,
and a sink `h.log` while only the separate field `h.other` is rebuilt
and reset.

Reverting the expansion reports all seven candidates and misses the
positive digested under the other spelling. Keeping the expansion but
not reversing it, so the fields run inner to outer, reports six.

## 2026-12-13: Sorts In The Loop And Clears

DEVELOP-7456 and DEVELOP-7458 reported two more shapes that make the
buffer deterministic before the digest.

### A sort at the end of every entry

```go
var tags []byte
for k := range m {
	tags = append(tags, k...)
	slices.Sort(tags)
}
sum := sha256.Sum256(tags)
```

The sort leaves the whole buffer sorted after every entry, so after the
loop it holds every key's bytes in sorted order, whatever the map order.
A loop is no longer reported when the last statement of its body that
mentions the buffer is a sort of all of it: the buffer itself,
`buf.Bytes()` for a `bytes.Buffer`, a conversion of one, or
`sort.Reverse` of one, with the reorderers that end the search after
the loop. Every entry must reach that sort, so a body with a goto, a
labeled break or continue, a break out of the range, or a continue
before the sort is still reported, as for a reset per entry. A sort of
a slice of the buffer, such as `tags[1:]`, a sort under a condition, a
sort of what another function returns, and a write after the sort still
report. The last statement is the last that names the buffer, a value
that holds it, such as `s` for `s.log`, or a variable the body assigns
or declares from it, or from another such variable, so a write through
`alias := tags`, `var alias = tags` or an alias of an alias after the
sort still reports. A buffer reset for each entry and then sorted holds only the
last entry, sorted, which depends on the order, so it is reported as
before. A conversion is followed only from one slice type to another,
so `[]byte(string(tags))`, which copies, is neither a sort nor a clear
of the buffer. Sorts are assumed to order the bytes totally.

### `clear` is a reset

`clear(tags)` after the loop zeroes every byte in place, so the digest
no longer depends on the order. The search after the loop now ends at
`clear` of the buffer or of a slice that shares its backing array,
including `buf.Bytes()`, as it does at an in-place sort. `clear` of a
copy, such as `slices.Clone(tags)`, still reports.

### Fixtures

Near misses: a `[]byte` sorted with `slices.Sort` at the end of every
entry, a `bytes.Buffer` sorted through
`sort.Reverse(byteOrder(buf.Bytes()))` at the end of every entry,
`clear` of a `[]byte`, of `tail[:]` and of `buf.Bytes()` after the
loop. Positives: a sort of `part[1:]` in the loop, a sort under an
`if`, a sort followed by a write, a sort after a `continue` guard, a
sort of `view(viewed)`, a loop whose last mention of the buffer is not
a sort, a `[]byte` and a `bytes.Buffer` reset for each entry and then
sorted, a sort of `[]byte(string(b))` in the loop, a write after the
sort through an alias, a `var` alias and an alias of an alias, `clear(slices.Clone(copied))` and
`clear([]byte(string(b)))`. Removing either change reports the near
misses again.

## 2026-12-13: Other Packages' Sinks And Called Literals

DEVELOP-7457 and DEVELOP-7459 reported two places where a reset of the
sink was not searched.

### Another package's variable

The search for aliases and resets of a package-level sink reads only the
files of the loop's own package. A sink that is a variable of another
package, such as `other.Buf`, or a field of one, may be aliased or reset
by that package's own code, as in `other.Normalize()`, which the search
cannot see. Such a candidate is now dropped. A local variable of a type
from another package, such as `var held other.Holder`, is the loop
function's own and is still searched as before. Reading the other
package's sources would keep more reports, but the rule has no corpus
hit in this shape, so the cheaper, sound choice was taken.

### A literal called after the loop

```go
normalize := func() { buf.Reset() }
for k := range m {
	buf.WriteString(k)
}
normalize()
sum := sha256.Sum256(buf.Bytes())
```

A literal called directly after the loop, as in `func() { tags = nil }()`,
was already searched, since the search walked into every literal after
the loop. That also counted a literal that was only written there and
never called, so the search now enters a literal only where it can run:
written in place and called, passed to another function, which may
call it, held by a variable that is called, or called in a defer or go
statement. A literal called in place, passed on or held by a called
variable is searched for digests as well as resets, as code written
there would be; a deferred or started one is searched for resets only,
as before. A literal held by a variable was defined before the loop and
never reached; where the search after the loop meets a call of a
variable that the loop's function declares with a function literal, by
`:=` or `var`, and never assigns again or takes the address of, it now
searches that literal's body at the call, once per literal and mode
however often it is called. The literal is written in the variable's
own declaration, so it cannot name the variable and call itself, and
the search cannot recurse; a parameter, named result or variable
assigned again, which can hold a literal that calls it, is not
followed. A literal that is written but never called or passed on, before
or after the loop, does not count. A digest found inside a called literal is placed at
the call, so a backward goto whose span holds the call still searches
the span for resets.

### Fixtures

Near misses: a loop writing `other.Buf`, a local literal resetting the
buffer and called after the loop, the same declared with `var`, a
deferred call of one, a literal called directly that assigns `nil`,
a literal passed to another function that resets the buffer, and a
called literal that digests the buffer inside a backward-goto span
that resets it. Positives: a field of a local `other.Holder`, a literal
that resets the buffer but is never called after the loop, a variable
holding such a literal and then reassigned, a called literal that only
reads the buffer, called twice, a literal called in place that digests
the buffer, a called variable's literal that digests it, a called literal that resets another
buffer, a literal written after the loop that resets the buffer but is
never called, a
literal whose variable a pointer assigns again, a literal assigned to
the blank identifier, alone in its function, before a conversion
digest, and a recursive literal
held by a parameter and by a named result, which the search must not
follow forever.
Without the change, `other.Buf` and the buffer reset by `normalize()`
are reported.

