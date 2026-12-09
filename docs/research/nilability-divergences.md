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
| N5 | A map read keyed by a variable reports unless guarded (`assertion/function/assertiontree/parse_expr_producer.go:417-475`, `assertion/function/assertiontree/backprop_util.go:818-832`), including a key from ranging the same map | That read is `Unknown` when the loop does not write the map before the read | Fewer false positives |
| N6 | Undetermined producers of error-guarded results are assumed non-nil (`inference/engine.go:256-278`) | Such results are `Unknown` and the explanation says so | Same findings; clearer explanation |
| N7 | Slices are nilable by default (`annotation/map.go:335-352`) | Slices are `NonNil`; a nil slice cannot cause a nil-dereference panic | Fewer false positives |
| N8 | Library behavior is hard-coded regular-expression tables (`hook/assume_return.go:133-209` and the other `hook/` tables) | Versioned TOML models, overridable through project contracts | Same coverage, changeable without a fork |
| N9 | `errors.As(err, &target)` and out-parameter calls such as `json.Unmarshal(data, &v)` refine the target (`hook/replace_conditional.go:94-118`, `hook/error_return.go:72-99`) | Loads from address-taken locals are `Unknown` in phase 1, so these targets are never reported and need no model | Fewer reports in phase 1, since NilAway can still report a target it did not refine; revisit when phase 2 tracks locals through memory |
| N10 | In a concrete-type switch arm, assertions on the bound variable move to the operand (`assertion/function/assertiontree/backprop.go:559-609`), so the arm reports when the operand may be nil | The bound variable is `Unknown` in concrete arms | Fewer reports; a typed nil stored in an interface goes unreported until phase 2's deep nilability |
| N11 | Field reads on a trackable receiver are tracked within one function (`assertion/function/assertiontree/parse_expr_producer.go:231-235`), so `x.f = nil; x.f.g()` can report | Field reads are `Unknown` until phase 2 | Possible fewer true positives in phase 1; not yet confirmed by tracing to a trigger, so the labeled comparison decides whether phase 1 needs local field tracking |
