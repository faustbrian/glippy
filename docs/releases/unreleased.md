# Glippy Unreleased Changes

Status: draft notes for the next release

## Values json.Unmarshal May Leave Nil

`nil-flow` now reports a write into a map, or a dereference of a
pointer, that `json.Unmarshal` or `(*json.Decoder).Decode` filled
through its address, as in `var m map[string]T; if json.Unmarshal(b,
&m) != nil { return }; m["k"] = v`. Decoding the JSON `null` sets the
target to nil and returns no error, so the write panics. A nil check or
a store after the call keeps the use silent, and reads stay silent. The
new `may-leave-nil` nilability key states this for a library model or a
project contract. The native effect cache component moves to
`native-effects-v80`, so earlier cache entries miss once and are
rebuilt.
