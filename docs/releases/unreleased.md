# Glippy Unreleased Changes

Status: draft notes for the next release

## Baseline Generation Refuses Incomplete Runs

`glippy lint --generate-baseline` no longer writes a baseline when a
package fails to load or type check, or a source file fails validation.
It exits with status 2, as `glippy lint` does for the same tree, and
leaves an existing baseline unchanged. Before, it wrote a baseline
without the findings of the packages that failed and exited 0, so a
later run reported those findings as new once the packages loaded. A
cgo source file still does not block generation: glippy's own typed
analysis is unavailable for it on every run, so the baseline misses
nothing a later run can report.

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
