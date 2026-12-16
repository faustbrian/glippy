# Glippy Unreleased Changes

Status: draft notes for the next release

## Decode Wrappers Pass On May-Leave-Nil

A function that passes one of its parameters straight to a
`may-leave-nil` parameter, as `func decode(b []byte, v any) error {
return json.Unmarshal(b, v) }` does, now has that parameter inferred as
`may-leave-nil`, also across packages. `nil-flow` reports a caller's
write into a map such a wrapper decoded, as it does for a direct
`json.Unmarshal`. The nilability fact schema moves to 25 and the native
effect cache component to `native-effects-v81`, so earlier cache
entries miss once and are rebuilt.
