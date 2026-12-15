# Database Call Without Context Rule Admission, 2026-12-05

This record covers two rules: `database-call-without-context`, in
`suspicious`, and its opt-in companion
`database-call-without-context-variant`, in `restriction`.

## Problem

A database call that does not carry the caller's context keeps running after
the request is canceled or its deadline passes. It holds its pooled connection
the whole time, so under load abandoned queries drain the pool and healthy
requests queue behind them. This is part of DEVELOP-6603 under DEVELOP-6600,
the scaling and long-term stability rule gaps.

pgx v5 is the standard Postgres driver for our services, so the rules target
pgx first. Every pgx v5 call takes a `context.Context`, so the pgx form of the
mistake is passing a root context, `context.Background()` or
`context.TODO()`, while the caller's context is in scope. database/sql and
sqlx have that form too, through their `...Context` methods, and also keep
older methods such as `Query`, `Exec`, `QueryRow`, `Prepare`, `Begin`, `Ping`,
`Get` and `Select` that call `context.Background` internally.

## Existing Coverage

`api/forbidden-call` can forbid the database/sql methods per repository with a
replacement, but nothing configures it by default. `context-background`,
`context-todo` and `context/no-background` report root contexts everywhere,
as restriction or policy rules with package exemptions; they do not know that
the call is a database call or that a context was available. No rule reports
the database calls themselves.

## Contract

A context is in scope at a call when a `context.Context` variable, or an
`*http.Request` variable through its `Context` method, is declared before the
call and is what its name resolves to at the call. Parameters and locals both
count, and a function literal sees the contexts of its enclosing functions.
The context used is taken from the nearest function that has one, preferring
a `context.Context` over a request in that function.

`database-call-without-context` reports, outside test files and outside
calls in a defer statement:

1. A call to a function or method of pgx v5 (`github.com/jackc/pgx/v5` and its
   subpackages such as `pgxpool` and `pgconn`), database/sql or sqlx whose
   first parameter is a `context.Context`, when that argument is
   `context.Background()` or `context.TODO()` written directly and a context
   is in scope. Message key `database-call-root-context`.
2. A call to a database/sql or sqlx function or method that has no context
   parameter while a `...Context` variant exists on the same receiver or in the
   same package, such as `Query` and `QueryContext`, `Exec`, `QueryRow`,
   `Prepare`, `Ping`, `Tx.Stmt`, and sqlx `Get`, `Select`, `Queryx`,
   `MustExec`, `NamedExec` and the package functions such as `sqlx.Select`,
   when a context is in scope. `Begin` maps to `BeginTx`, and sqlx `Beginx`
   and `MustBegin` map to `BeginTxx` and `MustBeginTx`. Message key
   `database-call-without-context`.

`database-call-without-context-variant` reports the second shape where no
context is in scope, such as in `main`, `init` or a function that accepts no
context, so a call site is reported by at most one of the two rules.

## Decisions

- Cleanup. Calls in a defer statement, including inside a deferred function
  literal, are not reported, and neither are pgx `Rollback` and `Close` calls
  with a root context anywhere. In pgx v5 a `Rollback` or `Close` whose
  context is already canceled closes the pooled connection instead of
  returning it, so `defer tx.Rollback(context.Background())`,
  `_ = tx.Rollback(context.Background())` on an error branch and
  `conn.Close(context.Background())` are the correct patterns. A deferred
  call with a context in scope is reported by neither rule.
- Goroutine and callback boundaries. A context reached across a function
  literal launched with `go`, or passed as an argument to a call such as
  `t.Cleanup` or a shutdown hook, may already be canceled when the literal
  runs. Such a call is reported without a fix, and only then does the help
  name `context.WithoutCancel` for work that must outlive the caller.
- Fixes. `use-context-variant` renames the method to its Context variant and
  inserts the context as the first argument, with `nil` options for `BeginTx`,
  `BeginTxx` and `MustBeginTx`. `pass-scope-context` replaces the root context
  with the context in scope, `request.Context()` for a request. Both are
  suggestions: a query that inherits the caller's context stops when the
  caller is canceled, which is the point, but it changes behavior for work
  that must finish. A fix is withheld when more than one context of the
  chosen kind is visible, when one of the other kind is nearer,
  when the context comes across a boundary, and when an existing argument is
  not assignable to the variant's parameter, as with `sqlx.Get` given a
  `Queryer` that is not a `QueryerContext`.
- The context-free shape without a context in scope is a separate opt-in rule.
  Such a call is still uncancellable, but a command-line tool or migration
  run from `main` may reasonably have no context to pass, so per the opt-in
  policy it belongs in `restriction`.
- Tests. `_test.go` files are excluded. Tests run setup and cleanup queries
  with root contexts, and `test-context-not-t-context` already moves tests to
  `t.Context()` where that is safe.
- Method values such as `query := db.Query` are not reported, because the call
  site is elsewhere and may pass through a variable of function type.

## Follow-up

Our services reach pgx through wrappers, such as `go-postgres`'s pool, and
through sqlc's `DBTX` interface. Calls through them are not database calls by
these rules' definition. Covering them needs receiver resolution for
interfaces shaped like pgx and database/sql, which DEVELOP-6629 adds as shared
resolution in `internal/sqlscan`: the scanner PR plus its follow-up for those
interfaces. These rules will switch to it once it lands.

## Sources

- database/sql documentation for `DB.Query`, `DB.Exec`, `DB.Begin` and their
  Context variants, which states that the non-Context methods use
  `context.Background` internally.
- pgx v5 documentation, where every query method takes a context first, and
  its connection handling, which closes a connection whose operation was
  canceled.
- The `noctx` linter, which reports the same shape for `net/http` and
  database/sql.

## Fixture

`internal/rulecatalog/database_call_without_context_test.go` builds a module
with stub pgx v5 and sqlx packages; the sqlx stub keeps the real `Queryer` and
`QueryerContext` shapes.

Root-context positives with a fix: `pgxpool.Pool.Exec` and `QueryRow`,
`pgx.Conn.Query` with a parenthesized root, `pgx.Tx.Exec` through the
interface, the package function `pgx.BeginFunc`, database/sql
`DB.ExecContext`, a function literal called in place, a `pgxpool.Pool.Begin`
after `ctx` is re-declared by `context.WithCancel`, a handler whose fix is
`request.Context()`, and a local context from `context.WithTimeout`.

Root-context positives without a fix: inside a goroutine literal, inside a
`t.Cleanup` callback, and with two contexts visible. A call before a loop
body's `ctx, cancel := context.WithTimeout(ctx, ...)` still gets the outer
`ctx`, and a handler literal returned from `routes(ctx)` and one registered
with `http.HandleFunc` get `request.Context()`.

Context-free positives without a fix, with help naming
`context.WithoutCancel`: inside a goroutine, inside a `t.Cleanup` callback,
and inside a goroutine in a handler, crossing into its request.

Context-free positives: database/sql `DB.Query`, `DB.Exec`, `Tx.QueryRow`,
`Stmt.Exec`, `Tx.Stmt`, `DB.Begin`, `DB.Ping` and `DB.Prepare`; sqlx
`DB.Get`, `Beginx`, `MustBegin`, `Exec` through the embedded `*sql.DB`,
`Queryx`, `NamedExec` and `MustExec`; `sqlx.Tx.Exec` promoted from `*sql.Tx`;
the package function `sqlx.Select`; and `sqlx.Get` given a `Queryer`, which
gets no fix. Both fixes are applied and the fixed files are compared whole.
`database-call-without-context-variant` reports a context-free `Exec` and
sqlx `Get` in a function without a context and a `Ping` in `init`.

Near misses: `defer tx.Rollback(context.Background())`, the same inside a
deferred function literal, `defer conn.Close(context.Background())`,
`_ = tx.Rollback(context.Background())` on an error branch,
`conn.Close(context.Background())` outside a defer, and a deferred
context-free `Exec`; a root context in a function without a context,
with a blank context parameter, stored in a variable first, before a context
is declared, or where `ctx` is shadowed by a string;
`context.WithoutCancel(ctx)`; a lookalike `Exec` on a local type; pgx methods
without a context and a method value; the Context variants themselves;
database/sql methods without a Context variant such as `Close` and
`SetMaxOpenConns`; `*sql.Conn`, which has only Context methods; sqlx
`Rebind`; a context-free call with a context in scope, which the variant rule
leaves alone; and both shapes in a `_test.go` file.

## False-Positive Boundary

The root-context shape is wrong only when detaching was not intended. Cleanup
is excluded by construction, and work that must outlive the request should
use `context.WithoutCancel(ctx)`, which keeps the request's values and is not
reported, or carry a suppression with a reason. The context-free shape has no
false positive: each reported call has a Context variant that behaves the same
apart from cancellation.

## Frequency, Cost, And Dogfood

An external corpus is not required for these rules; the application monorepo
and the golib modules are the evidence base, as for the other DEVELOP-6600
rules. The review's findings on deferred cleanup, goroutine boundaries and
context-free calls without a context are fixed by construction of the
contract above, not by corpus evidence.

A read-only run over all 12 modules in the application monorepo and all 256
golib modules, at any depth, found no reports for either rule. It analyzed
3,901 calls into the database packages outside tests: 2,929 into `pgx`, 641
into `pgxpool`, 130 into `pgconn`, 13 into `pgtype`, 8 into `pgx/stdlib` and
180 into database/sql, and none into sqlx, which the corpus does not use. Our
code passes contexts throughout and mostly reaches pgx through `go-postgres`.

Eight modules reported load errors in that checkout because of in-progress
cross-module changes:

| Module | Coverage |
| --- | --- |
| `go-identity/oauth`, `go-identity/http/scim`, `go-identity/http/session`, `go-identity/risk/postgres`, `go-passkey` | only the test package failed; production packages were analyzed. The `oauth` and `go-passkey` roots import no database package; `go-passkey/postgres` is its own module and loaded cleanly |
| `go-identity/reference` | loads with `GOWORK=off` and reports nothing; it opens `*sql.DB` handles through pgx `stdlib` and makes no direct query calls |
| `go-identity/apikey/postgres` | does not load; read by hand, every pgx call passes the caller's `ctx` and none is context-free |
| `go-library-tools/release/compatibility-consumer` | a dependency fails to load; the module imports no database package |

Each call costs one callee lookup; only calls into database packages look
further.

## Preset

`database-call-without-context` joins `suspicious`. Both shapes are likely
mistakes with a clear fix, but a root context can be a deliberate detachment,
so it is not a `correctness` default. The `strict` and `pedantic` profiles
enable `suspicious`. `database-call-without-context-variant` joins
`restriction`.

## Tier, Generated Files, Versions, And Suppressions

The rules need types to resolve callees, parameter types and scopes. They
visit files, skip generated files and packages with type errors, support Go
1.25 and later, and honor ordinary suppressions.

## Compatibility

These are new rules in the `suspicious` and `restriction` presets. They do
not change the `default` preset or the `default` or `recommended` profiles,
so this is a minor change.
