# Wrapper Function Rule Admission, 2026-12-07

## Decision

Admit `wrapper-function` to the opt-in `style` preset at warning severity,
with safe fixes and one suggestion fix. It ports the part of gocritic's
`wrapperFunc` that no existing Glippy rule covers.

## Defect And Sources

gocritic v0.15.0 (`wrapperFunc`) reports calls that spell out the argument
a dedicated standard library wrapper fixes. Each wrapper is defined as
exactly that call in the Go source: `(*sync.WaitGroup).Done` is
`Add(-1)`, `(*bytes.Buffer).Reset` is `Truncate(0)`, `strings.Split` and
`bytes.Split` are `SplitN` with `-1`, `strings.ReplaceAll` and
`bytes.ReplaceAll` are `Replace` with `-1`, `strings.ToTitle` is
`Map(unicode.ToTitle, s)`, `bytes.ToUpper`, `ToLower` and `ToTitle` return
the same bytes as `Map` with the matching `unicode` function,
`http.NotFoundHandler` returns `HandlerFunc(NotFound)`, and `draw.Draw`
calls `DrawMask` with a nil mask and `image.Point{}`.

## Overlap

gocritic's `wrapperFunc` also suggests `strings.Contains` and its
relatives for `Index(...) >= 0` and `!= -1`, which Glippy's
`index-for-contains` (Staticcheck S1003) already reports, and
`strings.Cut` for index-and-slice sequences, which the modernize rule's
`stringscut` analyzer reports for the forms whose rewrite keeps the
behavior. Those cases are left to those rules and not duplicated here.

## Contract

The rule visits calls on the types tier. It reports the long forms above
when the count argument is the integer constant `-1`, the truncation
length is the constant `0`, the mapping function is the named `unicode`
function, the conversion is `http.HandlerFunc(http.NotFound)`, or the
mask is the untyped nil and the point is the empty literal
`image.Point{}`. Callees are resolved through type information, so
renamed imports are matched. The fix `use-wrapper-function` renames the
call and removes the arguments the wrapper fixes; it is safe because each
wrapper is defined as that call. The fix `use-not-found-handler` is a
suggestion, because `http.NotFoundHandler` returns an `http.Handler`
rather than an `http.HandlerFunc`. Both are withheld when the edited range
holds a comment.

## Fixture

`internal/rulecatalog/gocritic_style_b_test.go` covers every gocritic
positive outside the overlap above, a pointer `WaitGroup`, and the fixed
source. Near misses are gocritic's non-matching arguments, `-2`,
`strings.Map(unicode.ToUpper, s)`, a method value such as
`unicode.TurkishCase.ToUpper`, function values and literals, and a
non-empty `image.Point`.

## Divergence From gocritic

- `bytes.SplitN` with `-1` is reported for any arguments. gocritic's
  pattern spells the literal `bytes.SplitN(b, []byte("."), -1)`, which
  only matches a variable named b and a dot separator.
- `Add(-1)` and `Truncate(0)` are reported when the receiver expression is
  a `sync.WaitGroup` or `bytes.Buffer` or a pointer to one; gocritic
  matches only the value types. A call promoted from an embedded field is
  not reported, because the outer type may define its own `Done` or
  `Reset`, which the rewrite would call instead.

## False-Positive Boundary

Every report calls a wrapper defined as the reported call, so the rule
reports nothing that is wrong.

## Hit Run

A read-only, capped run on 2026-12-07 over the 12 Go modules of the
external application codebase and 253 local golib module directories,
including nested modules, ran the six rules ported for DEVELOP-6746
together. Seven golib module directories had packages that failed to
load from their local checkouts, all go-identity submodules and
go-passkey whose tests no longer match a changed dependency; their other
packages were analysed. A probe module confirmed that each rule reports
through the command line. The rule reported nothing.

## Preset

A readability rewrite, so the opt-in `style` preset.

## Compatibility

A new rule in an opt-in preset. Default output does not change. It ships
in a minor release.

## Cost

Constant work per call.
