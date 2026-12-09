# Nilability Divergences From NilAway

Each row is a deliberate difference between glippy's nilability engine and
NilAway at `go.uber.org/nilaway@v0.0.0-20260918162853-acb8859b9031`, recorded
under the divergence policy in
[the engine design note](nilability-engine-design-2026-12-08.md#divergence-policy).
NilAway paths are relative to that module root. Code comments and tests cite
the IDs. A row changes or goes only with the same evidence that added it.

| ID | NilAway | Glippy | Direction |
| --- | --- | --- | --- |
| N1 | `errors.Join` is assumed to return non-nil, by design (`hook/assume_return.go:167-177`); the hook can only remove nilability, so it hides the nil that `Join` returns when every argument is nil | The standard-library model gives `errors.Join` `from-params` over its arguments (`internal/nilability/models/data/std.toml`), so its result is as nil as its inputs and a nil check refines it. `TestStandardLibraryModels/errors.Join` pins the model and the documented behavior; the engine testdata case `N1` follows with the engine | Fewer false negatives. The large private application modules also rewrote `errors.Join` guards while adopting NilAway; the study attributed that to this hook, but the mechanism was not traced, so no false-positive claim is made |
| N2 | Facts are keyed by full source position (`inference/primitive.go:57-81`) | Facts are keyed by package path and `objectpath` | Same findings; enables early cutoff |
| N3 | A package's fact is a diff over its whole imported closure, and downstream code can determine upstream sites (`inference/inferred_map.go:105-138`, `inference/engine.go:333-391`) | A summary depends only on the package, its imports' types and its imports' summaries; a nil passed to an upstream demanded parameter is reported at the downstream call | Same class reported, at the call site rather than at the upstream dereference |
| N4 | Backpropagation stops after five stable rounds (`config/const.go:26`) and skips functions over 500 CFG blocks (`assertion/function/analyzer.go:64-67`) | Forward monotone analysis to a true fixed point; functions over 20,000 SSA instructions are `Unknown` | Fewer false negatives in loops and large functions |
| N5 | A map read keyed by a variable reports unless guarded (`assertion/function/assertiontree/parse_expr_producer.go:417-475`, `assertion/function/assertiontree/backprop_util.go:818-832`), including a key from ranging the same map | That read is `Unknown` when nothing in the function can write a map: no map update, no call other than `len` and `cap`, no `go` or `defer` statement, no channel operation, and the map is not a merge of several maps. A write can go through another reference to the same map, so the rule stays this narrow until phase 2 tracks aliases | Fewer false positives |
| N6 | Undetermined producers of error-guarded results are assumed non-nil (`inference/engine.go:256-278`) | Such results are `Unknown` and the explanation says so | Same findings; clearer explanation |
| N7 | Slices are nilable by default (`annotation/map.go:335-352`) | Slices are `NonNil`; a nil slice cannot cause a nil-dereference panic | Fewer false positives |
| N8 | Library behavior is hard-coded regular-expression tables (`hook/assume_return.go:133-209` and the other `hook/` tables) | Versioned TOML models, overridable through project contracts | Changeable without a fork; the coverage differences are N1, N12 and N13 |
| N9 | `errors.As(err, &target)` and out-parameter calls such as `json.Unmarshal(data, &v)` refine the target (`hook/replace_conditional.go:94-118`, `hook/error_return.go:72-99`) | Loads from address-taken locals are `Unknown` in phase 1, so these targets are never reported and need no refinement model; `errors.As` itself still demands a non-nil target (N12) | Fewer reports in phase 1, since NilAway can still report a target it did not refine; revisit when phase 2 tracks locals through memory |
| N10 | In a concrete-type switch arm, assertions on the bound variable move to the operand (`assertion/function/assertiontree/backprop.go:559-609`), so the arm reports when the operand may be nil | The bound variable is `Unknown` in concrete arms | Fewer reports; a typed nil stored in an interface goes unreported until phase 2's deep nilability |
| N11 | Field reads on a trackable receiver are tracked within one function (`assertion/function/assertiontree/parse_expr_producer.go:231-235`), so `x.f = nil; x.f.g()` can report | Field reads are `Unknown` until phase 2 | Possible fewer true positives in phase 1; not yet confirmed by tracing to a trigger, so the labeled comparison decides whether phase 1 needs local field tracking |
| N12 | The standard library is outside NilAway's analysis scope (`config/config.go:72-93`) and its hook tables model none of these calls, so a nil passed to them is not reported and their results are trusted | The standard-library model declares documented or implementation-checked panics as `requires-non-nil` (`context.With*`, `errors.As`, `http.Handle`, `http.HandleFunc`, `signal.Notify`, `io.Copy`), and gives `errors.Unwrap` `may-nil` and `reflect.TypeOf`, `text/template.Must` and `html/template.Must` `from-params` results. Each entry cites its contract and has a probe in `TestStandardLibraryModels` | More true positives: a nil reaching one of these parameters panics, and these results can be nil |
| N13 | testify assertions that compare against a literal `nil` (`Equal`, `NotEqual`), `Len` with a positive constant, the ordering assertions on `len(s)`, and `Empty` on pointers refine their operand (`hook/split_blocks_on.go:395-443`) | The testify model covers `Nil`, `NotNil`, `NotEmpty`, `NoError`, `Error`, `EqualError`, `ErrorContains`, `True` and `False`; a model entry names one argument and one state, so the comparison forms are not expressible and refine nothing | More false positives: an operand these assertions check stays possibly nil after them. Revisit if the labeled comparison finds them in real code |
| N14 | The no-return tables match zap's loggers with an optional `stubs/` prefix (`hook/no_return_call.go:38-47`), so the stub that NilAway's own fixtures import counts as zap | Models name the real path `go.uber.org/zap` only, so nil-flow treats a call into the fixture stub at `stubs/go.uber.org/zap` as returning | None on real code, which imports the real module; on the fixtures, nil-flow's findings after the stub's `Fatal` calls are recorded as divergences |
| N15 | `testing.TB` methods that never return are `Fatal`, `Fatalf`, `SkipNow`, `Skip` and `Skipf` (`hook/no_return_call.go:53-57`) | `FailNow` never returns too, as its documentation says, in the models and in the no-return predicate `nilness` uses; a type that embeds `testing.TB` and overrides one of these methods to return is assumed not to, as NilAway assumes for the others | Fewer false positives: nothing is reported in code after `tb.FailNow()`, which cannot run |
| N16 | Dereferences of a value proven nil follow the same no-return tables as other flows, so code after a zap `Fatal` is not reported | `nilness` reports dereferences of a value proven nil, and its no-return predicate comes from source, built-in tables and project contracts but not from the nilability models, so it reports one in code after a zap `Fatal` call | More false positives, in code after a library call only a model marks as never returning; feeding the models into the predicate removes them |

## Engine Test Cases

`TestDivergences` in `internal/nilability/models_test.go` runs one file per
row under `internal/nilability/testdata`, named after the ID. In each file,
functions named `silent...` must produce no sink and functions named
`reported...` at least one. N1, N5, N7, N9, N10 and N11 have a case. N2 and
N3 concern the fact format and where a demand reports. The summary solver
pins N4 in `TestSummaryRecursion` and `TestSummaryLimits`, and N6, the
convention for unsummarized error-returning callees, in
`TestSummaryPrecedence`. N8, N12
and N13 are pinned by the model tests. N14 and N16 are pinned by their
entries in the parity scoreboard's `divergences.txt`, which fails on an entry
that no longer applies, and N15 by
`TestNilnessSkipsCodeAfterInterfaceCallsThatNeverReturn`.
