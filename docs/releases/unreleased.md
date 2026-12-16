# Glippy Unreleased Changes

Status: draft notes for the next release

## Failed Decodes Keep Their Target

`nil-flow` no longer reports a target of `json.Unmarshal` or
`(*json.Decoder).Decode` that held a value before the call where the
call's error is known not to be nil, as in `m := map[string]T{}; if
err := json.Unmarshal(b, &m); err != nil { m["error"] = v }`. A failed
decode leaves its target as it was, so only a successful decode of the
JSON `null` can leave it nil. A target that was nil before the call is
still reported on that path. A project contract's `may-leave-nil` now
states the same for its function: where the call's error is not nil,
the target is unchanged. A decoder that clears its target before it
fails, such as a pointer-receiver `UnmarshalJSON` that resets itself,
should not declare `may-leave-nil`.
