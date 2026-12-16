# Glippy Unreleased Changes

Status: draft notes for the next release

## Length Checks Prove Values Not Nil

`nil-flow` now reads a branch where a comparison of `len(x)` with an
integer constant proves the length above zero, such as `len(m) > 0`,
`len(m) != 0` or the path past `if len(m) == 0 { return }`, as proof
that `x` is not nil, since a nil map or channel has length zero. A map
that `json.Unmarshal` may leave nil is no longer reported after such a
check.
