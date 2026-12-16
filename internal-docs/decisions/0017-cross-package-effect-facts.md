# ADR 0017: Cross-Package Semantic Effect Facts

- Status: accepted for v0.4 development; schema advanced by ADR 0021
- Date: 2026-08-15

## Context And Evidence

Glippy already propagated no-return behavior through functions in one loaded
package and recognized an exact standard-library terminal set. Calls to a
same-module helper loaded only from export data remained conservatively
returning. That created false continuations for `context-cancel-leak`,
`nilness`, stream checks, and lifecycle rules.

Using the complete `go/analysis` control-flow fact graph was previously
measured at 374 retained sources, about 1.4 GB allocated, and more than 14
million allocations for a one-file cancellation target. Loading the complete
dependency syntax graph into Glippy's ordinary source set would also make
dependencies appear eligible for reporting and fixing unless every later
boundary remained perfectly filtered.

## Decision

Native CFG and SSA metadata may declare `RequiresEffectFacts`. The scheduler
loads only imported packages whose paths belong to the selected root modules,
in deterministic dependency layers. It derives summaries through independent
typed loads and identifies functions with stable package-qualified object
strings rather than process pointers.

Effect schema version 3 retains the proven no-return and parameter summaries
and adds returned nil/error relationships. A known parameter summary
distinguishes borrowing from an effect that every normally returning path
reaches: conventional `Close`,
`database/sql` `Commit` or `Rollback`, cancellation invocation, or ownership
transfer. A return summary records a nil-capable result only when every explicit
return for an exact built-in `error` state agrees. Exact `nil`, address, `new`,
`make`, function-literal, slice/map-literal, `errors.New`, and `fmt.Errorf`
forms are recognized. Bare results, delegated or recursive results, `&*x`,
unknown error construction, conflicting returns, dynamic calls, interface dispatch,
unsupported local aliases, ill-typed packages, third-party modules, and
workspace modules outside the selected module paths remain conservative.

The shared CFG builder, native `unreachable-code` control-flow walk, and SSA
no-return predicate consume the same immutable summary set. Effect source is
not added to the selected source set, is never a diagnostic or fix target, and
is not built into the root SSA program. Loading is demand-driven by enabled
rule metadata and remains serialized. Root and effect sources share the
configured package, file, and byte limits.

On the command line, the roots are analyzed in the same layers as their
imports, ordered by import height, so a package's facts depend only on its
import closure and not on which packages a run lists as roots. Here a
package's facts are the values its importers see through the fact
interface, whichever phase computed them: the rule tier may still solve a
root's nilability for its own rules and export it once, as long as every
importer sees the same summary it would see if the package were not a
root. Reusing results per root relies on this meaning. A package session
keeps leaving root facts to the tiers, since it keeps facts across edits
to its roots.

Native cache snapshots bind the effect requirement. Cache keys include a
digest identified as `native-effects-v3`, derived from the schema version,
canonically ordered stable no-return identities, ordered parameter-effect
records, and ordered returned-state records containing both result indexes and
both error-state relationships. A changed summary therefore invalidates native
diagnostics without making source pointers persistent.

ADR 0021 advances the active schema and cache component to
`native-effects-v4` for configured project contracts. The version-3 name in
this record remains the historical identity of the v0.4 decision.

The 2026-08-20 cleanup-managed result refinement advances the active schema and
cache component to `native-effects-v6`. Exact stable function and result
identities now record when selected-module source proves that a returned local
resource is registered through `testing.T.Cleanup` on every normal return.
Conditional, asynchronous, nested, reassigned, ambiguous, and non-testing
cleanup shapes remain absent from the fact set.

The 2026-08-20 receiver terminal-effect refinement advances the active schema
and cache component to `native-effects-v7`. Exact method identities now record
effects reached on the receiver across every normally returning path. A direct
receiver `Close` or a statically resolved receiver method with the same proven
effect may establish closure. Conditional or asynchronous closure, receiver
reassignment, aliases, address escape, recursion without a proof, and dynamic
dispatch remain conservative. A promoted method does not prove an effect for
the outer receiver value. The selected source boundary now includes root modules
plus reachable active-workspace modules and reachable local filesystem
replacements. Downloaded dependencies and workspace modules outside the root
import graph remain excluded.

The 2026-08-20 unconditional result-state refinement advances the active schema
and cache component to `native-effects-v8`. Exact function and result indexes
record nilness only when every explicit normal return proves the same state.
Bare, delegated, recursive, dynamic, typed-nil, unknown, or conflicting returns
remain absent. A named result also remains absent when its address is taken or a
function literal captures it because deferred or asynchronous execution can
replace the explicit return value. Package variants must agree on the exact
state or the fact is discarded. This lets an exact static caller classify a
delegated error result without retaining dependency syntax or process-local
type identity.

The 2026-08-20 delegated result-state refinement advances the active schema and
cache component to `native-effects-v9`. Exact static single-result calls and
same-arity tuple returns may reuse an already proven per-result state through a
bounded 4,096-definition traversal. Same-layer definitions resolve lazily;
dependency layers consume only stable facts already intersected across package
variants. Recursive cycles, dynamic calls, type mismatches, unavailable facts,
functions or deferred calls proven not to return, and every previously unknown
result remain unknown.

The 2026-08-20 delegated return-relationship refinement advances the active
schema and cache component to `native-effects-v10`. A sole exact static
multi-value return may reuse an already proven nil/error relationship when the
caller and callee have the same arity and exact types at both related result
indexes. It uses the same bounded, lazy, recursion-rejecting selected-package
traversal and stable dependency-layer facts as unconditional result-state
delegation. Dynamic calls, cycles, type mismatches, unavailable facts, and
functions or deferred calls proven not to return remain unknown.

The 2026-08-21 delegated cleanup-managed-result refinement advances the active
schema and cache component to `native-effects-v11`. Exact static single-result
calls and same-arity tuple returns may reuse a cleanup-managed result through a
bounded 4,096-definition traversal. Same-layer definitions resolve lazily;
dependency layers consume only stable facts already intersected across package
variants. Recursive cycles, dynamic calls, conversions, arity or type
mismatches, unavailable facts, and functions or deferred calls proven not to
return remain unmanaged.

The 2026-08-21 authoritative testing-cleanup refinement advances the active
schema and cache component to `native-effects-v12`. Cleanup-managed results may
now use the exact standard-library `testing.TB`, `*testing.B`, and `*testing.F`
receiver identities in addition to `*testing.T`. The interface method selected
through `testing.TB` is authoritative even though its concrete receiver is
dynamic. Named embedding interfaces, user-defined cleanup interfaces, and
other lookalikes remain unmanaged.

The 2026-08-21 no-op closer refinement advances the active schema and cache
component to `native-effects-v13`. An exact selected-module `Close() error`
method is classified as no-op only when its complete implementation is one
return statement for a field reached directly from its receiver. Package
variants must agree. Returning nil or another expression, receiver or global
mutation, nested cleanup, helper calls, additional statements, unavailable
source, and dynamic method identity remain ordinary resource lifecycle
boundaries.

The 2026-08-24 testing-skip provenance refinement advances the active schema
and cache component to `native-effects-v14`. Exact selected-module wrappers
around standard-library testing skips or Ginkgo `Skip` retain that provenance
across independent package loads. Name-only lookalikes remain returning.

The 2026-08-25 testing-failure provenance refinement advances the active
schema and cache component to `native-effects-v15`. Exact selected-module
wrappers retain testing-failure provenance only when every terminal path ends
in `testing.FailNow`, `Fatal`, or `Fatalf`; mixed terminal behavior and
name-only lookalikes remain ordinary no-return calls.

The 2026-08-25 infallible-writer refinement advances the active schema and
cache component to `native-effects-v16`. Exact selected-module `Write` methods
may export an unconditionally nil error-result fact through bounded static
delegation rooted in the standard-library `bytes.Buffer` and `strings.Builder`
contracts. Package variants must agree; interface dispatch, mutable or missing
source, recursion, and fallible delegates remain unknown.

The v0.8 exact-corpus correction advances the active schema and cache component
to `native-effects-v17`. Exact selected-module functions may export a
synchronous `io.Writer` borrow only when source proves the parameter is used
through `Write`, the non-retaining `fmt.Fprint` family, `io.WriteString`, or
another already-proven borrower. Returns, storage, closures, goroutines,
defers, type assertions, aliases, unknown calls, and package-variant
disagreement reject the fact. This lets buffered-writer analysis preserve an
infallible sink across a proven display helper without treating arbitrary
writer consumers as safe. Consumers accept the fact only for immediate calls;
deferred and asynchronous call sites remain conservative.

The v0.8 build-variant correction advances the active schema and cache
component to `native-effects-v18`. A function defined in a file with a build
constraint or a recognized GOOS or GOARCH filename suffix does not export
unconditional result states or nil/error return relationships. The selected
build alone cannot prove that an unloaded platform or tag variant agrees, so
the cross-package fact remains unknown.

On 2026-12-13 the same guard also covers cgo. A file that imports
`"C"` is built only with cgo, so a `//go:build !cgo` sibling may
implement the function differently. Typed analysis parses compiled
files, and cgo's output no longer imports `"C"`, so the guard also
rejects a file that starts with the `// Code generated by cmd/cgo;`
header. Such functions export no unconditional result states,
nil/error return relationships or purity facts. The schema and cache
component are unchanged because the facts are recomputed on every
run and persisted keys bind the tool identity.

The 2026-12-04 purity refinement advances the active schema and cache component
to `native-effects-v19`. Exact selected-module functions may export
staticcheck's purity fact, derived over SSA in import-ordered waves bounded like
the SSA rule tier, with a generated standard-library table for calls into
`std`. Only rules that declare `RequiresPurityFacts` pay for it. Receives,
function-value arguments, build-variant files, package-variant disagreement,
mutual recursion, and unknown callees reject the fact.
`internal-docs/research/purity-facts-2026-12-04.md` records the definition and its
differences from staticcheck.

The 2026-12-06 formatting-borrow correction advances the active schema and
cache component to `native-effects-v20`. A parameter passed to a `fmt`
function, or as an `any`-typed argument of a `log` or `log/slog` function or
method, is a borrow in the parameter summary rather than an unknown callee,
because those calls only format the value. A writer or handler handed to
`log.New`, `log.SetOutput`, `slog.New` or a handler constructor is kept by the
logger and still makes the summary unknown.

The 2026-12-07 interface-typedness refinement advances the active schema to 22
and the cache component to `native-effects-v22`; schema 21, from the sqlx
transaction change, kept the v20 component name. Exact selected-module
functions may export staticcheck's nilness fact for their pointer-like
results: whether each result can be nil and, for an interface result, whether
the value it stores can be nil, plus whether the function is a trivial stub.
It is derived over SSA in the same import-ordered waves as purity, by a forward
dataflow that refines a value on the branches of a comparison with nil, with
`errors.New` and `fmt.Errorf` as the only standard-library entries. Package
variants merge their summaries, build-variant files and unknown callees may be
nil, and a function whose deferred call may recover may return its zero value.
Only rules that declare `RequiresPurityFacts` pay for it.

The 2026-12-07 owned-response refinement advances the active schema to 23 and
the cache component to `native-effects-v23`. An exact selected-module
function result of type `*http.Response` is owned when every explicit return yields `nil`, a
`net/http` request result, an owned result of another such function, or a local
bound once to one of those beside only nil errors, and no use of the local's
body, no method call on it, no call that receives the local other than
formatting, and no deferred, asynchronous or captured use can reach a return
that yields it. Bare returns, a named result that a defer or function literal
mentions, recursion, dynamic calls and package-variant disagreement reject the
fact. `http-response-body-not-closed` starts the caller's obligation at such a call.
Parameter summaries do not record whether a helper closes a response's body,
so a call that receives the response counts as a possible close.

The 2026-12-09 nilability engine advances the active schema to 24 and the
cache component to `native-effects-v24`. When a selected rule declares
`RequiresNilabilityFacts`, the selected-module dependencies' and the linted
packages' exported functions and methods get nilability summaries, with the
library models and project contracts taking precedence, keyed by package path and
`objectpath`, and the digest binds each summary's canonical encoding, as phase
1 of the nilability design note's Facts And Cache section requires. Package
variants join their summaries. Only rules that declare the flag pay for it.

Package variable states in summaries add a result reason code for a
result that returns a package variable that may be nil, so the nilability
fact schema becomes 3, the active schema 25 and the cache component
`native-effects-v25`.

A comma-ok map miss returned by a function gets its own result reason code,
apart from a plain map read, so the nilability fact schema becomes 4, the
active schema 26 and the cache component `native-effects-v26`.

Inferred nil-check and must-helper conditions are part of the nilability
fact, so its schema becomes 5, the active schema 27 and the cache component
`native-effects-v27`.

A result that only returns a call's result whose error or ok was discarded
gets its own reason code, so the nilability fact schema becomes 6, the active
schema 28 and the cache component `native-effects-v28`.

A nil-with-error result names a set of guarding results, each with its
polarity, in place of one guard index, so the nilability fact schema becomes
7, the active schema 29 and the cache component `native-effects-v29`.

A result that returns a struct field nothing set since the struct was
allocated gets its own reason code, so the nilability fact schema becomes 8,
the active schema 30 and the cache component `native-effects-v30`.

A pointer-to-struct result carries a shape, the field paths that may be
nil after the call, so the nilability fact schema becomes 9, the active
schema 31 and the cache component `native-effects-v31`.

Exported package variables that are non-nil after their package's
initialization, such as error sentinels, are recorded too, so a
dependent package can rely on them. The nilability fact schema stays 9;
the active schema becomes 32 and the cache component
`native-effects-v32`.

A function whose final result is an error records the parameters that
are non-nil whenever that error is nil, so a caller that checks the
error can rely on them. The nilability fact schema becomes 10, the
active schema 33 and the cache component `native-effects-v33`.

The 2026-12-13 response-helper refinement advances the active schema to
34 and the cache component to `native-effects-v34`. A new body-effect
fact, read only by `http-response-body-not-closed`, records whether a
function ends or borrows the body of a `*http.Response` or
`io.ReadCloser` parameter on every path, under a strict allowlist whose
misses are unknown. The owned-response fact accepts calls that borrow
the response, and the RoundTrip method of `*http.Transport` is an
acquisition. The general parameter summary is unchanged.

A range over a slice, array or variadic parameter now records what the loop
body does with each element, so the active schema becomes 35 and the cache
component `native-effects-v35`. The element is summarized like a receiver
over the loop body. The parameter is ended only when it is never
reassigned, ranged into, address-taken or used to select a method anywhere in
the function, including its function literals, a ranged slice is not used
again inside the loop body, every body path ends the element, the body has
no return or branch statement and the element is never rebound. A body that
never ends the element borrows it, and any other range, including one over a
map, channel, integer or function, is ambiguous.
`http-response-body-not-closed` still judges a body passed into a variadic
parameter by its element type, because its strict body summary does not
follow elements and a general borrow is weaker than its allowlist.

On 2026-12-13 the build-variant guard covers the no-return,
testing-skip, testing-failure, parameter, receiver, owned HTTP response,
HTTP body and nilability facts; the active schema becomes 36 and the
cache component `native-effects-v36`. A function defined in a
build-constrained, GOOS/GOARCH-suffixed or cgo file exports none of
them. Its no-return, testing-skip, testing-failure, parameter, receiver
and nilability facts still apply in its own package when it is
unexported and every static reference to it there is in a file with the
same //go:build lines, file-name suffix and cgo status; an exported
name, which an importer can always reference, or any other reference
withholds them from every caller, because SSA's no-return predicate sees
only the callee. The answer depends on the defining package alone, as
its cache key does. So a shared caller of a `foo_windows.go` helper that
calls `os.Exit` no longer becomes a no-return function, while a caller
in `foo_windows.go` of an unexported one still does. A cgo file is
placed by the //line directive of its compiled form; cgo's own
`_cgo_gotypes.go` has none. Callers of a withheld function read only the
error convention its signature gives, which a sibling shares, and
nilability does not devirtualize an interface call to a variant method,
generic or not, which no reference names. No-op Close, writer-borrow and
cleanup-managed facts only hide reports and stay. Withholding mostly
removes reports, but it can add three kinds. Past a withheld helper that
never returns, `nilness`, the nilability rules and path rules such as
`resource-not-closed` can report a path the helper ended.
`http-response-body-not-closed` may report a value passed to a helper in
a build-variant file that closes it. And the error convention can report
a result that the withheld summary proved non-nil, as when a caller
discards the error of a withheld `Open() (*T, error)` and dereferences
the pointer. Declared contracts and library models still apply.
Package variable states follow the same guard from DEVELOP-7462 on, as
recorded below.
A configured target's run reads nilability facts per target, as below.

On 2026-12-13 a function parameter that the function reassigns,
increments, ranges into or takes the address of anywhere, including in
its function literals, is summarized as handed off on every path,
because the value it ends may not be the one the caller passed. An
unknown summary would not do: `http-response-body-not-closed` reads one
on a parameter that is not a closer as a borrow. A short declaration
that redeclares the parameter counts as an assignment, and so does a
compound assignment such as `+=`; only a plain assignment of the
variable's own value does not. A method selection counts only when it
takes the address implicitly: a pointer-receiver method selected on a
variable that is not itself a pointer. The ranged-parameter guard uses
the same rule. A cleanup callback now manages a value when it hands the
value off as well as when it closes it, since a managed result only
hides `resource-not-closed` reports. The active schema becomes 37 and
the cache component `native-effects-v37`.

The 2026-12-13 new-command refinement advances the active schema to 38
and the cache component to `native-effects-v38`. A new fact records
each function whose one unnamed `*exec.Cmd` result every return
statement builds with `exec.Command` or `exec.CommandContext` and
hands back unchanged, so `exec-start-not-waited` and
`exec-output-after-redirect` follow such a helper in another package.
It is kept only when every package variant proves it, and a function
defined in a build-constrained, GOOS/GOARCH-suffixed or cgo file
exports none outside a configured target, as below. `exec-output-after-redirect` moves from the types tier
to the control-flow tier to read it, and both rules now require
effect facts.

On 2026-12-13 the build-variant guard is lifted for each target of a
configured `[[analysis.targets]]` matrix for the no-return,
testing-skip, testing-failure, parameter, receiver, HTTP response, HTTP
body, new-command and nilability facts, custom-tag files included.
Purity, typedness and return states stay withheld there too. A matrix finding carries the
targets that reported it, but an accurate tag does not make advice such
as "remove the call" or "this condition is always true" safe for a
target that did not report it. So every control-flow and SSA rule, the
only ones whose contexts expose effect facts, keeps a finding only when
every target that compiled its file reported it, unless its metadata
marks it union-safe with a reason (`TargetMatrixMerge.UnionSafe`,
optionally limited to message keys). A rule left unmarked loses a
target-only finding rather than give wrong advice. `nilness` keeps nil
dereferences as a union and intersects its impossible and tautological
conditions; `http-response-body-not-closed` is a union, since closing a
body is right on every target. The default run, the LSP and package
sessions keep the guard. A configured target's facts digest differently
from a guarded run's, and its whole-run and root keys carry a target
marker, so neither restores the other's results. Intersecting the
variant facts across targets before the runs was built first; it gave
the same findings on eleven golib modules at about half again the cold
cost and twice the warm cost, so per-target facts replace it.

On 2026-12-13 the parameter and receiver summaries look through two
forms. A composite literal that holds only the address of one of the
value's fields, as in `policy{timeout: &c.timeout}`, no longer hands the
value off when the field is pointer-free: built only from basic values,
arrays and structs of them, with no Close method on any part, because
nothing reachable through it can be another resource. Any other field,
such as an interface, pointer, slice, map, channel, function, type
parameter, `uintptr` or `unsafe.Pointer`, still hands the value off. A
copy made with `copy := *value`, `var copy = *value` or `copy = *value`,
alone or in a tuple, shares what the value holds, so it is summarized
like a receiver: the value is borrowed when the copy is a borrow, and
handed off otherwise, including when the copy is closed on any path,
returned through its address, captured or stored, or when the copy goes
straight into a field or a package variable. Every copy in a tuple must
borrow, and a tuple that also uses the value in another position, as in
`peer, err := *c, c.Close()`, hands it off. Before, the copy was
invisible, so a method that closed or returned the copy was read as a
borrow. A borrow can add `resource-not-closed` reports to callers that
never close the value. The active schema becomes 39 and the cache
component `native-effects-v39`.

On 2026-12-13 the build-variant guard covers package variable states
too. A package variable declared in a build-constrained,
GOOS/GOARCH-suffixed or cgo file, or stored into by code written in
one, keeps only a non-nil state, for readers in its package and in what
it exports, because another target may declare or set it differently.
Code is placed by its own position, so a variant file's functions, init
functions and function literals count, including a literal in a
variable initializer that the package initializer runs. A may-nil or
nil-with-error state becomes Unknown: a shared `var Default *T` whose
only nil store is a `Reset` in `reset_windows.go` no longer reports its
shared readers on every target. A non-nil state stays, because it only
ever suppresses reports and the nil-beside-a-failing-guard proof needs
it: a sentinel declared in a variant file, or set by a variant `init`,
still covers a value left nil beside it. The elements of a collection
variable declared in a variant file are Unknown, and a variant file's
writes into any collection variable's elements are left out. The
classification is the one the function facts use, and a variable keeps
its state otherwise. Unknown reads as no state, so the guard only
removes reports. One target of a configured matrix marks no variant
file, so its run keeps every variable state, as it keeps the other
facts. The active schema becomes 40 and the cache component
`native-effects-v40`.

On 2026-12-13 a receiver summary follows only an allowlist of uses: a
field read, a method call that cannot take the receiver's address, an
argument of a statically resolved call, `==` and `!=`, a return, a send,
a composite element, a range operand, a discard, a switch tag or case,
a method value of a borrowing method other than a conventional ending
one such as Close, and a copy `copy := *receiver` whose every use is
followed. Any other use, such as another method value, a copy into an
interface or another variable, a conversion or the receiver's address,
may end the receiver under another name, so the summary becomes a
transfer, not an unknown summary, which the obligation rules read as
no effect. A summary that ends the receiver itself on every path, as in
`c.once.Do(c.cancel); return c.Close()`, stays unless a use may rebind
the receiver first: a range or increment target or a pointer-receiver
method selected on a value receiver. The active schema becomes 41 and
the cache component `native-effects-v41`.

On 2026-12-14 the receiver allowlist also follows `len`, `cap`, an index
read with a pointer-free element and a receive, also through a pointer
receiver, and a self-rewrite such as `*r = append(*r, x)` or `*r = T{}`;
`*r = f()` still hands the receiver off. A method value of a pooled
Release, or of a method that only ends with one, does not end the
receiver on a type that also has Close. A direct call is judged by its
own argument count and a method value by the fewest arguments it can be
called with, where a spread variadic slice, as in `Close(options...)`,
may be empty. The active schema becomes 42 and the cache component
`native-effects-v42`.

On 2026-12-13 a cleanup-managed result needs its cleanup registered only
on the paths on which the result may be non-nil, since a nil value holds
nothing to close and the result is never reassigned. A return of literal
nil, a direct `result != nil` or `result == nil` guard, or an `err ==
nil` or `err != nil` guard discharges a path. The error guard counts
only for the error defined beside the result by one `result, err :=
call(...)` with a static callee whose return-state facts prove the
result nil whenever the error is non-nil, and only when that error is
never reassigned, referenced by a closure or address-taken. Return
states of the same layer are built on demand before the managed results,
so a helper and its constructor in one package agree. A registration
under any other condition still counts for no path. Return-state facts
come from error returns that are literal nil, `errors.New`,
`fmt.Errorf`, or a delegated static call that itself has facts, so a
constructor that propagates `if err != nil { return nil, err }` gives
none. A configured `nil_error` contract wins over the callee's own
summary for the pair it names, wherever the callee is analyzed. Return
states now also skip a value and error pair when any closure refers to
either named result or its address is taken, as result states already
did: a deferred handshake check or a `recover` can turn `return value,
nil` into a non-nil value beside a non-nil error. A helper result that a
closure or an address may write is never cleanup-managed either.
`nilness` and `nil-error-wrap` read the same relation, so they draw
nothing from such functions and can only lose reports that rested on a
state a deferred write could falsify. The refinement only removes
reports. The active schema becomes 43 and the cache component
`native-effects-v43`.

On 2026-12-14 receiver and parameter summaries that reach each other
through calls, method values or parameters form strongly connected
components, found with Tarjan's algorithm as they are summarized. In a
cyclic component, one with more than one member or a call to itself,
every receiver summary is unknown, as without cycle handling, so callers
still report; a parameter keeps the value computed with the receivers
unknown, since an unknown parameter would read as a hand-off. A cycle
closed only through method values, such as a method that schedules
itself, is never entered by a call, so its members keep the values
computed with each other unknown. Every other summary is computed once
its dependencies are final, and every summary is cached, so none depends
on declaration order. A receiver, range element or copy walk goes past a
call with an unknown summary, which cannot rebind the value, so a later
Close still ends it, but a path that then returns without its own end,
or never returns, as a loop that serves forever, leaves the summary
unknown. The active schema becomes 44 and the cache component
`native-effects-v44`.

On 2026-12-14 a receiver or parameter summary records whether its
hand-off comes from losing track of the value: the first statement
that names the variable replaces it by a plain assignment, or passes
its address straight to a call, and names it nowhere else. Such a
summary is still a guaranteed hand-off for every rule, so no consumer
that reads a hand-off as ending the value starts to report, and an
absent mark keeps the previous reading. Only a cleanup callback
rejects it, since the method may close another value than the one the
cleanup was given. A separate bit in the effect kinds was rejected:
it would join into the possible kinds on alternative paths and make
summaries that guarantee Close or a hand-off fail the accepted-set
check for every consumer. Marking every rebound variable was rejected
too: a method that closes its receiver in a goroutine, stores it,
closes a chain of values or stores it while replacing it, and only then
rebinds it, would stop managing a value it does end. The active schema
becomes 45 and the cache component `native-effects-v45`.

On 2026-12-14 a new fact kind records method results that return a copy
of the receiver. A result counts when every return of it is nil or
`&peer` for one `peer := receiver` or `peer := *receiver`, the receiver
is otherwise only compared with nil, and the copy is otherwise only
changed by assigning a never-reassigned parameter or a literal to a
direct basic-typed field other than `uintptr` or `unsafe.Pointer`. A
copy made from anything but the receiver, such as a composite literal or
another call's result, records nothing. Such a copy shares every
resource the receiver holds. A copy is skipped only when the declaring
scope of its receiver proves the receiver unowned: the receiver is a
package variable nothing in the function rebinds, or a local that its
declaring function binds with `:=` to a cleanup-managed result or to a
skipped copy and otherwise rebinds only to a cleanup-managed result or
to a copy of itself, as in `client, err = client.WithTimeout(d)`. A
closure is judged by the function that declares the variable it
captures, so a `t.Run` closure over such a local stays quiet. Only `:=`
bindings are recognized. Every other copy is an obligation, as on main:
a copy of a parameter or receiver, whose caller may own it; of a
captured variable its declaring function owns; of an alias such as
`alt := c`; of a local bound by a type assertion, a range clause or a
parallel assignment; of a variable that is reassigned or address-taken;
of a field read; and of any receiver that is not a plain variable, such
as a call result, a field or an index, even a cleanup-managed call
result written inline, as in `newTestClient(t).WithTimeout(d)`. When the
function owns the receiver, the receiver summary hands its obligation to
the copy, so an unclosed original is reported at its copy, and closing
the copy discharges it. An original and its copies, including copies of
copies, form one alias group, so closing any member discharges every
member, and `defer c.Close(); d := c.WithTimeout(t)` does not report
`d` (DEVELOP-7492). A close counts when it is a direct Close call, one
inside a function literal that is deferred, launched, called in place
or passed to an exact testing `Cleanup`, or bound once to a local that
is then called, deferred, launched or registered that way
(DEVELOP-7504), on any path through the literal, as in
`defer func() { if fail { c.Close() } }()`, or a call whose parameter or
receiver summary guarantees closing the member, and a Close deferred
before the copy is taken counts when it is registered on every path to
the copy. Handing a member off, making
another copy, or closing a copy that its checked call may leave nil
closes nothing, so the other members stay open, as a copy of a value
someone else owns does. An unclosed group reports once, at its first
reported member, and a variable outside every group reports each leaked
binding. A variable bound more than once to anything but a copy of
itself, counting a parameter, receiver or named result as bound on
entry, rebound by a range clause, or address-taken joins no group, so
closing one of its
values never discharges another value's copy. The hand-off holds only
when something takes the copy over: a binding other than the blank
identifier, a `Close` call on it, or a callee parameter or method
receiver that closes or keeps it or has no summary. A copy used inline,
discarded, or lent to a formatting call or a borrowing callee or method,
as in `c.WithName("x").Ping()` or `_, _ = c.WithTimeout(5)`, leaves the
original's obligation open. When the return-state facts prove the copy
nil whenever the method's error is non-nil, and the error is compared to
nil right after the call, the original keeps its obligation on the
failing branch and hands it to the copy only on the other. An integer
field can
still hold a handle, which stays a known limit. The fact is kept apart
from cleanup-managed results, which claim that a cleanup closes the
value; a copy is closed by nothing of its own. It is not derived from
the receiver summary either, which describes what a method does to its
receiver rather than what one of its results is. Package variants must
agree, as for cleanup-managed results. Any other use of the copy or the
receiver, or any other field change, records nothing, which keeps the
report. The active schema becomes 46 and the cache component
`native-effects-v46`.

On 2026-12-14 return states also count a returned local error variable
as non-nil where a nil comparison proves it so on every path to the
return, as in `if err != nil { return nil, err }` or the return after
`if err == nil { return value, nil }`. Guards are intersected over the
function's control-flow graph: an `err != nil` true edge or an
`err == nil` false edge proves the variable, also through `!`, the true
edge of `&&`, the false edge of `||` and a tagless switch case, and any
assignment to it, including a range or select target, parenthesized or
not, ends the proof. Each guard edge is checked against the graph: the
true successor must be the then block, loop body or case body of the
statement whose condition it is. A tagged switch case proves nothing.
Only a variable of interface type declared in the function counts, since
a named slice, map, channel or function type may have a pointer method
that rewrites the variable through its implicit address, and only while
no closure refers to it and its address is never taken; named results
keep the deferred-write exclusion. A constructor that wraps `os.Open` or
`sql.Open` this way now proves its value nil whenever its error is
non-nil, so a helper's `err == nil` cleanup guard manages the value,
`nilness` reports a dereference of it under `err != nil`, and
`nil-error-wrap` reports a `%w` of the error under `value != nil`. A
constructor whose success return is a literal non-nil value, as in
`return &Client{file: file}, nil`, also proves the value non-nil
whenever the error is nil, so `nilness` reports a value comparison under
either branch of an error comparison as an impossible or tautological
condition. The active schema becomes 47 and the cache component
`native-effects-v47`.

On 2026-12-14 two more forms count as changing a result after a return.
Any function literal at the top level of the body, deferred or not, that
calls the built-in `recover` directly counts as a handler. A recovered
panic returns zero unnamed results, or what a return already set, so the
function keeps its nil states and its value state for a non-nil error,
and drops only a non-nil result state and a non-nil value state for a
nil error. A named result that an assignment or range clause of the
body writes may return that value instead, so it gives no facts and is
never cleanup-managed. A recover inside a nested literal or in a called
function counts for nothing, and a named function deferred as a
handler, as in `defer handler()`, is not seen yet. A pointer-receiver
method value or call on a named result, as in `defer values.reset()`,
takes its address implicitly and counts like `&values`, unless the
receiver is reached through an embedded pointer. `nilness` and
`nil-error-wrap` lose only reports that rested on a falsified state,
`unchecked-writer-error` and `writer-not-finalized` keep reading a nil
`Write` error state, and `resource-not-closed` reports callers of a
helper whose result such code may replace. The active schema becomes
48 and the cache component `native-effects-v48`.

On 2026-12-14 two more helper shapes stop reading as a borrow. A
method value of a parameter or a local copy, as in `f := c.Close`, hands
the value off unless the method only borrows its receiver and is not
one the rules end a value with; a method receiver keeps its allowlist. A
`var alias = c` declaration is ambiguous like `alias := c`. Two paths
that end the value in different ways, such as a close and a hand-off,
guarantee at least a hand-off instead of nothing. A receiver summary the
walk cannot decide, as in recursion, stays unknown. None of these claims
a close, so `resource-used-after-close` gains no report. The active
schema becomes 49 and the cache component `native-effects-v49`.

On 2026-12-14 the walk marks a path that ends a field of the value, as
in `c.file.Close()`, and goes on along it: a later end of the value
itself, as in `return c.Close()`, decides the path, and a marked path
that returns without one hands the value off, since the value itself may
hold more. Fields are compared by their whole path from the value. A
function that assigns the same field path a value other than nil
anywhere, as a `Rotate` that opens a new file into it, marks nothing,
while clearing the field to nil still marks the path. A field replaced
through an alias, through its address, through `(*l).file`, by `*l =`
or by a method is not seen. The active schema becomes 50 and the cache
component `native-effects-v50`.

On 2026-12-14 parameter and receiver summaries read a receiver-copy
call by what happens to its copy, as `resource-not-closed` does for an
obligation. A copy used inline, discarded, formatted or lent to a
borrowing callee or method leaves the parameter or receiver borrowed, so
`func ping(c *Client) error { return c.WithName("x").Ping() }` no
longer ends a caller's `c`. A copy that is bound, closed, returned,
handed to a callee or method that closes or keeps it, or used in any
other way still hands the value off. A copy method of the same layer is
judged from its source, since its fact is recorded only after the
summaries; a build-variant method whose facts no caller reads is not
read as a copy within its own layer, so its unknown receiver summary
decides as before. The active
schema becomes 51 and the cache component `native-effects-v51`.

On 2026-12-14 a configured `nil_error` contract wins over the callee's
own return-state summary for the value and error pair it names in the
caller's pass too, as it already did when the facts were merged for a
later pass. Before, a callee analyzed in the same pass, a same-package
callee or, in an editor package session, another root package, yielded
to its own summary, even an empty one, so the batch run and the editor
could disagree about the same pair of packages. A delegating helper's
summary and a nil-guarded cleanup now read the contract in every
placement, so `resource-not-closed` reports the same callers, and
`nilness` and `nil-error-wrap` read the same helper facts, whether the
constructor is in the caller's package, a dependency or another editor
root. A pair the contract does not name keeps the callee's own summary.
The active schema becomes 53 and the cache component
`native-effects-v53`.

On 2026-12-14 a receiver summary whose walk passes a call with an
unknown summary also ends a path at a call that stops the process:
`os.Exit`, `syscall.Exit`, and the `log.Fatal`, `log.Fatalf` and
`log.Fatalln` functions and `*log.Logger` methods. The unknown call may
have handed the value to code that outlives a caller that does not
stop, such as a timer that runs a method value, so such an end adds a
possible, never guaranteed, hand-off to the summary. A direct caller
stops with the call, so the summary's guaranteed kinds do not change
for it, but the summary is no borrow: a method value of it, as in
`time.AfterFunc(d, c.stopExit)`, still hands the receiver off. So
`func (c *conn) FinishByExit() { c.drain(); os.Exit(1) }` is known
instead of unknown. A block that only has no successors still ends
nothing: `runtime.Goexit`, the testing `FailNow`, `Skip` and `Fatal`
methods, any `panic` or `log.Panic`, which a deferred call in the
method or in a caller may recover, and a branch without a target in a
range-body graph leave the value to code that still runs, so they keep
the summary unknown and `Start() { time.AfterFunc(d, c.stop) }` keeps
its hand-off. The active schema becomes 54 and the cache component
`native-effects-v54`.

On 2026-12-14 a field, element or increment write counts like an
assignment when a recover handler may return a named result. A write
to a field of the result, as in `res.ptr = nil`, to an element of an
array result, as in `res[0] = x`, or by `res++` or `res--` changes the
result's own storage, so the result gives no facts and is never
cleanup-managed, and `resource-not-closed` reports callers of such a
helper. A write through a pointer, slice, map or embedded pointer, as in
`res.next = nil` on a pointer result, leaves the result's own value
alone and panics on its nil zero value, so it keeps the facts, as do
reads of the result and writes to other variables. The active schema
becomes 55 and the cache component `native-effects-v55`.

On 2026-12-14 a copy of the value stored into a named result hands the
value off when a naked return reaches the copy, as in
`func (v *R) Snap() (out R) { out = *v; return }`, since the naked
return gives every named result to the caller. An explicit return of
the result already handed it off. A naked return counts only on a path
past the statement that makes the copy, so one taken before the copy,
which hands back the result while it holds no copy, leaves the value
borrowed. The walk of a copy still starts at entry, so a deferred
closure or a pointer that aliases the copy before it is made still ends
the copy where it acts on it. A copy into a parameter or another local
still borrows at a naked return, and a named result copy that an
explicit return replaces with another value borrows as before. A copy
returned on only some paths still hands the value off. A copy of a
range element into a named result, as in
`for _, c := range cs { out = *c }`, is still read as a borrow, whether
a naked or an explicit return follows the loop, since the element walk
covers only the loop body. The active schema becomes 56 and the cache
component `native-effects-v56`.

On 2026-12-14 parameter and receiver summaries follow a call of a
concrete method promoted from an embedded field. The callee's receiver
summary applies to the embedding value, whether the field holds the
embedded type by pointer or by value, since every step of the selection
is a field of that value. That ends the embedding value only when its
`Close`, `Release`, `Commit` and `Rollback` methods, where it has them,
come through the same field: a value that declares its own `Close`, or
gets it from another embedded field, stays open. So a `Stop` method that
returns `l.Shutdown()`, where `Shutdown` comes from an embedded `*Base`
and closes it, ends `l` instead of reading as a borrow, and a cleanup
that calls such a method manages its result. `resource-not-closed` maps
a direct promoted call the same way, while `resource-used-after-close`
keeps reading only methods of the value's own type as closing it. A
method of an embedded interface has no static callee and stays unmapped,
and a promoted pointer method still never counts as taking the address
of the embedding value. A promoted callee without a known summary, such
as a standard library method, is skipped as before, so a promoted
`*http.Server` `Shutdown` still ends nothing and a method that only
calls `ListenAndServe` through an embedded `*http.Server` still borrows
its receiver. The active schema becomes 57 and the cache component
`native-effects-v57`.

On 2026-12-14 a method's own receiver, passed as an argument to a
statically resolved helper analyzed from source whose parameter summary
is unknown, is handed off at that call, as calling the helper directly
with the value is. So `func (l *Local) Park() { Keep(l) }`, where `Keep`
passes its value to a function variable, is a hand-off instead of
unknown, and callers of `Park` no longer report the value. A callee
without source, such as `json.NewEncoder` or `runtime.KeepAlive`, a
plain parameter, a copy of the receiver and a range element keep the
call ambiguous, so their summaries stay as before. A helper that is
unknown because it calls the method back, as in
`func again(c *conn) { c.Retry() }` with
`func (c *conn) Retry() { again(c) }`, is in the receiver's cycle, so
the receiver stays unknown and callers still report it. For
`resource-used-after-close`, a call of an operation-named method such as
`Write` on a closed value is still an operation when its receiver
summary is such a hand-off. The active schema becomes 58 and the cache
component `native-effects-v58`.

On 2026-12-14 the rebound mark follows every path to the value's end.
A summary that ends the value on every path is rebound when some path
from the entry may assign the variable, range into it, pass its address
to a call or hand it to a call whose own summary is rebound, after only
comparing it and lending it to calls that borrow it. So a conditional
replacement, a replacement after a read, a later address and delegation
to a method that loses the value are marked, and a cleanup that calls
them no longer manages the value. Any other use may end the value and
stops that path, and a path on which a comparison proves the variable
nil stops too, so a nil default stays a hand-off. An address passed to
any call still counts as a rebind, so `release(&value)` stays a known
false positive. Marking reads callee summaries, so it runs once every
summary is final and repeats until no mark changes: run inside the
summary solver, those reads would add call edges, and a rebound
parameter in mutual recursion would close a cycle that leaves a
receiver summary unknown. No fact field changes, but summaries do, so
the active schema becomes 59 and the cache component
`native-effects-v59`.

On 2026-12-14 a parameter summary also records whether a pointer
parameter is only dereferenced to read the value it points to: to call
a method on it, pass it on, compare it, assign, return, send or list it,
or select a field when it is a pointer. An address passed to such a
callee is not a rebind, so `release(&value)` manages the value again, in
another package too, while a callee that writes through the pointer or
hands it on still rebinds it. The digest binds the new state. The
active schema becomes 60 and the cache component
`native-effects-v60`.

On 2026-12-14 a deferred call of a named recover handler counts like a
recover handler literal. A native fact records each function or method
that calls the built-in `recover` in its own body, and another records
each function that returns, on some path, such a function or a
function literal that calls `recover` directly. `defer handler()`,
`defer pkg.Recover()`, `defer s.Recover()` and `defer factory()()` then
keep a function's nil states and drop its non-nil ones, and a named
result an assignment writes gives no facts. The facts travel across
packages like the other effect facts, and a function of the analyzed
packages is read from its declaration. A deferred call of a function
without the fact, as in `defer mu.Unlock()`, `defer cancel()` or
`defer body.Close()`, keeps the facts, as do a deferred interface
method, a deferred dynamic call and a call that a deferred literal
makes, since `recover` stops a panic only when the deferred function
calls it. The rule tiers record the facts of their own packages too,
so a root handler defined in a build-variant file counts in a package
session as it does in a cold run. Only direct forms count. A factory
that delegates, as in `func indirect() func() { return factory() }`, a
handler held in a variable, as in `h := func() { recover() }; return h`
or `h := handler; defer h()`, and other value forms keep the facts, so
callers of such code can still see facts a recovered panic breaks.
Cleanup-managed results still look only for handler literals. The
active schema becomes 61 and the cache component `native-effects-v61`.

On 2026-12-14 cleanup-managed results count a deferred named recover
handler the same way. A result an assignment writes before a
`defer handler()`, `defer pkg.Recover()`, `defer s.Recover()` or
`defer factory()()` handler can recover a panic is no longer
cleanup-managed, since the recovered call returns that value and its
cleanup never registered. A deferred call without the recover fact,
such as `defer cleanup()`, keeps the result managed. The active
schema becomes 62 and the cache component `native-effects-v62`.

On 2026-12-14 receiver summaries and obligation call sites decide
through one helper which method calls end a value by name. The
`Release` or `Hijack` that pgxpool declares still borrows a value that
also has `Close`, without reading pgxpool's summary, which is often
unknown. The same method declared on an interface no longer makes a
method value of it a borrow without its summary: that summary must be
known and borrow, ignoring a release in it. A `Release` without the
pgxpool shape ends nothing by name at call sites either, and only a
`Close` callable without arguments, variadic ones included, keeps a
release from ending a value in summaries. A method value whose name
already ends the value no longer reads the method's summary, so a frame
that sat in a cycle only through that read, such as a method passing
its own `Close` method value on from a method `Close` calls, becomes
known. No fact field changes, but summaries do, so the active schema
becomes 63 and the cache component `native-effects-v63`.

On 2026-12-14 a receiver summary whose walk passes a call with an unknown
summary also ends a path at a call of a function whose every path ends the
process. A native fact records each such function: every path through it
reaches a block without successors, and every such block ends in
`os.Exit`, `syscall.Exit`, a `log.Fatal` function or `*log.Logger` method,
or another function with the fact. It is the least fixed point over the
selected definitions, so a cycle that stops only through itself has no
fact, and it travels across packages like the testing-skip and
testing-failure facts. A local `die` helper and an imported wrapper with
the fact then end the path with the same possible, never guaranteed,
hand-off as a direct exit, so a method value of such a method still hands
its receiver off. A wrapper that panics, recovers a panic, leaves the
goroutine or the test, loops forever in its own body or returns on some
path has no fact and keeps the summary unknown. A wrapper that contains
any `defer` has no fact either, because go/cfg treats a defer as a
possible return. Wrappers outside the selected source, such as
`klog.Fatal`, have no fact and no exact model. The digest binds the new
fact. The active schema becomes 64 and the cache component
`native-effects-v64`.

On 2026-12-14 return-state facts read the nil-error relations of the
standard library models. A relation between a value and an error result
gives the callee's return state for that pair, as a configured
`nil_error` contract does, and a contract that names the pair still
wins. A relation whose guard is a bool, as for `sync.Map.Load`, relates
no error and gives none. A model relation rests either on the documented
contract or on the implementation of the Go release the model file
names, and its comment says which. So `os.Open`, `os.Create` and
`os.OpenFile` have a non-nil file beside a nil error and, checked
against go1.27, a nil file beside every error. `net.Dial`, `sql.Open`
and `DB.QueryContext` keep only a non-nil value beside a nil error.
`resource-not-closed` reads the os relations from these facts instead of
its own list, `nilness` reports comparisons that the relations decide
outside testing assertions, and a local helper that returns such a call
delegates to them. The active schema becomes 65 and the cache component
`native-effects-v65`.

On 2026-12-14 `(*net/http.Server).Shutdown` and `Close` close their
receiver under an exact model keyed by full method name, as the net/http
documentation describes both: they close every listener and idle
connection, and `ListenAndServe` then returns `ErrServerClosed`. The
standard library has no other exported `Shutdown` method. The model
answers every receiver-effect lookup before the stored facts, so a direct
call, a call promoted from an embedded server whose embedding value gets
`Close` from the same field, a method expression, a test cleanup and a
local method or function that forwards to one all end the server, and
the forwarding summaries change. The model checks the method name and
package path before it builds the full name. `resource-used-after-close`
treats a direct call as a close but reports nothing more, because
`ListenAndServe` and `Close` after it are not closed-handle operations.
`value-used-after-consume` treats a direct call as consuming the server,
so it reports `ListenAndServe` after `Shutdown`, which can only return
`ErrServerClosed`, and still accepts `Close` after a failed `Shutdown`,
the documented way to force it. No fact field changes, but summaries do,
so the active schema becomes 66 and the cache component
`native-effects-v66`.

On 2026-12-14 nilability facts move from digest tag 21, which HTTP body
effects also wrote, to tag 30. A body effect writes its state byte before
its identity, so a body record and a nilability record with aligned
lengths wrote the same bytes, and facts that differ could reuse one cache
entry. Every tag is now a named constant of one block, and a test
requires each to have its own value and every tag write to name one. The
active schema becomes 68 and the cache component `native-effects-v68`.

On 2026-12-14 a parameter summary that is only read through also
records whether the function only borrows the value the pointer points
to: every dereference compares it, lends it to a call that borrows it,
or calls a borrowing method on it, outside any function literal. The
mark reads callee summaries, so it is set in one pass after every
summary is final, beside the rebound marks, and adds no call edges to
the solver. An address passed to such a callee, as in `peek(&value)`,
lets the rebound walk continue past the call, so
`peek(&value); value = other; value.Close()` is rebound, while a callee
that closes, keeps or hands on the value through the pointer still ends
the path. The mark travels with the parameter-effect facts and the
digest binds it. The active schema becomes 69 and the cache component
`native-effects-v69`.

On 2026-12-14 the recoverer factory fact follows delegation. It is the
least fixed point over the selected definitions and the imported facts,
so a factory that returns another factory's result, as in
`func indirect() func() { return factory() }`, has the fact in any
declaration order and across packages, while a cycle of factories
without a recoverer has none. The return states compute the same fixed
point over their own declarations on first use. A dynamic factory call
still names no fact. The fact set changes, so the active schema becomes
70 and the cache component `native-effects-v70`.

On 2026-12-14 the recover handler facts also follow locals and gain a
certain direction. Only a declaration with one result of function type
can be a factory. A factory that returns a local bound once to a
recovering literal, a recoverer's name or a factory's result counts, and
so does `h := handler; defer h()`. A variable that is rebound, including
by a range clause, declared without a value, declared outside the body
or address-taken is ambiguous. Return states drop facts, so they count
it as recovering when it is address-taken or one of its bindings gives a
recoverer, as in `h := cleanup; if c { h = handler }`. Cleanup-managed
results report the caller, so they count it as not recovering. A second
fact, under its own digest tag, records the factories whose every return
certainly gives a recoverer, also as a least fixed point, and
cleanup-managed results read that one, so a factory that returns such an
ambiguous local, or a handler on only one path, keeps their results
managed. A literal that calls a handler, as in
`h := func() { handler() }`, recovers nothing, since recover then has no
deferred direct caller. Values from parameters, multi-value calls,
ranges and dynamic calls stay unknown and keep the facts. The fact set
changes, so the active schema becomes 71 and the cache component
`native-effects-v71`.

On 2026-12-14 each return-state summary records whether a known state
rests on a standard library nil-error model. A relation read from a
model is modeled, a configured `nil_error` contract or a relation that
analyzed source proves is not, and a local helper is modeled when any
return it summarizes delegates to a modeled relation, so a helper that
returns `url.Parse`'s results passes the model on. `nilness` leaves an
impossible or tautological comparison that a modeled relation helps
decide to the opt-in restriction rule `defensive-nil-check`, because
such a check of a `url.Parse` or `http.Client.Do` result is defensive
rather than a defect; dereferences it proves stay with `nilness`.
`nil-error-wrap` and `resource-not-closed` read the states and ignore
the flag, so their findings do not change. The digest binds the flag,
so the active schema becomes 72 and the cache component
`native-effects-v72`.

On 2026-12-14 a copy of a range element made in the loop body, as in
`for _, c := range cs { out = *c }`, is walked in the function around
the loop rather than in the loop body alone. The body's own graph ends
in an implicit naked return, so a copy into a named result read as a
hand-off even when every return after the loop replaced it, and a copy
into a local declared before the loop read as a borrow even when a
return after the loop handed it back. A naked or explicit return of the
named result, or an explicit return of such a local, after the loop now
hands the element off, and so do an alias taken before the loop and a
`Close` after it. The walk of any copy, from a range element or a
receiver, still starts at entry, but on a path before the copy a return
and an assignment that gives the variable a value by name without using
it otherwise leave the copy alone, so `last := client{}` before the loop
and an early `return last` while it holds no copy keep the element
borrowed. Taking the variable's address, capturing it or calling a
method on it before the copy still counts. A copy that every later
return replaces, or that is only read, borrows the element; one that
only some returns hand back still hands it off. A copy made on only
some iterations, as in `if c.ok { out = *c }`, leaves the summary
unknown. The active schema becomes 73 and the cache component
`native-effects-v73`.

On 2026-12-14 a cleanup-managed result's `Cleanup` callback still needs
a close or hand-off on every normally returning path, but a path on
which a direct `value == nil` or `value != nil` comparison proves the
value nil is pruned, as the rebound walk of DEVELOP-7494 prunes it. A
nil guard, as in `t.Cleanup(func() { if file != nil { file.Close() } })`
or an early `if file == nil { return }`, therefore manages its result,
while a close under any other condition still does not. Receiver-copy
groups keep counting a close on any path through a literal that runs.
Pruning works both ways: a close counted only on a path that a nil
comparison proves nil no longer manages the result, so
`if value != nil { panic(err) }; value.Close()` in a callback becomes
unmanaged, and its callers report again. The fact set changes, so the
active schema becomes 74 and the cache component `native-effects-v74`.

On 2026-12-14 parameter and receiver summaries read a call on the right
of `&&` or `||` in a plain expression as conditional, unless the left
operand is the value's own nil guard, `value == nil ||` or
`value != nil &&`. go/cfg does not split these operators, so an if or
for condition, a return, an assignment's right-hand side or a call
argument keeps them in one node, and a `Close` or a closing call there, as in
`return flag && f.Close() == nil`, ended the value on every path. Such
an end now counts only for some paths, as a callee that ends the value
on only some paths does, while a possible hand-off there still hands
the value off. No fact field changes, but summaries do, so the active
schema becomes 75 and the cache component `native-effects-v75`.

On 2026-12-14 cleanup-managed results read a Close on the right of
`&&` or `||` in a cleanup callback as conditional too, with the same
nil-guard exception, so
`t.Cleanup(func() { _ = flag && f.Close() == nil })` no longer manages
the result, while a callee there that may hand the value off still
does. No fact field changes, but cleanup-managed results do, so the
active schema becomes 76 and the cache component `native-effects-v76`.

On 2026-12-14 the strict HTTP body parameter summary reads a body
`Close`, or a call that ends the body, on the right of `&&` or `||` in
one control-flow node as running on only some paths. go/cfg keeps a
whole `if` or `for` condition, return, assignment or call argument in
one node, so `return flag && r.Body.Close() == nil` ended the body on
every path and callers missed the leak where `flag` is false. Unless
the left operand proves the parameter or its body nil whenever it skips
the end, as `rules.HTTPResponseShortCircuitGuard` decides for chained,
reversed and negated guards such as `r != nil && r.Body != nil &&`,
such an end now counts as a borrow, so the caller keeps the obligation,
only in an assignment to blank identifiers whose value reaches the
ending call through parentheses, `!` and binary operators alone, as in
`_ = flag && r.Body.Close() == nil`. Anywhere else the value may tell
the caller whether the body closed: an expression statement always
passes it to a call, as `closed.Store(flag && r.Body.Close() == nil)`
does, and a return or a condition hands it on directly, as in
`if discard(resp) { return }`. So the summary is unknown there and the
caller treats the call as a hand-off, as it does for a call after the
end in the same assignment and for a second such end, which may cover
the first. A caller that can learn the helper's condition anyway, by
recomputing it or from a value the helper sets from it, is reported
where it skips the close. A possible hand-off there still hands the body
off. No fact field changes, but summaries do, so the
active schema becomes 77 and the cache component `native-effects-v77`.

DEVELOP-7019 lets a project contract name a method an interface declares,
such as `testing.TB.FailNow`, so the same contract bytes can now bind a
function they previously left deferred or unresolved, and change the
no-return and other facts built from them. The active schema becomes 78 and
the cache component `native-effects-v78`.

DEVELOP-7642 loads the in-package test variant that an external test
imports whenever effect facts load and a `file=` run leaves the variant
out of the roots, not only for nilability. The layer solve solves it
just before the roots' test variants, which a package run, whose roots
include it, solves with it; its facts reach them through the exported
facts, since it is type checked by a load of its own. Functions declared only in the package's test files,
such as an `export_test.go` helper, so get no-return, return-state,
purity and the other effect facts, and a function of the external test
that calls one gets the facts a package run gives it. No fact field
changes, but a file run's facts do, so the active schema becomes 79 and
the cache component `native-effects-v79`.

DEVELOP-7742 adds the `may-leave-nil` nilability key, which library models
and project contracts use to state that a call may leave the value a
parameter points to nil even when it succeeds, as `json.Unmarshal` does
for a JSON null. Contract bytes that declare it now change the summaries
of their calls, and the contract identity moves to `nilability-v7`. No
fact field changes, so the active schema becomes 80 and the cache
component `native-effects-v80`.

DEVELOP-7796 infers `may-leave-nil` for a parameter a function passes
straight to a `may-leave-nil` parameter and carries it in the nilability
fact, whose schema moves to 25, so a decode wrapper's callers in other
packages see it. The active schema becomes 81 and the cache component
`native-effects-v81`.

## Alternatives

- Load the complete dependency syntax closure with `packages.NeedDeps`:
  rejected because the measured allocation and source-retention cost is
  disproportionate and includes standard-library bodies already covered by
  exact terminal contracts.
- Match helper names such as `Fatal`, `Must`, or `Exit`: rejected because names
  do not prove control-flow behavior.
- Reuse type-object pointers across independent loads: rejected because those
  identities are process- and load-specific.
- Treat every helper argument as ownership transfer: retained as the fallback
  only when no safe summary is available because proven borrowing must not hide
  a local leak.
- Infer returned states through arbitrary calls or aliases: rejected because
  delegated values and unknown error construction do not prove a relationship.

## Consequences

CFG and SSA rules can remove impossible continuations through selected
local-source helpers without making unrelated typed rules pay for effect
loading. The native `unreachable-code` rule reports the first statement after
those proven terminal calls while preserving branch, label, nested-function,
type-error, and suggestion-fix behavior. Cold runs perform additional
module-local package loads; warm native-result caching and the bounded source
policy constrain that cost.

The third schema improves the four lifecycle consumers and lets `nilness`
diagnose direct dereferences and nil comparisons dominated by a proven error
branch. It does not prove relationships through unsupported aliases,
downloaded dependency bodies, or workspace modules outside the selected import
graph. Those gaps remain explicit rather than being filled with optimistic
assumptions.

## Revisit Trigger

Advance the schema again only when a returned-state or additional ownership
effect has exact positive and close-negative fixtures, stable cross-load
identity, deterministic cache invalidation, bounded cold and warm cost, and
dogfood evidence. Revisit aliasing when a repeated real helper pattern can be
modeled without optimistic ownership claims. The module-selection trigger was
satisfied by the 2026-08-20 receiver-effect dogfood record. Revisit downloaded
dependency inference only with a bounded provenance and source-trust policy
that does not turn arbitrary dependency bodies into analysis inputs.
