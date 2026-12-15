# `http-response-body-not-closed` Rule Admission, 2026-08-15

## Decision

Admit `http-response-body-not-closed` to the opt-in `suspicious` preset at
warning severity. The native control-flow rule tracks directly acquired
standard-library HTTP responses after a conventional successful error guard
and reports when a normally returning path neither closes nor conservatively
transfers the response body.

## Defect And Existing Tools

Go 1.26.6 documents that callers must close `Response.Body` and that a
successful `Client.Do` response has a non-nil body. Failing to close it can
retain network resources and prevent persistent-connection reuse. The default
Go vet catalog checks only response use before the acquisition error; it does
not prove that every successful path closes the body.

The current `timakin/bodyclose` implementation was reviewed at
`857993a2939c1245454bd304459ac3c7e61a98ad`. It establishes the value of this
diagnostic but uses broader SSA escape heuristics and optional body-consumption
policy that Glippy does not adopt as its initial contract.

A current public occurrence was reviewed in `knadh/listmonk` commit
`d946ce543f90d77caf751efab54ab86f94127e14`, `cmd/updates.go`. Its update check
closes the body only after status validation and `io.ReadAll`; both a non-200
response and a read failure return first. The focused fixture reproduces both
open paths and distinguishes reading a body from transferring its ownership.

## Precision, Policy, And Fixes

The rule recognizes the exact `net/http` package functions `Get`, `Head`,
`Post`, and `PostForm`, plus the corresponding `Client` methods and
`Client.Do`. An assignment or one-spec initialized local `var` declaration must
bind a direct `*http.Response` and error and be followed immediately by an
`err != nil` guard whose body returns. Declarations containing multiple
specifications and parallel multi-expression declarations remain conservative.
Ownership begins on the successful continuation, avoiding redirect-error
responses that the standard client may already have closed.

An exact `response.Body.Close()` completes the obligation. Returning, passing,
sending, storing, or capturing the response transfers ownership. Returning,
storing, or sending the body also transfers it. Passing the body transfers
ownership when unavailable helper facts leave only a destination parameter
with `Close() error`, including variadic closer parameters. An exact
same-module or configured summary takes precedence: proven borrowing preserves
the obligation, while guaranteed close or transfer ends it. Passing the body
as `io.Reader` to `io.ReadAll`, a decoder, or another consumer does not imply
cleanup.

The shared bounded obligation engine reports conditional cleanup and response
reassignment. During admission, its method-value classifier was corrected to
require a real `types.MethodVal`; field selectors such as `response.Body` no
longer masquerade as ownership-transferring method values. Existing SQL
transaction and local-closer regressions remain green under the narrower
classification.

The rule remains `suspicious`, not `correctness`, because arbitrary helpers can
close a response without accepting a close-capable parameter and the initial
contract deliberately does not infer interprocedural effects. Generated files
and ill-typed packages are excluded. No fix is offered because cleanup
placement, error handling, and whether ownership should move are contextual.

## Admission Evidence

Focused package fixtures cover all admitted package and client acquisitions,
partial cleanup, read failures, reassignment, direct and deferred close,
complete branches, response and body transfer, closer-typed variadic transfer,
lookalikes, noncanonical guards, exact ranges, suppressions, generated files,
type errors, source versions, and absence of fixes.

Five complete-load iterations over 100 candidates on Go 1.26.6, Darwin arm64,
Apple M4 Max measured `396,092,967 ns/op`, `7,606,955 B/op`, and `72,014
allocs/op`. Package loading dominates this proportional probe; it is not a
stable latency budget.

Non-mutating exact-rule dogfood completed without findings over the current
Glippy tree based on `044fd9e` and `go-libraries/pkg/prompts` at
`5ead3d540eb6109a6bc8cfc2a2449640cb847108`. Both repository status
fingerprints and the prompts head were unchanged.

## Revisit Trigger

Add `RoundTripper` or helper-summary support only from reviewed defects and
measured precision. Promote the rule to `correctness` only if interprocedural
effect evidence closes the known helper-cleanup false-positive boundary without
making default analysis disproportionately expensive.

## 2026-12-07 Acquisition Widening

The rule now follows the acquisition shapes that `bodyclose` covers and that
the initial contract left conservative:

- an error check that comes after other statements instead of straight after
  the call;
- a discarded error, as in `response, _ := http.Get(url)`;
- any specification of a `var` declaration with several specifications;
- functions and methods in the selected modules that return a response they
  acquired, through a new owned-response effect fact.

Ownership now starts right after the acquisition. A branch whose condition
proves that the request error is non-nil, or that the response or its body is
nil, carries no obligation; the proof combines `err != nil`,
`response == nil` and `response.Body == nil` through `&&`, `||` and `!`. The
error proves failure only while it still holds the request's result on every
path to the check, so `_, err = io.ReadAll(response.Body)` followed by
`if err != nil { return err }` still reports the open body. On every path, the
first read of a named error must be an `if` condition that only compares it
with nil; an error inspected first by `errors.Is`, `os.IsTimeout`, a `switch`
case or any other expression leaves the acquisition untracked, because that
check may end the function on a failure the rule cannot see.

A function result of type `*http.Response` is owned when every explicit
return yields `nil`, a `net/http` request result, an owned result of another
function, or a local bound once to one of those beside only nil errors, and
no use of that local's body, no method call on it, no call that receives the
local other than formatting, and no deferred, asynchronous or captured use can
reach a return that yields it. A return that can carry a non-nil error beside
the response, and a named result that a defer or function literal mentions,
deny the fact, since callers drop the response on the error path. A wrapper
that closes the body on an error path and returns the response on success is
owned; one that closes, reads or stores the response before returning it is
not, so its callers stay quiet. Parameter summaries do not record whether a
helper closes a response's body, so passing the response to any helper other
than a formatter makes the wrapper's result unowned rather than risk a false
report at every caller. The fact is exported across packages like the other
native effect facts, and package variants must agree.

Returning, storing, sending and passing the response still transfer
ownership at the caller, and the fixtures keep each of those unreported for
both direct and wrapper acquisitions.

The `lifecycle/cleanup-ownership` policy rule no longer defers HTTP response
bodies to `bodyclose`.

### Hit Run

One read-only capped run of the widened rule (`nice -n 10`, `GOMAXPROCS=4`)
covered 10 modules of the external application codebase and 256 golib
modules, one module at a time. Seven golib modules did not type-check at
their current heads and were skipped by the rule's type-error policy. The
run reported two findings, both in one HTTP client adapter of an
application, and both false positives: each request is guarded by
`err != nil || response == nil || response.Body == nil` or by a separate
`response == nil || response.Body == nil` check, so the open path the rule
saw had a nil body. One of the two shapes was already reported before the
widening. The rule now treats a nil `Body` like a nil response, and the
`nilBody` and `nilBodyLater` fixtures reproduce both shapes without a
finding. No other module reported a finding, and no finding came from a
returned, stored or passed response.

## 2026-12-13 Helper And Transport Ownership

The rule now has its own body-effect fact for helpers whose parameter is
a `*http.Response` or an `io.ReadCloser`; the general parameter summary
that other rules read is unchanged. The fact records only whether the
helper ends the body on every normally returning path or borrows it on
every path. `Body.Close`, a helper that ends it, and the request body of
`http.Post`, `Client.Post`, `NewRequest` or `NewRequestWithContext` end
it. `Body.Read`, the exact `io` reads, formatting, `==` and `!=`
comparisons, other fields, and `Cookies`, `Location` and `ProtoAtLeast`
borrow it.

Every other use leaves the fact unknown, including method values such as
`defer closeQuietly(body.Close)`, `&body`, type assertions, `var`
declarations, assignments, returns, sends, stores, function literals and
`go` statements. The rule treats unknown as a hand-off, so a form
missing from the list can hide a report but cannot add one.

At the caller, a helper that ends the body completes the obligation, one
that borrows it leaves it open, and every other call takes over the
response. A close inside an `if` condition counts on every path through
it, even behind `&&` or `||`, which can only hide a finding. A copy made
with `*response`, other than for formatting, hands the body on. A body
passed into a variadic parameter is judged by its element type. The
RoundTrip method of `*http.Transport` is an acquisition; RoundTrip
through an `http.RoundTripper` interface is not tracked, because a test
double may stand behind it.

`TestHTTPResponseBodyNotClosedFollowsResponseHelpers` covers each form
with a reported or silent caller. The new fact and the owned-response
change move the fact schema to 34 and the cache component to
`native-effects-v34`. Because the general summary is unchanged, the
other rules that read it report the same findings as before;
go-bulkhead, go-config and the RabbitMQ libraries, where an earlier
shared version of this change moved findings, match the base run again.

## 2026-12-13 Short-Circuit Body Closes

DEVELOP-7560 made the shared obligation walk read a close on the right
of `&&` or `||` as conditional, but this rule checks a direct
`Body.Close` call before that walk, so
`_ = flag && resp.Body.Close() == nil` still closed the body on every
path (DEVELOP-7584). go/cfg keeps these operators in one node even in
an if or for condition. A direct body Close there now leaves the
obligation open unless the left operand proves the response or its
body nil whenever it skips the Close: false for `&&`, true for `||`.
The exported `rules.HTTPResponseShortCircuitGuard` decides this with
the existing failure-condition prover, so chained guards such as
`resp != nil && resp.Body != nil &&`, reversed ones such as
`nil != resp &&` and negated ones such as `!(resp.Body == nil) &&`
all count, while `flag && resp != nil &&` does not. A first version
that accepted only one plain comparison reported those three shapes
in review. The change only adds reports, each on a path where the
body stays open.

## 2026-12-13 Body Nil Guard Before A Closing Helper

The shared obligation walk accepted a short-circuit nil guard only on
the tracked value itself, so `resp.Body != nil && closeBody(resp)` and
`resp.Body == nil || closeBody(resp)` read the helper's close as
conditional and reported a body that is closed whenever it exists
(DEVELOP-7586). The walk now takes the guards it accepts from the rule
that runs it. This rule passes `rules.HTTPResponseShortCircuitGuard`,
so a closing helper counts behind the same chained, reversed and
negated guards of the response or its net/http `Body` field as a direct
Close, such as `resp != nil && resp.Body != nil &&`,
`nil != resp.Body &&` and `!(resp.Body == nil) &&`. Every other
obligation keeps the value's own nil guard alone, so a `Body` field on
any other type changes nothing. A guard behind another operand, as in
`flag && resp.Body != nil &&`, one negated the wrong way, a guard on
another response's body, one that lets only a nil body through, or a
comparison with something other than nil still leaves the close
conditional. The change only removes reports.
## 2026-12-13 Short-Circuit Closes In Body Helpers

The strict body summary read a helper's own body `Close` as ending the
body on every path even on the right of `&&` or `||`, as in
`_ = flag && r.Body.Close() == nil`. go/cfg keeps a whole condition,
return, assignment or call argument in one node, so the summary said
the helper ends the body and its callers missed the leak where `flag`
is false. Such an end, including a closing helper call, now counts as
a borrow, so the caller keeps the obligation, only in an assignment to
blank identifiers whose value reaches the ending call through
parentheses, `!` and binary operators alone. A factory that passes its
response to such a helper still owns the response, so its callers must
close it.

Anywhere else the value may tell the caller whether the body closed, and
a borrow would report a caller that closes only on the other path. An
expression statement holding `&&` or `||` is always a call, so
`set(loaded, flag && r.Body.Close() == nil)` with a caller that returns
when `loaded` is true would be such a report; so would
`return r.StatusCode != 200 && r.Body.Close() == nil` with a caller that
returns when the helper reports true, and a call between the end and the
blank assignment, as in `_ = flag && check(r.Body.Close() == nil)`.
These ends, and those in an `if` or `for` condition or any other
statement, make the summary unknown, and the caller treats the call as a
hand-off. So does a call after the end in the same blank assignment, as
in `_ = flag && r.Body.Close() == nil && mark(closed)`, which runs only
when the close did, and a second such end in the helper, because two
ends such as `_ = (flag && r.Body.Close() == nil) || r.Body.Close() ==
nil` may cover each other. A caller that can learn the helper's
condition anyway, by recomputing it, as in
`if r.StatusCode != http.StatusOK { return }` after a helper that
closes only then, or from a result, pointer or variable the helper sets
from it in another statement, is still reported where it skips the
close; the rule help states this limitation. The result is asymmetric: `_ = flag && r.Body.Close() == nil`
borrows the body, so callers report, while `if flag { r.Body.Close() }`,
a close on some paths in separate control-flow steps, still makes the
summary unknown and keeps callers silent.

A left operand that proves the parameter or its body nil whenever it
skips the end, as `rules.HTTPResponseShortCircuitGuard` decides above,
still lets the end count, including chained, `||`, reversed and
negated guards, while `flag && r != nil &&` does not. A `Close` on the
left still ends the body, and a possible hand-off there still hands it
off. The earlier note that a close inside an `if` condition counts on
every path no longer holds.

`TestHTTPResponseBodyNotClosedReadsHelperShortCircuitClosesAsConditional`
pins reporting callers for each operator, a negated and a compared
operator value, an `io.ReadCloser` helper, a closing helper call,
guards on another response and its body, a nil guard of another field,
a body compared with something other than nil, an inverted guard, a
guard nested inside a conditional operand, a guard behind a flag and an
owned-response factory, and silent callers for call arguments in
expression statements and blank assignments, a stored result read back
by the caller, a call or a negation between the end and the operator,
returns, `if` and `for` conditions, assignments to a variable and a
field, a discard-style helper, left-hand closes, a close compared with
nil on the right, each nil guard, including chained, `||`, reversed and
negated ones, a later unconditional close and a hand-off. Summaries
change, so the schema becomes 77.
