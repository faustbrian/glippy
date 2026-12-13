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
covered 10 modules of the private application monorepo and 256 golib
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

This change closes the helper and transport shapes that the
standard-library audit deferred. The parameter-effect fact now says what
a helper does to the body of a `*http.Response` parameter. A helper ends
the body when it calls `Body.Close`, defers it, or passes the body or
the response to a helper that closes or takes it over on every path. It
borrows the body when it only reads `Body`, other fields, or the
`Cookies`, `Location` and `ProtoAtLeast` methods. Any other use makes
the fact unknown: replacing or aliasing `Body`, copying the response or
taking its address, calling another method such as `Write`, or passing
the response where a parameter of another type expects it.

At the caller, passing the response to a helper whose fact closes or
hands on the body on every normally returning path completes the
obligation. Passing it to a helper that borrows it on every path leaves
the obligation open. Every other call still takes over the response,
including a helper that closes the body on some paths only, so a status
check that closes the body before returning an error does not report the
caller. The owned-response fact uses the same borrow proof, so a wrapper
that logs the response through a borrowing helper before returning it
now passes its obligation to the caller.

The RoundTrip method declared on `*http.Transport` is an acquisition
like `Client.Do`, and a middleware RoundTrip that returns its base
transport's result gets the owned-response fact. RoundTrip through an
`http.RoundTripper` interface is not tracked, because a test double or a
transport that builds a fresh response may stand behind it.

A body passed into a variadic parameter is judged by its element type
alone. The parameter-effect fact does not follow slice elements, so a
helper that closes its variadic bodies in a range loop was recorded as a
borrow and its caller was reported. The fixture `closedByVariadic`
reproduced that false positive; the earlier `passBodyVariadic` fixture,
a no-op variadic helper, is now a hand-off and no longer reported.

Review of the first version found four more ways a helper or caller can
end a body that the summaries read as a borrow. The body may become the
request body of the net/http Post function, the Client Post method,
`NewRequest` or `NewRequestWithContext`, and net/http closes it when the
request is sent; such an argument now transfers the body, at the caller
as well as in a helper. A helper that passes the body to any other
callee without a summary, such as `json.NewDecoder`, is now unknown
instead of a borrow, and only the exact `io` reads `ReadAll`,
`ReadAtLeast`, `ReadFull`, `Copy`, `CopyN` and `CopyBuffer` still borrow
it. The general parameter summary now treats a type assertion on the
parameter and a `var` declaration whose value uses it as unknown,
because `closer, ok := body.(io.Closer)` and
`var closer io.Closer = body` close it under another name. A caller that
copies the response with `*response` into an assignment, a `var`
declaration, a composite literal or a return hands the open body to the
copy.

A close counts on every path through an `if` condition even behind `&&`
or `||`, because the control-flow graph treats the whole condition as
one step. That can only hide a finding, not add one.

The fixtures in `TestHTTPResponseBodyNotClosedFollowsResponseHelpers`
cover closing helpers, a deferred close, helper chains, a body helper, a
local helper, near misses that close on one path or only when the
response is not nil, helpers that read or log without closing, every
unknown use listed above, request-body forwarding in a helper and at the
caller, `json.NewDecoder`, type assertion and `var` closes through a
`Finish` helper, closes in a goroutine or function literal, a channel
send, a field store, recursion and mutual recursion, method helpers,
generic functions and methods of generic types, dereferenced copies,
`*http.Transport` and interface RoundTrip, a middleware over an
interface, a transport that returns a fresh response, and wrappers. The
meaning of the parameter-effect and owned-response facts changed, so the
fact schema is now 34 and the cache component `native-effects-v34`. A
read-only run over 248 Golib modules and nine private application
modules reports no finding before or after.
