# Unchecked Index Bound Rule Admission, 2026-12-05

## Decision

Rejected. The corpus shows no defect, and most reports are either deliberate
uses of the -1 result or searches the input is known to satisfy.

## Candidate

`strings.Index` and its relatives return -1 when nothing is found.
`s[:strings.Index(s, ":")]` then panics, and `s[strings.Index(s, ":")+1:]`
returns the whole string. The candidate from a comment on DEVELOP-6616
reports such a result used as a slice bound, directly or through a variable,
with no check for -1 first.

## Prototype

A types-tier prototype reported a slice bound that was a `strings` or
`bytes` search call, optionally plus a constant, or a local variable assigned
once from one and not compared earlier in the function.

## Evidence

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy reported 42 sites, 30 of them in tests. Among the 12
production sites:

- `s[strings.LastIndex(s, sep)+1:]`, the idiom for "the part after the last
  separator, or all of it", used on purpose in `go-identity` host label
  checks and in Glippy's `rootPackagePath`;
- searches guarded by `strings.Contains` or a `switch` with `case -1`, as in
  `go-config/config.go` and `go-http-client/egress.go`;
- searches the input format guarantees: an exponent in
  `strconv.FormatFloat(value, 'e', ...)` output in
  `mono/apps/track/.../netlux/php_json.go`, a digit after a regular
  expression match in `go-international/postal/syntax.go`, and a slash in a
  JSON pointer in `go-openapi/compose/merge.go`.

Dropping the `+1` form and recognizing `Contains` and `switch` guards would
leave only reports that rely on format guarantees, with no defect among them.

## Recommendation

`strings.Cut` and `bytes.Cut` express the check in the code. A modernization
that suggests `Cut` for a checked `Index` followed by slicing is a better fit
than a correctness rule, and can be proposed separately.
