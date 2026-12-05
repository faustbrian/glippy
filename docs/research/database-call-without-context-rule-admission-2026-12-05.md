# Database Call Without Context Rule Admission, 2026-12-05

## Problem

A database call that does not carry the caller's context keeps running after
the request is canceled or its deadline passes. It holds its pooled connection
the whole time, so under load abandoned queries drain the pool and healthy
requests queue behind them. This is part of DEVELOP-6603 under DEVELOP-6600,
the scaling and long-term stability rule gaps.

pgx v5 is the standard Postgres driver for our services, so the rule targets
pgx first. Every pgx v5 call takes a `context.Context`, so the pgx form of the
mistake is passing a root context, `context.Background()` or
`context.TODO()`, while the caller's context is in scope. database/sql and
sqlx have that form too, through their `...Context` methods, and also keep
older methods such as `Query`, `Exec`, `QueryRow`, `Prepare`, `Begin`, `Ping`,
`Get` and `Select` that call `context.Background` internally.

## Existing Coverage

`api/forbidden-call` can forbid the database/sql methods per repository with a
replacement, but nothing configures it by default. `context/blocking-api-context`
checks that configured functions accept a context, not their callers.
`context-background`, `context-todo` and `context/no-background` report root
contexts everywhere, as restriction or policy rules with package exemptions;
they do not know that the call is a database call or that a context was
available. No rule reports the database calls themselves.

## Contract

The rule `database-call-without-context` reports two shapes, outside test
files:

1. A call to a function or method of pgx v5 (`github.com/jackc/pgx/v5` and its
   subpackages such as `pgxpool` and `pgconn`), database/sql or sqlx whose
   first parameter is a `context.Context`, when that argument is
   `context.Background()` or `context.TODO()` written directly and the
   enclosing function, or a function literal's enclosing function, has a named
   `context.Context` parameter that is visible at the call. Message key
   `database-call-root-context`.
2. A call to a database/sql or sqlx function or method that has no context
   parameter while a `...Context` variant exists on the same receiver or in the
   same package: `Query` and `QueryContext`, `Exec`, `QueryRow`, `Prepare`,
   `Ping`, `Stmt`, sqlx `Get`, `Select`, `Queryx`, `MustExec`, `NamedExec` and
   the package functions such as `sqlx.Select`. `Begin` maps to `BeginTx`, and
   sqlx `Beginx` and `MustBegin` map to `BeginTxx` and `MustBeginTx`. This is
   reported whether or not a context is in scope, because the call cannot be
   canceled either way. Message key `database-call-without-context`.

## Decisions

- Context in scope. The root-context shape needs a context the call could have
  used, otherwise there is nothing to propagate and `context/no-background`
  already owns the question of where roots may be created. The context is the
  nearest enclosing function's `context.Context` parameter. A blank parameter
  means the function deliberately ignores its context, and a declaration of
  the same name that is not a context hides it, so neither is reported.
  Re-declaring the name as another context, as in
  `ctx, cancel := context.WithTimeout(ctx, d)`, keeps it in scope.
- Context-free calls everywhere. A database/sql `Query` with no context in
  scope is still uncancellable, and the fix is to accept a context. The rule
  reports it with help that says so and offers no fix.
- Fixes. `use-context-variant` renames the method to its Context variant and
  inserts the context as the first argument, with `nil` options for `BeginTx`
  and `BeginTxx`. `pass-scope-context` replaces the root context with the
  context in scope. Both are suggestions: a query that inherits the caller's
  context stops when the caller is canceled, which is the point, but it
  changes behavior for work that must finish.
- Tests. `_test.go` files are excluded. Tests run setup and cleanup queries
  with root contexts, and `test-context-not-t-context` already moves tests to
  `t.Context()` where that is safe.
- Method values such as `query := db.Query` are not reported, because the call
  site is elsewhere and may pass through a variable of function type.
- Wrappers. Our services reach pgx through `go-postgres`, which wraps
  `pgxpool.Pool`; calls through such wrappers are not database calls by this
  rule's definition, and a project that wants them covered can declare the
  wrapper's methods in `context/blocking-api-context`.

## Sources

- database/sql documentation for `DB.Query`, `DB.Exec`, `DB.Begin` and their
  Context variants, which states that the non-Context methods use
  `context.Background` internally.
- pgx v5 documentation, where every query method takes a context first.
- The `noctx` linter, which reports the same shape for `net/http` and
  database/sql, and `sqlclosecheck`, which follows database/sql values.

## Fixture

`internal/rulecatalog/database_call_without_context_test.go` builds a module
with stub pgx v5 and sqlx packages.

Positives: `pgxpool.Pool.Exec`, `pgxpool.Pool.QueryRow`, `pgx.Conn.Query` with
a parenthesized root, `pgx.Tx.Exec` through the interface, the package
function `pgx.BeginFunc`, database/sql `DB.ExecContext`, a root context inside
a goroutine's function literal that captures `ctx`, a `pgxpool.Pool.Begin` after
`ctx` is re-declared by `context.WithCancel`, database/sql `DB.Query`,
`DB.Exec`, `Tx.QueryRow`, `Stmt.Exec`, `DB.Begin`, `DB.Ping`, `DB.Prepare`,
sqlx `DB.Get`, `DB.Beginx`, `DB.Exec` through the embedded `*sql.DB`, and the
package function `sqlx.Select`, plus a context-free `Exec` in a function
without a context, which gets no fix. Both fixes are applied and the fixed
file is compared whole.

Near misses: a root context in a function without a context, with a blank
context parameter, stored in a variable first, or where `ctx` is shadowed by a
string; `context.WithoutCancel(ctx)`; a lookalike `Exec` method on a local
type; pgx methods without a context and a method value; the Context variants
themselves; database/sql methods without a Context variant such as `Close` and
`SetMaxOpenConns`; sqlx `Rebind`; and both shapes in a `_test.go` file.

## False-Positive Boundary

The root-context shape is wrong only when detaching was not intended. Work
that must outlive the request, such as writing an audit record after the
client disconnects, should use `context.WithoutCancel(ctx)`, which keeps the
request's values and is not reported, or carry a suppression with a reason.
The context-free shape has no false positive: each reported call has a Context
variant that behaves the same apart from cancellation.

## Frequency, Cost, And Dogfood

A read-only run over the 12 modules in the application monorepo and the 139
golib modules found no reports, so the rule is preventive. Our code reaches
pgx through `go-postgres` and passes contexts throughout, and the 38
non-test files importing database/sql or sqlx all use Context methods. Three
golib modules did not load in that checkout because of in-progress
cross-module changes: `go-identity/oauth`, `go-identity/reference` and
`go-passkey`. Each call costs one callee lookup; only calls into database
packages look further.

## Preset

The rule joins `suspicious`. Both shapes are likely mistakes with a clear fix,
but the root-context shape can be a deliberate detachment, so it is not a
`correctness` default. The `strict` and `pedantic` profiles enable
`suspicious`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve callees and parameter types. It visits files,
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change.
