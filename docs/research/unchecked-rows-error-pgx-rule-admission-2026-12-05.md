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
combined ordering, a rows parameter the function closes, a `Next`
promoted through a struct embedding `pgx.Rows`, and an
`INSERT ... RETURNING` loop with a `break` and a deferred `Close`
followed by `return ids, rows.Err()`, the same loop whose rows are
acquired in both branches of an `if`/`else` with the `RETURNING` query
in one of them, the loop over rows from local `query(ctx, sql, args...)`
helpers whose query parameter is a `string` or a named string type, a `WITH d AS (DELETE ... RETURNING id) SELECT` loop,
and a `database/sql` loop whose
rows are only logged afterwards. Near misses cover
`return rows.Err()`, an `Err` check in a condition, `pgx.CollectRows`,
borrowed pgx and `database/sql` rows parameters in a function and a
function literal, the `RETURNING` loop with `rows.Close()` before
`Err` and a labeled break, a `RETURNING` loop whose breaks, including labeled breaks
from a `switch` case and a `select` case, are each directly preceded by
`rows.Close()`, `SELECT` loops that break before `Err` with `returning`
in a comment, a string literal and a dollar-quoted body, a `SELECT` loop
followed by an `INSERT ... RETURNING` reassignment that is unreachable
after a `break`, a helper whose parameter before the variadic is not a
string, a `SELECT` loop whose reaching
acquisition is not the later `RETURNING` query, inner breaks that leave only nested loops,
a `SELECT` page and a non-constant query that break before `Err`, rows
handed to a helper or returned after the loop, and a local type with
`Next` and `Err` methods. The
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

## Err After Close

pgx v5 documents that `Rows.Err` is only reliable after the rows are
closed, either by `Close` or by `Next` returning false. A loop that ends
on a `break` leaves the rows open; `Close` then reads the remaining
protocol messages and stores any error it meets, which a preceding `Err`
call cannot see. For a data-modifying statement with `RETURNING`, that
error means the write failed after the rows already read, so checking
`Err` before `Close` can accept a failed write. For pgx rows where
any acquisition that reaches the loop on the control-flow graph is a
recognized database call whose constant query has a `RETURNING` clause,
when the loop can exit through a
`break` that targets it and is not directly preceded by a non-deferred
`rows.Close()`, the rule counts an `Err` check only after a direct,
non-deferred `rows.Close()` on the same path. The help text reads
`rows.Close(); return rows.Err()`.

`RETURNING` is read from the query scanned by `internal/sqlscan`, at any
query level, including a data-modifying common table expression. The
query is the argument of a recognized pgx or `database/sql` call or
wrapper, or otherwise the string-typed parameter directly before a final
variadic parameter, as in a local `query(ctx, sql, args...)` helper, so `returning` in a comment, a string literal or a
dollar-quoted body never matches. The acquisitions are the assignments
of the rows variable that reach the loop head: each path is walked
backward from the head to the last assignment of the variable, so rows
acquired in both branches of an `if`/`else` are held to the stricter
check when either branch runs a `RETURNING` query. An assignment from
anything but a single call, or one inside a function literal, adds no
query. A deferred `Close`
runs after the `return` evaluates `Err` and does not count. A `SELECT`
page abandoned early is exempt: its unread rows have no effect. A
non-constant query is not held to this rule because its kind is
unknown.

## Hand-Off

Rows returned after the loop, or passed to a call after the loop, are
handed off, and the code that receives them is expected to check `Err`.
Calls into `fmt`, `log` and `log/slog` only format their arguments and
are not hand-offs, so logging the rows does not silence the rule.
A loop variable initialized from a borrowed parameter, as in
`for r := rows; r.Next(); {}`, is treated as owned, because the rule
does not follow aliases; it reports, and is pinned as a positive.

## False-Positive Boundary

The rule cannot correlate a flag set before an early `break` with a
later guarded `Err` check.

## Hit Run

A read-only run with only this rule enabled covered every module in the private
application monorepo at `ae64a43e27` and every `~/Developer/golib` `go-*`
module. Six modules in `go-scim`, `go-passkey` and `go-identity` fail to load
for unrelated dependency reasons and were not analyzed. The run before the
change produced no findings for this rule. After the change one finding
appeared:

| Location | Classification |
| --- | --- |
| `internal/.../legacymigrate/postgres_stream_responses.go:224` in application A | False positive. It is a `SELECT` page: on the `break` path the loop stops after reading one row beyond the page, and the next page re-reads from the cursor, so skipping `Err` there loses nothing. The rule cannot see that the unchecked path only abandons a read-only page. |

An intermediate version that held every pgx loop with a `break` to
`Close` before `Err` reported five go-organization `SELECT` pages
(`dynamic_role.go`, `invitation_repository.go`, `repository.go` and
`team.go`). They read one row past the page limit and break, which is
safe for a read; limiting the requirement to `RETURNING` queries
removed them.

Before the borrowed-rows exemption, five more findings appeared in application
B's `legacyimport` semantic readers. Each iterated rows received from
`ReadSemanticRecords`, which closes them and checks `Err` after the helper
returns. The exemption removes all five.

The private application monorepo's analysis policy sets `presets = []` and does
not select this rule, so the extension adds no findings to its gate.

## Preset

Keep `suspicious`. The extension changes coverage, not the precision
profile that kept the rule out of the default presets.

## Compatibility

The rule sits in the opt-in `suspicious` preset. Extending it to pgx rows
can add findings for projects that enable that preset, and the
borrowed-rows exemption removes some `database/sql` findings, so the
change ships in a minor release, not a patch. Code that newly reports
adds `rows.Close(); return rows.Err()` after the loop, or moves to
`pgx.CollectRows`. Projects that do not enable `suspicious` see no
change.

## Cost

The rule now runs one additional candidate pass over the function's CFG
blocks per specification, plus one body walk for each candidate whose
receiver is a parameter and, for pgx loops with a `break`, one more to
find the query text. All are linear in the function size.

## Revisit Triggers

Revisit the borrowed-rows exemption if dogfood shows helpers whose
callers drop the rows without checking `Err`.
