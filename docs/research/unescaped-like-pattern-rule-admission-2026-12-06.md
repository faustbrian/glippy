# Unescaped LIKE Pattern Rule Admission, 2026-12-06

## Defect

In a SQL `LIKE` or `ILIKE` pattern, `%` matches any text and `_` any one
character, and `\` escapes them by default in PostgreSQL. A search that
wraps request input in wildcards, as in `'%' || $1 || '%'` or a parameter
built as `"%" + q + "%"`, lets the client send wildcards of its own. A
single `%` matches every row: the search no longer narrows what it returns,
and the query scans the whole table. PostgreSQL's pattern matching
documentation describes the wildcards and the escape character. Part of
DEVELOP-6618.

## Existing Coverage

`sql-value-interpolation` reports values spliced into SQL text. A LIKE
pattern passed as a query parameter is safe from SQL injection, so nothing
reported wildcard injection.

## Contract

The rule reads the constant SQL argument of every call that `querySources`
recognizes, including wrapper and interface receivers, with `sqlscan`. For
each `LIKE` or `ILIKE`, it reads the pattern expression that follows:
parameters (`$n`, or `?` when the query has no `$n`, also inside operator
tokens such as `=?` and `||?||`), constant strings, `||`, casts, and calls
of `lower`, `upper`, `trim`, `btrim`, `ltrim`, `rtrim`, `concat` and
`unaccent`, which keep the value's wildcards. The arguments of any other
SQL function, such as `replace`, `regexp_replace`, `translate` or
`coalesce`, are skipped, because the function can escape or replace the
value. It maps each parameter to the call's argument and
reports the argument when:

- it derives from a `*http.Request` parameter of the function, through the
  shared tracker with `path-traversal-flow`'s propagation; and
- wildcards are added around it: a `%` in a constant string of the SQL
  pattern, or a constant containing `%` in the Go argument expression,
  directly, in `fmt.Sprintf`'s format as `%%`, or through a local assigned
  once.

A value passed through `strings.Replace` or `strings.ReplaceAll` of `%`,
`_` or `\`, a `strings.Replacer`, a function or method whose name contains
`escape`, other than the `html` and `net/url` escapers such as
`url.QueryEscape`, which leave `%` and `_` alone, or any function outside
`fmt`, `strings`, `path`, `path/filepath` and `net/url` counts as escaped.
So does a value the function checks with `strings.ContainsAny`, `IndexAny`
or `ContainsRune` for `%` or `_`, or with a regexp's `MatchString`, in the
condition of an `if` statement whose body ends in a return, a panic, a
continue, or a break that leaves a loop. A check whose result is first
stored in a variable, or whose `if` body only logs and goes on to the
query, does not count; the first is a known miss that can report a guarded
value. A check written directly on a request read, as in
`strings.ContainsAny(r.FormValue("q"), "%_")` before
`q := r.FormValue("q")`, names no variable and is not credited, a rare
false positive. Each argument is reported once per call. A pattern taken
from the request whole, with no added wildcards, is not reported, because
the caller may mean to accept wildcards. Spread arguments and SQL built at
run time are not followed.

## Near Misses

Each has a fixture: a `strings.Replacer`, an escaping helper, and
`strings.ReplaceAll` of `%`; a request pattern used whole; `=` instead of
`LIKE`; a parameter that is not request input; a wildcard on another
parameter; a spread argument list; SQL built at run time; a placeholder
number past the arguments; a value rejected after `ContainsAny`,
`ContainsRune` or a regexp check, by a return, a check in the `if`
initializer, a panic, a continue, a break out of a loop and a labeled
break out of a loop; an `Escape` method on a request value;
escaping with nested `replace` in the SQL; `coalesce($1, '%')`; and test
files. Positives: `"%"+q+"%"` with
`$1`, `'%' || $1 || '%'` in the SQL, `fmt.Sprintf("%%%s%%", q)` with a `?`
placeholder, a trimmed value made into a prefix pattern through two locals
with `lower($1)::text`, a pattern closed by a parenthesis, `?`
placeholders after `id=?` and inside `'%'||?||'%'`, one argument used by
two patterns, which is reported once, `upper($1) || '%'`,
`url.QueryEscape` and `url.PathEscape`, and checks that do not leave: an
`if` body that logs, counts or waits, an empty body, a check stored in a
variable, a `for` condition, a break that ends a `switch`, and a labeled
break out of a `switch`.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, and over Glippy itself, reports
nothing, so the rule is preventive. Eight golib modules did not load because
their local dependencies are out of step and were not checked:
`go-identity/apikey/postgres`, `go-identity/http/scim`,
`go-identity/http/session`, `go-identity/oauth`, `go-identity/reference`,
`go-identity/risk/postgres`, `go-library-tools/release/compatibility-consumer`,
and `go-passkey`.

The compiler and `go vet` treat SQL as an ordinary string and do not look
at LIKE patterns on any supported Go version. The rule reads only the
constant SQL of recognized query calls in functions that take a request, so
its cost is one `sqlscan` tokenization per such call.

## Preset

`suspicious`, with the safety and suspicious categories. The client
broadens a search it controls, which is a real defect whenever the pattern
was meant to match the input literally.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the query calls and the tracker. It visits
function declarations, skips test files, generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. The escape character and the place to escape depend on the query.

## Compatibility

New rule in the `suspicious` preset. It does not change the `default` or
`recommended` profiles, so it is a minor change; `strict` and `pedantic`
include it.
