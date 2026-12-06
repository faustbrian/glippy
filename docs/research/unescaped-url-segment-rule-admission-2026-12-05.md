# Unescaped URL Segment Rule Admission, 2026-12-05

## Problem

Our carrier and payment integrations build request URLs from tracking
numbers, postcodes and other identifiers. A value concatenated or formatted
into a URL path or query without `url.PathEscape` or `url.QueryEscape` breaks
when it contains `/`, `?`, `#`, `%` or a space, and can call a different
endpoint than intended. This is the third candidate of DEVELOP-6628 under
DEVELOP-6600.

## Existing Coverage

No glippy rule follows how request URLs are built. `http-response-*` rules
and `http/client-timeout` cover the response and the client.

## Contract

The rule `unescaped-url-segment` looks at the URL argument of
`http.NewRequest`, `http.NewRequestWithContext`, the package functions
`http.Get`, `http.Head`, `http.Post` and `http.PostForm`, and the same
`http.Client` methods, followed through one local variable assigned once in
the same function. When that URL is a `+` concatenation of strings, or a
`fmt.Sprintf` call with a constant format, the rule splits it into constant
text and operands, the `%s`, `%v` and `%q` arguments for `Sprintf`. It reports
an operand of the basic `string` type that lies in the path or query: after a
`/`, `?` or `#` that follows `://`, or after a first non-constant operand that
is taken as the base URL. It does not report an operand that is:

- a call to `url.PathEscape`, `url.QueryEscape`, `url.Values.Encode`, or
  `url.URL` `String`, `EscapedPath` or `RequestURI`, or a `strconv`
  formatting function;
- a field of the method's receiver, treated as configuration such as a base
  URL;
- a value of, or a conversion from, a named string type, treated as an
  already-safe identifier;
- a local variable assigned once from one of the above.

## Decisions

- The base and the host. A non-constant first operand is the base URL, and an
  operand between `://` and the first `/`, `?` or `#` is a host, which
  `PathEscape` would corrupt; neither is reported, as in
  `fmt.Sprintf("%s://%s/v1/%s", scheme, host, id)`. Only a `://` before any
  path character names the scheme, so the `http://` in
  `/cb?next=http://...` is part of the path and does not hide what follows.
- Constants, named constants and locals assigned a constant, such as
  `path := "/health"`, are never reported.
- Configuration. The ticket asks for configured base-URL fields and safe
  identifier types. Rather than a configuration list, fields of the method's
  receiver count as configuration, so a client's base URL is accepted while a
  request DTO's `shipment.TrackingNumber` is reported. Any named string type
  counts as already validated, so a project marks a safe identifier by giving
  it its own type; note that this means a `type TrackingNumber string` that
  is never validated also silences the rule.
- Conversions. `string(x)` is safe only when `x` has a named string type; a
  conversion from bytes, such as `string(raw)`, is reported.
- `fmt.Sprintf` formats with explicit argument indexes or starred widths are
  not followed.
- Follow-through is one level: a URL built in a local variable assigned once
  is followed, but a path passed in as a parameter is not traced to its
  callers, which is the rule's main false-positive source.
- `strings.Join`, `url.JoinPath` and `path.Join` are not followed.
- Test files are excluded; tests build URLs for servers they control.

## Fix

No fix is offered. Whether a segment needs `PathEscape` or `QueryEscape`
depends on where it lands, and an operand may already be escaped by its
builder.

## Sources

- `net/url` documentation for `PathEscape`, `QueryEscape` and `Values.Encode`.
- `net/http` documentation for `NewRequestWithContext`, which parses the URL
  string as given.

## Fixture

`internal/rulecatalog/unescaped_url_segment_test.go`.

Positives: a call result concatenated after `c.base + "/shipments/"`, the
second `%s` and a `%v` argument of `fmt.Sprintf("%s/postcodes/%s?country=%v",
...)`, a segment in a URL built in a local variable and passed to
`http.Client.Get`, a parenthesized segment passed to `http.Post`, a segment
directly after a non-constant base, a DTO field `s.TrackingNumber` by `+` and
by `%q`, a local assigned from that field, a `string(raw)` conversion from
bytes, the path segment of `%s://%s/v1/%s`, a query value after `?`, and a
value after `/cb?next=http://`, both in a full URL and after a non-constant
base.

Near misses: a local assigned a constant path by `:=` and by `var`, a local
assigned a named constant, a named constant path,
`url.PathEscape` and `url.QueryEscape` segments,
`url.Values.Encode`, a host and port between the scheme and the path, the host
in `%s://%s/v1/%s`, a field of the method receiver, a conversion of a named
string type directly and through a local, `strconv.Itoa`, a `%d` argument, a
local assigned once from `PathEscape`, a URL that is a single variable, a base
followed by a constant, a URL variable assigned twice, a `Sprintf` with
explicit argument indexes, a `Sprintf` that is not a request URL, values of a
named string type in both forms, and a raw segment in a `_test.go` file.

## False-Positive Boundary

A report is wrong when the operand is already safe for reasons the rule does
not see: a path parameter whose callers pass constants or escaped values, or
a string validated elsewhere. All four corpus reports are of that kind, which is
why the rule is opt-in.

## Frequency, Cost, And Dogfood

A read-only run over all 12 modules in the application monorepo and all 256
golib modules, at any depth, found four reports:

| Location | Class |
| --- | --- |
| `mono/apps/mcp/internal/shipit/client.go:252` | false positive: `path` is built by its callers from constants, with `url.PathEscape` and `url.Values` for the variable parts |
| `mono/apps/track/cmd/track-rpc-benchmark/main.go:858` | false positive: a benchmark tool's `path` parameter that its callers pass as constants |
| `golib/go-identity/risk/hibp/checker.go:448` | false positive: `string(prefix[:])` converts a hash prefix whose bytes are hexadecimal digits |
| `golib/go-identity/reference/cmd/identity-baseline/exercise.go:57` | false positive: a baseline exercise tool's `path` parameter, found with `GOWORK=off` |

Eight modules reported
load errors in that checkout because of in-progress cross-module changes. In
`go-identity/oauth`, `go-identity/http/scim`, `go-identity/http/session`,
`go-identity/risk/postgres` and `go-passkey` only the test package failed, so
production code was analyzed. `go-identity/reference` loads with
`GOWORK=off`, which found the third report. `go-identity/apikey/postgres` and
`go-library-tools/release/compatibility-consumer` did not load; neither
builds request URLs.

## Preset

The rule joins `restriction`. Every report is a raw string in a URL, but a
path parameter built safely by its callers is the common case the rule cannot
see through, so a project that wants every segment escaped at the request
site opts in.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits files, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
