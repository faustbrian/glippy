# Glippy Unreleased Changes

Status: draft notes for the next release

## Struct Fields json.Unmarshal May Leave Nil

`nil-flow` now also reports a struct field that `json.Unmarshal` or
`(*json.Decoder).Decode` filled through its address, as in
`json.Unmarshal(b, &cfg.Fields)` followed by `cfg.Fields["k"] = v`,
where before only locals were followed. A nil check or a store after
the call keeps the use silent, and so, for a field, does any call
between that could change it.
