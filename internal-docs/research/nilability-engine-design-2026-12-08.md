# Nilability Engine Design, 2026-12-08

## Decision

Glippy gets a may-be-nil engine in `internal/nilability`. It computes one
summary per function over SSA, solves the summaries of each package to a
least fixed point over the static call graph, and exports them as per-package
facts keyed by object identity. Rules ask the engine whether a value can be
nil at an instruction and why. The engine does not port NilAway's
whole-program implication graph.

This note is the contract that the engine's child tickets build against
(DEVELOP-6969 and its children). It specifies behavior, not code layout. It
describes facts against the per-package dependency fact keys that
[#363](https://github.com/faustbrian/glippy/pull/363) added and that
`internal-docs/spec/cache.md` defines, not against fact-wave internals that the
DEVELOP-6886 work is still changing.

Sources: glippy at `f294827d`; NilAway at
`go.uber.org/nilaway@v0.0.0-20260918162853-acb8859b9031`. NilAway paths below
are relative to that module root. Nothing was run for this note, so every
performance figure is a target, not a measurement.

## Why Summaries, Not NilAway's Inference

NilAway turns each dereference and each nil-producing expression into a
trigger, builds a 2-SAT-like implication graph over "nilable" sites, and
exports each package's part of that graph as a fact. Three properties of that
design do not fit glippy:

- A site is keyed by its full `token.Position`
  (`inference/primitive.go:57-81`), and explanations embed positions too
  (`inference/primitive.go:36-40`). Any edit that moves a line changes the
  fact, so every dependent reruns.
- A package's fact is a diff against the union of every upstream fact it
  imported (`inference/inferred_map.go:105-138`, `inference/engine.go:83-130`),
  so it depends on the whole dependency closure, and a downstream package can
  determine an upstream site.
- The result is order-dependent, which NilAway handles by sorting upstream
  facts by package path (`inference/engine.go:93-99`).

A summary depends only on the package's own source, the types its imports
export, and its imports' summaries. It is position-free, and it is the least
fixed point of monotone equations, so it does not depend on evaluation order.
That is what makes early cutoff possible (see [Facts And Cache](#facts-and-cache)).

## Scope

Phase 1 covers results, parameters and receivers of functions and methods,
map reads, discarded or unchecked errors, and the library models. Phase 2 adds
struct fields, package globals, closures called through function values,
interface dispatch, channel receives and deep (element) nilability. Phase 2
items are specified here so the fact format does not need a redesign, but
phase 1 code treats them as described under each section.

Nil-capable types are pointers, interfaces, maps, channels, functions and
`unsafe.Pointer`. Slices are nil-capable, but a nil slice cannot panic in a way
this engine reports: indexing it is a bounds failure, and `len`, `range` and
`append` accept it. The engine therefore gives every slice the state `NonNil`
and leaves nil-slice behavior to other rules. NilAway instead makes slices
nilable by default (`annotation/map.go:335-352`); see divergence N7.

## The Lattice

Each nil-capable SSA value has one of these states:

| State | Meaning |
| --- | --- |
| `Bottom` | No value reaches here yet. Used only during solving and for unreachable code. |
| `NonNil` | Never nil on any normal path. |
| `Unknown` | Nothing is known, and the engine assumes it is not nil. It never causes a report. |
| `NilWithError(G)` | Nil only on paths where one of the guards in `G` failed. |
| `MayNil` | Can be nil on some path. |

A guard is an SSA value with a polarity: an error, which fails when it is
non-nil, or a bool, which fails when it is false or, inverted, when it is
true. `G` is a set of one to four guards (DEVELOP-7022), so a value can be
nil beside either of two results, as the permit of
`func try() (p *Permit, err error, wait bool)` that returns `nil, err, false`
and `nil, nil, true` is. The issue's "nil only alongside an error" is the
error case; the `ok` case covers comma-ok reads and `(T, bool)` functions
with the same machinery.

The order is `Bottom < NonNil < Unknown < NilWithError(G) < MayNil`, with
`NilWithError(G1) ≤ NilWithError(G2)` when `G1 ⊆ G2`. Joining two
`NilWithError` values unites their sets; a union past four guards, or with a
bool in both polarities, is `MayNil`. A check passes or fails each guard by
its polarity, which is read from the bool's observed value: a failed guard
makes the value `MayNil`, a passed one is dropped, and with none left the
value is `Unknown`. The join at a control-flow merge (an SSA `Phi`) is the
least upper bound:

- `Bottom`, `NonNil` and `Unknown` join as the maximum.
- `MayNil` absorbs everything.
- Joining operands that are `NilWithError(g_k)` on some edges and `NonNil`,
  `Unknown` or `Bottom` on the others gives `NilWithError(g)` only when one
  guard `Phi` `g` in the same block has `g_k` on every edge whose operand is
  `NilWithError(g_k)`. Its operands on the other edges do not matter: on
  those edges the value is not nil-with-error, so whatever the guard holds
  there, a passed check still means the value is not nil. So
  `if c { r = cached } else { r, err = fetch() }; if err != nil { return }; r.X`
  is guarded by the error `Phi`, and the check refines `r`.
- Joining operands that are `NilWithError(g)` with one shared guard `g` on
  every such edge keeps `NilWithError(g)` when `g` strictly dominates the
  merge, so a check of `g` after the merge still refines the value.
- Each value keeps one guard set, fixed from the program's structure before
  solving, so the join is monotone: the shared set when every guarded edge
  carries it and it strictly dominates the merge, else each edge's guard
  mapped to a guard Phi that carries a guard of every guarded edge, or kept
  when it strictly dominates the merge. A loop whose guards do not settle,
  or a guard that maps to neither, leaves the value with no guard for good,
  so it stays nilable after a check. Sets are disjunctive: every guard must
  pass. Alternative guards, where any one passing clears the value, are not
  modeled in the set.
- A `Phi` that is still nilable where it is used is joined once more with
  each operand under its edge's facts and the bools observed at the use
  that hold on that edge too (DEVELOP-7022): a bool defined in a block that
  strictly dominates the merge, and each bool `Phi` of the merge as the
  operand it takes on that edge. This applies only where the `Phi` is
  defined before the use on every path, at a sink, a return or a stored
  value's store, so the use sees the same execution of the merge; a value
  forwarded from a store, field or element elsewhere is looked up plainly.
  An edge whose constant flag contradicts an observed value is skipped.
  Each operand keeps its own guards, so this needs no guard `Phi`; it
  decides when it shows the value is not nilable, or may be nil where the
  plain join may be nil too (see 2026-12-13). It looks through at
  most three `Phis` of at most 16 edges, and each use has a budget of 256,
  one per observed bool scanned and per edge whose facts are copied; past
  any of these the plain join answers. So
  `if d1 { v, ok1 = m[0] }; if d2 { v, ok2 = m[0]; if !ok2 { return } };
  if !ok1 { return }; return v` returns a checked value, as do loops that
  clear or set their ok on one branch and a read whose ok a later
  assignment shares.
- Two limits of guard sets are accepted. A bool's value that a discarded
  library-model assertion assumes, such as `assert.True(t, ok)`, counts as
  observed when a return's bool marks the nil, as it already did for the
  final ok. And a value whose guards are lost while they settle carries none
  for good, even if a later pass would give them back, so it stays nilable
  after a check; no shape in the measured code does this. A package
  variable stored from a value whose guard the earlier rules could not
  give, a set, an inverted bool, or a bool result other than the last or a
  bool `Phi` over one, stays `MayNil`.
- Two consequences of guard sets reach past the extended rules and are
  accepted. A callee whose result the extended rules made nil-with-error
  guards its callers' values by a single usual guard, so a package
  variable stored from such a value is `Unknown`, as one stored from any
  checked error result is. And a caller that returns such a value gets
  `returns-guarded-by-error` where it had `returns-callee-result`, since
  its own return now forwards a guarded value.
- A `MayNil` operand on an edge where the guard's operand fails, an error
  that is `NonNil` there or a `false` ok, counts as `NilWithError(g)` on
  that edge: the value is nil there only beside a failing guard. A `Phi`
  with no guarded operand whose nil-constant operands all arrive beside a
  known non-nil operand of an error `Phi` in the same block takes that
  `Phi` as its guard, so `var v *T; switch { case a: err = ErrFull; case b:
  v, err = make() }` is guarded by the error. A guard operand that is still
  `Bottom` counts as failing, which keeps the join monotone.
- Any other join that involves `NilWithError` is `MayNil`. A guard that does
  not dominate the merge is never kept.

`Unknown` sits above `NonNil` so that a merge of a proven value and an
unanalyzed one is not reported as proven, and an explanation can say the
value was assumed. It sits below `NilWithError` so that a known nil source
still wins a merge. Values from outside the analyzed code with no model,
convention or contract are `Unknown`, which keeps dependencies optimistic, as
NilAway is under `-include-pkgs`.

A definitely nil value is `MayNil` here. Proving nilness on every path is the
`nilness` rule's job (`internal/rules/nilness.go`); a rule built on this
engine skips a site that `nilness` already reports, so a dereference of a
literal `nil` is reported once.

Each value also carries an origin set: up to four origins that made it
`NilWithError` or `MayNil`, each one of the kinds under
[Consumer API](#consumer-api). A join takes the union and keeps the four
lowest in kind and identity order, so the set and the explanation are
deterministic.

## Analysis Within A Function

The engine works on the SSA function glippy already builds for the SSA tier,
and never mutates it: other rules share it. It runs in two steps.

**Base states.** SSA gives each value one definition, so each value gets a
base state from its defining instruction:

| Definition | Base state |
| --- | --- |
| `nil` constant | `MayNil` (origin: literal nil) |
| `Alloc`, `MakeMap`, `MakeChan`, `MakeClosure`, `MakeInterface` of a non-nil-capable value, address of a global, `FieldAddr` or `IndexAddr` result | `NonNil` |
| Static call result | The callee's summary for that result, instantiated at the call (see [Function Summaries](#function-summaries)) |
| Map `Lookup` without comma-ok, element nil-capable | `MayNil` (origin: map read), except under the range-key rule below |
| `Extract 0` of a comma-ok map `Lookup` or `TypeAssert` | `NilWithError(ok)` with that `Extract 1` as guard (origin: map miss or failed assertion) |
| Static call result whose callee is guarded by a result it forwards | See `NilWithError` under [Function Summaries](#function-summaries) |
| `TypeAssert` without comma-ok to a nil-capable type | `Unknown`: a failed assertion panics, so the result is whatever the interface held |
| Parameter or receiver | `MayNil` with origin "parameter j", used only to compute demands and `FromParams` results |
| `Phi` | Join of its edges, each taken at the end of its predecessor |
| `ChangeType`, `ChangeInterface`, `Convert` | State of the operand |
| `MakeInterface` of a nil-capable value | `NonNil` for the interface itself; the held value is not tracked in phase 1 |
| Field or global read, phase 2 | The field or global summary |
| `Load` of an address-taken local | Its zero value, the nearest dominating store or load, or what a call with a `pointee-non-nil` condition leaves there, unless something that could change it runs between (divergence N9) |
| Anything else in phase 1: other `Load`s, `Field`, `Index`, `Next`, `UnOp <-` (receive), builtin results, field and global reads, function-value call results, and interface method results outside the convention under [Callees with no summary](#function-summaries) | `Unknown` |

A call to an instance of a generic function uses the summary of its origin
`*types.Func`.

A map read whose key is the key of a `range` over the same map value, with no
write to that map in the loop body before the read, is `Unknown`. NilAway
reports it (`assertion/function/assertiontree/parse_expr_producer.go:417-475`,
`assertion/function/assertiontree/backprop_util.go:818-832`); see divergence
N5.

Base states and the refinement below are solved as one fixed point. A
`Phi`'s state depends on the refined state of each operand at the end of its
edge, and in a loop that refined state can depend on the `Phi` itself, so the
engine iterates base states, edge facts and `Phi` joins together, from
`Bottom`, until no value changes. Each refinement maps states on an edge by
a fixed monotone function, lowering some and raising others such as a failed
check, and joins only raise, so every step is monotone, and the
lattice's height of four bounds the rounds per `Phi`.

**Refinement.** The engine then walks the dominator tree, as x/tools
`nilness` does, carrying facts learned from branch edges. On an edge out of
an `If`, it learns:

- `v == nil` false or `v != nil` true: `v` is `NonNil`.
- `v == nil` true: `v` is `MayNil` with the extra origin "checked nil", so a
  dereference in that branch is reported with that reason. (`nilness`
  reports it too when it is certain; the dedupe above applies.)
- The guard `g` did not fail (`err == nil` true, `err != nil` false, `ok`
  true): every value `NilWithError(g)` becomes `Unknown`, and every other
  state is unchanged. The producer's success state is often `NonNil`, but
  mapping to it would not be monotone: a passed check would lower
  `NilWithError(g)` to `NonNil` while leaving the smaller `Unknown` where it
  is, so the result could depend on solving order. Neither `Unknown` nor
  `NonNil` ever reports, so the choice changes no finding, only an
  explanation. `Unknown` is also the precise answer for a comma-ok map read,
  where the map may hold a nil value, and for a comma-ok `TypeAssert` to a
  concrete type, where the interface may hold a typed nil; phase 2's deep
  nilability refines both.
- The guard failed: every value `NilWithError(g)` becomes `MayNil` with origin
  "error was non-nil" or "ok was false".
- A conjunction or disjunction is split into its SSA blocks, so `x != nil &&
  x.ok` and `err != nil || v == nil` refine each operand on its own edge.

A fact applies to a block only when the edge dominates it: the successor has
that edge as its only predecessor, or the dominator walk proves every path to
the block passes through it. `Phi` operands see the facts at the end of their
own edge, so a `Phi` whose every operand is refined to `NonNil` is `NonNil`.

After a sink on `v` (below), every instruction that the sink dominates sees
`v` as `NonNil`: a nil `v` would have panicked. So `x.a; x.b` reports once.

**Type switches.** SSA lowers `switch v := x.(type)` to a chain of comma-ok
`TypeAssert`s. In a concrete-type arm, `v` is `Unknown`, since `x` may hold a
typed nil. In an interface-type arm, `v` is `NonNil`, since a nil interface
matches no type. In the `case nil` arm, `x` is nil. NilAway synthesizes the
same `case nil` and interface-arm conditions and deliberately none for
concrete arms (`assertion/function/preprocess/cfg.go:624-634`), but it then
transfers assertions on the bound variable to the operand
(`assertion/function/assertiontree/backprop.go:559-609`), so a concrete-arm
dereference reports when the operand itself may be nil. Here it does not; see
divergence N10.

**Errors.** A call `x, err := f()` whose summary gives result 0 as
`NilWithError(1)` binds `x` to the call's `Extract 1` as guard. If that
`Extract` has no uses, the error was discarded (`x, _ := f()`), and `x`
becomes `MayNil` with origin "error discarded". If it has uses but no
dominating check guards a use of `x`, `x` reaches the use as
`NilWithError(err)`, and a rule reports it as an unchecked error. Assigning
`err` to a variable, wrapping it or returning it does not check it; only a
nil comparison on `err`, on a `Phi` that merges it, or a modeled call that
returns only when `err` is nil (see [Library Models](#library-models)) does.

**Early returns, panics and no-return calls.** A block that ends in `Panic`
or `Return` has no successors in SSA, so `if err != nil { return }` or a
branch that panics already leaves the join dominated by the other edge.
Glippy builds SSA with its no-return facts (`program.SetNoReturn`,
`internal/analysis/ssa.go:200`), so static calls to known no-return functions
already end their blocks. Two cases remain: interface calls that never return,
such as `(testing.TB).Fatal`, and modeled no-return or conditional-return
calls. For those, the engine computes dominance over a private view of the
function's CFG in which the block after such a call has no successor, or, for
a conditional return, only the edge where the condition holds. The shared SSA
function is not changed.

**Sinks.** A sink is an instruction that panics on a nil operand:

| Sink | Operand |
| --- | --- |
| `UnOp` `*` (load) | pointer |
| `Store` | address |
| `FieldAddr`, `IndexAddr` on a pointer to an array | base |
| `Slice` of a pointer to an array | base |
| `Call` of a function value | callee value |
| `Call` with `Invoke` (interface method) | receiver interface |
| `MapUpdate` | map |
| `close` builtin | channel |
| Static call | an argument passed to a parameter or receiver with a demand |

A sink whose operand is `MayNil`, or `NilWithError` without a dominating
check, is a candidate finding. A sink whose operand's only nil origins are
the function's own parameters does not report; it adds to that parameter's
demand instead.

## Function Summaries

A summary records, for one function or method:

- **Results.** For each nil-capable result `i`, one of:
  - `NonNil` or `Unknown`;
  - `FromParams(S, floor)`: nil only if one of the parameters in the set `S`
    is nil, where `floor` is `NonNil` or `Unknown`. `S` may include the
    receiver. At a call, the result is
    `floor` joined with the states of the arguments in `S`. A variadic
    parameter in `S` contributes the join of its elements when the call
    builds the slice in place, and `Unknown` otherwise.
  - `NilWithError(E)`, where `E` is a set of one to four guarding results,
    each a built-in `error` result or a `bool` result with its polarity. At a
    call, the guards are the call's `Extract`s of `E`; when one of them is
    discarded the result is `MayNil`, since it could be the one that failed.
  - `MayNil`.

  Results are ordered `Bottom < NonNil < Unknown < FromParams < NilWithError
  < MayNil`, with `FromParams(S1)` joined with `FromParams(S2)` being
  `FromParams(S1 ∪ S2)` and `NilWithError(E1)` joined with
  `NilWithError(E2)` being `NilWithError(E1 ∪ E2)`, or `MayNil` past four
  guards or with a bool in both polarities. `NilWithError(e)`
  joined with `FromParams(S)` is `NilWithError(e)` that keeps `S`: the
  result is nil when `e` fails or a parameter in `S` is nil, and at a
  call the guarded value is joined with the arguments in `S`. Dropping
  `S` would let a nil argument fall from `MayNil` to `NilWithError` as a
  callee rises from `FromParams` to `NilWithError` during solving, which
  is not monotone and makes summaries depend on visiting order.

  The engine computes a result from the function's own refined states at
  each normal `Return`:
  - A `Return` whose value for result `i` is `NonNil`, `Unknown` or `Bottom`
    contributes that state.
  - A value whose only nil origins are parameters contributes
    `FromParams` over those parameters.
  - A value that may be nil contributes `NilWithError(e)` when the value of
    result `e` at that `Return` is refined to fail, that is non-nil or
    `false`, or is `Unknown`, which is assumed to fail as `Unknown` is assumed
    non-nil. So `if err != nil { return nil, err }` contributes
    `NilWithError(1)`, because `err` is refined to non-nil on that edge.
  - A value that is still `NilWithError(g)` at the `Return` contributes
    `NilWithError(e)` when the value of result `e` at that `Return` is `g`
    itself, or a `Phi`, `ChangeType`, `ChangeInterface` or `MakeInterface` of
    `g` that carries `g` on every edge where the value is nil-with-error. This
    covers forwarded guards: `return g()`, `x, err := g(); return x, err`, and
    a wrapper that returns `v, ok` from a comma-ok read.
  - Only where these rules and the nil-parameter rule below give nothing, a
    `bool` result whose value at the `Return` is known marks the nil: one
    that is `true` is a guard that fails when true, as the wait of
    `return nil, nil, true`, and one other than the final that is `false` a
    guard that fails when false; the final `bool` is preferred, then the
    lowest index. Failing that, a value still `NilWithError(G)` whose guards
    are each a returned result, in their polarity, contributes those
    results. These rules only turn what would be `MayNil` into
    `NilWithError`, and a test pins every fixture's summary so no other
    summary changes.
  - The nil literal returned where a parameter is nil by a direct comparison
    with nil, as in an error wrapper's `if err == nil { return nil }`,
    contributes `FromParams` over that parameter with a `NonNil` floor,
    since that `Return` runs only when the parameter is nil. A fact from a
    library model's assumption does not count. This contribution is tried
    after `NilWithError`, so in a recursive component it can fall from
    `NilWithError` to `FromParams` as a guard rises from `Bottom`; the join
    of each round's summary with the last keeps the solve terminating and
    sound, at the cost of keeping `NilWithError` in that case.
  - Any other value that may be nil contributes `MayNil`.
  - The result is the join of all contributions. A result still at `Bottom`,
    because the function never returns normally, is recorded as `NonNil`.

  This does not use glippy's existing `ReturnState` facts
  (`internal/analysis/return_states.go`). Those are a must-analysis over
  syntax, and they give up when the returned error is an identifier rather
  than `nil`, `errors.New` or `fmt.Errorf`, which is the common
  `return nil, err` case.
- **Parameters and receiver.** For each parameter `j`, and for the receiver as
  index `-1`: a demand bitset of the sink kinds the function reaches with that
  parameter not yet refined to `NonNil`, including demands inherited by passing
  the parameter to a callee's parameter with a demand. An empty set means the
  function tolerates nil.
- **Reason codes.** Each result and demand has one reason code from a small
  closed enumeration, for example `returns-nil-literal`, `returns-map-read`,
  `returns-guarded-by-error`, `returns-callee-result`,
  `dereferences-parameter` and `passes-to-demanded-parameter`. A code names
  the kind of evidence, not where it is, so a fact stays the same when lines
  move. The code is chosen after solving, from the final state, by a fixed
  priority, so it does not affect termination. `returns-map-miss` names a
  comma-ok miss, and `returns-map-read`, a plain read, comes after every
  other code, so a result carries it only when plain map reads are its only
  evidence. `returns-discarded-result` names a result that only returns a
  call's result whose error or ok was discarded; mixed with anything else it
  becomes `returns-callee-result`.
- **Nil-check and must helpers.** Every function's summary lists the
  parameters compared equal to nil on every path to a normal return, as for
  `func check(err error) { if err != nil { panic(err) } }`, so a call
  refines that argument to nil after it returns. For a function whose only
  result is a `bool`, the
  summary also lists the parameters that are non-nil at every normal return
  that can give `true`, and at every one that can give `false`, found by
  refining each return as if its value were that one. A call then refines
  its arguments on the matching branch, as for
  `func provided(ctx context.Context) bool { return ctx != nil }`. These
  conditions start from the first analysis and only shrink while a
  component is solved, they are part of the fact, and an inferred one
  refines only the argument itself, never a value converted into an empty
  interface parameter, since the body saw only the interface. A function
  that defers a call infers none, since a deferred recover can return
  normally from any path.
- **Phase 2, fields and globals.** Field and global summaries are separate
  facts on the field or variable object, owned by its declaring package. A
  field is `MayNil` when the declaring package stores a value that may be nil
  into it or builds a composite literal that omits it, and demanded when the
  declaring package reaches a sink with the field read unchecked. A global is
  summarized the same way from its initializer and every store in the
  declaring package. Other packages read these facts; a store from another
  package into a demanded field is checked against the demand at that store.
  A function's own reads add per-parameter field demands: a field path of
  the object a parameter points to that the function reads unchecked and
  unset on every path to a normal return is demanded of its callers, who
  are reported at the call when they pass an object whose field may be nil
  there, and who pass the demand on when they forward their own parameter
  undecided. These are the summary's `FieldDemands`, a fact section since
  schema 17.
  Within one function, a field load reads what the nearest dominating store
  or load of that field on the same object gave, unless something that
  could change the field runs between (divergence N11); otherwise field
  reads stay `Unknown` until the field summaries land. A package variable
  of the package's own gets its state after the summaries are solved, from
  every store the package makes into it and nil when initialization does
  not store into it. The components that read a variable with a known state
  are then solved again with it, callees first, and the states computed
  again, for at most two rounds, so summaries carry the states of the
  variables they read (divergence N29). NilAway replaces the producer of every field assignment with
  "never nil" (`accumulation/analyzer.go:113-127`, upstream issue 339).

**Solving.** Within a package, the engine builds the static call graph from
SSA static callees, including calls to anonymous functions defined in the
same function, and computes its strongly connected components. It visits the
components in reverse topological order, so callees are done before callers.
Within one component, every result starts at `Bottom` and every demand set
empty, and the engine reanalyzes each function in the component until no
summary changes. The equations are monotone: results only move up their
order, parameter sets only grow, and demand sets only grow. A result can
rise at most five times plus once per parameter added to its set, and a
demand set at most once per sink kind, so a component stabilizes in a
bounded number of passes; recursion in real code normally settles in two.
Because the least fixed point of monotone equations is unique, the summaries
do not depend on visiting order, and no sorting is needed for determinism.

NilAway's per-function backpropagation is not a monotone fixed point: it
stops once the entry triggers have been stable for five rounds
(`config/const.go:26`, `assertion/function/assertiontree/backprop.go:1121-1132`)
because the assertion tree can grow without bound in loops. Forward SSA
analysis needs no such cutoff (divergence N4).

**Size limits.** A function with more than 20,000 SSA instructions, or a
component that has not stabilized after 64 passes, is not analyzed. Its
results are `Unknown` and its demands empty, and a statistics counter records
it. NilAway skips functions above 500 CFG blocks
(`assertion/function/analyzer.go:64-67`); the limit here is on SSA
instructions because the forward walk is linear in them (divergence N4).

**Callees with no summary.** A static callee with no summary, model or
contract, and every interface method called through `Invoke` (whose dynamic
callee is unknown in phase 1), follows NilAway's convention for error- and
ok-returning functions, which NilAway applies to any `*types.Func` including
interface methods
(`assertion/function/assertiontree/parse_expr_producer.go:550-586`): when
its last result is an `error` or a `bool`, every other nil-capable result is
`NilWithError(last)`; otherwise its results are `Unknown` and its parameters
have no demands. So `u, _ := thirdparty.Parse(s)` is reported even before the
dependency is analyzed, while a checked call is not.

NilAway assumes an undetermined producer of an error-guarded result is
non-nil once the error is checked (`inference/engine.go:256-278`), which its
own comment marks as a known false negative. Here such a result is `Unknown`
after the check; the outcome is the same, but the explanation records the
assumption (divergence N6).

## Facts And Cache

**Format.** The engine exports one object fact per summarized function or
method, `FunctionNilability`, attached to the `*types.Func`, and in phase 2
`FieldNilability` and `GlobalNilability` on the field or variable. Each fact
is keyed by the persistent object identity that `internal-docs/spec/cache.md` defines:
the owning package path plus the canonical x/tools `objectpath`. A fact never
holds a position, a process-local pointer, a type string, or a reason with a
location in it.

```text
FunctionNilability {
  Schema   uint8            // 2
  Results  []ResultSummary  // index = result index
  Receiver ParamSummary     // zero for functions
  Params   []ParamSummary   // index = parameter index
}
ResultSummary { State uint8; Guard int8; Params uint64; Floor uint8; Reason uint8 }
// Params: bit 0 is the receiver, bit j+1 is parameter j, for FromParams
// and for a NilWithError that keeps parameters. A function with more than
// 63 parameters gets Unknown instead of FromParams.
ParamSummary  { Demands uint16; Reason uint8 }
```

Only exported functions and methods get a fact, including methods with
exported names on unexported types, since a value of an unexported type can
escape through an exported function or an interface. `objectpath` gives all
of these a path. Unexported package-level functions and functions local to
another function are only called from inside their package and need no
fact. NilAway similarly limits export to sites reachable from
exported identifiers (`inference/inferred_map.go:170-232`).

The package snapshot is the existing analyzer-package fact snapshot: sorted
records, canonical encoding, one fact type name per fact. A summary is a few
bytes per result and parameter, so a package with a thousand exported
functions produces a snapshot of tens of kilobytes. NilAway's equivalent is a
gob plus s2 compressed map of positioned sites and implication edges
(`inference/inferred_map.go:141-168`).

**Where the engine runs.** Today glippy has two fact paths. Native effect
facts are recomputed in-process over the selected local modules and bound into
the native result entry by one `native-effects` digest component; the
#363 per-package dependency fact keys and import-order waves exist only for
fact-bearing `go/analysis` analyzers. The engine uses them in two steps:

1. **Phase 1.** Summaries of the selected local modules are computed like the
   other native effect facts, and the native effects component binds every
   summary's identity and value, so a summary change invalidates the native
   result. Every other package is optimistic apart from models and the
   convention above. There is no per-package caching or cutoff in this step.
2. **Bridge.** A dedicated child registers the engine as a fact-bearing
   analyzer, so dependency summaries are computed, stored and restored per
   package in the #363 waves under the keys below, and the native SSA tier
   reads them through its effects view. Root packages are still analyzed in
   the native tier, over the shared SSA function. Running the engine on every
   dependency, once DEVELOP-6886's single dependency pass lands, is then a
   configuration change.

The rest of this section specifies the bridge.

**Keys under #363.** A dependency's nilability facts are cached like any other
fact rule's: under a key built from package metadata alone, which digests the
package's identity, its compiled source files and bytes and, recursively, its
imports' digests, plus the rule and filter identity, the run's cache
identities and the environment digest. For this engine, the rule identity
must also cover the fact schema version, the digest of the embedded library
models, and the digest of the nilability entries in the project contracts.
Changing any of them must miss.

**Early cutoff.** The #363 key chains source digests, so any source edit in a
package misses the key of every package that imports it, directly or not,
even when its summaries come out the same. The engine adds a second key per
package, the cutoff key:

```text
factDigest(P) = SHA-256 of P's canonical nilability snapshot
apiDigest(P)  = SHA-256 of P's API fingerprint (below)
closure(P)    = digest over sorted (path, factDigest(I), apiDigest(I),
                closure(I)) for every direct import I of P
cutoffKey(P)  = digest of (rule identity, run identities, environment
                digest, P's package ID and path, P's compiled file names
                and source digests, closure(P))
```

The API fingerprint is position-free, unlike export data, which records
positions and so would change on any line shift. It is the canonical encoding
of every exported package-level object and every method and field reachable
from one, sorted by `objectpath`, each with its kind and its type written with
package paths in place of names and no positions, its method set, and the
value of each constant. The engine produces it while analyzing `P`, from
`P`'s `types.Package`, in the same step that produces the facts.
`factDigest` and `apiDigest` are stored with the facts, so a restored package
supplies them without being loaded. Lookup for a dependency `P`, in import
order:

1. Look up `P` under its #363 metadata key. A hit restores the facts and
   ends the lookup, as today.
2. On a miss, `P`'s imports are already restored or computed, because waves
   run in import order, so `closure(P)` is known. Look up `P` under
   `cutoffKey(P)`. A hit restores `P`'s facts without loading or analyzing `P`,
   and stores them under the new metadata key too.
3. On a miss, analyze `P`, store the facts with both digests under both keys.

When `P`'s source changes but neither its summaries nor its exported types
do, `factDigest(P)` and `apiDigest(P)` stay the same, so `closure` and
`cutoffKey` stay the same for every package above it, and each of them hits
at step 2 without being analyzed. The closure covers indirect imports because
a package can read the facts of, and depend on types from, a package it does
not import directly. The API digest is required because a change to an
imported type alone can change a summary, for example by turning a struct
type alias into a pointer alias and so making a result nil-capable. Package
identity and file names are bound so that two byte-identical packages at
different paths, such as two major versions, never share a cutoff key and
conflict on write. Both keys are stored only for complete packages, under
the completeness and stamp rules that `internal-docs/spec/cache.md` already sets for
dependency facts.

The native result entry for the root packages binds the closure digest of the
nilability facts it read, so a summary or API change in a dependency reruns
the root's rules and an unchanged closure lets the entry hit.

## Library Models

Code the engine does not analyze, mainly the standard library and third-party
modules before the bridge, is described by models. Models also correct
analyzed code where its inferred summary is less precise than its documented
contract, for example a function implemented in assembly.

**Format.** Models are TOML files embedded in the binary, one file per module
path (`std` for the standard library), under `internal/nilability/models/`;
the example below shows three such files.
Entry fields use the project contracts spelling where one exists, so a model
entry and a contract entry read the same:

```toml
schema = 1
module = "std"
go = ">=1.25"   # Go versions the entries were checked against

# Undocumented; checked against the go1.27 implementation: every return of a
# nil *URL carries a non-nil error.
[[functions]]
symbol = "net/url.Parse"
nil-error = [{ value = 0, error = 1, when-error-nil = "non-nil" }]

# Documented: "Join returns nil if every value in errs is nil."
[[functions]]
symbol = "errors.Join"
nil-results = [{ result = 0, state = "from-params", params = [0] }]

# Documented: "The returned context is always non-nil."
[[functions]]
symbol = "net/http.Request.Context"
nil-results = [{ result = 0, state = "non-nil" }]

# Documented: "Do not pass a nil Context"; WithCancel panics on a nil parent.
[[functions]]
symbol = "context.WithCancel"
requires-non-nil = [0]

[[globals]]
symbol = "os.Stdout"
state = "non-nil"   # read from phase 2, when global reads stop being Unknown
```

```toml
schema = 1
module = "github.com/stretchr/testify"
versions = ">=1.8.0, <2.0.0"

# Documented: "NoError asserts that a function returned no error"; require
# calls t.FailNow on failure.
[[functions]]
symbol = "github.com/stretchr/testify/require.NoError"
returns-only-if = [{ param = 1, state = "nil" }]

# Same assertion through require.Assertions: no t, so the error is param 0.
[[functions]]
symbol = "github.com/stretchr/testify/require.Assertions.NoError"
returns-only-if = [{ param = 0, state = "nil" }]

# Documented: "NotNil asserts that the specified object is not nil"; assert
# returns whether it passed and continues on failure.
[[functions]]
symbol = "github.com/stretchr/testify/assert.NotNil"
true-only-if = [{ param = 1, state = "non-nil" }]
assumes-only-if = [{ param = 1, state = "non-nil" }]
```

```toml
schema = 1
module = "go.uber.org/zap"
versions = ">=1.20.0, <2.0.0"

# Documented: "Fatal logs a message at FatalLevel ... The logger then calls
# os.Exit(1)".
[[functions]]
symbol = "go.uber.org/zap.Logger.Fatal"
noreturn = true
```

- `schema` is the format version. A binary rejects a schema it does not know
  in its own tests, so an unknown schema never reaches a run.
- `module` and a `versions` semver range, required for third-party files, or a
  `go` range for the standard library select when a file applies. A file
  whose range does not include the selected version is skipped and counted
  in a statistic, so its entries fall back to the convention and `Unknown`,
  never to a wrong state, and a new testify or zap release cannot fail a
  run.
- `symbol` uses the project contracts spelling: `package/path.Function` or
  `package/path.Type.Method`, the same for pointer and value receivers, or
  `package/path.Variable` for a global.
- `nil-error` is the existing project contracts relation and gives
  `NilWithError`. `nil-results` states are `non-nil`, `may-nil`, `unknown`
  and `from-params` (with `params`).
- `requires-non-nil` and `receiver-requires-non-nil` add a demand.
- `noreturn` marks a call that never returns.
- `returns-only-if` marks a call that returns normally only when an argument
  is `nil`, `non-nil`, `true` or `false`, such as testify's `require.NoError`,
  `NotNil` and `True`. After the call, the engine refines that argument as if
  it had been checked.
- `true-only-if` marks a bool-returning call whose result is true only when
  the condition holds, such as `assert.NoError`. Used as a condition,
  `if assert.NoError(t, err) { ... }` refines the argument on the true edge.
- `assumes-only-if` marks a call that continues on failure, such as the
  `assert` functions, but after which the engine still refines as if the
  condition held when its result is discarded. This is deliberately unsound:
  a test that fails the assertion and then dereferences has already failed.
  NilAway makes the same choice, applying its split-block table to both
  `assert` and `require` (`hook/split_blocks_on.go:403-438`) and its
  conditional table to bool-returning `assert` calls
  (`hook/replace_conditional.go:106-117`), so this is not a divergence.
- The argument a condition names is often converted to `interface{}` at the
  call, as in `require.NotNil(t, p)`. When the argument is a `MakeInterface`
  or `ChangeInterface`, the refinement also applies to its operand `p`.
  testify's nil checks see through a typed nil, so `NotNil` passing means `p`
  is not nil. This holds only for a parameter of type `any`, which testify
  checks by reflection. A parameter of another interface type, such as the
  `error` of `require.Error`, is compared with nil directly, and a typed nil
  passes that comparison, so the operand of its conversion is not refined.
- Method forms are separate entries with their own indexes: the
  `require.Assertions` and `assert.Assertions` methods take no `t`, so their
  condition argument is one index lower. `suite.Suite` needs no entries of its
  own: it embeds `*assert.Assertions`, so `s.NoError` resolves to the
  `assert.Assertions` method and its entry, and `s.Require().NoError` reaches
  the `require.Assertions` method through `Require()`, which returns the
  suite's unexported `*require.Assertions` field.
- Every entry must cite in a comment the documented contract it encodes, or,
  when the documentation is silent, the implementation version it was checked
  against. A test resolves every standard-library symbol against the selected
  Go version and fails on a symbol that no longer exists or whose index is out
  of range. Third-party symbols are resolved against the loaded packages,
  but unlike project contracts a mismatch never fails the run, because the
  user does not control the models: an entry whose symbol is missing or whose
  indexes do not fit the loaded signature is skipped, counted in a
  statistic, and falls back to the convention and `Unknown`. A symbol whose
  package is not loaded stays deferred.

The phase 1 file holds the 40 to 60 standard-library entries the study listed:
constructors returning `(T, error)`, always non-nil results such as
`errors.New`, `fmt.Errorf` and `regexp.MustCompile`, comma-ok methods such as
`sync.Map.Load`, and the `os.Std*` globals. Phase 2 may grow it to 70
entries, starting with `errors.Is`. Third-party files start with the
testify assertions and logger `Fatal` methods. The digest of all model files
is part of the rule identity, so a binary with different models never reuses
facts.

NilAway encodes the same knowledge as regular-expression tables in Go code
(`hook/assume_return.go:133-209`, `hook/assume_global_var.go:45-51`,
`hook/no_return_call.go:37-57`, `hook/split_blocks_on.go:370-473`), with no
version selection and no way for a project to change an entry without
forking (divergence N8).

**Project contracts.** The existing project contracts file
(`docs/project-contracts.md`) is the override channel. Its `nil-error`
relation is reused as is. The nilability child adds the `nil-results`,
`requires-non-nil`, `receiver-requires-non-nil`, `returns-only-if`,
`true-only-if` and `assumes-only-if` fields
to the same function entries, with the meanings above:

```toml
[[functions]]
symbol = "example.com/project/config.Lookup"
nil-results = [{ result = 0, state = "may-nil" }]
requires-non-nil = [0]
receiver-requires-non-nil = true
```

The project contracts spec gets these fields in the same child that
implements them. The existing `noreturn` field already applies.

**Precedence.** For one object, the engine takes the first that exists:
project contract, library model, inferred summary, the convention for
error- and ok-returning callees, then `Unknown`. A contract replaces the whole
result or parameter entry it names and leaves other indexes to the next
source. Explicit `//nilable`-style annotations in source are not supported;
NilAway reads them (`annotation/map.go:227-331` and `:402-666`). Contracts
declare results and non-nil parameters and receivers. A nilable parameter
has no declaration, since its nilability comes from its callers. A field
that nothing in its package stores into can only be declared, so contracts
gain field declarations in DEVELOP-7093; globals, deep forms and call-site
annotations have no project declaration for now (divergence N25).

## Consumer API

Rules reach the engine through the SSA rule context, beside the existing
`ReturnState`, `ResultState` and `Typedness` helpers:

```go
// Package nilability.
type State uint8 // Bottom, NonNil, Unknown, NilWithError, MayNil

type Origin struct {
    Kind   OriginKind   // LiteralNil, MapRead, MapMiss, FailedAssertion,
                        // ErrorDiscarded, ErrorUnchecked, GuardFailed,
                        // CheckedNil, CalleeResult, Parameter, Field, Global
    Callee *types.Func  // CalleeResult; nil otherwise
    Index  int          // result or parameter index
    Reason Reason       // the callee's reason code, from its fact
    Pos    token.Pos    // only for origins in the current function
}

type Value struct {
    State   State
    Guard   ssa.Value // the guard for NilWithError
    Origins []Origin  // at most four, deterministic order
}

type Function interface {
    // At returns v's state at instruction at, after refinement.
    At(v ssa.Value, at ssa.Instruction) Value
    // Sinks lists the function's nil-panicking sinks whose operand is
    // MayNil or unchecked NilWithError, excluding parameter-only origins.
    Sinks() []Sink
    // Explain returns the steps from origin to sink.
    Explain(s Sink) Explanation
}

type Sink struct {
    Instr   ssa.Instruction
    Operand ssa.Value
    Kind    SinkKind
    Value   Value
    Callee  *types.Func // for a demanded parameter: the callee
    Param   int         // and the parameter index, -1 for the receiver
}

type Explanation struct {
    Steps []Step // origin first, sink last, at most eight
}

type Step struct {
    Text string    // "result 0 of net/url.Parse is nil when its error is non-nil"
    Pos  token.Pos // NoPos for steps in other packages
}

// rules.SSAContext
func (c *SSAContext) Nilability() nilability.Function
func (c *SSAContext) NilabilitySummary(fn *types.Func) (nilability.Summary, bool)
```

`Nilability` returns the analysis of the context's function, computed once
and shared by every rule in the run. `At` is cheap after the first call: the
engine computes base states and dominator-tree facts once per function.
`NilabilitySummary` returns the summary after contract and model precedence,
and reports whether one exists.

The first consumer is a nursery rule, `nil-flow` (name provisional), which
reports each sink from `Sinks` that `nilness` does not already report, with
the explanation as related information. A step in another package names the
function and reason code from the fact but no position, since facts hold
none; steps in the current function carry their position. NilAway's messages
carry positions across packages because its facts embed them
(`inference/primitive.go:36-40`).

Suppression uses glippy's normal directive on the reported line. NilAway's own
`//nolint:nilaway` covers the whole line range of the node the comment
attaches to and is exported to dependents as a fact
(`diagnostic/nolint.go:42-119`); a project that waives NilAway findings,
through that comment or a wrapper of its own, maps each waiver to a glippy
suppression with the same reason on the line glippy reports.

## Divergence Policy

A deliberate difference from NilAway is recorded before the code that makes
it is merged. Each one gets a row in
[nilability-divergences.md](nilability-divergences.md), with:

- an ID (`N1`, `N2`, and so on) that code comments and tests cite;
- NilAway's behavior, with file:line at the pinned version;
- glippy's behavior;
- the direction: fewer false positives, fewer false negatives, or both;
- why the difference is right, as a soundness or precision argument;
- a testdata case under `internal/nilability/testdata` named after the ID that
  pins glippy's behavior;
- the measurement that supports it, once the measurement harness exists.

A difference found later, for example in the labeled comparison, is either
fixed or added as a row in the PR that finds it. Changing or removing a row
needs the same evidence as adding one. When the pinned NilAway version
changes, the rows are rechecked and their file:line references updated in one
PR.

## Budgets

The engine is admitted only within these limits, measured with the plan in
the DEVELOP-6969 study comment and the DEVELOP-6878 measurement command.

**Memory.** Transient state is one `Value` per nil-capable SSA value of the
function being analyzed, plus the dominator-tree facts, and is released when
the function is done. Retained state is the summaries, at most 64 bytes per
summarized function on average, and a snapshot of at most 1 MiB per package,
well under the cache's 16 MiB entry limit. With the rule on, peak RSS may grow
by at most 5% over the same run with it off, and the run must stay inside
DEVELOP-6878's ceilings: about 1 GB on the 3.7 MB reference module and about
2 GB on a module 50 times its size, with sublinear growth.

**Time.** A cold run with the rule on takes at most 10% more wall time than
with it off. Once the bridge exists, a warm run restores every unchanged
dependency's facts with no engine work, and an edit that leaves a package's
summaries and exported types unchanged analyzes that package only, while every
dependent hits at step 2 of the cutoff lookup. The limits under
[Function Summaries](#function-summaries) bound the worst case.

**False positives.** At most 0.02 per thousand non-test lines on the large
private application modules, the rate NilAway's nine remaining waivers
represent over about 573,000 lines, and at most 0.1 per thousand lines on a
hand-classified sample of glippy's corpus. Any excess is explained per
finding before the rule leaves the nursery.

**Recall.** On the labeled history the study describes, every true positive
NilAway reports is either reported or covered by a divergence row or a phase 2
class. On seeded mutations of the phase 1 classes, the engine reports at
least as many as NilAway.

## Open Questions

- The 20,000-instruction function limit, the 64-pass component limit and the
  four-origin cap are design values. The first engine child measures the
  largest functions in the corpus and adjusts them before the rule leaves the
  nursery.
- The cutoff key adds one store lookup per dependency that misses its
  metadata key. Whether DEVELOP-6886 adopts it for every fact rule or only for
  this engine is that ticket's decision; this note only requires it for the
  nilability facts.

## 2026-12-13: Nilable Correlated Joins

DEVELOP-7202 drops the miss origin of a comma-ok read inside `if ok`,
but an ok checked only after a merge that includes the read kept it:
in `v, ok := <-c; x := v; if cond { x = &T{} }; if ok { _ = *x }` the
correlated join applied the passed ok to the read's edge, yet it was
used only when it showed the value not nilable, so the plain join with
the closed-channel origin answered (DEVELOP-7417). A correlated join
that may be nil now answers too, so the merged value keeps only what
was written into the collection; a nil on the other edge still
reports. Where the plain join is nil only with an error, it stays:
the correlated join takes raw operands, so for a failing-guard join,
such as a switch that sets either the error or the value, used under a
dominating flag, it would be may-nil and lose the error, and a caller
that checks the error would be reported. An ok of another read, or one
reassigned before the check or on the read's own edge, does not reach
that edge.

A read-only run of every control-flow and SSA rule over the Golib
modules and nine private application modules found 15607 findings, the
same as main, with no differences.
