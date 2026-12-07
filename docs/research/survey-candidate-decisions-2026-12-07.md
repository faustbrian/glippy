# Survey Candidate Decisions, 2026-12-07

## Goal

The [strict rules survey](strict-rules-survey-2026-12-03.md), the
[expert guidance survey](go-expert-guidance-2026-12-04.md) and the
[pedantic catalog audit](pedantic-catalog-audit-2026-08-13.md) left
eighteen candidates either deferred with no decision or rejected for
reasons the rule policy does not accept. DEVELOP-6715 asks for a decision
on each: a sound shape and the preset it belongs in, or a reason the policy
accepts for leaving it out.

The policy: correctness and suspicious rules report only real defects or
soundly preventive cases; a rule that is correct but noisy, or whose
pattern has legitimate uses, goes to the opt-in restriction preset. A
candidate is rejected only when no sound shape exists, it cannot apply to
the supported Go versions, or every shape reports code that is not wrong.
Zero hits, noise and implementation cost are not reasons.

Row numbers are the audit's (B6 to B45). Each admitted shape is
implemented in its own rule with an admission record, fixtures with near
misses and a read-only hit run; the record, not this note, holds the
measured frequency.

## Facilities

Glippy already provides everything the admitted shapes need:

- syntax and types for every package;
- control-flow graphs and SSA for a function (40 control-flow and 17 SSA
  rules ship today);
- effect facts across a module's functions;
- a module-wide view of every package and test in the load, which
  `unused-interface-or-generic` uses to count uses of internal
  declarations.

The surveys marked several rows "needs SSA" or "needs whole-program
facts". Those facilities exist, so no row is blocked on missing
infrastructure.

## Decisions

### Admitted

| Row | Candidate | Shape | Preset | Facility |
| --- | --- | --- | --- | --- |
| B6 | Pointer into a slice kept across `append` | `p := &s[i]` (or of a field of `s[i]`), then `s = append(s, ...)` on the same variable, then a use of `p` reached from the append: if the append reallocated, `p` reads and writes the old array | suspicious | types, control flow |
| B7 | Non-thread-safe value shared across goroutines | A local `strings.Builder`, `bytes.Buffer`, `*rand.Rand` or map used inside a `go` function literal that runs more than once (a loop body or two `go` statements), with no lock call in the literal | restriction | types |
| B9 | Division or modulo by a length | `x / len(s)` or `x % len(s)` on a slice, map or string, with no dominating check that the length is not zero | restriction | types, control flow |
| B10 | Inclusive length bound | A loop `for i := lo; i <= len(s); i++` whose body indexes `s[i]` unconditionally before any exit, which panics on the last iteration | suspicious | syntax, types |
| B11 | Unsynchronized write to a captured variable | A variable written inside a `go` function literal and read by the spawning function after the `go` statement and before any statement that could synchronize: a channel operation, `select`, or any call that is not a pure builtin or conversion | suspicious | types |
| B16 | Assertion libraries, `reflect.DeepEqual` | Two rules: an import of an assertion library (testify `assert` and `require`, gomega, gocheck, is) in a test file; a `reflect.DeepEqual` call in a test file. The style guides disagree, which is the restriction case | restriction | types |
| B18 | Signal channels and closed channels in `select` | Two rules: a `for` loop around a `select` whose receive case reads `v, ok := <-ch` and, when `!ok`, neither sets `ch` to nil nor leaves the loop, so it spins on the closed channel (suspicious); a channel whose element type is `bool` or `int` used only to signal, with constant sends and receives that discard the value, which should be `chan struct{}` (restriction) | suspicious, restriction | types, control flow |
| B21 | `pointer-to-reference-type` for fields and results | A struct field or function result whose type is a pointer to an interface, map, channel or function | restriction | types |
| B23 | Type parameter with a single instantiation | An exported generic function or type in an internal package that the whole load instantiates with exactly one type-argument list | restriction | module-wide view |
| B25 | Partially tagged JSON structs | A struct type in which some exported fields carry a `json` tag and others do not; the same for `xml`, `yaml` and `toml` | restriction | syntax |
| B26 | Panic crossing a package boundary | An exported function or method of a non-main package that can reach a `panic` call, directly or through same-package functions, without a deferred `recover`; `Must` functions are exempt by convention | restriction | types, intra-package call graph |
| B41 | Necessity ladder | Two rules: an interface in an internal package with exactly one implementing type in the load; a function whose result is an interface type and whose every non-nil return is the same concrete type | restriction | module-wide view, types |
| B43 | Overly broad interfaces | A parameter of a named interface type with at least two methods that the body uses only through method calls, calling fewer of its methods than the interface declares | restriction | types |
| B44 | Unnamed results in complex signatures | A function with two or more unnamed results of the same type, which the signature cannot tell apart | restriction | syntax, types |

Notes on the presets:

- B6, B10, B11 and the closed-channel half of B18 are suspicious because
  each reported shape is wrong on some execution: a reallocation the code
  cannot rule out, a final iteration that indexes past the end, a read that
  races with the goroutine's write, a receive on a closed channel that is
  always ready. The hit run in each admission record decides whether a rule
  needs a narrower default form.
- B9 is restriction rather than suspicious, unlike its panic class sibling
  `unchecked-split-index`: the survey's sampled hits were fixed-size rings
  whose length is never zero, which the rule cannot always prove.
- B7, B16, the signal half of B18, B21, B23, B25, B26, B41, B43 and B44
  report patterns with legitimate uses or conflicting guidance, so they are
  restriction rules.

### Not Admitted

| Row | Candidate | Decision | Reason |
| --- | --- | --- | --- |
| B8 | Interprocedural nil dereference | Covered | `nilness` already carries nil and error return relationships across a module's functions and reports the dereferences they prove. The rest of NilAway's class, inferred nilability of parameters and fields, reports dereferences that the program's invariants make safe; NilAway runs advisory for that reason. Glippy keeps the proven subset |
| B32 | `strconv` over `fmt` on hot paths | Covered | `sprintf-for-conversion` (performance preset) reports every `fmt.Sprintf` and `fmt.Sprint` of one integer, boolean or byte value that a `strconv` or `hex` function converts directly. "Hot path" needs no separate rule: the performance preset is the opt-in |
| B41 | Config field that never changes (third rung) | Rejected | Configuration fields are written by decoders through reflection, from files and the environment, so a static check sees no write and would report fields that do change: it reports correct code |
| B42 | Unnecessary allocations | Covered; general form rejected | The allocations a static rule can prove have their own rules: `preallocatable-slice`, `string-concat-in-loop`, `regexp-compile-in-loop`, `bufio-reader-in-loop`, `buffer-string-conversion`, `map-key-conversion-not-inlined` and the `fmt` simplifications. A general allocation heuristic reports code that does not allocate, because the compiler's escape analysis and inlining decide that, as the survey found for B33 |
| B45 | Inefficient string construction | Covered | `string-concat-in-loop`, `sprintf-concatenation`, `sprint-of-literal`, `unnecessary-sprintf`, `inefficient-io-string-write` and `buffer-string-conversion` cover the measured cases. Builder sizing and `strings.Concat`-style choices depend on lengths known only at run time, so a rule would report code that is already efficient |

## Follow-up

The admitted rules are implemented under DEVELOP-6715, grouped with the
DEVELOP-6714 restriction rules where they share a theme. Each rule's
admission record links back to this note.
