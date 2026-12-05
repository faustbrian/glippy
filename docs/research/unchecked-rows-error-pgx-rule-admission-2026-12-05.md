# `unchecked-rows-error` pgx v5 Extension Admission, 2026-12-05

## Decision

Extend `unchecked-rows-error` to pgx v5 `pgx.Rows` and keep it in the
opt-in `suspicious` preset at warning severity. pgx v5 is the standard
Postgres client in our code, so the rule now checks pgx first and
`database/sql` second. The contract is unchanged in every other respect:
a direct identifier-backed `Rows.Next` loop must observe the matching
`Rows.Err` result on every normally returning path after the loop.

The extension reuses the shared iteration-error engine with a second
type specification rather than adding a new rule. The two APIs share
the same defect, the same message and the same remedy, and one rule ID
keeps suppressions and configuration stable for code that moves from
`database/sql` to pgx.

## Defect And Sources

The pgx v5 `Rows` interface documents that `Next` returns false both at
the end of the result set and when an error occurs, and that `Err` must
be consulted to tell the two apart. Returning collected rows without
that check turns a failed read, a dropped connection, or a server-side
error raised mid-stream into a successful partial result. Postgres sends
some errors, such as a division by zero in a later row, only after
earlier rows have been delivered, so the failure is not limited to
network faults.

`pgx.CollectRows`, `pgx.CollectOneRow`, `pgx.ForEachRow` and the other
collection helpers check `Err` themselves. They have no `Next` loop at
the call site, so the rule never reports them. That is the idiomatic
pgx path and the recommended remedy alongside an explicit `Err` check.

`rowserrcheck` covers `database/sql` and, in recent versions, pgx, but
counts any reachable `Err` call including `_ = rows.Err()`. The reasons
recorded in the 2026-08-14 admission for preferring the stricter
every-path contract apply unchanged.

## Fixture

`internal/rulecatalog/pgx_lifecycle_test.go` builds a stub pgx v5 module
through a `replace` directive. Positives cover rows from `pgx.Conn.Query`,
`pgxpool.Pool.Query` and `pgx.Tx.Query`, a loop checked on only one
branch, and a `database/sql` loop in the same package to pin the
combined ordering. Near misses cover `return rows.Err()`, an `Err` check
in a condition, `pgx.CollectRows`, and a local type with `Next` and
`Err` methods. The existing `database/sql` fixtures still pass
unchanged.

## False-Positive Boundary

The rule reports a loop over a rows value received as a parameter, as it
already did for `database/sql`. A helper that iterates borrowed rows and
leaves the `Err` check to the owner therefore reports. The rule also
cannot correlate a flag set before an early `break` with a later guarded
`Err` check. Both shapes are deliberate code and are best handled with a
suppression or by moving the check into the iterating function.

## Hit Run

A read-only run with only this rule enabled covered every module under
`~/Developer/mono/apps` at `ae64a43e27` and every `~/Developer/golib`
`go-*` module. The run before the change produced no findings for this
rule. Six modules in `go-scim`, `go-passkey` and `go-identity` fail to
load for unrelated dependency reasons and were not analyzed, as in
earlier hit runs. After the change, six findings appeared, all in mono:

| Location | Classification |
| --- | --- |
| `location/.../legacyimport/semantic_reader.go:153` | Borrowed rows; `ReadSemanticRecords` checks `Err` after the helper returns |
| `location/.../legacyimport/semantic_reader.go:207` | Same borrowed-rows helper shape |
| `location/.../legacyimport/semantic_reader.go:286` | Same borrowed-rows helper shape |
| `location/.../legacyimport/location_semantic_reader.go:21` | Same borrowed-rows helper shape |
| `location/.../legacyimport/vendor_semantic_reader.go:16` | Same borrowed-rows helper shape |
| `track/.../legacymigrate/postgres_stream_responses.go:224` | `break` sets `hasMore`; `Err` is checked only when the loop ran to completion, which is correct because `Next` had just returned true |

None of the six is a defect. All six follow from the existing contract
and would also report for `database/sql` code of the same shape. Mono's
analysis policy sets `presets = []` and does not select this rule, so
the extension adds no findings to its gate. The borrowed-rows shape is the larger noise source
and is recorded below as the revisit trigger.

## Preset

Keep `suspicious`. The extension changes coverage, not the precision
profile that kept the rule out of the default presets.

## Cost

The rule now runs one additional candidate pass over the function's CFG
blocks per specification. The pass is a linear scan of loop blocks and
only does further work for loops whose condition is an exact `Next` call
on the target type.

## Revisit Triggers

Treat rows received as a parameter as borrowed, and skip them, if more
codebases show the owner-checks convention. That would change the
`database/sql` contract as well and needs its own admission.
