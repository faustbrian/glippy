# impossible-interface-nil-comparison: typed nil results (SA4023)

## Decision

Extend `impossible-interface-nil-comparison` to cover all of Staticcheck
SA4023 and keep it in the default `correctness` preset. The rule moves from
the types tier to the SSA tier and declares effect and purity facts. It now
reports a nil comparison of an interface that:

- holds a concrete value through any chain of assignments in the function,
  not only a direct conversion such as `any(42) == nil`, including a value
  switch case `case nil:`; or
- is a result of a statically called function whose typedness fact proves it
  never returns a nil interface but may return one holding a nil pointer,
  map, slice, function or channel.

Either comparison always has the same result. The second form is the
classic typed-nil bug: `func find() error { var p *Problem; ...; return p }`
makes every `if err := find(); err != nil` true.

## Sources

- Staticcheck v0.8.2, `staticcheck/sa4023/sa4023.go` and its nilness fact in
  `analysis/facts/nilness/nilness.go`.
- The Go FAQ entry "Why is my nil error value not equal to nil?".

## Typedness fact

The fact is a port of Staticcheck's nilness fact onto x/tools SSA. For every
pointer-like result of a declared function it records the nilness of the
result and, for an interface result, of the concrete value it stores, plus
whether the function is a trivial stub. It is computed in the purity waves,
in import order, by a forward dataflow over the function's blocks:

- conversions, allocations, `make`, address and field operations, stores,
  sends, map updates and calls through a function value prove the operand
  non-nil afterwards;
- a branch on `x == nil` or `x != nil` refines `x` on each edge;
- a load from a package-level variable is "maybe nil because of a global",
  which the rule does not count as a typed nil, as in Staticcheck;
- static calls into the wave are summarized recursively, calls outside it use
  exported facts, and `errors.New` and `fmt.Errorf` are the only
  standard-library entries; anything else may be nil.

A function with a deferred call has a recover block that returns the zero
value, so its results may be nil even when every explicit return is typed.
Staticcheck's IR does not model this, so Glippy can miss a typed nil there;
it never reports one that a recovered panic would make nil.

A conversion of a type parameter constrained only by methods or comparable
may yield a nil interface, so the fact records it as possibly nil. Phis on a
block take their edge values together, and returns are merged in block order
so the fact and its cache digest are deterministic.

Triviality mirrors Staticcheck on its debug IR, where any non-constant
expression makes a function non-trivial: a trivial function only returns
constants or untyped nil.

The effect schema moves to 22 and the cache component to
`native-effects-v22`.

## Fixture

`internal/rulecatalog/impossible_interface_nil_comparison_test.go` runs all
eleven Staticcheck SA4023 test packages unchanged except for marker quoting
and matches their 24 reported lines exactly, with no extra reports. Glippy's
own additions cover a cross-package producer and a wrapper around it, nil on
the left of the comparison, a phi through a loop, a value switch case, a type
parameter with a numeric constraint, and near misses for an error built by a
constructor, unrestricted and method-constrained type parameters, generic
producers instantiated with an interface type through comparable and method
constraints, a loop that swaps a typed nil with a nil interface, values merged
from two conversions, a type switch case, comparisons of two interfaces,
dynamic and function-literal calls, and a function result compared in a test
file. `internal/analysis/typedness_internal_test.go` pins the fact for each
SSA instruction the dataflow handles.

## False-Positive Boundary

Every report is a comparison whose result is fixed: an interface holding a
concrete type is never nil, and the fact only claims "never a nil interface"
when every reachable return, including a recovered panic, yields a typed
value. Unknown callees, dynamic calls, function literals and build-variant
files may return nil.

## Hit Run

A read-only run over the 10 application modules of the external application
codebase and the 248 local golib module directories, one module at a time,
reports nothing. 257 modules loaded; go-identity's `apikey/postgres` did not
load from its local checkout because of a missing `go.sum` entry.

The run found two defects in the first version of this change, both fixed
with fixtures before it was recorded:

- The dataflow accumulated each block's entry with its previous value and
  never settled on a loop in one golib module, because the interface merge
  is not monotone. Entries are now recomputed from the predecessors' current
  exits, as Staticcheck does, with a visit budget after which a function's
  results may be nil.
- A type parameter constrained only by methods was treated as concrete, so
  `any(resource) != nil` on such a parameter was reported. SSA converts it
  with MakeInterface even though it may be instantiated with an interface
  type, so the rule again requires a type set that lists only concrete types.

A probe module with a helper returning a typed nil error is reported through
the CLI, so the empty result is real.

## Preset

`correctness`, unchanged: every report is a comparison with a constant
result, and the typed-nil form is a real defect in the producer.

## Cost

The rule now needs SSA and the purity waves, which build one more SSA program
per bounded package wave for the linted packages and their selected-module
dependencies, and run the typedness dataflow over it. Only the SSA tier and
the dependency fact loading compute typedness; the control-flow tier's purity
waves do not. Block states are dense slices indexed by a per-function
numbering of the pointer-like values, as in Staticcheck.

Measured on an Apple Silicon laptop shared with other work, `GOMAXPROCS=4`,
without `--stats`, whose per-call allocation accounting dominates the run
time. The first run of a freshly built binary is several seconds slower for
both builds, so each figure is three runs after one warm-up run, comparing
main at `18f73c82` with this change:

| Corpus | Command | Main | This change |
| --- | --- | --- | --- |
| go-queue | default profile | 0.81, 0.81, 0.80 s; 385-407 MB | 0.95, 1.03, 0.95 s; 377-496 MB |
| go-identity root module | default profile | 0.76, 0.75, 0.76 s; 371-380 MB | 0.85, 0.87, 0.91 s; 383-391 MB |
| go-http-client | default profile | 0.99, 0.95, 0.93 s; 403-465 MB | 0.99, 1.06, 0.99 s; 447-497 MB |
| sqlc at `8a7cddfb` | `lint -Wsuspicious` | 1.64, 1.61, 1.64 s; 561-606 MB | 2.11, 2.19 s; 598-606 MB |

A default run costs about 0.1 s more on these modules, and the
release-budget typed corpus about 0.5 s more, far inside its 240-second and
3 GiB budgets. Its output is byte-identical with both builds, 2952 lines, so
the pinned darwin/arm64 output digest is unaffected. The first measurement of
this change found 11 s on the typed corpus; map-based block states and
typedness computed again in the control-flow tier caused that, and both are
fixed.

## Compatibility

The rule ID, message key and preset are unchanged. Messages now read "this
comparison is never true" or "always true" with the reason, and the rule
reports more cases, so projects that run the default preset can see new
findings after upgrading.
