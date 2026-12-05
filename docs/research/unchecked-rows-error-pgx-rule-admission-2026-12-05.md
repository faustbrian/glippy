# `unchecked-rows-error` pgx v5 Extension Admission, 2026-12-05

## Decision

Extend `unchecked-rows-error` to pgx v5 `pgx.Rows` and keep it in the
opt-in `suspicious` preset at warning severity. pgx v5 is the standard
Postgres client in our code, so the rule now checks pgx first and
`database/sql` second. A direct identifier-backed `Rows.Next` loop must
observe the matching `Rows.Err` result on every normally returning path
after the loop, except over borrowed rows as described below.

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
combined ordering, a rows parameter the function closes, and a `Next`
promoted through a struct embedding `pgx.Rows`. Near misses cover
`return rows.Err()`, an `Err` check in a condition, `pgx.CollectRows`,
borrowed pgx and `database/sql` rows parameters in a function and a
function literal, and a local type with `Next` and `Err` methods. The
existing `database/sql` fixtures now close the rows they iterate so that
they stay owned positives.

## Borrowed Rows

A `Next` loop over a rows value received as a parameter is not reported
when the function never calls `Close` on that value. Such rows are
borrowed: the owner that queried them, and that will close them, is
expected to check `Err` after the helper returns. This applies to
`database/sql` rows as well as pgx rows, so a `database/sql` helper of
this shape that reported before no longer does. A parameter the function
does close is treated as owned and still reported. Function literals
follow the same rule for their own parameters.

The exemption has a false negative: a helper that iterates borrowed rows
and is the only place that could check `Err`, because its caller
discards the rows afterwards, is no longer reported. The owner-checks
convention is the common one in our code, so the exemption removes more
noise than it hides.

Method identity uses the declaring receiver, so a `Next` or `Err`
promoted through a struct that embeds `pgx.Rows` or `*sql.Rows` is
recognized.

## False-Positive Boundary

The rule cannot correlate a flag set before an early `break` with a
later guarded `Err` check. That shape is deliberate code and is best
handled with a suppression or by checking `Err` unconditionally.

## Hit Run

A read-only run with only this rule enabled covered every module under
`~/Developer/mono/apps` at `ae64a43e27` and every `~/Developer/golib`
`go-*` module. Six modules in `go-scim`, `go-passkey` and `go-identity`
fail to load for unrelated dependency reasons and were not analyzed.
The run before the change produced no findings for this rule. After the
change one finding appeared:

| Location | Classification |
| --- | --- |
| `track/.../legacymigrate/postgres_stream_responses.go:224` | False positive. `break` sets `hasMore`, and `Err` is checked only when the loop ran to completion. That is correct, because `Next` had just returned true on the break path. |

Before the borrowed-rows exemption, five more findings appeared in
location's `legacyimport` semantic readers. Each iterated rows received
from `ReadSemanticRecords`, which closes them and checks `Err` after the
helper returns. The exemption removes all five.

Mono's analysis policy sets `presets = []` and does not select this
rule, so the extension adds no findings to its gate.

## Preset

Keep `suspicious`. The extension changes coverage, not the precision
profile that kept the rule out of the default presets.

## Compatibility

The rule sits in the opt-in `suspicious` preset. Extending it to pgx rows
can add findings for projects that enable that preset, and the
borrowed-rows exemption removes some `database/sql` findings, so the
change ships in a minor release, not a patch. Code that newly reports
adds `return rows.Err()` or an `Err` check after the loop, or moves to
`pgx.CollectRows`.

## Cost

The rule now runs one additional candidate pass over the function's CFG
blocks per specification, plus one body walk for each candidate whose
receiver is a parameter. Both are linear in the function size.

## Revisit Triggers

Revisit the borrowed-rows exemption if dogfood shows helpers whose
callers drop the rows without checking `Err`.
