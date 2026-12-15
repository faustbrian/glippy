# Request Context In Goroutine Rule Admission, 2026-12-05

## Defect

The context of an incoming `*http.Request` is canceled when `ServeHTTP`
returns (net/http documents this for server requests). A goroutine that a
handler starts and does not wait for, and that uses `r.Context()` or a
context derived from it, is canceled as soon as the response is written. The
background work, such as an audit write, a cache fill, or a notification,
stops partway, usually with only a `context canceled` error in a log. Tests
pass because the test handler often waits or the work finishes quickly. Part
of DEVELOP-6617.

## Existing Coverage

`context/no-stored-context` reports contexts kept in structs, and
`context/no-background` reports `context.Background`. Neither reports a
request context crossing into a goroutine.

## Contract

A handler is a function declaration or a function literal inside one whose
signature takes both an `http.ResponseWriter` and a `*http.Request`, so
`RoundTrip` methods and client wrappers that take only a request are not
handlers. A context counts as the request's when it is `r.Context()` or a
local variable whose every assignment derives from one through
`context.WithCancel`, `WithCancelCause`, `WithDeadline`,
`WithDeadlineCause`, `WithTimeout`, `WithTimeoutCause`, or `WithValue`;
`context.WithoutCancel` ends the chain. The rule reports a `go` statement
that passes such a context as a `context.Context` argument, or whose
function literal uses one for anything other than reading a value with
`.Value`, unless the function that contains the `go` statement waits: after
the `go` statement it calls a `Wait` method, receives from a channel,
ranges over a channel, or runs a `select`, or anywhere it defers a `Wait`
call or a literal that waits. The finding is on the `go` keyword.

## Near Misses

Each has a fixture: `context.WithoutCancel(r.Context())`, both bound to a
variable and passed inline, and `WithoutCancel` of a derived timeout
context; `context.Background()`; a literal that only reads
`r.Context().Value(key)`; `go work(r)`, which passes the request rather
than a context; a variable reassigned to `context.Background()`; a
goroutine joined with a `sync.WaitGroup`, directly or through
`defer group.Wait()`; one joined by receiving from a channel; a timeout
middleware that selects between the goroutine finishing and the deadline;
a `RoundTrip` method; and test files.

## False-Positive Boundary

Any wait counts, even one for something else, so the rule misses some
detached goroutines. Not followed: `go work(r)` where `work` reads
`r.Context()` itself; a helper that receives the request's context and
starts its own goroutine; waits inside helper functions; handler literals
assigned to package-level variables; and a request passed through a struct
or a context stored in a field.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported one finding with the first
version of the rule: `go-http-middleware`'s `deadline` timeout middleware,
which runs the next handler in a goroutine and selects on its completion and
the deadline inside the handler function literal. The wait search now looks
at the function that contains the `go` statement, and the middleware is a
fixture. With the reviewed contract the rule reports nothing.

Eight golib modules did not load because their local dependencies are out
of step and were not checked: `go-identity/apikey/postgres`,
`go-identity/http/scim`, `go-identity/http/session`, `go-identity/oauth`,
`go-identity/reference`, `go-identity/risk/postgres`,
`go-library-tools/release/compatibility-consumer`, and `go-passkey`.

## Preset

`suspicious`, with the correctness and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify requests and `context` functions. It visits
function declarations, skips test files, generated files, and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Whether the work should outlive the request is a design choice.

## Compatibility

New rule in the `suspicious` preset. It does not change the `default` or
`recommended` profiles, so it is a minor change; `strict` and `pedantic`
include it.
