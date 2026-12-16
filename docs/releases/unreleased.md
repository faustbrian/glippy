# Glippy Unreleased Changes

Status: draft notes for the next release

## Length Checks Prove Values Not Nil

`nil-flow` now reads a branch where a comparison of `len(x)` with an
integer constant proves the length above zero, such as `len(m) > 0`,
`len(m) != 0` or the path past `if len(m) == 0 { return }`, as proof
that `x` is not nil, since a nil map or channel has length zero. A map
that `json.Unmarshal` may leave nil is no longer reported after such a
check.

## Failed Decodes Keep Their Target

`nil-flow` no longer reports a target of `json.Unmarshal` or
`(*json.Decoder).Decode` that held a value before the call where the
call's error is known not to be nil, as in `m := map[string]T{}; if
err := json.Unmarshal(b, &m); err != nil { m["error"] = v }`. A failed
decode never sets a target that held a value to nil, so only a
successful decode of the JSON `null` can leave it nil. A target that was
nil before the call is still reported on that path. A project
contract's `may-leave-nil` now states the same for its function. A
pointer-receiver `UnmarshalJSON` that clears its receiver and then
returns an error breaks this: a contract on such a decoder should not
declare `may-leave-nil`, and the standard library model misses that
case for `json.Unmarshal` too.

## Decode Wrappers Pass On May-Leave-Nil

A function that passes one of its parameters straight to a
`may-leave-nil` parameter, as `func decode(b []byte, v any) error {
return json.Unmarshal(b, v) }` does, now has that parameter inferred as
`may-leave-nil`, also across packages. `nil-flow` reports a caller's
write into a map such a wrapper decoded, as it does for a direct
`json.Unmarshal`. A wrapper may fail after a decode that succeeded, as
one that validates the result does, so its error path does not keep
the target's earlier value the way a failed `json.Unmarshal` does. The nilability fact schema moves to 25 and the native
effect cache component to `native-effects-v81`, so earlier cache
entries miss once and are rebuilt.
