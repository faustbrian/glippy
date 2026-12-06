# `pgtype-null-unchecked` Rule Admission, 2026-12-05

## Decision

Admit `pgtype-null-unchecked` to the opt-in `restriction` preset at
warning severity. The rule reports a read of any field other than
`Valid` on a `pgtype` struct that has a `bool` `Valid` field, such as
`Text.String`, `Int8.Int64`, `Timestamptz.Time` or a range's `Lower`,
when the same value's `Valid` field is not referenced earlier in the
function and the value was not built from a composite literal there.
Generated files and ill-typed packages are excluded, and no fix is
offered.

## Defect And Sources

pgx v5 scans SQL `NULL` into a `pgtype` value by setting `Valid` to
false and leaving the value field at its zero value, as the pgtype
documentation describes for every nullable type. Reading the value
field without `Valid` turns `NULL` into an empty string, zero or the
zero time, and nothing records that the value was missing.

## Contract

Values are identified by identifier and field-selector paths, such as
`row.Name`. A reference to `row.Name.Valid` anywhere earlier in the
function counts as a check; this is a textual stand-in for dominance
that misses unguarded reads after an unrelated check rather than
reporting guarded ones. Writes, increments, address-of operands such as
`&row.Name.String` passed to `Scan`, and values assigned a composite
literal in the function are not reported, and a value passed whole to a
call earlier in the function, such as a validation helper, counts as
checked. Function literals are checked against their own bodies.

## Fixture

`internal/rulecatalog/pgx_listen_null_test.go` uses a stub `pgtype`
package. Positives cover `Int8.Int64`, `Timestamptz.Time` and
`Text.String` reads without a check, a read before a later check, and a
read inside a function literal. Near misses cover reads after a `Valid`
guard on a value and through a pointer, a read after a validation
helper, values built from literals, a
multi-result assignment, writes, an increment, `&value.String`, a
`pgtype` struct without `Valid`, and a read through an index
expression.

## False-Positive Boundary

The rule cannot see the schema. sqlc and hand-written models often use
`pgtype.Timestamptz` or `pgtype.Text` for `NOT NULL` columns, and reading
those without `Valid` is correct. A value built by a constructor that
guarantees validity, or compared with a non-empty expected value, is
also correct. These are why the rule is opt-in.

Two textual gaps cause false positives. A parenthesized path such as
`(r).Name.String` does not match a check of `r.Name.Valid`, and
function literals are checked on their own, so a `Valid` check outside
a closure does not cover a read inside it.

## Hit Run

A read-only run covered every module in the private application monorepo at
`ae64a43e27` and every `~/Developer/golib` `go-*` module, with six modules
unloadable as in earlier runs. The first run reported 54 findings. Eleven of
them read a value only after passing it to a validation helper such as
`validTerminalTimestamp`, `validBackfillLifecycleTimestamp` or
`validConvergenceTimestamp`, which checks `Valid`; an earlier call that receives
the whole value now counts as a check. That run reported 43 findings. A rerun on
2026-12-06, with the monorepo still at `ae64a43e27`, current golib modules and
only `go-passkey` unloadable, reports 37 findings, 18 of them in tests. The six
go-identity findings no longer appear on its current code, where two of the
three files that held them are gone. None of the 37 is a defect:

| Location | Classification |
| --- | --- |
| application A `adapter/outbound/postgres/cache.go` and `cache_boundaries_test.go` (8) | Intended. `checked_at` and `expires_at` are `NOT NULL` in `000016_create_cache_schema.sql`. |
| application A `legacyimport/adapter/targetpostgres/run.go` (4) | Intended. `source_started_at`, `created_at` and `updated_at` are `NOT NULL` in the generated schema. |
| application A `legacyimport/adapter/targetpostgres` tests (6) | Intended. Test assertions on rows the test inserted. |
| application B `booking/adapter/evidence/postgres/store.go` (3) | Intended. `expires_at` and `created_at` are `NOT NULL` in `000002_retain_booking_evidence.sql`. |
| go-temporal `sql.go` and `range_test.go` (16) | Intended. The ranges come from a constructor that always sets `Valid`, after an explicit validity check on the wrapper. |

## Preset

`restriction`, per the opt-in policy for correct but noisy rules. No
narrow default form separates nullable from `NOT NULL` columns without
the schema.

## Compatibility

A new rule in an opt-in preset; it ships in a minor release.

## Cost

One walk of each function body. No CFG search or SSA.

## Revisit Triggers

Read sqlc's generated nullability, or a schema file, to admit a narrow
form for columns known to be nullable.
