# CSV Formula Injection Rule Admission, 2026-12-06

## Defect

A spreadsheet opening a CSV file treats a cell that starts with `=`, `+`,
`-`, `@`, a tab, or a carriage return as a formula. A cell taken from user
data, such as a shipment reference or a recipient name, can then run a
formula on the machine of whoever opens the export: DDE commands in older
Excel, or `HYPERLINK` and `WEBSERVICE` calls that send other cells to
another site. OWASP's CSV injection guidance is to prefix such cells with a
single quote and quote every cell, or to strip the leading character. Our
portals export shipment and invoice CSVs. Part of DEVELOP-6618.

## Existing Coverage

`unchecked-csv-writer-error` checks that a CSV writer's error is checked.
Nothing looks at cell content.

## Contract

This record admits two rules over the same cells: the elements of a
`[]string` literal passed to `(*csv.Writer).Write`, directly or through a
local assigned once, and of `[][]string` literals passed to `WriteAll`.

- `csv-formula-injection` (restriction) reports every cell that is not
  neutralized. A cell is neutralized when it is a constant, a `strconv`
  result or a `fmt.Sprintf` with a leading numeric verb, `strings.TrimLeft`
  with a cutset holding `=`, `+`, `-`, `@`, a tab and a carriage return, a concatenation or
  `fmt.Sprintf` whose leading constant text is not empty and does not start
  with a formula character, or the result of a function outside `fmt`,
  `strings`, `path`, `path/filepath` and `net/url`, which is taken to be a
  sanitizer. A formatted number can start with `-` but is a number, not a
  formula. A variable is followed through its assignments: it is
  neutralized when every assignment is, when an assignment prefixes it with
  safe text as in OWASP's `v = "'" + v`, whether or not that is
  conditional, when it starts as safe constant text and only grows with
  `+=`, which cannot change its first character, or when the function
  checks it with `strings.ContainsAny`, `IndexAny`, `ContainsRune` or
  `HasPrefix` for a formula character, or with a regexp's `MatchString`, in
  the condition of an `if` statement whose body ends in a return, a panic,
  a continue, or a break that leaves a loop. A check whose result is first
  stored in a variable, or whose `if` body goes on to write the cell, does
  not count, and neither does a check written directly on a request read
  before the value is stored, which names no variable. The rule cannot tell which
  stored values came from users, so it is opt-in.
- `request-csv-formula-injection` (suspicious) reports the same cells only
  when they derive from a `*http.Request` parameter of the function, through
  the shared tracker. That is provably user-controlled.

Records built with `append` or passed in from elsewhere are not followed.

## Near Misses

Each has a fixture: OWASP's conditional quote prefix, an unconditional
`v = "'" + v`, a `safe := "'" + v` copy, `v := "'"` followed by `v += x`, `strings.TrimLeft` of the formula
characters, values rejected after `HasPrefix`, `ContainsRune` or a regexp
check, a sanitizer function, a `strconv` result, a constant,
a concatenation with a safe constant prefix, a `fmt.Sprintf` with a safe
leading text, records built with `append` or passed in, `WriteAll` of a
record variable, and test files. Positives for the restriction rule: a
field, a method result, a `strings` result, a concatenation starting with
`=`, a `fmt.Sprintf` starting with a verb, `fmt.Sprint`, a concatenation
starting with a field, a `WriteAll` literal, a request value, a request
value whose `HasPrefix` check only counts a metric, `strings.TrimLeft`
without the tab and carriage return, and `+=` onto a parameter, an empty
string or a variable declared without a value; only the two request values
are positives for the suspicious rule.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, and over Glippy itself, reports
nothing for `request-csv-formula-injection` and 31 cells for
`csv-formula-injection`, all in developer tooling that writes its own data:

| Location | Cells | Classification |
| --- | ---: | --- |
| `go-openapi` `internal/specification` matrix and object exports | 15 | specification identifiers and text from the repository's own sources |
| `go-concurrency-limit` benchmark report | 4 | workload and implementation names from the benchmark configuration |
| `go-jsonapi` and `go-jsonrpc` interoperability runners | 12 | decision IDs, case names and outcomes from the test matrix |

None writes user data, so nothing is filed; this is why the broad form is
opt-in. A first run also reported three `fmt.Sprintf("%.3f", ...)` cells;
a leading numeric verb now counts as neutralized, since its output is a
number. The Go applications in the monorepo only read CSV (Postal's
GePosit decoder); the portal exports this ticket names are not written in
these modules. Eight golib modules did not load because
their local dependencies are out of step and were not checked:
`go-identity/apikey/postgres`, `go-identity/http/scim`,
`go-identity/http/session`, `go-identity/oauth`, `go-identity/reference`,
`go-identity/risk/postgres`, `go-library-tools/release/compatibility-consumer`,
and `go-passkey`.

The compiler and `go vet` do not look at CSV cell content on any supported
Go version. The rules inspect only the records of `encoding/csv` writer
calls, so their cost is negligible.

## Presets

`csv-formula-injection` is `restriction`, enabled only by exact ID.
`request-csv-formula-injection` is `suspicious`. Both carry the safety and
suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

Both rules need types for the CSV writer and the tracker. They visit
function declarations, skip test files, generated files and packages with
type errors, support Go 1.25 and later, and honor ordinary suppressions.

## Fix

None. Prefixing a quote changes the exported value, which a consumer that
reads the CSV back may not expect.

## Compatibility

`request-csv-formula-injection` is new in the `suspicious` preset and
`csv-formula-injection` is a new opt-in rule. Neither changes the
`default` or `recommended` profiles, so this is a minor change; `strict`
and `pedantic` include the suspicious rule.
