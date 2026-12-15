# Large Value Copy Rule Admission, 2026-12-11

## Defect

Go passes arguments and receivers by value and copies each element into a
range loop's value variable. A large struct or array is therefore copied on
every call or iteration, even when the function or loop only reads it. A
pointer, or an index into the slice, does the same work without the copy.
This is part of DEVELOP-7260.

## Sources

The Go specification on calls, method values and `for` statements with a
`range` clause, and gocritic's `hugeParam` and `rangeValCopy` checks, whose
default thresholds of 80 and 128 bytes the rule takes over.

## Existing Coverage

`copied-lock` and `copied-buffer` report copies that are wrong, not merely
expensive. Nothing reports a large copy that the code only reads.

## Contract

Outside test files, the rule reports:

- a named parameter or receiver of a function declaration or method with a
  body whose struct or array type is at least `parameter-size` bytes, 80 by
  default; and
- the value variable a range over a slice, an array or a pointer to an
  array declares, when its type is at least `range-size` bytes, 128 by
  default.

Sizes come from `types.Sizes` for the analysis target. A value is not
reported when the body changes it: by assigning to it or a part of it,
incrementing it, taking its address or a part's, slicing an array in it,
calling a pointer-receiver method on it, or using it in a function literal.
A range value is also not reported when the body writes the ranged elements
or reassigns the ranged expression or a prefix of its access path, such as
`c.items = fresh` or `c = other` while ranging over `c.items`. Promoted
fields count as their full path, so `c.items` and `c.inner.items` match. A
write elsewhere under the same root, such as `c.total +=`, does not matter.

Not reported: function literal parameters, whose types the callee usually
fixes and which go and defer copy on purpose; interface values; values
whose size depends on a type parameter; blank and unnamed parameters and
receivers; receivers of methods named `String`, `GoString`, `Format`,
`Error`, `Unwrap`, `Is`, `As`, `LogValue`, `Value` and the `Marshal` and
`Append` encoding methods, which formatting, errors, logging, encoding and
database drivers find on values; and range values over maps, channels,
strings, integers and functions.

## Near Misses

Each has a fixture: a value below the threshold, assignment to a field or
array element, increment, address of the value or a part, array slicing, a
pointer-method call and method value, capture in a closure, a range with
`=`, a write to the ranged slice, a reassignment of it through an embedded
field and its promoted name, a range over an array value that writes the
array, a `String` receiver, a comparator passed to `slices.SortFunc`,
literals run by go and defer, interface and generic parameters, unnamed and
blank parameters, ranges over maps and channels, and a test file.

Positives: receivers, parameters at and above 80 bytes, an array
parameter, a write through a pointer field, a pointer method promoted
through an embedded pointer, ranges over a slice, a pointer to an array, a
call, and `range c.items` beside `c.total +=`.

## False-Positive Boundary

Switching to a pointer changes a signature. An exported function's callers,
a value method needed to satisfy an interface by a name the rule does not
know, and a function that must match a function type keep their copy, and
the rule cannot tell them apart. A callee that changes the ranged slice or
the caller's original while the body reads the copy is not followed. The
compiler can remove some copies when it inlines. A run over several targets
with different sizes reports the same copy once per size, since the message
names it.

## Frequency And Dogfood

A read-only run on 2026-12-11 at the default thresholds finds 6716 reports
in the 93 golib modules and Glippy, and 7399 in the ten modules of a large
private application: 3356 receivers, 8928 parameters and 1831 range values.
A random sample of 14 findings was read against the source. All 14 match
the contract: the value is only read, passed on by value, used as a map key
or stored into a new value. None is a wrong report, but most would be left
as they are, for example small accessors on a large value type, which is
why the rule is opt-in.

## Preset

The rule is correct but fires very often in ordinary code, so it joins the
opt-in `pedantic` preset, with the category `performance`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and target sizes, so it is a package rule. It skips
generated files, test files and packages with type errors, supports Go 1.25
and later, and honors ordinary suppressions.

## Fix

None. Changing a value to a pointer changes callers and aliasing.
