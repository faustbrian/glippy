# Retained Subslice Rule Admission, 2026-12-11

## Defect

Slicing a slice or a string shares its backing memory. A function that reads
a whole file or response and keeps a few bytes of it, by returning them or
storing them where they outlive the call, keeps the entire buffer alive for
as long as those bytes are reachable. `bytes.Clone`, `strings.Clone` or
`slices.Clone` copies the piece so the buffer can be collected. This is
part of DEVELOP-7260.

## Sources

The Go specification on slice expressions and the Go blog's "Go Slices:
usage and internals", which describes this retention under "A possible
gotcha".

## Existing Coverage

`exposed-internal-collection` and the copy rules report aliasing of state,
not retention of a large buffer by a small piece.

## Contract

Outside test files, the rule reports a slice expression of constant length
greater than zero, written with constant bounds, as `b[i:i+n]` or `b[i:n+i]`
with a constant `n`, or as a three-index slice, of a local variable assigned
once from `io.ReadAll`, `os.ReadFile`, their `io/ioutil` forms, a string
conversion of such a buffer, or a `make` of at least 1024 bytes of constant
length. The piece must be at most 1024 bytes of a whole read, or at most a
quarter of a made buffer. It is reported when the piece, or a local
variable assigned once from it, is returned, sent, assigned to a package
variable or to a field or map element of a value the function did not
create, or held by a composite literal used that way. A field of a local
struct or an element of a map in a local variable dies with the function and
does not count.

The rule stays quiet when the function also keeps the buffer: when the
buffer, another slice of it or a local alias of either is returned, sent,
stored, assigned to anything but a new local, appended other than as a
spread of pointer-free elements, captured by a function literal, has an
element's address taken, or is a named result. A `make` whose element size
depends on a type parameter is skipped.

## Near Misses

Each has a fixture: the whole buffer returned beside a piece, open-ended and
variable-length pieces, `bytes.Clone` and `string` copies, a piece used only
locally or stored in a local struct or map, a small `make`, a piece over the
quarter or the 1024-byte limit, a reassigned buffer, a parameter buffer,
generic `make`, another slice of the buffer escaping, an alias stored in a
field, an append of the buffer, a closure returning it, a named result
aliasing it, a zero-length piece, a 1023-byte `make`, and a test file.

Positives: returned, field, map, package-variable and channel stores, an
offset piece, a substring of a string conversion stored through a variable,
a piece in a returned composite literal, a large `[]int64` make, a function
literal, the exact 1024-byte and quarter limits, swapped offset operands, a
three-index slice, a `var` declaration, a pairwise assignment, a named byte
element type, a piece stored beside a stored element, and a piece kept
beside a spread append of the buffer.

## False-Positive Boundary

Calls are not followed: a buffer passed to a function that stores it is
taken not to escape, so its piece is still reported although the buffer
lives on anyway, and a piece passed to a function that stores it is missed.
A whole read is taken to be large, so a piece of a read that is itself tiny
is reported. Pieces cut at an index found at run time are not reported.

## Frequency And Dogfood

A read-only run on 2026-12-11 over the 93 golib modules, Glippy and the ten
modules of a large private application finds no reports, so the rule is
preventive.

## Preset

A report is wasted memory rather than wrong behavior, so the rule joins the
opt-in `performance` preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and target sizes, so it is a package rule. It skips
generated files, test files and packages with type errors, supports Go 1.25
and later, and honors ordinary suppressions.

## Fix

None. The help names the clone function for the piece's type.
