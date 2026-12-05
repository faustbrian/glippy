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

Inside a function declaration, the rule collects the `*http.Request`
parameters of the function and of function literals inside it, and the
local variables holding `r.Context()` or a context derived from one through
`context.WithCancel`, `WithCancelCause`, `WithDeadline`,
`WithDeadlineCause`, `WithTimeout`, `WithTimeoutCause`, or `WithValue`. It
reports a `go` statement whose call or function literal uses such a context,
unless the function that contains the `go` statement waits after it: it
calls a `Wait` method, receives from a channel, ranges over a channel, or
runs a `select`. The finding is on the `go` keyword.

## Near Misses

Each has a fixture: `context.WithoutCancel(r.Context())`, the documented way
to detach work; `context.Background()`; a goroutine joined with a
`sync.WaitGroup`; one joined by receiving from a channel; a timeout
middleware that selects between the goroutine finishing and the deadline;
`Context()` on a request the function creates as a client; and test files.

## False-Positive Boundary

Any wait after the `go` statement counts, even one for something else, so
the rule misses some detached goroutines. A request passed through a struct
or a context stored in a field is not followed.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported one finding with the first
version of the rule: `go-http-middleware`'s `deadline` timeout middleware,
which runs the next handler in a goroutine and selects on its completion and
the deadline inside the handler function literal. The wait search looked at
the enclosing declaration and skipped function literals; it now searches the
function that contains the `go` statement, and the middleware is a fixture.
With that change there are no findings.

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
