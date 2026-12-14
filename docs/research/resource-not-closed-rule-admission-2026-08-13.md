# `resource-not-closed` Rule Admission, 2026-08-13

## Decision

Admit `resource-not-closed` to the opt-in `suspicious` preset at warning
severity. As expanded on 2026-08-15, the native control-flow rule tracks
locally owned call results with a static `Close() error` method and reports
when a normally returning path neither closes nor conservatively transfers the
value.

## Defect And Existing Tools

Leaking files, connections, compressors, and similar resources can exhaust
descriptors, retain network capacity, or defer important flush and shutdown
work. Go permits these local results to leave scope without a close. Default Go
1.26.5 vet has no general local closer ownership analyzer; Staticcheck has
specific resource rules but no equivalent general transfer contract.

Sources inspected on 2026-08-13 were Go 1.26.5 type and method-set semantics,
the default vet catalog, Staticcheck source at
`d69e7ee19e2d79b721aa696626cea310c807dd3e`, and Clippy source at
`9a73ad846274efca140b1d2ea316b830fa1fb8de` for must-use and ownership-inspired
lint boundaries.

## Precision, Policy, And Fixes

The rule recognizes one direct call assigned through an assignment or a
one-spec initialized local `var` declaration whose corresponding result has
`Close() error`. A conventional immediately following acquisition-error guard
starts ownership on its successful continuation; other shapes start after the
acquisition. Declarations containing multiple specifications and parallel
multi-expression declarations remain conservative. Exact `Close` calls
complete the obligation. A direct argument,
return, send, assignment, composite insertion, method value, or closure capture
transfers it conservatively. Reassignment before either effect loses the
obligation and reports. Zero-result `Close` methods remain excluded because a
method name alone includes non-resource reflection values.

When an exact same-module or configured parameter effect exists, proven
borrowing preserves the obligation while guaranteed close or transfer ends it.
Unavailable helper behavior retains the conservative direct-transfer boundary.

The bounded shared obligation engine summarizes each reachable CFG block as
open, completed, transferred, or lost and stops a path after completion or
transfer. It uses the shared CFG's no-return policy and visits each block state
at most once per candidate. `sql-transaction-not-completed` uses the same
engine with exact `Commit` and `Rollback` completion effects.

The 2026-08-20 nil-result refinement discharges only the exact CFG edge where
`resource == nil` or `resource != nil` proves that no owned resource exists.
The non-nil edge must still close or transfer the value. Compound conditions,
aliases, and indirect comparisons remain conservative.

The 2026-08-20 cleanup-managed result refinement recognizes an exact
`testing.T.Cleanup` function-literal callback when a helper returns one stable
direct local object and every normally returning callback path closes that
object directly or through a statically resolved helper with a guaranteed
close parameter effect. The summary crosses selected-module package loads by
stable function and result identity. Package variants must agree. Conditional
registration or close, observation-only callbacks, goroutines, nested
functions, reassignment, aliases, and non-testing cleanup APIs remain
unmanaged. Cleanup registered on a copied `testing.T` value is also unmanaged
because it is not attached to the test runner's pointer.

The authoritative testing-cleanup refinement on 2026-08-21 applies the same
contract to exact `testing.TB`, `*testing.B`, and `*testing.F` receivers.
Named interfaces embedding `testing.TB`, user-defined cleanup interfaces, and
other lookalikes remain unmanaged. This advances the native effect schema and
cache component to `native-effects-v12`.

The receiver terminal-effect refinement on 2026-08-20 also proves a cleanup
callback that calls an exact method such as `resource.Shutdown()` when the
method closes its receiver on every normal path. Known receiver effects
propagate through statically resolved receiver methods, method expressions, and
parameter helpers. Reachable active-workspace and local filesystem replacement
modules now join root modules inside the selected local-source boundary;
downloaded dependencies and unrelated workspace modules remain excluded.

The constructor-callback refinement on 2026-08-20 applies the same conservative
closure-capture boundary when a direct function-literal argument references the
result being assigned by that constructor call. It also resolves the final
direct assignment to a local argument in the acquisition block, covering stable
callback containers passed through a configuration value. The indirect value
remains stable only when intervening statements do not mutate it, expose it to a
call, or take its address; harmless reads remain eligible. The callback may be
retained and later own or close the resource, so the generic rule treats the
acquisition as transferred. A callback that captures only another value, a
replaced or escaped container, a mutated field, or a capture assigned only
through conditional or nested control flow does not discharge the new resource
obligation.

The transfer classification applies only to the leak rule: the shared closer
acquisition remains eligible for `resource-used-after-close`, so an explicit
local close followed by an operation still reports even when a constructor
callback also captures the value.

The rule remains `suspicious`, not `correctness`, because ownership may be
transferred through conventions it cannot prove. No fix is offered because the
correct cleanup point and error policy are contextual.

## Admission Evidence

Focused fixtures cover leaked files, deferred and explicit close, partial and
complete branches, reassignment, implicit returns, argument and result
transfer, exact ranges, suppressions, generated and type-error policy, source
versions, CLI output, baselines, absence of fixes, same-package and imported
cleanup-managed results, disagreeing package variants, and conservative
conditional, asynchronous, nested, replacement, and copied-test-handle
boundaries, plus direct and stable-container constructor callbacks and their
same-block dominance, mutation, escape, and harmless-read boundaries.

Five complete-load iterations on Go 1.26.6, Darwin arm64, Apple M4 Max averaged
`106,638,825 ns/op`, `1,969,809 B/op`, and `15,669 allocs/op` for the one-file
CFG fixture. Imports and package loading dominate the measurement; this is
proportional admission evidence rather than a stable latency budget.

After the nil-edge refinement, five one-iteration samples on the same runtime
and host measured `71,115,750-75,769,167 ns/op`,
`2,103,768-2,675,120 B/op`, and `16,835-17,277 allocs/op`. The range remains
proportional rule evidence rather than a release latency or allocation budget.

Non-mutating dogfood completed without findings over Glippy and
`go-libraries/pkg/prompts` at
`6aa246ba6cd9e8bcb4d94d4ad156635285cc2f22`; the prompts repository head and
pre-existing dirty status were unchanged.

The nil-result refinement was reproduced against
`go-libraries/pkg/http-client`: an `io.ReadCloser` result guarded against nil
before transfer into a request-body wrapper previously reported as leaked.
The corrected analyzer removes that diagnostic and two equivalent nil-result
false positives while retaining the other 22 findings for separate ownership
review. The external repository remained unmodified.

The constructor-callback refinement was reproduced against
`go-libraries/pkg/http-client` at
`b2bcdc33836d6800db0f51ebf9b816e5d5fb33ee`. Direct and stable-container
captures remove the two false positives in `client_test.go` and
`session_test.go`. The five retained findings are one response body in
`compression_test.go` and four fake files in `resume_test.go`. Exact-rule
dogfood remained clean on Glippy and `go-libraries/pkg/prompts` at the same
revision. These were non-mutating lint runs; unrelated concurrent dirty changes
in the shared external repository remain outside this batch.

Five one-iteration samples on Go 1.26.7, Darwin arm64, Apple M4 Max measured
`72,107,625-80,146,375 ns/op`, `2,133,768-2,704,144 B/op`, and
`17,039-17,473 allocs/op`. This remains proportional rule evidence rather than
a portable latency or allocation budget.

The stability follow-up retained the exact five `go-libraries/pkg/http-client`
findings at `556e3d5d9a6cd7981f2aaabdbc0f7aaef9ecc7ae` while exact-rule
dogfood remained clean on Glippy and `go-libraries/pkg/prompts`. All external
checks were non-mutating; unrelated dirty state remained outside this batch.
Five one-iteration samples on the same Go 1.26.7 Darwin arm64 host measured
`72,960,291-75,878,708 ns/op`, `2,131,400-2,707,320 B/op`, and
`17,043-17,487 allocs/op`.

## 2026-12-13 Nil-Guarded Cleanup

Test helpers that register `t.Cleanup` only when the constructed value
is non-nil, as in `if native != nil { t.Cleanup(...) }`, were not
cleanup-managed, because the registration did not dominate every
return. Callers of such helpers in private application modules were
reported 19 times, and every one was a false positive: a nil value
needs no cleanup.

A cleanup-managed result now needs its registration only on the paths on
which it may be non-nil. A return of literal nil, a direct nil
comparison of the result, or a comparison of the error defined beside
it, when the constructor's return-state facts prove the result nil
whenever that error is non-nil, discharges a path. Registration under an
unrelated condition, a constructor that returns a value beside an error,
a constructor or helper whose named results a closure refers to or whose
address is taken, and an error that is reassigned, referenced by a
closure or address-taken still report. Return-state facts come from
error returns that are literal nil, `errors.New`, `fmt.Errorf`, or a
delegated call that itself has facts, so a constructor that propagates
`if err != nil { return nil, err }` gives none. A configured `nil_error`
contract wins over the callee's own summary for the pair it names,
wherever the callee is analyzed (DEVELOP-7484). Fixtures cover each
guard, the full helper shape with a direct caller, the reporting
boundaries and a constructor, helper and caller in three packages;
`resource-used-after-close` gains no report on them.

A caller that rebinds such a result through a method returning the
address of a copy of its receiver was still reported: the copy shares
the receiver's connection pool, so it holds no resource of its own. The
corpus run over private application modules showed 7 more false
positives of this shape on top of the nil-guard change; each binds the
client with `:=` from a cleanup-managed test helper in the test function
or `t.Run` closure that copies it. A method result that is nil or the
address of one copy made from the receiver, changed only by assigning a
never-reassigned parameter or a literal to a direct basic-typed field
other than `uintptr` or `unsafe.Pointer`, is now its own receiver-copy
fact. A copy is skipped only when the declaring scope of its receiver
proves the receiver unowned: the receiver is a package variable nothing
in the function rebinds, or a local that its declaring function binds
with `:=` to a cleanup-managed result or to a skipped copy and otherwise
rebinds only to a cleanup-managed result or to a copy of itself, as in
`client, err = client.WithTimeout(d)`. A closure is judged by the
function that declares the variable it captures, so a `t.Run` closure
over such a local stays quiet. Only `:=` bindings are recognized. Every
other copy is an obligation, as on main: a copy of a parameter or
receiver, whose caller may own it; of a captured variable its declaring
function owns; of an alias such as `alt := c`; of a local bound by a
type assertion, a range clause or a parallel assignment; of a variable
that is reassigned or address-taken; of a field read; and of any
receiver that is not a plain variable, such as a call result, a field or
an index, even a cleanup-managed call result written inline, as in
`newTestClient(t).WithTimeout(d)`. When the function owns the receiver,
the receiver summary hands its obligation to the copy, so an unclosed
original is reported at its copy, and closing the copy discharges it.
Closing the original does not discharge the copy, so
`defer c.Close(); d := c.WithTimeout(t)` still reports `d`, a known
false positive (DEVELOP-7492), which alias groups below remove. A
discarded or unbound copy, as in
`_, _ = c.WithTimeout(5)` or `c.WithName("x")`, still discharges the
original, and nothing reports it (DEVELOP-7493). A copy built from a
literal or another call, a copy that replaces a pointer field or a
promoted field, a copy returned from a closure, any other use of the
copy, and a receiver used other than as the copy source or in a nil
comparison still report. An integer field holding a handle stays a known
limit. The fixtures cover rebinding through a value-receiver copy and
through a pointer-receiver `*c` copy, unclosed originals behind both,
`t.Run` closures over managed and owned locals, package variables,
parameters including a generic receiver, aliases, type assertions, range
and parallel-assignment locals, reassigned and address-taken variables
and field reads, and copies that swap in a new pool or come from a
literal, another call or a blank receiver.

## 2026-12-13 Cleanups That Lose The Value

Receiver and parameter summaries that lose track of the value, by
reassigning it or taking its address, became known hand-offs, and a
cleanup callback that hands the value off manages it. A cleanup whose
method replaces its receiver before closing, as in
`value = &resource{}; _ = value.Close()`, or hands the receiver's
address to a call that replaces it first, therefore stopped reporting,
though it closes another value.

Such a summary is now marked when the first statement naming the
variable is a plain assignment to it, or passes its address straight
to a call, and names it nowhere else. A cleanup callback does not
manage a value through a marked summary; every other rule reads it as
before. Sending, returning, storing or passing on the value, closing
it in a goroutine, closing a chain of values in a loop, and storing it
while replacing it still manage it. A replacement under a condition,
and a method that delegates to one that loses the value, still count
as a hand-off, so those cleanups stay silent as before; these are known
false negatives, tracked as DEVELOP-7494. A method whose first statement
passes the address to a callee that only closes or keeps the value
through it, as in `release(&value)`, now reports. That is an accepted
false positive: a pointer parameter's summary describes the pointer,
not what the callee does through it, so telling such a callee from one
that replaces the value needs a new fact.

## 2026-12-13 Unbound Receiver Copies

A receiver-copy call ended the original's obligation through the copy
method's receiver summary even when nothing took the copy over, so
`c.WithName("x").Ping()`, `helper(c.With())` and
`_, _ = c.WithTimeout(5)` hid an unclosed original. The receiver
summary of a copy call now counts only when something takes the copy
over: a binding other than the blank identifier, a `Close` call on it,
or a callee parameter or method receiver that closes or keeps it or has
no summary. A copy used as a statement, bound to the blank identifier,
lent to a formatting call, or lent to a callee or method that only
borrows it leaves the original open, and so does a copy of such a copy.

A bound copy whose error is compared to nil right after the call, from
a method whose return-state facts prove the copy nil whenever the error
is non-nil, hands the obligation to the copy only on the branch where
the error is nil. On the failing branch the original stays open, so
`d, err := c.WithTimeout(5); if err != nil { return err }` reports `c`
unless that branch closes it. A copy method whose error comes from
another call without return-state facts, an error checked later, and a
copy call whose arguments name the original keep the plain hand-off.

The fixtures cover inline, chained, borrowed, formatted, discarded,
statement, blank-assigned, blank-declared and parallel-assigned copies,
which report; copies handed to closing, keeping and dynamic callees,
closed inline, used as a method value or through a function field,
returned, and an original closed after an inline copy, which stay
silent; and failing copies bound to a new variable, rebound to the
original and bound in an if statement, which report, beside failing
copies closed on the error branch, unproven, unguarded or naming the
original, and a failing copy of another value, which keep the hand-off.

## 2026-12-13 Nil-Error Guards

An acquisition's obligation started right after the acquiring call and
moved only past an `err != nil` early return, so
`d, err := os.Open(p); if err == nil { defer d.Close() }` reported `d`
although `d` is nil whenever the error is non-nil. When the
acquisition's error is compared with nil right after the call, and the
callee's return-state facts, or the standard contract of `os.Open`,
`os.Create` or `os.OpenFile`, prove the resource nil whenever that error
is non-nil, the edge where the error is non-nil now carries no
obligation. This covers `err == nil` and `nil != err` guards, an `else`
branch, and receiver copies with such facts.

A comparison of another error variable, a comparison after any other
statement, and a callee whose error comes from a call without
return-state facts keep the obligation on both branches. The fixtures
cover `os.Open`, `os.Create`, `os.OpenFile`, a local constructor with
facts, a `var` declaration, a reversed comparison with an `else`
branch, an `else` return and a close nested in the guard, which stay
silent, beside an unclosed success branch, another error variable, a
guard after a use, an unproven constructor and a close under a nested
condition, which report.

## 2026-12-13 Receiver-Copy Alias Groups

An original and the variables bound to its receiver copies, including
copies of copies and sibling copies, now form one alias group, so
closing any member discharges every member. A close counts when it is a
direct Close call, one inside a function literal such as a deferred
closure, or a call whose parameter or receiver summary guarantees
closing the member. A Close registered before a copy is taken counts
when every path from the function entry to the copy passes it, so
`defer c.Close(); d := c.WithTimeout(t)` no longer reports `d`, while a
defer under a condition still does. Handing a member off, as in
`pin(&c)`, and taking another copy close nothing, so the other members
stay open, as a copy of a value someone else owns does. An unclosed
group reports once, at its first reported member: a chain reports its
last copy, and sibling copies report the first. A copy that replaces the
pool is not a receiver copy and stays independent, and a copy whose
receiver is proven unowned stays skipped. A variable bound more than
once to anything but a copy of itself, rebound by a range clause, or
address-taken joins no group, so closing one of its values never
discharges another value's copy. The fixtures cover each case above
and the acceptance cases of DEVELOP-7492.

A blank or unbound copy joins no group, so it keeps the original open as
described above. A checked copy shares its original's group, so when the
failing branch reports the original, the copy adds no second report.

Review narrowed four things. Report-once applies only to grouped
variables, so each leaked binding of `f, _ = os.Open(name)` reports. A
copy a checked call may leave nil closes nothing for its group. A
parameter, receiver or named result counts as bound on entry. A Close
in a function literal counts only when it is deferred, launched or
called in place, and then on any path through the literal, as in
`defer func() { if fail { c.Close() } }()`.

## 2026-12-13 Cleanups That Lose The Value Later

The rebound mark from the section on cleanups that lose the value now
follows every path to the value's end instead of only the first
statement that names it. A path that may assign the variable, range into
it, pass its address to a call that may write through it, or hand it to
a call whose own summary is rebound, after only comparing it and lending
it to calls that borrow it, marks the summary. A conditional
replacement, as in `if replace { value = other }; value.Close()`, a
replacement after a read, as in
`_ = value.Name(); value = other; value.Close()`, a later address, as in
`value.Ping(); reset(&value); value.Close()`, and a method that
delegates to one that loses the value therefore report again. These were
the known false negatives of DEVELOP-7494.

Any other use, such as sending, returning, storing or passing on the
value, a field read, a deferred or `go` call, or a closure, may end it
and stops that path, so the hand-offs stay managed. A path on which a
comparison proves the variable nil stops too, so
`if c == nil { c = def }` and nested defaults stay managed. The accepted
`release(&value)` false positive is gone: a parameter summary now
records whether a pointer parameter is only dereferenced to read the
value it points to, and an address passed to such a callee, in the same
or another package, is not a rebind. A read uses the dereferenced value
as a call argument, a comparison operand, the value of an assignment,
declaration, return, send or composite element, a field selection when
that value is a pointer, or the receiver of a method that cannot take
its address, so `if r := *p; r != nil { r.Close() }` and `stored = *p`
count. A callee that assigns through the pointer, increments, ranges
into or takes the address of the value it points to, or hands the
pointer itself on still counts as a rebind, which can only keep a
report.

## 2026-12-13 Receiver-Copy Closures

A Close inside a function literal discharged a receiver-copy group only
when the literal was the function of a call, so two common closing
forms still reported the copy: `t.Cleanup(func() { c.Close() })` and
`f := func() { c.Close() }; defer f()` (DEVELOP-7504). A literal now
also runs with a call when it is passed to an exact `Cleanup` call on
`*testing.T`, `testing.TB`, `*testing.B` or `*testing.F`, the receivers
that cleanup-managed results recognize, and a local bound once to a
literal with `:=` or `var`, never rebound or address-taken, runs that
literal when it is called, deferred, launched or registered with such a
`Cleanup`. A literal that runs this way may call another such local,
whose literal then runs too.

A literal that is stored and never called, called or registered only on
some paths, or passed to any other callee still closes nothing, and so
does a call through another local, as in `alias := f; defer alias()`, a
local that is rebound or address-taken, and `Cleanup` on any other
type, such as an interface embedding `testing.TB` or a local type with
its own `Cleanup` method. A `Cleanup` registered from a goroutine,
directly or through a literal the goroutine runs, as in
`go func() { t.Cleanup(f) }()` or `go register()`, may come after the
test ends and never run, so it closes nothing either. Each literal is
walked once per member and mode, so a chain of literals that each call
the one before twice stays linear. Inside a literal only a direct Close
counts, as before.

The fixtures cover `Cleanup` on each exact type, before and after the
copy, closing the original or a sibling copy, a bound literal
registered, deferred before and after the copy, called, launched,
called from another bound literal and from a literal called in place,
which stay silent, and each negative above, a literal rebound to one
that closes, a deferred call in a loop that may run no times, and a
local that one branch registers in a goroutine and another directly,
which report. A test counts the literal walks over doubling chains 10,
20 and 40 deep and requires at most two walks per level.

## 2026-12-13 Peeks Through An Address

An address passed to a callee that only reads through the pointer ended
the rebound walk, so a callee that only peeks, as in
`peek(p **R) { _ = *p == nil }`, counted like one that releases through
the read. A cleanup method such as
`peek(&value); value = other; value.Close()` therefore stayed managed
although it may close another value; this was DEVELOP-7524.

A summary that is only read through now also records whether every
dereference only borrows the value it points to: compares it, lends it
to a call whose summary borrows it, or calls a method on it whose
receiver summary borrows it and whose name does not complete it. A
field read, a copy, a store, a return, a send, a call without a summary
and any dereference in a function literal may end the value and clear
the mark. An address passed to a callee with the mark lets the walk
continue, in the same or another package, so such a cleanup reports
again, while `release(&value)`, a callee that keeps `*p`, and a peek
followed by a close stay managed.

## 2026-12-14 Conditional Closes In Literals

Receiver-copy groups counted a Close inside a literal that runs when it
closed a member on any path through the literal, while cleanup-managed
results required the callback to close or hand off the value on every
normally returning path (DEVELOP-7561). The two now share one rule for
nil: a path that exists only while the value is nil needs no close. They
keep different rules for every other condition, and the trade-off is
deliberate.

A cleanup-managed result needs a close or hand-off on every path on
which the value may be non-nil. The callback walk prunes an edge on
which a direct `value == nil` or `value != nil` comparison proves the
value nil, as the rebound walk of DEVELOP-7494 does. So
`t.Cleanup(func() { if file != nil { file.Close() } })` and an early
`if file == nil { return }` manage the result; before, every caller that
relied on such a helper reported its result, a false positive. A close
under any other condition, as in `if keep { file.Close() }`, still
leaves the result unmanaged, so its caller must close it. This catches a
callback that forgets the close on a non-nil branch. The cost is a
report when the condition is deliberate, such as an already-closed
flag.

A receiver-copy group still counts a Close inside a literal that is
deferred, launched, called in place or registered with an exact
`Cleanup` on any path through the literal. The common shape is a close
on failure while success hands the value on, as in
`defer func() { if err != nil { c.Close() } }()`, and requiring every
path there would report a copy that shares the handed-off value's
resources. The cost is a false negative: a literal that forgets the
close on one branch discharges the group. The literal itself must still
run, or be registered, on every normally returning path.

Callers of nil-guarded callbacks stop reporting. The pruning also works
the other way: a close counted only on a path that a nil comparison
proves nil no longer manages the result, so
`if value != nil { panic(err) }; value.Close()` in a callback becomes
unmanaged and its callers report. `conditionallyManaged(t, false)` still
reports. New fixtures pin the nil wrap and the nil early return as
managed, a close on a flag and a close only on the nil branch as
unmanaged, and, for copy groups, a conditional `Cleanup` and a deferred
close on failure as silent. The effect fact set changes, so the schema
becomes 74.

## 2026-12-13 Short-Circuit Closes

A call on the right of `&&` or `||` runs only when the left operand
does not decide the result, but go/cfg does not split these operators.
An if or for condition, a return, an assignment's right-hand side and a
call argument keep them in one node, so the obligation walk and the
parameter and receiver summary walk read a close there as running on
every path: `_ = flag && f.Close() == nil` ended `f`, and a helper
`return flag && f.Close() == nil` claimed to close its value on every
path (DEVELOP-7560).

Both walks now read such a call as conditional, unless the left
operand is the value's own nil guard, `value == nil ||` or
`value != nil &&`, which runs the right operand whenever there is a
value to close. A Close or a closing call through a summary ends
nothing there, and in a summary it counts only for some paths. A
hand-off there, or a callee that may hand the value off, still takes
the value over, so the change adds no report for a value another owner
may hold. Conditions keep their existing per-branch handling. The
other rules that share the obligation walk skip a conditional end too:
the leak rules `sql-transaction-not-completed`,
`sql-transaction-not-committed`, `statement-outside-transaction`,
`pgx-resource-not-released` and `http-response-body-not-closed` gain
reports where a completion or helper summary is conditional, and the
use-after rules lose reports of a later use. Whether the operand ran
is not correlated with a later check of the result, so a second close
guarded on that result still reports.

The fixtures cover `&&`, `||`, a nested left operand, a call argument
and a return, a closing helper and method, helpers whose own close is
conditional, and a guard on another value, one that lets only nil
through or a comparison with something other than nil, which report,
and the same closes on the left or behind the value's own nil guard,
conditional hand-offs and helpers that pass the value to an unknown
callee, which stay silent. A unit test pins the receiver summaries of
each form.

## 2026-12-13 Short-Circuit Closes In Groups And Cleanups

The receiver-copy group walk and the cleanup callback walk of
cleanup-managed results had the same flaw: `_ = flag && closeIt()`
discharged a group, and
`t.Cleanup(func() { _ = flag && f.Close() == nil })` made the result
cleanup-managed (DEVELOP-7560). Both now read a call on the right of
`&&` or `||` as conditional, with the same nil-guard exception, so a
direct Close, a closing call through a summary and a bound literal
that closes there neither discharge a group nor manage a result. A
callee that may hand the value off still manages a cleanup result.
Inside a literal that runs with a group, a close on either side still
discharges the group, as a close under a condition there does.

The fixtures cover groups through a bound literal, a direct close and
a summary, before and after the copy, and cleanups that close on the
right directly or through a helper, which report, and the same closes
on the left, behind the member's nil guard or inside a deferred
literal, and a cleanup that hands the value off conditionally, which
stay silent.

## Revisit Trigger

Add interprocedural completion and transfer facts only when real missed-defect
evidence justifies their cost. Expand resource shapes only from reviewed
occurrences; do not infer that every method named `Close` is an ownership
boundary.
