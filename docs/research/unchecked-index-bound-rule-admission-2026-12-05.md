# Unchecked Index Bound Rule Admission, 2026-12-05

## Defect

`strings.Index` and its relatives return -1 when nothing is found.
`s[:strings.Index(s, ":")]` then panics, and `s[strings.Index(s, ":")+1:]`
silently returns the whole string. Carrier responses and headers that lack
the separator hit exactly this. The candidate came from a comment on
DEVELOP-6616.

## Sources

The `strings` and `bytes` documentation for `Index`, `IndexByte`,
`IndexRune`, `IndexAny`, `IndexFunc` and the `LastIndex` forms ("or -1 if
... is not present"), and the Go specification on slice expressions.

## Existing Coverage

No Glippy rule, `go vet` analyzer or Staticcheck check reports an unchecked
search result used as a slice bound. `index-for-contains` reports searches
compared with -1 that `Contains` expresses better.

## Contract

Within one top-level function, the rule reports a low or high slice bound
that is a `strings` or `bytes` search call, or that call plus a constant,
directly or through a plain local variable assigned once from it, when:

- the function neither compares nor switches on the variable before the
  slice;
- no earlier `Contains`, `ContainsRune`, `ContainsAny`, `ContainsFunc`,
  `HasPrefix`, `HasSuffix`, `Count` or `Cut` call from the same package has
  the same arguments, written the same way, naming the same constant text,
  such as `"["` and `'['`, or written `string([]byte{c})` for the byte `c`
  of an `IndexByte` or `LastIndexByte` search;
- no earlier comparison, such as `>= 0`, `!= -1`, `> 0` or `== 0`, tests a
  call of the same search function with the same arguments;
- the search is not `Index` or `LastIndex` for `""` or `nil`, which returns
  0 or the input's length and never -1.

A search call used directly as a bound outside a test file is left to
`negative-search-bound`, so the two rules never report the same site.

## Near Misses

Each has a fixture: a compared variable, a variable used in a `switch`, a
`Contains` guard, a `HasPrefix` guard, a `Contains("/")` guard for
`IndexByte('/')`, a `string([]byte{c})` guard for `LastIndexByte(c)`, a
`Count` guard, a `Cut` guard, earlier comparisons of the same call with
`>= 0`, `!= -1`, `> 0` and `== 0`, searches for `""` and `nil`, a
reassigned variable and a search result used as an index rather than a
slice bound. A guard on other arguments does not count.

## Noise

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy reported 39 sites, 30 of them in tests, which slice known
fixture text. Accepting `Count`, `Cut` and comparisons of the same call
as checks, and skipping searches for `""` and `nil`, left the same 39
sites. The latest run, on 2026-12-06, covered every module in the
monorepo and golib at any depth, 268 modules including Glippy, and
reported 40 sites, 30 of them in tests; the added site is in
`go-identity/oauth`, which did not load in the earlier run. None of the 10
production sites is a defect:

- `s[strings.LastIndex(s, sep)+1:]`, the idiom for the part after the last
  separator or the whole string, used on purpose in
  `go-identity/http/network.go`, `go-identity/session/provider_preauth.go`,
  `go-identity/oauth/onetap/callback.go` and Glippy's `redundant_assertion_nil_check.go` and
  `unreachable_from_main.go`;
- searches the input format guarantees: an exponent in
  `strconv.FormatFloat(value, 'e', ...)` output, twice in `.../php_json.go` in
  an application's carrier adapter, a digit after a regular expression match in
  `go-international/postal/syntax.go`, a slash in a JSON pointer in
  `go-openapi/compose/merge.go`, and the `<` of an element the XML decoder just
  started in `go-wire/soap/soap.go`.

## Preset

The rule was first rejected as noise. Under the rule admission policy a
correct but noisy rule is admitted into the opt-in `restriction` preset for
code that wants every search result checked or written with `strings.Cut`.
The narrow form, a search call used directly as a bound in production code,
is admitted separately into `suspicious` as `negative-search-bound`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the `strings` and `bytes` calls and variable
identity. It reads whole files, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. What a missing separator should do is a program decision.
