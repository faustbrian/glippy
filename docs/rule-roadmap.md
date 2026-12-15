# Rule Roadmap

Glippy expands lint coverage only after the shared syntax, types, CFG, SSA, fact,
cache, and fix foundations have passed their evidence gates. The
[Phase 4 exit audit](../internal-docs/research/phase4-exit-gate-2026-08-13.md) closes that
foundation boundary. This roadmap therefore starts rule-growth planning; it
does not reserve rule IDs, promise a rule count, or weaken the admission gate.

The v1 catalog remains deliberately curated. `correctness` is the default
preset group. `suspicious`, `performance`, `complexity`, `style`, `pedantic`,
and `nursery` are composable opt-in choices. Nursery holds rules that still
need broad corpus validation and is excluded from every curated profile. v1
freezes the nursery IDs and rule contracts it ships; later validation status
does not weaken ordinary compatibility guarantees.
Restriction rules are enabled individually, and migration rules require an
explicit target. The exact-ID `policy` group holds the 27 organization policy
rules ported from go-analysis under
[ADR 0023](../internal-docs/decisions/0023-organization-policy-rules.md), which change only
through that decision's provenance and equivalence requirements, and the native
organization rules its Consequences section admits, each with its own
admission record rather than a place in this queue.

## Priorities

Work proceeds in this order:

1. **Improve precision of admitted rules.** Resolve evidence-backed false
   positives, false negatives, and documented representation gaps before
   adding nearby rules that would repeat them.
2. **Add proven correctness defects.** Prefer code that panics, loses data,
   makes control flow ineffective, violates a standard-library contract, or
   produces a result the author cannot use as intended.
3. **Grow the suspicious preset cautiously.** Admit likely defects only after
   reviewed positive examples and broad negative dogfood establish a useful
   boundary.
4. **Add opt-in policy groups.** Performance, complexity, style, pedantic,
   restriction, and migration rules require an explicit consumer and
   group-specific cost and noise evidence. Restriction remains rule-by-rule;
   migration requires a target. None justifies increasing default analysis
   cost.
5. **Validate nursery candidates.** A nursery rule must start from a concrete
   defect hypothesis and focused positive and negative fixtures, then earn
   promotion through pinned-corpus adjudication, bounded cost, and a documented
   false-positive boundary. Nursery is not a bypass around the rule admission
   gate.

Formatter-owned layout never enters this queue. A semantic transformation is
considered through the fix coordinator, not hidden inside formatting.

The project-contract track now admits `must-use-result` as a default
correctness rule. Exact configured function or method results report when a
call statement, `go` or `defer` statement, or blank destination discards them.
Ordinary assignments, returns, and arguments count as consumption. When the
contract rule is selected, its exact call diagnostic owns and supersedes the
broader `discarded-error` diagnostic before suppression or baselining. Dynamic
calls and unconfigured APIs stay outside this exact policy boundary.

The project-contract track also makes `returns-alias` observable in the shared
lifecycle obligation engine. When an exact contracted result is assigned back
to the same tracked transaction, closer, or cancellation function, ownership
returns to the caller and the existing completion obligation remains live. A
guaranteed close, transaction completion, or cancellation invocation still
discharges it. New alias bindings and post-close state remain conservative
rather than inferring an unbounded alias graph.

The response and stream lifecycle track has admitted its first two CFG rules:
`unchecked-rows-error` and `unchecked-scanner-error` prove that direct
`database/sql.Rows.Next` and `bufio.Scanner.Scan` loops check the matching
terminal error on every normally returning path. Alias and interface expansion
remains evidence-gated rather than silently increasing either rule to SSA.

The output-integrity track now admits `unchecked-writer-error`,
`unchecked-csv-writer-error`, and `writer-not-finalized` as default correctness
rules. The first reports
discarded Flush and Close errors from exact standard-library buffered,
archive, compression, encoding, multipart, and tabular writers whose
finalizers emit pending bytes or required framing. Ordinary, deferred,
asynchronous, and explicit blank-identifier discards share one diagnostic
identity; the broader `discarded-error` and `blank-error-discard` rules
delegate these calls to prevent duplicate output. The CSV rule separately
proves that every normally returning path after a direct
`encoding/csv.Writer.Flush` observes the matching `Writer.Error`. Interface-
returning streaming encoders from `encoding/ascii85`, `encoding/base32`, and
`encoding/base64` are also covered when an exact constructor result remains in
a stable direct binding through `Close`. Since 2026-12-13 an interface-
dispatched finalizer also reports when every declaration and assignment of its
local receiver is such a constructor, a concrete checked writer without an
in-memory exclusion, or a same-package helper whose every return yields one.
Zero-value, nil, tuple, range, address-escaped, parameter, field,
package-variable, and method bindings remain unproven boundaries.

`writer-not-finalized` covers the distinct missing-finalizer state for direct
tar, gzip, multipart, ascii85, base32, and base64 writer acquisitions. Exact
output-producing method calls start the obligation; direct or deferred `Close`
completes it. Only normal returns with no error result or an explicit nil
built-in error result count as success. Transfers, aliases, asynchronous calls,
and unknown error results remain conservative. A same-package function with
one result whose every return directly yields one constructor kind over the
same sink counts as a direct acquisition; methods, nested helpers, shared or
nil returns, mixed kinds, and mixed sinks remain outside. The generic
`resource-not-closed` rule delegates these acquisitions so configuration-
only writers and failed output paths do not receive a competing
close-on-every-return diagnostic.

The restriction catalog provides exact-ID policies for explicit blank error
discards, direct panic, process termination, root background contexts, and
placeholder contexts. It also provides configurable exported API documentation
coverage for declarations and named members. It is not a selectable preset:
deliberate best-effort, invariant, executable-boundary, detached-work,
compatibility, and documentation-policy cases require reasoned suppressions,
and test files remain separately configurable for every rule.

The error-flow track now admits `overwritten-error` as an SSA-backed suspicious
rule. It is deliberately narrower than Staticcheck SA4006: only error-typed
values followed by another definition of the same object report, while any
observable use or explicit blank assignment prevents a finding.

The error-flow track now also admits `ineffective-assignment` as an opt-in
nursery rule from the v0.6 corpus queue. It reports direct identifier
assignments, compound assignments, tuple components, receives, and increments
whose resulting SSA value is never observed, while preserving RHS effects and
offering no guessed fix. Exact error overwrites remain owned by the more
specific `overwritten-error` diagnostic when both rules are enabled.

The error-flow track now also admits `failed-type-assertion-value` as a default
correctness rule. It matches only the exact
`if value, ok := value.(T); ok` shadowing form and reports a failure-branch read
only when SSA proves that the value is still the assertion result's zero value.
Renamed results, assignments, type switches, compound or negated conditions,
reassignment, address-taking, closure capture, and ambiguous joins remain
conservative. The rule complements the standard vet catalog and follows
Staticcheck SA9008's proven defect boundary without adopting its frontend.

The resource-lifetime track now admits `finalizer-captures-object` as a default
correctness SSA rule. An exact `runtime.SetFinalizer` call reports only when the
registered closure binds the same escaping variable cell used to load the
finalized object. That capture keeps the object reachable, so the finalizer can
never run and the object cannot be collected. Finalizers that use their
argument, named finalizers, unrelated captures, user-defined functions, object
aliases, unresolved function calls, and ambiguous value flow remain
conservative. The rule follows
Staticcheck SA5005's proven allocation-identity boundary without importing its
frontend and offers no guessed rewrite.

The standard-library misuse track now admits `uncatchable-signal` as a default
correctness types rule. Exact calls to `os/signal.Ignore`, `Notify`,
`NotifyContext`, and `Reset` report direct `os.Kill`, `syscall.SIGKILL`, and
`syscall.SIGSTOP` arguments because Go cannot catch or alter those signals.
Typed object identity excludes user-defined lookalikes; local aliases, numeric
signal values, and unresolved function values remain conservative. Removing a
sole signal can change a call to its all-signals form, so the rule offers no
automatic fix.

The standard-library misuse track also admits `overlapping-encoder-slices` as
a default correctness SSA rule. Exact calls to the expanding encoders in
`encoding/ascii85`, `encoding/hex`, `encoding/base32`, and `encoding/base64`
report when destination and source are the same typed variable, the same
normalized SSA value, or slices of the same normalized base with equal lower
bounds. Same-file package variables initialized directly by `make` or a
composite literal, method expressions, and statically resolved function and
bound-method aliases retain exact destination ranges. Package initializer
aliases, unknown values, and cross-file declarations remain conservative unless
SSA independently proves overlap. This follows Staticcheck SA1031's proven
data-corruption boundary. Distinct buffers, differing or unproven lower bounds,
dynamic calls, lookalikes, decoders, and append encoders remain conservative.
The rule offers no guessed allocation or relocation fix.

The deferred-execution track now admits `deferred-function-not-called` as an
opt-in suspicious rule. A `defer setup()` call reports only when type
information proves that the deferred call itself returns a function, which is
usually an uninvoked cleanup or completion closure. Named function results,
methods, function variables, and returned functions requiring arguments share
the same type boundary. Ordinary results and an invoked `defer setup()()` stay
silent. Intentional deferred side effects can validly discard a function
result, so the rule remains outside `correctness` and provides no guessed fix.
An exact project `must-use-result` contract owns the same call location when
both rules are enabled.

The concurrency track now admits `busy-select-loop` as an opt-in suspicious
syntax rule. It reports the exact `for { select { ... } }` shape when the select
has an empty default and is the loop's only statement. That default prevents
blocking when no communication is ready and can consume a CPU core without
doing work. Conditions, init or post statements, surrounding work, nonempty
defaults, and blocking selects remain outside the rule. Intentional busy-poll
stress loops require contextual judgment, so the rule stays outside the
default correctness preset and offers no behavior-changing fix.

The file-safety track now admits `non-octal-file-mode` as an opt-in suspicious
types rule. It reports a direct three-digit decimal integer made only of octal
digits when `go/types` resolves that argument to the exact standard FileMode
identity. Such a literal usually omitted its octal prefix and therefore grants
different permissions than its digits imply. Canonical octal forms, constants,
variables, calculations, and distinct defined modes remain outside the rule.
The explicit `use-octal-file-mode` suggestion changes runtime permissions and
is never selected by ordinary safe fixing.

The same track now admits `typed-nil-error-return` as an opt-in suspicious
rule. It reports only concrete error values proven nil at an explicit return;
untyped nil, interface operands, unknown values, bare returns, and tuple calls
remain excluded. This complements Staticcheck SA4023 by locating the definite
return-site defect without waiting for a caller to compare the result to nil.
It remains opt-in because returning a non-nil interface that contains a typed
nil may be an intentional compatibility contract even though the
representation is definite. The default preset's newly admitted SSA-debug cost
does not turn that product-intent question into a correctness finding.

The error-flow track also admits `shadowed-error` as an opt-in suspicious
types rule. A broad adaptation of x/tools `shadow` was rejected after it
reported ordinary local error handling during dogfood. The admitted contract
is limited to two stale flows: breaking from a loop on an inner error before
observing the unchanged outer error, and deferred assignment to an inner error
that hides a named result. General lexical shadowing of a function's own
variables, other than errors, is the opt-in restriction rule
`shadowed-variable`, see [record](../internal-docs/research/shadowed-variable-rule-admission-2026-12-07.md).

The `nil-error-wrap` SSA rule now also consumes the shared return-state facts
used by `nilness`. For one direct tuple call, a sibling result's exact nil or
non-nil branch can prove the error nil only when that state contradicts every
non-nil-error return summarized for the selected local helper. Exact edge
dominance keeps loop back-edges conservative. Dynamic calls, phis, delegated
results, conflicting summaries, and unavailable dependency facts do not
report.

A nil comparison that a standard library nil-error model helps decide,
such as `u == nil` after `url.Parse` returned a nil error, is correct but
defensive, so `nilness` leaves it to the opt-in restriction rule
`defensive-nil-check`. A corpus run found 17 such checks, 16 of `url.Parse`
results and one of an `http.Client.Do` response, and none was a defect.

The lifecycle track now admits `sql-transaction-not-completed` as a default
correctness CFG rule for direct `database/sql` transactions. After a
conventional successful acquisition guard, every normally returning path must
call the exact transaction Commit or Rollback method or conservatively transfer
ownership. Reassignment loses the original obligation; wrapper constructors and
arbitrary finalizers remain outside the initial contract.

The transaction state track also admits
`sql-transaction-used-after-completion` as a default correctness CFG rule.
After the same proven acquisition boundary, exact Commit, Rollback, and
guaranteed helper effects establish completed state. A direct transaction
operation or repeated completion reports only when every reaching path is
already completed. Conditional completion, aliases, transfers, asynchronous
use, deferred calls, and multiple transaction calls in one CFG node remain
conservative instead of assuming order or ownership.

The first shared obligation/effect layer now summarizes bounded intraprocedural
CFG paths as open, completed, transferred, or lost. Both SQL transactions and
local `Close() error` resources use it; `resource-not-closed` therefore reports
partial cleanup and reassignment instead of accepting one close anywhere in a
function. Shared CFG and SSA construction now propagates no-return behavior
through statically called functions and methods in the loaded package and exact
terminal APIs from `os`, `runtime`, `syscall`, `log`, and `testing`. Same-module
facts and configured project contracts now provide exact completion, transfer,
and no-return behavior. Direct static receiver summaries now discharge generic
resource obligations and establish closed state for later use-after-close
analysis, including method expressions without treating the receiver as an
ordinary parameter. Dynamic dispatch, conditional effects, and promoted
methods remain conservative; speculative third-party inference remains
excluded.

The response lifecycle track now also admits
`http-response-body-not-closed`. It follows exact `net/http` package and Client
acquisitions after a conventional error guard, requires close or transfer on
every normal return, and does not mistake body reads for ownership transfer.
Since 2026-12-13, effect facts follow helpers that close or borrow a
response or its body; transports, dynamic calls and body replacement
remain boundaries.

The HTTP response state track now admits
`http-response-body-used-after-close` as an opt-in suspicious rule. The same
acquisition boundary seeds an open body state; direct close and guaranteed
helper effects establish closed state, and direct reads, selected exact `io`
consumers, and repeated closes report only from an all-path closed state.
Conditional close, aliases, transfer, reassignment, deferred or asynchronous
execution, and unknown helpers fail closed. The rule is intentionally absent
from `recommended` until external positive evidence and broader negative
dogfood justify changing that curated profile.

The channel state track now admits `channel-used-after-close` as a default
correctness rule. Direct local channels initialized by the exact built-in
`make` function move through untracked, open, closed, and conservative unknown
states. Sends and repeated exact closes report only from an all-path closed
state; a later exact close reestablishes closed state on its normal
continuation. Conditional closure, nonlocal channels, aliases, helper calls,
closure capture, asynchronous execution, and ambiguous multi-operation nodes
fail closed. Receives remain legal, deferred close is not applied at
registration, and reacquisition establishes a new open channel.

The WaitGroup state track now admits `waitgroup-negative-counter` as a default
correctness rule alongside the existing `waitgroup-misuse` analyzer. Direct
local `sync.WaitGroup` values and pointers initialized from the exact zero
value carry bounded counter states through CFG joins. Constant `Add` and direct
`Done` calls report only when every reaching counter state underflows. A
`Wait` continuation establishes zero only when the represented path can return;
an exact positive local counter with no escape stops propagation instead of
creating diagnostics in unreachable code. Aliases, helpers, closure capture,
asynchronous counter changes, dynamic deltas, and large counts fail closed.
Deferred counter operations are not modeled at function exit.

The first shared state-transition track now admits `unlock-without-lock` as a
default correctness rule and `lock-not-released` as an opt-in suspicious rule.
One finite monotone worklist reaches a stable CFG entry state before any
diagnostic is observed, and the three lock consumers reuse that result for each
function. Exact `sync.Mutex` and `sync.RWMutex` identities distinguish write
locks and bounded local read depth, ordinary deferred releases apply at normal
returns, and branch joins, loops, no-return calls, escapes, generated files,
type errors, suppressions, and configured blocking calls retain one contract.
The existing `lock-held-across-blocking-call` rule now consumes this CFG state
instead of one lexical statement list. `sync.Cond.Wait` is deliberately
excluded because its contract requires and temporarily releases its Locker.
Unknown helper-managed transitions, indexed receivers, and intentional
cross-function lock handoff remain conservative boundaries.

The state-transition track now also admits `resource-used-after-close` as an
opt-in nursery rule. It follows locally acquired `Close() error` results,
reports curated direct operations only when every reaching CFG state is proven
closed, and consumes exact selected local-source module or configured close
effects on parameters and direct receivers. Proven
ownership transfer and every helper without an exact close effect stop state
tracking: an ownership borrow does not prove that a helper left the resource's
internal state unchanged. Deferred or asynchronous closes do not establish an
immediate closed state, and a direct reacquisition establishes a new open
state. Aliases, nested tracked calls, arbitrary methods, and uncertain joins
remain conservative. No fix guesses whether the operation, close, or
acquisition should move.

`value-used-after-consume` generalizes that state machine as an opt-in
restriction rule. Any local variable or parameter whose type has a consuming
method is tracked: the `io.Closer` `Close` method, a method named in the
`consuming-methods` option, or a same-package method that sets a closed-state
bool field of its receiver to true. Proven receiver and parameter close
effects consume the value as well. Every later reference on a path where all
reaching states are consumed is reported, not only curated I/O operations;
nil comparisons, repeated consuming calls and reassignment are not uses.
`resource-used-after-close` runs the same propagation with its original
candidates and operations, so its findings are unchanged.

`typestate` applies that propagation to the typestate pattern, as an
opt-in restriction rule. A generic struct whose type parameter no field
uses carries the state, and a function or method that takes `T[A]` and
returns `T[B]` is an inferred transition; a `//glippy:transition` doc line
marks transitions between separate per-state types. A value passed to a
transition is consumed, except on the branch where the transition's own
error is not nil. The rule also reports a discarded transition result,
through `must-use-result`'s collector, a composite literal of a state type
outside the type package's transitions and the constructors of states no
transition produces, and a state value taken or stored by pointer.

The pedantic track now also admits `empty-branch`, `manual-min-max`, and
`redundant-type-declaration`. These rules retain narrow syntax or exact-type
contracts, remain opt-in, and avoid claiming that a readability preference is
a correctness defect. Only redundant type spelling has a safe fix, and comment
ownership can withhold that edit.

The standard-library correctness track now admits `invalid-random-bound` for
exact `math/rand` and `math/rand/v2` bounded calls. Constant nonpositive bounds
panic, while a bound of one always returns zero. Unknown values, function
values, interface dispatch, and local lookalikes remain excluded, and no fix
guesses the intended result domain.

The same track now admits `zero-replace-count` for exact `strings.Replace` and
`bytes.Replace` calls. Compile-time zero counts replace no occurrences, while
nonzero and dynamic counts, function values, and local lookalikes remain
excluded. No fix guesses whether the caller intended one, some, or all
replacements.

The same track now also admits `exact-suffix-as-cutset` as an opt-in nursery
rule from the v0.6 comparator queue. A direct `strings.HasSuffix` guard proves
exact suffix intent before a matching first-body `strings.TrimRight` call used
as the sole assignment right-hand side, return result, or expression statement.
The rule offers an explicit unsafe fix that replaces only the function
identifier with `TrimSuffix`; the rewrite intentionally corrects observable
trimming behavior and therefore cannot run under ordinary safe `--fix`.
Earlier expression evaluation, different values, suffixes, helpers, combined
conditions, and broader dominance remain conservative until corpus evidence
justifies expansion.

The regexp correctness track now admits `invalid-regexp` and
`zero-regexp-match-limit`. Exact constant patterns are checked with the
appropriate Perl or POSIX parser under a 64 KiB work bound, while exact FindAll
methods report a compile-time zero result limit. Dynamic arguments, indirect
calls, local lookalikes, generated files, and ill-typed packages remain
excluded, and neither rule guesses a replacement.

The standard-library argument track now also admits
`invalid-strconv-argument` and `invalid-binary-write`. Exact `strconv` calls
validate constant bases, bit sizes, and format bytes, while exact
`encoding/binary.Write` calls reject statically unsupported variable-size data
shapes. Dynamic values, indirect calls, top-level interfaces, generated files,
and ill-typed packages remain conservative, and neither rule guesses an
intended representation.

The same track now admits `non-slice-sort` for exact `sort.Slice`,
`sort.SliceStable`, and `sort.SliceIsSorted` calls. Statically non-slice values
panic despite the APIs' `any` parameter, while slices and runtime-unknown
interface or type-parameter values remain conservative. No fix guesses whether
the caller intended a dereference, copy, or different data shape.

The IP comparison track now admits `net-ip-bytes-equal` for exact
`bytes.Equal` calls over two exact `net.IP` values. Raw byte equality can treat
equivalent 4-byte and 16-byte IPv4 representations as different addresses,
while `net.IP.Equal` accounts for both representations. Ordinary byte slices,
distinct named wrappers, indirect calls, and local lookalikes remain excluded,
and the behavior-changing replacement is suggestion-only. The transaction
preserves operand source and removes a qualified `bytes` import only when the
accepted edit makes its final use unused.

## Investigation Queue

The queue contains defect classes to investigate, not accepted rule IDs.
Every investigation may conclude that the compiler, `go vet`, Staticcheck, or
another existing default tool already owns the problem well enough.

| Order | Defect class | Cheapest plausible tier | Admission question |
| ---: | --- | --- | --- |
| 1 | Cross-package obligation and no-return facts | CFG plus facts | Which stable imported function effects materially improve the admitted transaction, closer, cancellation, and stream rules without loading dependency syntax speculatively? |
| 2 | Standard-library argument roles and state contracts | types | Can typed object identity prove a misuse without guessing caller intent, as it does for the admitted `errors-is-arguments` and `context-key` rules? |
| 3 | Ineffective or misleading control transfer beyond the current terminal-break cases | syntax, then CFG only if needed | Is the transfer observably ineffective, and can Glippy distinguish the intended enclosing construct without path-sensitive speculation? |
| 4 | Resource cleanup inside repeated execution | CFG | Can reachability prove that cleanup is deferred indefinitely or skipped, while excluding deliberate process and goroutine termination? |
| 5 | Impossible nil and state transitions across calls | SSA plus admitted facts | Do interprocedural facts materially improve precision over the current intraprocedural `nilness` boundary? |
| 6 | Response, stream, and closer lifecycle misuse | types plus CFG or SSA | Can ownership and escape boundaries identify a real leak or use-after-close defect without treating every transfer as local ownership? |
| 7 | Repeated, subsumed, or contradictory conditions | syntax or types | Can the comparison remain side-effect-safe and avoid pretending syntactic similarity proves semantic equivalence? |
| 8 | Structurally credible allocation or concurrency costs | types, CFG, or SSA | Is there a reproducible cost mechanism and an opt-in performance contract rather than a generic micro-optimization preference? |
| 9 | Explicit Go-version and API migrations | syntax or types | Is there a configured target version, a canonical replacement, and a migration-specific safety classification? |

The first priority now has versioned no-return, parameter-effect,
receiver-effect, and returned nil/error facts. Enabled CFG and SSA consumers
summarize selected local-source module helpers through stable function
identities without retaining dependency source as lint targets. Exact
unconditional result states and exact nil/error return relationships may cross
bounded static delegation chains. The resource, HTTP-body, transaction, and
cancellation lifecycle rules
distinguish proven borrowing from guaranteed completion, invocation, or
ownership transfer on every normally returning path. `nilness` consumes exact
returned relationships for direct uses dominated by error checks. Broader
aliasing, dynamic delegation, workspace modules outside the selected import
graph, and downloaded third-party packages remain outside the admitted boundary
rather than being inferred from names.

Opt-in `lint/check --stats` now exposes package-loading versus analysis cost,
per-tier and per-rule process-local measurements, cache outcomes, final finding
dispositions, and the rule reasons for dependency syntax and effect facts. This
is the measurement surface for evaluating later fact-schema and catalog growth;
ordinary diagnostics retain their deterministic output without timing fields.

The first six tracks focus on correctness and suspicious behavior. The last
three remain opt-in unless release evidence justifies a compatibility-reviewed
preset change.

## Clippy Catch-Up Queue

Glippy tracks rust-clippy `main` at
[`3de4326`](https://github.com/rust-lang/rust-clippy/commit/3de432653c83ad8aafdd320e2754d2d6f54e40cb)
(2026-12-02): Rust 1.100 stable plus the unreleased 1.101 cycle. The
[2026-12-03 catch-up review](../internal-docs/research/clippy-catch-up-2026-12-03.md) gives
every clippy change since the previous reference a disposition and ranks the
Go ports below. Names are working labels, not reserved rule IDs, and hit
counts are syntactic estimates over the private application monorepo and the
reusable `go-*` modules.

| Rank | Candidate | Clippy source | Group | Estimated hits |
| ---: | --- | --- | --- | --- |
| 1 | `regexp-compile-in-loop` exit-path precision | `regex_creation_in_loops` | performance | 0; done, see [record](../internal-docs/research/regexp-compile-in-loop-exit-paths-2026-12-04.md) |
| 2 | `case-folded-literal-mismatch` | `match_str_case_mismatch` | correctness | 0 of 86 case-folded comparisons; admitted to suspicious and promoted to correctness 2026-12-12, see [record](../internal-docs/research/case-folded-literal-mismatch-rule-admission-2026-12-04.md) |
| 3 | `mismatched-bit-width` | `mismatched_bit_width_type` | suspicious | 0; admitted, see [record](../internal-docs/research/mismatched-bit-width-rule-admission-2026-12-04.md) |
| 4 | `manual-hypot` | `imprecise_flops` | suspicious | 0; admitted, see [record](../internal-docs/research/manual-hypot-rule-admission-2026-12-04.md) |
| 5 | `test-failure-omits-value` | `assert_is_empty` | pedantic | 68; admitted, see [record](../internal-docs/research/test-failure-omits-value-rule-admission-2026-12-04.md) |
| 6 | `if-as-logical-operator` | `ifs_as_logical_ops`, `needless_bool` | pedantic | 18; admitted, see [record](../internal-docs/research/if-as-logical-operator-rule-admission-2026-12-04.md) |
| 7 | `manual-bit-length` | `manual_bit_width` | style | 0 once parsed; admitted to style, see [record](../internal-docs/research/manual-bit-length-rule-admission-2026-12-04.md) |
| 8 | `approximate-math-constant` | `approx_constant` | style | 1, a true positive in a test; admitted to style, see [record](../internal-docs/research/approximate-math-constant-rule-admission-2026-12-04.md) |
| 9 | `undocumented-must-call` | `undocumented_may_panic_call` | restriction | 48 runtime calls, 1 naming false positive; admitted to restriction, see [record](../internal-docs/research/undocumented-must-call-rule-admission-2026-12-04.md) |
| 10 | `redundant-full-slice` | `unnecessary_as_slice` | style | 0 with types; admitted to style, see [record](../internal-docs/research/redundant-full-slice-rule-admission-2026-12-04.md) |
| 11 | `empty-deprecation-notice` | `deprecated_attributes_without_note` | pedantic | 0 of 300 `Deprecated:` lines; admitted to pedantic, see [record](../internal-docs/research/empty-deprecation-notice-rule-admission-2026-12-04.md) |
| 12 | `identity-operation` | `identity_op` | restriction | 0; admitted, see [record](../internal-docs/research/identity-operation-rule-admission-2026-12-07.md) |
| 13 | `double-comparison` | `double_comparisons` | style | 2, both real simplifications; admitted, see [record](../internal-docs/research/double-comparison-rule-admission-2026-12-07.md) |
| 14 | `branches-sharing-code` | `branches_sharing_code` | restriction | 4, all correct by contract; admitted, see [record](../internal-docs/research/branches-sharing-code-rule-admission-2026-12-07.md) |
| 15 | `new-map-instead-of-clear` | `new_instead_of_clear` | performance | 0; admitted, see [record](../internal-docs/research/new-map-instead-of-clear-rule-admission-2026-12-07.md) |

The top-ranked ports are implemented one rule per pull request after the
policy group consolidation. Each still needs its own admission record.

## Strict Rule Queue

The [strict rules survey](../internal-docs/research/strict-rules-survey-2026-12-03.md) maps
checks from rustc, clippy, Miri, Go analyzers, NilAway, golangci-lint,
semgrep, GHC, HLint, and Liquid Haskell onto Go, records what Glippy and the
application lint floor already cover, and ranks the rest by defects
prevented per unit of false-positive cost. Names are working labels, not
reserved rule IDs, and hits are syntactic estimates over the private
application monorepo and the reusable `go-*` modules.

| Rank | Candidate | Defect class | Estimated hits |
| ---: | --- | --- | --- |
| 1 | `pooled-value-escape` | Memory and aliasing | 1, confirmed; admitted to suspicious and promoted to correctness 2026-12-12, see [record](../internal-docs/research/pooled-value-escape-rule-admission-2026-12-04.md) |
| 2 | `ineffective-omitempty` | API misuse | 10, lower bound |
| 3 | `swallowed-error` | Error handling | 17 prod measured in the private application monorepo, none a defect; admitted to restriction, see [record](../internal-docs/research/swallowed-error-rule-admission-2026-12-06.md) |
| 4 | `read-before-finalize` | Resource lifetimes | 0; admitted to suspicious, see [record](../internal-docs/research/read-before-finalize-rule-admission-2026-12-04.md) |
| 5 | `mixed-atomic-access` | Concurrency | 0; admitted to suspicious, see [record](../internal-docs/research/mixed-atomic-access-rule-admission-2026-12-04.md) |
| 6 | `abandoned-unbuffered-send` | Concurrency | 0; admitted to suspicious, see [record](../internal-docs/research/abandoned-unbuffered-send-rule-admission-2026-12-04.md) |
| 7 | `non-strict-sort-comparator` | Closed sets and ordering | 0; admitted to suspicious, see [record](../internal-docs/research/non-strict-sort-comparator-rule-admission-2026-12-04.md) |
| 8 | `http-error-without-return` | API misuse | 0; admitted to suspicious, see [record](../internal-docs/research/http-error-without-return-rule-admission-2026-12-04.md) |
| 9 | `context-grows-in-loop` | Performance | 0 in the private application monorepo, 2 in golib; admitted to suspicious, see [record](../internal-docs/research/context-grows-in-loop-rule-admission-2026-12-06.md) |
| 10 | `unchecked-split-index` | Numeric safety | 12 prod measured on 2026-12-12, none unvalidated; admitted to nursery, see [record](../internal-docs/research/unchecked-split-index-rule-admission-2026-12-04.md) |
| 11 | `string-rune-truncation` | Numeric safety | 11 prod measured on 2026-12-12, 9 safe; admitted to nursery, see [record](../internal-docs/research/string-rune-truncation-rule-admission-2026-12-04.md) |
| 12 | `query-in-loop` | Resource lifetimes | 20 prod measured; admitted to nursery, see [record](../internal-docs/research/query-in-loop-rule-admission-2026-12-04.md) |
| 13 | `unchecked-type-assertion` on untrusted data | Closed sets | 365 prod measured, none unvalidated; admitted to restriction, see [record](../internal-docs/research/unchecked-type-assertion-rule-admission-2026-12-06.md) |
| 14 | `sleep-in-test` | Code smell | 30 tests measured; admitted to pedantic, see [record](../internal-docs/research/sleep-in-test-rule-admission-2026-12-04.md) |
| 15 | `goroutine-without-recover` | Concurrency | 143 prod measured; admitted to restriction, see [record](../internal-docs/research/goroutine-without-recover-rule-admission-2026-12-04.md) |

Each candidate needs its own admission record before implementation.

## Test Quality Queue

The [test-quality survey](../internal-docs/research/test-quality-rules-survey-2026-12-07.md)
lists rules for tests that pass without checking anything: tests with no
failure path, expected values that are never compared, and assertions
decided before the test runs. Hits are typed counts over the reusable
`go-*` modules and the private application monorepo once a rule is
admitted, and the survey's syntax estimates before.

| # | Candidate | Preset | Hits |
| ---: | --- | --- | --- |
| 1 | `never-failing-test` | restriction | 44, 3 real defects; admitted, see [record](../internal-docs/research/never-failing-test-rule-admission-2026-12-09.md) |
| 2 | `tautological-test-assertion` | suspicious | 1, a fixture guard that cannot fail; admitted, see [record](../internal-docs/research/tautological-test-assertion-rule-admission-2026-12-12.md) |
| 3 | `unread-test-case-field` | suspicious | 5, 2 real defects; admitted, see [record](../internal-docs/research/unread-test-case-field-rule-admission-2026-12-09.md) |
| 4 | `error-path-silent-pass` | restriction | 35, all deliberate; admitted, see [record](../internal-docs/research/error-path-silent-pass-rule-admission-2026-12-12.md) |
| 5 | `example-without-output` | restriction | 38, deliberate compile-only examples; admitted, see [record](../internal-docs/research/example-without-output-rule-admission-2026-12-12.md) |
| 6 | `non-failing-assertion-helper` | suspicious | 0; admitted, see [record](../internal-docs/research/non-failing-assertion-helper-rule-admission-2026-12-09.md) |
| 7 | `duplicate-subtest-name` | suspicious | 2, both real repeated names; admitted, see [record](../internal-docs/research/duplicate-subtest-name-rule-admission-2026-12-12.md) |
| 8 | `single-case-table` | restriction | 6, all correct one-case tables; admitted, see [record](../internal-docs/research/single-case-table-rule-admission-2026-12-12.md) |
| 9 | `test-never-reaches-package` | restriction | 273, 5 run the package as a process, the rest correct and mostly repository checks; admitted, see [record](../internal-docs/research/test-never-reaches-package-rule-admission-2026-12-12.md) |
| 10 | `unconditionally-skipped-test` | restriction | 0; admitted, see [record](../internal-docs/research/unconditionally-skipped-test-rule-admission-2026-12-09.md) |

## Expert Guidance Queue

The [expert guidance survey](../internal-docs/research/go-expert-guidance-2026-12-04.md) maps
written Go guidance onto lint checks: the Go Proverbs, Effective Go, Code
Review Comments, Common Mistakes, Go team blog posts, the Uber and Google
style guides, Dave Cheney, Peter Bourgon, Mat Ryer, spf13's talks and
go-skills playbook, 100 Go Mistakes, and Ardan Labs. It records existing
coverage, the conflicts between sources and the position Glippy takes on
each, and ranks the remaining gaps. Names
are working labels, not reserved rule IDs, and hits are syntactic estimates
over the private application monorepo and the reusable `go-*` modules,
production code unless noted.

| Rank | Candidate | Source | Group | Estimated hits |
| ---: | --- | --- | --- | --- |
| 1 | `numcpu-parallelism` | Effective Go, Go 1.25 GOMAXPROCS | suspicious | 2 of 5 calls; admitted to suspicious, see [record](../internal-docs/research/numcpu-parallelism-rule-admission-2026-12-04.md) |
| 2 | `log-and-return-error` | Uber, Google, Cheney | suspicious | 0; admitted to suspicious, see [record](../internal-docs/research/log-and-return-error-rule-admission-2026-12-04.md) |
| 3 | `ineffective-recover` | Effective Go | correctness | 0 |
| 4 | `legacy-octal-literal` | 100 Go Mistakes | style | 21; admitted to style with a safe fix, see [record](../internal-docs/research/legacy-octal-literal-rule-admission-2026-12-04.md) |
| 3 | `ineffective-recover` | Effective Go | correctness | 0; admitted to suspicious and promoted to correctness 2026-12-12, see [record](../internal-docs/research/ineffective-recover-rule-admission-2026-12-04.md) |
| 4 | `legacy-octal-literal` | 100 Go Mistakes | style | 21 |
| 5 | `context-not-first-parameter` | Code Review Comments, Google | style | 77; admitted to style, see [record](../internal-docs/research/context-not-first-parameter-rule-admission-2026-12-04.md) |
| 6 | `pointer-to-reference-type` | Uber, Code Review Comments | pedantic | 11, lower bound; admitted to pedantic, see [record](../internal-docs/research/pointer-to-reference-type-rule-admission-2026-12-04.md) |
| 7 | `naked-return-in-long-function` | Code Review Comments, Google | style | 49; admitted to style, see [record](../internal-docs/research/naked-return-in-long-function-rule-admission-2026-12-04.md) |
| 8 | `redundant-loop-variable-copy` | Common Mistakes | style | 6, plus tests; admitted to style with a safe fix, see [record](../internal-docs/research/redundant-loop-variable-copy-rule-admission-2026-12-04.md) |
| 9 | `test-context-not-t-context` | Google | pedantic | about 45,000, tests only |
| 8 | `redundant-loop-variable-copy` | Common Mistakes | style | 6, plus tests |
| 9 | `test-context-not-t-context` | Google | pedantic | about 45,000, tests only |
| 10 | `error-message-match` in tests | Google, Cheney | pedantic | 2,277, tests only; admitted to pedantic, see [record](../internal-docs/research/error-message-match-rule-admission-2026-12-04.md) |
| 9 | `test-context-not-t-context` | Google | pedantic | about 45,000, tests only; admitted to pedantic, see [record](../internal-docs/research/test-context-not-t-context-rule-admission-2026-12-04.md) |
| 10 | `error-message-match` in tests | Google, Cheney | pedantic | 2,277, tests only |
| 11 | `shadowed-predeclared` | Uber | pedantic | 221; admitted, see [record](../internal-docs/research/shadowed-predeclared-rule-admission-2026-12-04.md) |
| 12 | `embedded-mutex` | Uber, 100 Go Mistakes | pedantic | 8; admitted, see [record](../internal-docs/research/embedded-mutex-rule-admission-2026-12-04.md) |
| 13 | `blank-import-in-library` | Code Review Comments, Google | restriction | 16; admitted, see [record](../internal-docs/research/blank-import-in-library-rule-admission-2026-12-04.md) |

The survey also mines spf13's
[go-skills](https://github.com/spf13/go-skills) playbook, the source of the
"channels before mutexes, no static worker pools" rule that DEVELOP-6422
adopts. These candidates rank after the shortlist above:

| Rank | Candidate | go-skills source | Group | Estimated hits |
| ---: | --- | --- | --- | --- |
| 14 | `shutdown-with-done-context` | `go/references/http.md` | correctness | 0, lower bound; admitted to suspicious and promoted to correctness 2026-12-12, see [record](../internal-docs/research/shutdown-with-done-context-rule-admission-2026-12-04.md) |
| 15 | `timer-channel-len` | `go/references/concurrency.md` | correctness | 0; admitted to suspicious, see [record](../internal-docs/research/timer-channel-len-rule-admission-2026-12-04.md) |
| 16 | `exit-after-defer` | `cobra-viper/SKILL.md` | suspicious | 32, all in `main`; admitted, see [record](../internal-docs/research/exit-after-defer-rule-admission-2026-12-04.md) |
| 17 | `obsolete-timer-drain` | `go/references/concurrency.md` | style | 4, plus 2 test; admitted, see [record](../internal-docs/research/obsolete-timer-drain-rule-admission-2026-12-04.md) |
| 18 | `duplicated-sentinel-error` | `go/SKILL.md` | pedantic | 3; admitted, see [record](../internal-docs/research/duplicated-sentinel-error-rule-admission-2026-12-04.md) |
| 19 | `modernize` adapter | `go/SKILL.md`, `go/references/*.md` | migration | 1,368, upper bound; admitted as `modernize`, see [record](../internal-docs/research/modernize-rule-admission-2026-12-04.md) |

go-skills also rejects `internal/` in applications, layer-named packages,
and `cmd/<name>/` for a single binary. Our applications use all three
deliberately, so Glippy adds no restriction or judgment item for layout.

The survey recommends that DEVELOP-6422's `static-worker-pool` stay a
restriction rather than join a curated preset, because the Go team's own
pipelines and Effective Go examples use fixed worker pools, and that its
message suggest `errgroup` with `SetLimit` as go-skills does. It is admitted to the restriction preset with 17 production pools
measured, see [record](../internal-docs/research/static-worker-pool-rule-admission-2026-12-04.md). The
`lifecycle/unbounded-goroutine-fanout` policy now recommends that bounded
spawn too, see [record](../internal-docs/research/goroutine-fanout-guidance-2026-12-04.md).
DEVELOP-6422's `mutex-as-queue` is admitted to the nursery with no hits
measured, see [record](../internal-docs/research/mutex-as-queue-rule-admission-2026-12-04.md). Each candidate
needs its own admission record before implementation.

## Survey Candidate Decisions

| Row | Rule | Preset | Record |
| --- | --- | --- | --- |
| B23 | `single-instantiation-generic` | restriction | [record](../internal-docs/research/single-instantiation-generic-rule-admission-2026-12-07.md) |
| B26 | `exported-function-panics` | restriction | [record](../internal-docs/research/exported-function-panics-rule-admission-2026-12-07.md) |
| B41 | `single-implementation-interface` | restriction | [record](../internal-docs/research/single-implementation-interface-rule-admission-2026-12-07.md) |
| B41 | `single-product-factory` | restriction | [record](../internal-docs/research/single-product-factory-rule-admission-2026-12-07.md) |
| B1 | `nil-nil-return` | restriction | [record](../internal-docs/research/nil-nil-return-rule-admission-2026-12-07.md) |
| B15 | `wrap-verb-position` | restriction | [record](../internal-docs/research/wrap-verb-position-rule-admission-2026-12-07.md) |
| B27 | `failure-prefix-in-wrap` | restriction | [record](../internal-docs/research/failure-prefix-in-wrap-rule-admission-2026-12-07.md) |
| B31 | `hand-quoted-string-verb` | restriction | [record](../internal-docs/research/hand-quoted-string-verb-rule-admission-2026-12-07.md) |
| B36 | `separator-joined-errors` | restriction | [record](../internal-docs/research/separator-joined-errors-rule-admission-2026-12-07.md) |
| B16 | `assertion-library-import` | restriction | [record](../internal-docs/research/assertion-library-import-rule-admission-2026-12-07.md) |
| B16 | `reflect-deep-equal-in-test` | restriction | [record](../internal-docs/research/reflect-deep-equal-in-test-rule-admission-2026-12-07.md) |
| B4 | `reslice-append-alias` | suspicious | [record](../internal-docs/research/reslice-append-alias-rule-admission-2026-12-07.md) |
| B13 | `preallocatable-slice` | performance | covered by the existing rule, see [record](../internal-docs/research/preallocatable-slice-rule-admission-2026-12-07.md) |
| B3 | `shadowed-variable` | restriction | [record](../internal-docs/research/shadowed-variable-rule-admission-2026-12-07.md) |
| B14 | `struct-allocation-form` | restriction | [record](../internal-docs/research/struct-allocation-form-rule-admission-2026-12-07.md) |
| B14 | `import-grouping` | restriction | [record](../internal-docs/research/import-grouping-rule-admission-2026-12-07.md) |
| B14 | `unprefixed-unexported-global` | restriction | [record](../internal-docs/research/unprefixed-unexported-global-rule-admission-2026-12-07.md) |
| B28 | `get-prefixed-getter` | restriction | [record](../internal-docs/research/get-prefixed-getter-rule-admission-2026-12-07.md) |
| B29 | `generic-package-name` | restriction | [record](../internal-docs/research/generic-package-name-rule-admission-2026-12-07.md) |
| B30 | `package-name-stutter`, covered; `constructors` option adds `widget.NewWidget` | restriction | [record](../internal-docs/research/package-name-stutter-rule-admission-2026-12-07.md) |
| B34 | `context-parameter-name` | restriction | [record](../internal-docs/research/context-parameter-name-rule-admission-2026-12-07.md) |
| B5 | `reentrant-lock` | suspicious | [record](../internal-docs/research/reentrant-lock-rule-admission-2026-12-07.md) |
| B12 | `channel-buffer-size` | restriction | [record](../internal-docs/research/channel-buffer-size-rule-admission-2026-12-07.md) |
| B17 | `channel-parameter-direction` | restriction | [record](../internal-docs/research/channel-parameter-direction-rule-admission-2026-12-07.md) |
| B6 | `stale-element-pointer` | suspicious | [record](../internal-docs/research/stale-element-pointer-rule-admission-2026-12-07.md) |
| B9 | `division-by-length` | restriction | [record](../internal-docs/research/division-by-length-rule-admission-2026-12-07.md) |
| B10 | `inclusive-length-loop` | suspicious | [record](../internal-docs/research/inclusive-length-loop-rule-admission-2026-12-07.md) |
| B28 | `flag-outside-main` | restriction | [record](../internal-docs/research/flag-outside-main-rule-admission-2026-12-07.md) |
| B28 | `global-logger-in-library` | restriction | [record](../internal-docs/research/global-logger-in-library-rule-admission-2026-12-07.md) |
| B28 | none: cgo build constraint covered by the implicit `cgo` constraint | covered | [note](../internal-docs/research/test-tooling-survey-coverage-2026-12-07.md) |
| B35 | `missing-test-helper-call` | restriction | [record](../internal-docs/research/missing-test-helper-call-rule-admission-2026-12-07.md) |
| B37 | `math-rand-v1-import` | restriction | [record](../internal-docs/research/math-rand-v1-import-rule-admission-2026-12-07.md) |
| B38 | `test-os-call-not-t-method` | restriction | [record](../internal-docs/research/test-os-call-not-t-method-rule-admission-2026-12-07.md) |
| B39 | `benchmark-n-in-loop` | suspicious | [record](../internal-docs/research/benchmark-n-in-loop-rule-admission-2026-12-07.md) |
| B40 | none: `tools.go` blank imports covered by `blank-import-in-library` | covered | [note](../internal-docs/research/test-tooling-survey-coverage-2026-12-07.md) |
| B40 | `os-filesystem-in-test` | restriction | [record](../internal-docs/research/os-filesystem-in-test-rule-admission-2026-12-07.md) |
| B40 | `package-level-cobra-command` | restriction | [record](../internal-docs/research/package-level-cobra-command-rule-admission-2026-12-07.md) |
| B40 | `viper-global-instance` | restriction | [record](../internal-docs/research/viper-global-instance-rule-admission-2026-12-07.md) |
| B2 | `exposed-internal-collection` | restriction | [record](../internal-docs/research/exposed-internal-collection-rule-admission-2026-12-07.md) |
| B19 | `string-pointer-parameter` | restriction | [record](../internal-docs/research/string-pointer-parameter-rule-admission-2026-12-07.md) |
| B20 | `pointer-receiver-on-reference-type` | restriction | [record](../internal-docs/research/pointer-receiver-on-reference-type-rule-admission-2026-12-07.md) |
| B22 | `method-only-type-parameter` | restriction | [record](../internal-docs/research/method-only-type-parameter-rule-admission-2026-12-07.md) |
| B24 | `embedded-field-in-exported-struct` | restriction | [record](../internal-docs/research/embedded-field-in-exported-struct-rule-admission-2026-12-07.md) |
| B7 | `shared-unsafe-value-in-goroutines` | restriction | [record](../internal-docs/research/shared-unsafe-value-in-goroutines-rule-admission-2026-12-07.md) |
| B11 | `unsynchronized-goroutine-read` | suspicious | [record](../internal-docs/research/unsynchronized-goroutine-read-rule-admission-2026-12-07.md) |
| B18 | `closed-channel-spin` | suspicious | [record](../internal-docs/research/closed-channel-spin-rule-admission-2026-12-07.md) |
| B18 | `value-signal-channel` | restriction | [record](../internal-docs/research/value-signal-channel-rule-admission-2026-12-07.md) |
| B21 | `pointer-to-reference-field-or-result` | restriction | [record](../internal-docs/research/pointer-to-reference-field-or-result-rule-admission-2026-12-07.md) |
| B25 | `partially-tagged-struct` | restriction | [record](../internal-docs/research/partially-tagged-struct-rule-admission-2026-12-07.md) |
| B43 | `broad-interface-parameter` | restriction | [record](../internal-docs/research/broad-interface-parameter-rule-admission-2026-12-07.md) |
| B44 | `unnamed-same-type-results` | restriction | [record](../internal-docs/research/unnamed-same-type-results-rule-admission-2026-12-07.md) |
The candidates both surveys and the pedantic catalog audit left without a
decision, or rejected for noise, zero hits or cost, are decided in the
[survey candidate decisions](../internal-docs/research/survey-candidate-decisions-2026-12-07.md):
fourteen are admitted, mostly to restriction, and five are covered by
existing rules or report correct code.

## Staticcheck Catch-Up Queue

DEVELOP-6521 compared `staticcheck -list-checks` against the Staticcheck
IDs Glippy's rules cite. None is fully covered by an existing rule; for
SA2002, `testing-goroutine-call` only reports goroutines started in
functions with a `*testing.T` or `*testing.B` parameter. Each is ported in
this order, with fixtures adapted from Staticcheck's own tests.
DEVELOP-6525 extends the queue with the remaining ST1015, ST1017, ST1021,
ST1023, SA4016, SA4025 and SA4026, and records SA3000 as not applicable.
DEVELOP-6525 extends the queue with the remaining ST1015, ST1017, ST1021
and ST1023, records SA3000 as not applicable, and adds SA1024 and
SA6001.
and ST1023, and records SA3000 as not applicable.
It also admits SA4019 and covers SA9009 in `invalid-directive`.

| Check | Candidate | Group | Status |
| --- | --- | --- | --- |
| SA4000 | `identical-operands` | suspicious | admitted, see [record](../internal-docs/research/identical-operands-rule-admission-2026-12-04.md) |
| SA2002 | `goroutine-test-termination` | suspicious | admitted, see [record](../internal-docs/research/goroutine-test-termination-rule-admission-2026-12-04.md) |
| SA1001 | `invalid-template` | suspicious | admitted, see [record](../internal-docs/research/invalid-template-rule-admission-2026-12-04.md) |
| SA1002 | `invalid-time-parse-layout` | suspicious | admitted, see [record](../internal-docs/research/invalid-time-parse-layout-rule-admission-2026-12-04.md) |
| SA1005 | `exec-command-shell-string` | suspicious | admitted, see [record](../internal-docs/research/exec-command-shell-string-rule-admission-2026-12-04.md) |
| SA1007 | `invalid-url` | suspicious | admitted, see [record](../internal-docs/research/invalid-url-rule-admission-2026-12-04.md) |
| SA1013 | `swapped-seek-arguments` | suspicious | admitted, see [record](../internal-docs/research/swapped-seek-arguments-rule-admission-2026-12-04.md) |
| SA1020 | `invalid-listen-address` | suspicious | admitted, see [record](../internal-docs/research/invalid-listen-address-rule-admission-2026-12-04.md) |
| SA1011 | `invalid-utf8-cutset` | suspicious | admitted, see [record](../internal-docs/research/invalid-utf8-cutset-rule-admission-2026-12-04.md) |
| SA1023 | `writer-modifies-buffer` | suspicious | admitted, see [record](../internal-docs/research/writer-modifies-buffer-rule-admission-2026-12-04.md) |
| SA1025 | `timer-reset-result` | suspicious | admitted, see [record](../internal-docs/research/timer-reset-result-rule-admission-2026-12-04.md) |
| SA1026 | `unsupported-marshal` | suspicious | admitted, see [record](../internal-docs/research/unsupported-marshal-rule-admission-2026-12-04.md) |
| SA3001 | `benchmark-n-assignment` | suspicious | admitted, see [record](../internal-docs/research/benchmark-n-assignment-rule-admission-2026-12-04.md) |
| SA4001 | `ineffective-copy` | suspicious | admitted, see [record](../internal-docs/research/ineffective-copy-rule-admission-2026-12-04.md) |
| SA4013 | `double-negation` | suspicious | admitted, see [record](../internal-docs/research/double-negation-rule-admission-2026-12-04.md) |
| SA4015 | `pointless-integer-rounding` | suspicious | admitted, see [record](../internal-docs/research/pointless-integer-rounding-rule-admission-2026-12-04.md) |
| SA9004 | `partially-typed-const-group` | suspicious | admitted, see [record](../internal-docs/research/partially-typed-const-group-rule-admission-2026-12-04.md) |
| SA4008 | `loop-condition-unchanged` | suspicious | admitted, see [record](../internal-docs/research/loop-condition-unchanged-rule-admission-2026-12-04.md) |
| SA4032 | `impossible-platform-comparison` | suspicious | admitted, see [record](../internal-docs/research/impossible-platform-comparison-rule-admission-2026-12-04.md) |
| SA4024 | `tautological-comparison` | suspicious | covered, see [record](../internal-docs/research/tautological-comparison-rule-admission-2026-12-04.md) |
| SA4028 | `modulo-by-one` | suspicious | admitted, see [record](../internal-docs/research/modulo-by-one-rule-admission-2026-12-06.md) |
| SA1027 | `misaligned-atomic-field` | correctness | admitted, see [record](../internal-docs/research/misaligned-atomic-field-rule-admission-2026-12-06.md) |
| S1010 | `redundant-slice-length` | style | admitted, see [record](../internal-docs/research/redundant-slice-length-rule-admission-2026-12-06.md) |
| SA4009, SA4017 | overwritten argument, discarded pure result | correctness | waits for purity facts |
| ST1008 | `error-not-last-result` | style | admitted, see [record](../internal-docs/research/error-not-last-result-rule-admission-2026-12-04.md) |
| ST1011 | `duration-unit-suffix` | style | admitted, see [record](../internal-docs/research/duration-unit-suffix-rule-admission-2026-12-04.md) |
| ST1013 | `http-status-literal` | style | admitted, see [record](../internal-docs/research/http-status-literal-rule-admission-2026-12-04.md) |
| ST1018 | `invisible-character-literal` | style | admitted, see [record](../internal-docs/research/invisible-character-literal-rule-admission-2026-12-04.md) |
| ST1021 | `exported-api-documentation` with `require-documentation = false` | restriction | covered, see [record](../internal-docs/research/exported-type-doc-prefix-st1021-2026-12-05.md) |
| ST1023 | `redundant-type-declaration` | pedantic | covered, see [record](../internal-docs/research/staticcheck-st1023-sa3000-coverage-2026-12-05.md) |
| SA3000 | none | not applicable | Go 1.15 made `os.Exit` in `TestMain` unnecessary, see [record](../internal-docs/research/staticcheck-st1023-sa3000-coverage-2026-12-05.md) |
| ST1015 | `default-case-position` | style | admitted, see [record](../internal-docs/research/default-case-position-rule-admission-2026-12-05.md) |
| ST1017 | `yoda-condition` | style | admitted, see [record](../internal-docs/research/yoda-condition-rule-admission-2026-12-05.md) |
| ST1005 | `error-string-format` | restriction | admitted, see [record](../internal-docs/research/error-string-format-rule-admission-2026-12-06.md) |
| ST1006 | `generic-receiver-name` | restriction | admitted, see [record](../internal-docs/research/generic-receiver-name-rule-admission-2026-12-06.md) |
| ST1012 | `error-variable-prefix` | restriction | admitted, see [record](../internal-docs/research/error-variable-prefix-rule-admission-2026-12-06.md) |
| SA5012 | `odd-pair-argument` | restriction | admitted, see [record](../internal-docs/research/odd-pair-argument-rule-admission-2026-12-05.md) |
| SA9005 | `marshal-without-exported-fields` | suspicious | admitted, see [record](../internal-docs/research/marshal-without-exported-fields-rule-admission-2026-12-05.md) |
| SA1015 | none | not applicable | Go 1.23 collects unstopped tickers, see [record](../internal-docs/research/staticcheck-sa1015-time-tick-2026-12-05.md); `time-after-in-loop` reports a `time.Tick` consumed on every loop iteration as an allocation |
| SA1024 | `duplicate-cutset-character` | suspicious | admitted, see [record](../internal-docs/research/duplicate-cutset-character-rule-admission-2026-12-05.md) |
| SA6001 | `map-key-conversion-not-inlined` | performance | admitted, see [record](../internal-docs/research/map-key-conversion-not-inlined-rule-admission-2026-12-05.md) |
| SA4004 | `single-iteration-loop` | suspicious | admitted, see [record](../internal-docs/research/single-iteration-loop-rule-admission-2026-12-05.md) |
| SA4020 | `unreachable-type-case` | suspicious | admitted, see [record](../internal-docs/research/unreachable-type-case-rule-admission-2026-12-05.md) |
| SA2001 | `empty-critical-section` | suspicious | admitted, see [record](../internal-docs/research/empty-critical-section-rule-admission-2026-12-05.md) |
| SA5002 | `empty-spin-loop` | suspicious | admitted, see [record](../internal-docs/research/empty-spin-loop-rule-admission-2026-12-05.md) |
| SA5008 | `encoding-tag-option` | correctness | admitted, see [record](../internal-docs/research/encoding-tag-option-rule-admission-2026-12-07.md) |
| SA4029 | `ineffective-sort-conversion` | suspicious | admitted, see [record](../internal-docs/research/ineffective-sort-conversion-rule-admission-2026-12-05.md) |
| SA4016 | `ineffective-bitwise-operation` | suspicious | admitted, see [record](../internal-docs/research/ineffective-bitwise-operation-rule-admission-2026-12-05.md) |
| SA4025 | `literal-division-truncates-to-zero` | suspicious | admitted, see [record](../internal-docs/research/literal-division-truncates-to-zero-rule-admission-2026-12-05.md) |
| SA4026 | `constant-negative-zero` | suspicious | admitted, see [record](../internal-docs/research/constant-negative-zero-rule-admission-2026-12-05.md) |
| SA4019 | `duplicate-build-constraint` | suspicious | admitted, see [record](../internal-docs/research/duplicate-build-constraint-rule-admission-2026-12-05.md) |
| SA9009 | `invalid-directive`, key `ineffectual-directive` | correctness | covered, see [record](../internal-docs/research/ineffectual-directive-admission-2026-12-05.md) |
| ST1000 | `package-comment` | restriction | admitted, see [record](../internal-docs/research/package-comment-rule-admission-2026-12-06.md) |
| ST1019 | `duplicate-import` | restriction | admitted, see [record](../internal-docs/research/duplicate-import-rule-admission-2026-12-06.md) |
| ST1001 | `dot-import` | restriction | admitted, see [record](../internal-docs/research/dot-import-rule-admission-2026-12-06.md) |
| ST1003 | `identifier-naming` | restriction | admitted, see [record](../internal-docs/research/identifier-naming-rule-admission-2026-12-06.md) |

## Scaling And Stability Queue

| Ticket | Rule | Preset | State |
| --- | --- | --- | --- |
| DEVELOP-6622 | `check-then-insert-race` | restriction | admitted, see [record](../internal-docs/research/check-then-insert-race-rule-admission-2026-12-05.md) |
| DEVELOP-6616 | `byte-rune-index-mix` | suspicious | admitted, see [record](../internal-docs/research/byte-rune-index-mix-rule-admission-2026-12-05.md) |
| DEVELOP-6616 | `unchecked-last-index` | restriction | admitted, see [record](../internal-docs/research/unchecked-last-index-rule-admission-2026-12-05.md) |
| DEVELOP-6616 | `short-result-last-index` | suspicious | admitted, see [record](../internal-docs/research/short-result-last-index-rule-admission-2026-12-05.md) |
| DEVELOP-6616 | `unchecked-index-bound` | restriction | admitted, see [record](../internal-docs/research/unchecked-index-bound-rule-admission-2026-12-05.md) |
| DEVELOP-6616 | `negative-search-bound` | suspicious | admitted, see [record](../internal-docs/research/negative-search-bound-rule-admission-2026-12-05.md) |
| DEVELOP-6616 | `negative-modulo-index` | restriction | admitted, see [record](../internal-docs/research/negative-modulo-index-rule-admission-2026-12-05.md) |
| DEVELOP-6616 | `wrapped-unsigned-modulo-index` | suspicious | admitted, see [record](../internal-docs/research/wrapped-unsigned-modulo-index-rule-admission-2026-12-05.md) |
| DEVELOP-6614 | `duration-times-duration` | suspicious | admitted, see [record](../internal-docs/research/duration-times-duration-rule-admission-2026-12-05.md) |
| DEVELOP-6614 | `unix-time-unit-mismatch` | suspicious | admitted, see [record](../internal-docs/research/unix-time-unit-mismatch-rule-admission-2026-12-05.md) |
| DEVELOP-6614 | `missing-tzdata` | restriction | admitted, see [record](../internal-docs/research/missing-tzdata-rule-admission-2026-12-05.md) |
| DEVELOP-6628 | `unescaped-url-segment` | restriction | admitted, see [record](../internal-docs/research/unescaped-url-segment-rule-admission-2026-12-05.md) |
| DEVELOP-6602 | `network-call-in-transaction` | performance | admitted, see [record](../internal-docs/research/network-call-in-transaction-rule-admission-2026-12-05.md) |
| DEVELOP-6621 | `errgroup-parent-context` | suspicious | admitted, see [record](../internal-docs/research/errgroup-parent-context-rule-admission-2026-12-05.md) |
| DEVELOP-6621 | `copied-buffer` | suspicious | admitted, see [record](../internal-docs/research/copied-buffer-rule-admission-2026-12-05.md) |
| DEVELOP-6616 | `shared-append-base` | suspicious | admitted, see [record](../internal-docs/research/shared-append-base-rule-admission-2026-12-05.md) |
| DEVELOP-6616 | `copy-into-empty-slice` | suspicious | admitted, see [record](../internal-docs/research/copy-into-empty-slice-rule-admission-2026-12-05.md) |
| DEVELOP-6616 | `lost-map-value-update` | suspicious | admitted, see [record](../internal-docs/research/lost-map-value-update-rule-admission-2026-12-05.md) |
| DEVELOP-6611 | `uncancellable-loop` | suspicious | admitted, see [record](../internal-docs/research/uncancellable-loop-rule-admission-2026-12-05.md) |
| DEVELOP-6611 | `uncancellable-send` | none | rejected, see [record](../internal-docs/research/uncancellable-send-rule-rejection-2026-12-05.md) |
| DEVELOP-6621 | `panicking-sync-once` | restriction | admitted, see [record](../internal-docs/research/panicking-sync-once-rule-admission-2026-12-05.md) |
| DEVELOP-6621 | `once-cached-error` | restriction | admitted, see [record](../internal-docs/research/once-cached-error-rule-admission-2026-12-05.md) |
| DEVELOP-6621 | `once-cached-context-error` | suspicious | admitted, see [record](../internal-docs/research/once-cached-context-error-rule-admission-2026-12-05.md) |
| DEVELOP-6611 | `leaked-guarded-state` | restriction | admitted, see [record](../internal-docs/research/leaked-guarded-state-rule-admission-2026-12-05.md) |
| DEVELOP-6611 | `lock-order-inversion` | suspicious | admitted, see [record](../internal-docs/research/lock-order-inversion-rule-admission-2026-12-05.md) |
| DEVELOP-6628 | `http-response-status-not-checked` | suspicious | admitted, see [record](../internal-docs/research/http-response-status-not-checked-rule-admission-2026-12-05.md) |
| DEVELOP-6628 | `http-response-body-not-drained` | restriction | admitted for go before 1.27, see [record](../internal-docs/research/http-response-body-not-drained-rule-admission-2026-12-06.md) |
| DEVELOP-6614 | `parse-without-location` | restriction | admitted, see [record](../internal-docs/research/parse-without-location-rule-admission-2026-12-05.md) |
| DEVELOP-6614 | `date-format-in-server-zone` | restriction | admitted, see [record](../internal-docs/research/date-format-in-server-zone-rule-admission-2026-12-05.md) |
| DEVELOP-6614 | `add-date-month-overflow` | restriction | admitted, see [record](../internal-docs/research/add-date-month-overflow-rule-admission-2026-12-05.md) |
| DEVELOP-6603 | `database-call-without-context` | suspicious | admitted, see [record](../internal-docs/research/database-call-without-context-rule-admission-2026-12-05.md) |
| DEVELOP-6603 | `database-call-without-context-variant` | restriction | admitted, see [record](../internal-docs/research/database-call-without-context-rule-admission-2026-12-05.md) |
| DEVELOP-6601 | `http-server-timeout` | suspicious | admitted, see [record](../internal-docs/research/http-server-timeout-rule-admission-2026-12-05.md) |
| DEVELOP-6601 | `errgroup-without-limit` | restriction | admitted, see [record](../internal-docs/research/errgroup-without-limit-rule-admission-2026-12-05.md) |
| DEVELOP-6609 | tls-insecure-skip-verify | suspicious | admitted, see [record](../internal-docs/research/tls-insecure-skip-verify-rule-admission-2026-12-05.md) |
| DEVELOP-6609 | world-writable-chmod | suspicious | admitted, see [record](../internal-docs/research/world-writable-chmod-rule-admission-2026-12-05.md) |
| DEVELOP-6609 | permissive-file-mode | restriction | admitted, see [record](../internal-docs/research/permissive-file-mode-rule-admission-2026-12-05.md) |
| DEVELOP-6609 | sql-value-interpolation | suspicious | admitted, see [record](../internal-docs/research/sql-value-interpolation-rule-admission-2026-12-05.md) |
| DEVELOP-6609 | math-rand-token | suspicious | admitted, see [record](../internal-docs/research/math-rand-token-rule-admission-2026-12-05.md) |
| DEVELOP-6609 | path-traversal | suspicious | admitted, see [record](../internal-docs/research/path-traversal-rule-admission-2026-12-05.md) |
| DEVELOP-6609 | path-traversal-flow | restriction | admitted, see [record](../internal-docs/research/path-traversal-rule-admission-2026-12-05.md) |
| DEVELOP-6609 | math-rand-use | restriction | admitted, see [record](../internal-docs/research/math-rand-use-rule-admission-2026-12-05.md) |
| DEVELOP-6609 | sql-string-building | restriction | admitted, see [record](../internal-docs/research/sql-string-building-rule-admission-2026-12-05.md) |
| DEVELOP-6618 | timing-unsafe-mac-compare | suspicious | admitted, see [record](../internal-docs/research/timing-unsafe-compare-rule-admission-2026-12-05.md) |
| DEVELOP-6618 | timing-unsafe-secret-compare | restriction | admitted, see [record](../internal-docs/research/timing-unsafe-compare-rule-admission-2026-12-05.md) |
| DEVELOP-6618 | fixed-aead-nonce | suspicious | admitted, see [record](../internal-docs/research/fixed-aead-nonce-rule-admission-2026-12-05.md) |
| DEVELOP-6618 | fixed-aead-nonce-local | restriction | admitted, see [record](../internal-docs/research/fixed-aead-nonce-rule-admission-2026-12-05.md) |
| DEVELOP-6609 | weak-hash | restriction | admitted, see [record](../internal-docs/research/weak-hash-rule-admission-2026-12-05.md) |
| DEVELOP-6609 | weak-hmac | restriction | admitted, see [record](../internal-docs/research/weak-hash-rule-admission-2026-12-05.md) |
| DEVELOP-6609 | weak-signature-hash | suspicious | admitted, see [record](../internal-docs/research/weak-hash-rule-admission-2026-12-05.md) |
| DEVELOP-6618 | unsafe-template-conversion | restriction | admitted, see [record](../internal-docs/research/unsafe-template-rule-admission-2026-12-05.md) |
| DEVELOP-6618 | request-template-conversion | suspicious | admitted, see [record](../internal-docs/research/unsafe-template-rule-admission-2026-12-05.md) |
| DEVELOP-6618 | text-template-response | suspicious | admitted, see [record](../internal-docs/research/unsafe-template-rule-admission-2026-12-05.md) |
| DEVELOP-6618 | dynamic-regexp | suspicious | admitted, see [record](../internal-docs/research/dynamic-regexp-rule-admission-2026-12-05.md) |
| DEVELOP-6617 | request-context-in-goroutine | suspicious | admitted, see [record](../internal-docs/research/request-context-in-goroutine-rule-admission-2026-12-05.md) |
| DEVELOP-6617 | retried-request-body-reused | suspicious | admitted, see [record](../internal-docs/research/retried-request-body-reused-rule-admission-2026-12-05.md) |
| DEVELOP-6617 | debug-endpoint-import | restriction | admitted, see [record](../internal-docs/research/debug-endpoint-import-rule-admission-2026-12-05.md) |
| DEVELOP-6617 | debug-endpoint-exposed | suspicious | admitted, see [record](../internal-docs/research/debug-endpoint-import-rule-admission-2026-12-05.md) |
| DEVELOP-6617 | open-redirect | suspicious | admitted, see [record](../internal-docs/research/open-redirect-rule-admission-2026-12-05.md) |
| DEVELOP-6618 | forwarded-for-trusted | suspicious | admitted, see [record](../internal-docs/research/proxy-header-trust-rule-admission-2026-12-06.md) |
| DEVELOP-6618 | client-ip-header | restriction | admitted, see [record](../internal-docs/research/proxy-header-trust-rule-admission-2026-12-06.md) |
| DEVELOP-6618 | host-header-url | restriction | admitted, see [record](../internal-docs/research/proxy-header-trust-rule-admission-2026-12-06.md) |
| DEVELOP-6618 | unescaped-like-pattern | suspicious | admitted, see [record](../internal-docs/research/unescaped-like-pattern-rule-admission-2026-12-06.md) |
| DEVELOP-6618 | csv-formula-injection | restriction | admitted, see [record](../internal-docs/research/csv-formula-injection-rule-admission-2026-12-06.md) |
| DEVELOP-6618 | request-csv-formula-injection | suspicious | admitted, see [record](../internal-docs/research/csv-formula-injection-rule-admission-2026-12-06.md) |
| DEVELOP-6604 | `time-equality` | restriction | admitted, see [record](../internal-docs/research/time-equality-rule-admission-2026-12-05.md) |
| DEVELOP-6614 | `time-key-or-struct-equality` | restriction | admitted, see [record](../internal-docs/research/time-key-or-struct-equality-rule-admission-2026-12-05.md) |
| DEVELOP-6601 | `grow-only-package-state` | restriction | admitted, see [record](../internal-docs/research/grow-only-package-state-rule-admission-2026-12-05.md) |
| DEVELOP-6601 | `unbounded-body-read` | restriction | admitted, see [record](../internal-docs/research/unbounded-body-read-rule-admission-2026-12-05.md) |
| DEVELOP-6601 | `decompression-without-limit` | restriction | admitted, see [record](../internal-docs/research/decompression-without-limit-rule-admission-2026-12-05.md) |
| DEVELOP-6601 | `decompressed-request-body-without-limit` | suspicious | admitted, see [record](../internal-docs/research/decompression-without-limit-rule-admission-2026-12-05.md) |
| DEVELOP-6604 | wall-clock reads in domain code | policy | rejected, covered by an `api/forbidden-call` recipe, see [record](../internal-docs/research/wall-clock-in-domain-rule-admission-2026-12-05.md) |
| DEVELOP-6608 | `narrowing-integer-conversion` | restriction | admitted, see [record](../internal-docs/research/narrowing-integer-conversion-rule-admission-2026-12-06.md) |
| DEVELOP-6608 | `manual-half-rounding` | restriction | admitted, see [record](../internal-docs/research/manual-half-rounding-rule-admission-2026-12-06.md) |
| DEVELOP-6610 | environment reads outside configuration | policy | rejected, covered by an `api/forbidden-call` recipe, see [record](../internal-docs/research/env-read-outside-config-rule-admission-2026-12-06.md) |
| DEVELOP-6610 | undrained shutdown | none | rejected, see [record](../internal-docs/research/undrained-shutdown-rule-admission-2026-12-06.md) |
| DEVELOP-6610 | `server-ignores-sigterm` | suspicious | admitted, see [record](../internal-docs/research/interrupt-without-sigterm-rule-admission-2026-12-06.md) |
| DEVELOP-6610 | `interrupt-without-sigterm` | restriction | admitted, see [record](../internal-docs/research/interrupt-without-sigterm-rule-admission-2026-12-06.md) |
| DEVELOP-6622 | `unchecked-rows-error` (pgx v5 rows) | suspicious | admitted, see [record](../internal-docs/research/unchecked-rows-error-pgx-rule-admission-2026-12-05.md) |
| DEVELOP-6622 | `sql-transaction-not-completed` (pgx v5 transactions) | correctness | admitted, see [record](../internal-docs/research/sql-transaction-not-completed-pgx-rule-admission-2026-12-05.md) |
| DEVELOP-6622 | `database-pool-per-request` | suspicious | admitted, see [record](../internal-docs/research/database-pool-per-request-rule-admission-2026-12-05.md) |
| DEVELOP-6622 | `database-pool-per-call` | restriction | admitted, see [record](../internal-docs/research/database-pool-per-call-rule-admission-2026-12-05.md) |
| DEVELOP-6630 | `pgx-listen-on-pool` | correctness | admitted, see [record](../internal-docs/research/pgx-listen-on-pool-rule-admission-2026-12-05.md) |
| DEVELOP-6630 | `pgtype-null-unchecked` | restriction | admitted, see [record](../internal-docs/research/pgtype-null-unchecked-rule-admission-2026-12-05.md) |
| DEVELOP-6622 | `pgx-rows-not-closed` | correctness | admitted, see [record](../internal-docs/research/pgx-rows-not-closed-rule-admission-2026-12-05.md) |
| DEVELOP-6622 | `pgx-conn-not-released` | correctness | admitted, see [record](../internal-docs/research/pgx-conn-not-released-rule-admission-2026-12-05.md) |
| DEVELOP-6622 | `statement-outside-transaction` | suspicious | admitted, see [record](../internal-docs/research/statement-outside-transaction-rule-admission-2026-12-05.md) |
| DEVELOP-6622 | `database-pool-cap-unset` | restriction | admitted, see [record](../internal-docs/research/database-pool-cap-unset-rule-admission-2026-12-05.md) |
| DEVELOP-6615 | `json-number-precision-loss` | nursery | admitted, see [record](../internal-docs/research/json-number-precision-loss-rule-admission-2026-12-05.md) |
| DEVELOP-6615 | `promoted-json-marshaler` | suspicious | admitted, see [record](../internal-docs/research/promoted-json-marshaler-rule-admission-2026-12-05.md) |
| DEVELOP-6615 | `ineffective-array-omitempty` | suspicious | admitted, see [record](../internal-docs/research/ineffective-array-omitempty-rule-admission-2026-12-05.md) |
| DEVELOP-6629 | `distinct-on-without-order-by` | suspicious | admitted, see [record](../internal-docs/research/distinct-on-without-order-by-rule-admission-2026-12-05.md) |
| DEVELOP-6629 | `unordered-aggregate` | restriction | admitted, see [record](../internal-docs/research/unordered-aggregate-rule-admission-2026-12-05.md) |
| DEVELOP-6629 | `window-without-order` | suspicious | admitted, see [record](../internal-docs/research/window-without-order-rule-admission-2026-12-05.md) |
| DEVELOP-6629 | `unordered-row-numbering` | restriction | admitted, see [record](../internal-docs/research/unordered-row-numbering-rule-admission-2026-12-06.md) |
| DEVELOP-6629 | `unordered-paging` | suspicious | admitted, see [record](../internal-docs/research/unordered-paging-rule-admission-2026-12-06.md) |
| DEVELOP-6629 | `unordered-limit` | restriction | admitted, see [record](../internal-docs/research/unordered-limit-rule-admission-2026-12-06.md) |
| DEVELOP-6629 | `paging-order-without-tiebreaker` | restriction | admitted, see [record](../internal-docs/research/paging-order-without-tiebreaker-rule-admission-2026-12-06.md) |
| DEVELOP-6629 | `select-star-by-position` | suspicious | admitted, see [record](../internal-docs/research/select-star-by-position-rule-admission-2026-12-05.md) |
| DEVELOP-6629 | `offset-paging` | restriction | admitted, see [record](../internal-docs/research/offset-paging-rule-admission-2026-12-05.md) |
| DEVELOP-6629 | `unscoped-delete-update` | suspicious | admitted, see [record](../internal-docs/research/unscoped-delete-update-rule-admission-2026-12-05.md) |
| DEVELOP-6629 | `always-true-filter` | suspicious | admitted, see [record](../internal-docs/research/always-true-filter-rule-admission-2026-12-05.md) |
| DEVELOP-6606 | `unwrapped-error-format` | restriction | admitted, see [record](../internal-docs/research/unwrapped-error-format-rule-admission-2026-12-05.md) |
| DEVELOP-6606 | `unwrapped-error-cause` | restriction | admitted, see [record](../internal-docs/research/unwrapped-error-cause-rule-admission-2026-12-05.md) |
| DEVELOP-6606 | `dropped-context-cancellation` | restriction | admitted, see [record](../internal-docs/research/dropped-context-cancellation-rule-admission-2026-12-05.md) |
| DEVELOP-6620 | `sentinel-error-comparison` | restriction | admitted, see [record](../internal-docs/research/sentinel-error-comparison-rule-admission-2026-12-05.md) |
| DEVELOP-6607 | `persisted-iota-enum` | restriction | admitted, see [record](../internal-docs/research/persisted-iota-enum-rule-admission-2026-12-06.md) |
| DEVELOP-6607 | `map-order-hash` | suspicious | admitted, see [record](../internal-docs/research/map-order-output-rule-admission-2026-12-06.md) |
| DEVELOP-6607 | `map-order-output` | restriction | admitted, see [record](../internal-docs/research/map-order-output-rule-admission-2026-12-06.md) |
| DEVELOP-6607 | changed struct tags | none | split into DEVELOP-6655, see [design](../internal-docs/research/changed-struct-tag-rule-admission-2026-12-06.md) |
| DEVELOP-6655 | `changed-wire-tag` | correctness | admitted, see [record](../internal-docs/research/changed-wire-tag-rule-admission-2026-12-06.md) |
| DEVELOP-6655 | `changed-wire-type` | suspicious | admitted, see [record](../internal-docs/research/changed-wire-tag-rule-admission-2026-12-06.md) |
| DEVELOP-6655 | `wire-contract-out-of-date` | restriction | admitted, see [record](../internal-docs/research/changed-wire-tag-rule-admission-2026-12-06.md) |
| DEVELOP-6624 | `unconditional-message-ack` | restriction | admitted, see [record](../internal-docs/research/unconditional-message-ack-rule-admission-2026-12-06.md) |
| DEVELOP-6624 | `ack-before-effects` | restriction | admitted, see [record](../internal-docs/research/ack-before-effects-rule-admission-2026-12-06.md) |
| DEVELOP-6624 | `unbounded-message-requeue` | none | rejected, see [record](../internal-docs/research/unbounded-message-requeue-rule-admission-2026-12-06.md) |
| DEVELOP-6624 | `resilience/idempotent-consumer` | policy | admitted, see [record](../internal-docs/research/idempotent-consumer-rule-admission-2026-12-06.md) |
| DEVELOP-6367 | `resilience/classified-adapter-error` | policy | admitted, see [record](../internal-docs/research/classified-adapter-error-rule-admission-2026-12-06.md) |
| DEVELOP-6711 | `missing-enum-switch-case` options `explicit-exhaustive-switch`, `default-case-required` and `package-scope-only` | restriction | admitted, see [record](../internal-docs/research/exhaustive-switch-modes-admission-2026-12-06.md) |
| DEVELOP-6711 | `unused-identifier` option `report-type-parameters` | restriction | admitted, see [record](../internal-docs/research/unused-type-parameters-option-admission-2026-12-06.md) |
| DEVELOP-6365 | `domain/constructor-only` | policy | admitted, see [record](../internal-docs/research/constructor-only-rule-admission-2026-12-06.md) |
| DEVELOP-6620 | `error-type-assertion` | restriction | admitted, see [record](../internal-docs/research/error-type-assertion-rule-admission-2026-12-05.md) |
| DEVELOP-6605 | `unbounded-retry` | restriction | admitted, see [record](../internal-docs/research/unbounded-retry-rule-admission-2026-12-06.md) |
| DEVELOP-6605 | `retry-without-backoff` | restriction | admitted, see [record](../internal-docs/research/retry-without-backoff-rule-admission-2026-12-06.md) |
| DEVELOP-6605 | `non-idempotent-retry` | restriction | admitted, see [record](../internal-docs/research/non-idempotent-retry-rule-admission-2026-12-06.md) |
| DEVELOP-6605 | `idempotency-key-per-attempt` | suspicious | admitted, see [record](../internal-docs/research/idempotency-key-per-attempt-rule-admission-2026-12-06.md) |
| DEVELOP-6605 | `retry-on-client-error` | restriction | admitted, see [record](../internal-docs/research/retry-on-client-error-rule-admission-2026-12-06.md) |
| DEVELOP-6605 | retries of errors classified as permanent | restriction | deferred to DEVELOP-6367, see [record](../internal-docs/research/retry-permanent-error-rule-admission-2026-12-06.md) |
| DEVELOP-6630 | `pgx-batch-not-closed` | correctness | admitted, see [record](../internal-docs/research/pgx-batch-not-closed-rule-admission-2026-12-05.md) |
| DEVELOP-6630 | `pgx-batch-result-count` | correctness | admitted, see [record](../internal-docs/research/pgx-batch-result-count-rule-admission-2026-12-05.md) |
| DEVELOP-6630 | `sql-placeholder-mismatch` | correctness | admitted, see [record](../internal-docs/research/sql-placeholder-mismatch-rule-admission-2026-12-05.md) |
| DEVELOP-6630 | `sql-multi-statement-arguments` | correctness | admitted, see [record](../internal-docs/research/sql-multi-statement-arguments-rule-admission-2026-12-05.md) |
| DEVELOP-6626 | `partial-read` | suspicious | admitted, see [record](../internal-docs/research/partial-read-rule-admission-2026-12-06.md) |
| DEVELOP-6626 | `read-error-before-data` | suspicious | admitted, see [record](../internal-docs/research/read-error-before-data-rule-admission-2026-12-06.md) |
| DEVELOP-6626 | `bufio-reader-in-loop` | suspicious | admitted, see [record](../internal-docs/research/bufio-reader-in-loop-rule-admission-2026-12-06.md) |
| DEVELOP-6619 | `unchecked-file-close` | suspicious | admitted, see [record](../internal-docs/research/unchecked-file-close-rule-admission-2026-12-06.md) |
| DEVELOP-6619 | `in-place-file-rewrite` | restriction | admitted, see [record](../internal-docs/research/in-place-file-rewrite-rule-admission-2026-12-06.md) |
| DEVELOP-6627 | `missing-root-cas` | restriction | admitted, see [record](../internal-docs/research/missing-root-cas-rule-admission-2026-12-06.md) |
| DEVELOP-6623 | `exec-output-after-redirect` | correctness | admitted, see [record](../internal-docs/research/exec-output-after-redirect-rule-admission-2026-12-06.md) |
| DEVELOP-6623 | `exec-env-replaced` | restriction | admitted, see [record](../internal-docs/research/exec-env-replaced-rule-admission-2026-12-06.md) |
| DEVELOP-6627 | `loopback-listen-address` | restriction | admitted, see [record](../internal-docs/research/loopback-listen-address-rule-admission-2026-12-06.md) |
| DEVELOP-6627 | `relative-path-in-service` | restriction | admitted, see [record](../internal-docs/research/relative-path-in-service-rule-admission-2026-12-06.md) |
| DEVELOP-6623 | `exec-start-not-waited` | restriction | admitted, see [record](../internal-docs/research/exec-start-not-waited-rule-admission-2026-12-06.md) |
| DEVELOP-6623 | `exec-cmd-reused` | correctness | admitted, see [record](../internal-docs/research/exec-cmd-reused-rule-admission-2026-12-06.md) |
| DEVELOP-6625 | `subtest-stops-parent` | suspicious | admitted, see [record](../internal-docs/research/subtest-stops-parent-rule-admission-2026-12-06.md) |
| DEVELOP-6625 | `subtest-uses-parent-test` | restriction | admitted, see [record](../internal-docs/research/subtest-stops-parent-rule-admission-2026-12-06.md) |
| DEVELOP-6625 | `defer-before-parallel-subtests` | suspicious | admitted, see [record](../internal-docs/research/defer-before-parallel-subtests-rule-admission-2026-12-06.md) |
| DEVELOP-6625 | `parallel-test-mutates-process-state` | suspicious | admitted, see [record](../internal-docs/research/parallel-test-mutates-process-state-rule-admission-2026-12-06.md) |
| DEVELOP-6625 | `parallel-test-assigns-package-variable` | restriction | admitted, see [record](../internal-docs/research/parallel-test-mutates-process-state-rule-admission-2026-12-06.md) |
| DEVELOP-6627 | `embed-drops-dotfiles` | restriction | admitted, see [record](../internal-docs/research/embed-drops-dotfiles-rule-admission-2026-12-06.md) |
| DEVELOP-6627 | `local-module-replace` | restriction | admitted, see [record](../internal-docs/research/local-module-replace-rule-admission-2026-12-06.md) |
| DEVELOP-6710 | `errgroup-without-limit` (sync.WaitGroup.Go) | restriction | extended, see [record](../internal-docs/research/errgroup-without-limit-rule-admission-2026-12-05.md#waitgroupgo-2026-12-06) |
| DEVELOP-6710 | `fresh-error-comparison` | correctness | admitted, see [record](../internal-docs/research/fresh-error-comparison-rule-admission-2026-12-06.md) |
| DEVELOP-6710 | `month-as-minutes-layout` | suspicious | admitted, see [record](../internal-docs/research/month-as-minutes-layout-rule-admission-2026-12-06.md) |
| DEVELOP-6739 | `hardcoded-credential` | restriction | admitted, see [record](../internal-docs/research/hardcoded-credential-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `command-injection` | restriction | admitted, see [record](../internal-docs/research/gosec-taint-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `request-forgery` | restriction | admitted, see [record](../internal-docs/research/gosec-taint-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `conflicting-framing-headers` | restriction | admitted, see [record](../internal-docs/research/gosec-http-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `redirect-header-propagation` | suspicious | admitted, see [record](../internal-docs/research/gosec-http-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `cross-origin-bypass-pattern` | suspicious | admitted, see [record](../internal-docs/research/gosec-http-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `insecure-cookie` | restriction | admitted, see [record](../internal-docs/research/gosec-http-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `listen-all-interfaces` | restriction | admitted, see [record](../internal-docs/research/gosec-filesystem-network-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `http-dir-root` | restriction | admitted, see [record](../internal-docs/research/gosec-filesystem-network-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `predictable-temp-file` | restriction | admitted, see [record](../internal-docs/research/gosec-filesystem-network-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `walk-path-race` | restriction | admitted, see [record](../internal-docs/research/gosec-filesystem-network-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `ssh-insecure-host-key` | suspicious | admitted, see [record](../internal-docs/research/gosec-ssh-tls-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `ssh-stateful-public-key-callback` | suspicious | admitted, see [record](../internal-docs/research/gosec-ssh-tls-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `tls-verify-peer-resumption` | suspicious | admitted, see [record](../internal-docs/research/gosec-ssh-tls-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `weak-rsa-key` | suspicious | admitted, see [record](../internal-docs/research/gosec-crypto-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `weak-cipher` | suspicious | admitted, see [record](../internal-docs/research/gosec-crypto-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `weak-legacy-hash` | suspicious | admitted, see [record](../internal-docs/research/gosec-crypto-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `tls-weak-version` | suspicious | admitted, see [record](../internal-docs/research/gosec-crypto-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `tls-weak-cipher-suite` | suspicious | admitted, see [record](../internal-docs/research/gosec-crypto-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | `weak-crypto-import` | restriction | admitted, see [record](../internal-docs/research/gosec-crypto-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | gosec G402 `PreferServerCipherSuites` | none | rejected, see [record](../internal-docs/research/gosec-crypto-rule-admission-2026-12-07.md) |
| DEVELOP-6739 | gosec G504 `net/http/cgi` import | none | rejected, see [record](../internal-docs/research/gosec-crypto-rule-admission-2026-12-07.md) |
| DEVELOP-6740 | `callee-drops-context` | restriction | admitted, see [record](../internal-docs/research/callee-drops-context-rule-admission-2026-12-07.md) |
| DEVELOP-6748 | `block-padding` | restriction | admitted, see [record](../internal-docs/research/block-padding-rule-admission-2026-12-07.md) |
| DEVELOP-6748 | `comment-sentence-end` | pedantic | admitted, see [record](../internal-docs/research/comment-sentence-end-rule-admission-2026-12-07.md) |
| DEVELOP-6748 | `misspelled-word` | pedantic | admitted, see [record](../internal-docs/research/misspelled-word-rule-admission-2026-12-07.md) |
| DEVELOP-6748 | `preallocatable-slice` | performance | admitted, see [record](../internal-docs/research/preallocatable-slice-rule-admission-2026-12-07.md) |
| DEVELOP-6748 | `http-status-literal` (response status sites) | style | extended, see [record](../internal-docs/research/http-status-literal-rule-admission-2026-12-04.md#response-status-sites-2026-12-07) |
| DEVELOP-6748 | `http-method-literal` | style | admitted, see [record](../internal-docs/research/http-method-literal-rule-admission-2026-12-07.md) |
| DEVELOP-6748 | `sprintf-for-conversion` | performance | admitted, see [record](../internal-docs/research/sprintf-for-conversion-rule-admission-2026-12-07.md) |
| DEVELOP-6748 | `sprintf-concatenation` | restriction | admitted, see [record](../internal-docs/research/sprintf-concatenation-rule-admission-2026-12-07.md) |
| DEVELOP-6748 | `string-concat-in-loop` | performance | admitted, see [record](../internal-docs/research/string-concat-in-loop-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `temporary-variable-swap` | style | admitted, see [record](../internal-docs/research/temporary-variable-swap-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `regexp-compile-constant` | style | admitted, see [record](../internal-docs/research/regexp-compile-constant-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `wrapper-function` | style | admitted, see [record](../internal-docs/research/wrapper-function-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `capitalized-local-name` | style | admitted, see [record](../internal-docs/research/capitalized-local-name-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `comment-missing-space` | style | admitted, see [record](../internal-docs/research/comment-missing-space-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `flag-dereferenced-at-definition` | suspicious | admitted, see [record](../internal-docs/research/flag-dereferenced-at-definition-rule-admission-2026-12-07.md) |
| DEVELOP-6745 | `append-to-nonzero-length-make` | suspicious | admitted, see [record](../internal-docs/research/append-to-nonzero-length-make-rule-admission-2026-12-07.md) |
| DEVELOP-6745 | `variadic-any-slice-not-spread` | suspicious | admitted, see [record](../internal-docs/research/variadic-any-slice-not-spread-rule-admission-2026-12-07.md) |
| DEVELOP-6745 | `slog-mixed-arguments` | style | admitted, see [record](../internal-docs/research/slog-mixed-arguments-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `index-at-length` | suspicious | admitted, see [record](../internal-docs/research/index-at-length-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `duplicate-call-argument` | suspicious | admitted, see [record](../internal-docs/research/duplicate-call-argument-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `suspicious-map-literal-key` | suspicious | admitted, see [record](../internal-docs/research/suspicious-map-literal-key-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `invalid-flag-name` | suspicious | admitted, see [record](../internal-docs/research/invalid-flag-name-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `verbose-assignment` (gocritic assignOp) | style | admitted, see [record](../internal-docs/research/verbose-assignment-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `nested-else-if` (gocritic elseif) | style | admitted, see [record](../internal-docs/research/nested-else-if-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `if-else-chain` (gocritic ifElseChain) | pedantic | admitted, see [record](../internal-docs/research/if-else-chain-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `single-case-switch` (gocritic singleCaseSwitch) | style | admitted, see [record](../internal-docs/research/single-case-switch-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `switch-true` (gocritic switchTrue) | style | admitted, see [record](../internal-docs/research/switch-true-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `dereferenced-new` (gocritic newDeref) | style | admitted, see [record](../internal-docs/research/dereferenced-new-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `redundant-dereference` (gocritic underef) | style | admitted, see [record](../internal-docs/research/redundant-dereference-rule-admission-2026-12-07.md) |
| DEVELOP-6738 | `malformed-deprecation-notice` (gocritic deprecatedComment) | suspicious | admitted, see [record](../internal-docs/research/malformed-deprecation-notice-rule-admission-2026-12-12.md) |
| DEVELOP-6745 | `untagged-marshaled-field` | restriction | admitted, see [record](../internal-docs/research/untagged-marshaled-field-rule-admission-2026-12-07.md) |
| DEVELOP-6745 | `foreign-package-variable-assignment` | suspicious | admitted, see [record](../internal-docs/research/foreign-package-variable-assignment-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `reversed-search-arguments` | restriction | admitted, see [record](../internal-docs/research/reversed-search-arguments-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `append-result-to-other-slice` | restriction | admitted, see [record](../internal-docs/research/append-result-to-other-slice-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `single-argument-path-join` | suspicious | admitted, see [record](../internal-docs/research/single-argument-path-join-rule-admission-2026-12-07.md) |
| DEVELOP-6746 | `malformed-generated-header` | suspicious | admitted, see [record](../internal-docs/research/malformed-generated-header-rule-admission-2026-12-07.md) |
| DEVELOP-6738 | `duplicate-switch-case` (gocritic dupCase) | suspicious | admitted, see [record](../internal-docs/research/duplicate-switch-case-rule-admission-2026-12-12.md) |
| DEVELOP-7356 | `duplicate-select-case` (gocritic dupCase, select form) | suspicious | admitted, see [record](../internal-docs/research/duplicate-select-case-rule-admission-2026-12-12.md) |
| DEVELOP-6744 | `unused-struct-write` | suspicious | admitted, see [record](../internal-docs/research/unused-struct-write-rule-admission-2026-12-07.md) |
| DEVELOP-6744 | `go-fix-inline` | migration | admitted, see [record](../internal-docs/research/go-fix-inline-rule-admission-2026-12-07.md) |
| DEVELOP-6744 | `deep-equal-errors` | correctness | admitted, see [record](../internal-docs/research/govet-extras-rule-admission-2026-12-07.md) |
| DEVELOP-6744 | `reflect-value-compare` | correctness | admitted, see [record](../internal-docs/research/govet-extras-rule-admission-2026-12-07.md) |
| DEVELOP-6744 | `sentinel-error-comparison` option `report-non-sentinel-comparisons` | restriction | admitted, see [record](../internal-docs/research/non-sentinel-error-comparison-option-admission-2026-12-07.md) |
| DEVELOP-6970 | `unsynchronized-shared-state` | nursery | admitted, see [record](../internal-docs/research/unsynchronized-shared-state-rule-admission-2026-12-09.md) |

## Linter Overlay Catch-Up Queue

The golangci-lint overlays of the private application monorepo enable
revive's default rule set, unparam, and copyloopvar. Each row closes one
gap between those linters and Glippy.

| Ticket | Linter check | Rule | Preset | State |
| --- | --- | --- | --- | --- |
| DEVELOP-6747 | revive `increment-decrement` | `increment-decrement` | style | admitted, see [record](../internal-docs/research/increment-decrement-rule-admission-2026-12-07.md) |
| DEVELOP-6747 | revive `unexported-return` | `unexported-return` | restriction | admitted, see [record](../internal-docs/research/unexported-return-rule-admission-2026-12-07.md) |
| DEVELOP-6747 | revive `exported` stutter check | `package-name-stutter` | restriction | admitted, see [record](../internal-docs/research/package-name-stutter-rule-admission-2026-12-07.md) |
| DEVELOP-6747 | revive `empty-block` | `empty-branch` | pedantic | extended, see [record](../internal-docs/research/pedantic-control-rule-admission-2026-08-15.md#empty-loop-switch-and-plain-blocks-2026-12-07) |
| DEVELOP-6747 | unparam methods, revive `unused-parameter` | `constant-or-unread-parameter` | restriction | extended, see [record](../internal-docs/research/constant-or-unread-parameter-rule-admission-2026-12-04.md#methods-and-exported-functions-2026-12-07) |
| DEVELOP-6747 | revive `var-declaration` zero value | `redundant-type-declaration` | pedantic | extended, see [record](../internal-docs/research/pedantic-control-rule-admission-2026-08-15.md#zero-value-initializers-2026-12-07) |
| DEVELOP-6747 | copyloopvar | `redundant-loop-variable-copy` | style | extended, see [record](../internal-docs/research/redundant-loop-variable-copy-rule-admission-2026-12-04.md#copies-later-in-the-body-2026-12-07) |

## Pending Adoption-Affecting Changes

These changes are on main and MUST ship in a minor release, with
migration guidance in its release notes, under the
[compatibility policy](compatibility-policy.md).

| Ticket | Change | Migration guidance |
| --- | --- | --- |
| DEVELOP-7396 | A member module of a `go.work` workspace keys its baseline, and resolves relative `contract-files` paths, from the go.work directory when the member has no Glippy configuration of its own; see [workspace members](command-reference.md#workspace-members) | Regenerate a baseline that was generated inside a member: its entries now key as `a/x.go` and its configured path resolves beside `go.work`. Write `contract-files` paths relative to the go.work directory, or add a `.glippy.toml` to the member to keep the member as the root |
| DEVELOP-7422 | A member module of a `go.work` workspace without Glippy configuration of its own matches `[[lint.overrides]]` paths from the go.work directory, in `glippy check`, `glippy config show` and the language server, as DEVELOP-7396 does for the baseline; `glippy config show` also looks for that member's baseline beside `go.work`; see [workspace members](command-reference.md#workspace-members) | Rewrite override paths that target such a member relative to the go.work directory, as `a/internal/**` instead of `internal/**`, or add a `.glippy.toml` to the member to keep member-relative paths |
| DEVELOP-6724 | `pooled-value-escape`, `shutdown-with-done-context`, `ineffective-recover` and `case-folded-literal-mismatch` join `correctness`, staying in `suspicious` | The `default` and `recommended` profiles report them; allow a rule with `-A <rule>` while fixing its findings, see each record's promotion section |
| DEVELOP-6723 | `changed-wire-tag`, `changed-wire-type` and `wire-contract-out-of-date` report in generated files, and compare a recorded type that became generic by encoded name instead of reporting it removed | Projects with a wire contract may gain findings in generated files; regenerate the contract with `glippy wire`, baseline them, or turn the rules off for generated paths with `[[lint.overrides]]`, see the admission record's 2026-12-13 update |
| DEVELOP-6723 | `log-and-return-error` also reports an error logged in a branch and returned after it, and its summary changes to "detects errors that are logged and then returned" | Existing configurations may gain findings; remove the log or the return, or suppress a deliberate one with a reason, see the record's 2026-12-12 update |
| DEVELOP-7406 | `log-and-return-error` follows a branch log past an unlabeled `break` that leaves a `switch`, type switch, or `select`, including one in a `switch` or `select` between the log and the return | Existing configurations may gain findings; remove the log or the return, or suppress a deliberate one with a reason, see the record's 2026-12-13 update |
| DEVELOP-6723 | `persisted-iota-enum` also reports iota enums used as JSON map keys whose type has no method that writes them as text | Configurations that select `persisted-iota-enum` may gain findings; give the key type `MarshalText`, or keep the map keyed by a string type, see the record's 2026-12-13 section |
| DEVELOP-6723 | `map-order-hash` also reports a digest after a map loop that resets its buffer for each entry | Configurations that enable `suspicious` may gain findings; sort the keys before the loop, see the record's 2026-12-13 section |
| DEVELOP-6723 | `dropped-context-cancellation` follows aliases of the operation context, such as `c := ctx` and `ctx := r.Context()`, and drops reports on parameters reassigned to a `WithTimeout` or `WithDeadline` budget | Opt-in `restriction` users may see new reports on aliased contexts and lose reports on budget timeouts; fix or suppress the new ones, see the record's aliases and budget timeouts section |
| DEVELOP-7412 | `missing-enum-switch-case` and `missing-enum-map-key` derive the members of an enum reached only through export data from its package's compiled source, so they report the same missing members whichever packages a run selects | Configurations that enable these rules may gain findings for enums of packages reached only through dependencies; add the missing cases or keys, or mark the switch `//exhaustive:ignore`; see the [record's 2026-12-13 section](../internal-docs/research/exhaustive-sum-type-feasibility-2026-12-03.md#members-through-export-data-2026-12-13) |
| DEVELOP-7407 | `dropped-context-cancellation` counts a comparison with `context.Canceled` or `context.DeadlineExceeded`, or `errors.Is` with one as the target, only on the operation context's own `Err()` or `context.Cause`, so a budget timeout mapped to a package error is no longer reported; it may also gain findings on `context.Cause(ctx) != nil` and on a local declared once from `ctx.Err()` or `context.Cause(ctx)` | Opt-in `restriction` users may lose findings; add `ctx.Err() != nil` to the condition to keep a report. For a new finding, return `ctx.Err()` or wrap it with `%w`. See the record's 2026-12-13 section |
| DEVELOP-6723 | `unchecked-writer-error` also reports an interface `Close` or `Flush` whose local receiver is bound only to checked writers, including through same-package helpers and reassignment, and stops reporting package variables bound to a streaming encoder | Configurations that enable `correctness` may gain findings; check the finalizer error, see the interface encoder record's 2026-12-13 section |
| DEVELOP-6723 | `writer-not-finalized` also follows writers returned by same-package helpers that always return a fresh exact constructor result | Configurations that enable `correctness` may gain findings; close the writer on every successful path, see the record's 2026-12-13 section |
| DEVELOP-6723 | `resource-not-closed` no longer reports writers returned by those helpers, which `writer-not-finalized` owns | Configurations that disable `writer-not-finalized` but keep `resource-not-closed` lose these findings; enable `writer-not-finalized` to keep coverage |
| DEVELOP-7123 | Project contracts accept `non-nil-beside` on a function, stating a result is not nil beside a named sentinel error | Contract files that use it fail strict loading on earlier glippy versions; add it only after upgrading, see the project contracts spec |

## Sound Linter Port Queue

These golangci-lint checks are sound, but the private application
monorepo does not enable them. Each row ports one of them or records the
Glippy rule that already covers it.

| Ticket | Linter check | Rule | Preset | State |
| --- | --- | --- | --- | --- |
| DEVELOP-6751 | spancheck (End) | `span-not-ended` | suspicious | admitted, see [record](../internal-docs/research/span-not-ended-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | sqlclosecheck | `resource-not-closed` | suspicious | already covered: it reports `database/sql` Rows and Stmt not closed on every path, see [record](../internal-docs/research/iota-mixed-const-group-rule-admission-2026-12-12.md#sqlclosecheck) |
| DEVELOP-6751 | iotamixing | `iota-mixed-const-group` | suspicious | admitted, see [record](../internal-docs/research/iota-mixed-const-group-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | testifylint expected-actual | `testify-expected-actual` | suspicious | admitted, see [record](../internal-docs/research/testify-expected-actual-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | testifylint go-require, apart from HTTP handlers | `goroutine-test-termination` | suspicious | extended, see [record](../internal-docs/research/goroutine-test-termination-rule-admission-2026-12-04.md#testify-require-in-goroutines-2026-12-12) |
| DEVELOP-6751 | testifylint error-is-as and error-nil, equality form | `testify-error-equality` | suspicious | admitted, see [record](../internal-docs/research/testify-error-equality-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | nilnil | `nil-nil-return` | restriction | already covered: DEVELOP-6714 ported it, see [record](../internal-docs/research/nil-nil-return-rule-admission-2026-12-07.md) |
| DEVELOP-6751 | err113 dynamic errors, returns of exported functions | `dynamic-error-return` | restriction | admitted, see [record](../internal-docs/research/dynamic-error-return-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | paralleltest | `missing-parallel-test` | restriction | admitted, see [record](../internal-docs/research/missing-parallel-test-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | errname, types | `error-type-name` | restriction | admitted, see [record](../internal-docs/research/error-type-name-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | tparallel | `parallel-subtests-without-parallel-parent` | restriction | admitted, see [record](../internal-docs/research/parallel-subtests-without-parallel-parent-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | gocyclo, cyclop | `cyclomatic-complexity` | complexity | admitted, see [record](../internal-docs/research/complexity-metrics-rules-admission-2026-12-12.md) |
| DEVELOP-6751 | gocognit | `cognitive-complexity` | complexity | admitted, see [record](../internal-docs/research/complexity-metrics-rules-admission-2026-12-12.md) |
| DEVELOP-6751 | dupword | `duplicate-word` | restriction | admitted, see [record](../internal-docs/research/duplicate-word-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | maintidx | `maintainability-index` | complexity | admitted, see [record](../internal-docs/research/maintainability-index-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | interfacebloat | `interface-method-count` | complexity | admitted, see [record](../internal-docs/research/interface-method-count-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | goconst | `repeated-string-literal` | restriction | admitted, see [record](../internal-docs/research/repeated-string-literal-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | ireturn | `returns-interface` | restriction | admitted, see [record](../internal-docs/research/returns-interface-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | errchkjson check-error-free-encoding | `json-error-check-unneeded` | restriction | admitted, see [record](../internal-docs/research/json-error-check-unneeded-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | dupl | `duplicate-code-block` | restriction | admitted, see [record](../internal-docs/research/duplicate-code-block-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | loggercheck for logr | `invalid-logr-arguments` | restriction | admitted, see [record](../internal-docs/research/invalid-logr-arguments-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | thelper | `missing-test-helper-call`, `test-helper-shape` | restriction | covered: helpers of any name that never call `Helper`, see [record](../internal-docs/research/missing-test-helper-call-rule-admission-2026-12-07.md), and a late `Helper` call or a misplaced or misnamed testing parameter, see [record](../internal-docs/research/test-helper-shape-rule-admission-2026-12-12.md) |
| DEVELOP-6751 | usetesting | `test-os-call-not-t-method`, `test-context-not-t-context` | restriction, pedantic | covered: Setenv, Chdir, MkdirTemp, CreateTemp and TempDir, see [record](../internal-docs/research/test-os-call-not-t-method-rule-admission-2026-12-07.md), and context.Background and TODO, see [record](../internal-docs/research/test-context-not-t-context-rule-admission-2026-12-04.md) |

## Admission Evidence

Before implementation, each candidate receives its own record under
`internal-docs/research`. That record identifies:

- an observable defect and at least one reviewed real occurrence;
- the compiler and default `go vet` boundary for every supported Go version;
- positive examples and close negative examples;
- the expected false-positive and false-negative boundaries;
- the cheapest representation that satisfies the precision contract;
- behavior for generated files, type errors, suppressions, and source versions;
- fix availability and independent safe, suggestion, or unsafe classification;
- a proportional cost probe; and
- non-mutating dogfood across Glippy plus representative external code.

Candidates without this evidence remain investigations. They are not added as
disabled built-ins merely to advertise future coverage.

## Release Discipline

Rule additions remain independently reviewable. A release may add no rules at
all when the evidence queue is weak. Default-preset changes require the
compatibility process, release notes, before-and-after examples, and fresh
noise measurements. Rule IDs become stable only under the published
[compatibility policy](compatibility-policy.md).

Safe fixes need semantic evidence beyond successful parsing. Suggestion and
unsafe fixes stay separately selectable, and every applied edit continues
through stale-source, conflict, reparse, formatter, reanalysis, and atomic
write validation.

The fixability track now includes `remove-redundant-nil-check` as a safe fix.
It replaces the matched boolean expression with the exact length-comparison
source and withholds edits that would discard comments. The shared coordinator
formats, reanalyzes, validates, and writes the complete result idempotently.
It also includes the `use-format-operand` suggestion for `unnecessary-format`.
That edit retains the constant operand's exact source and comments, while the
coordinator removes a qualified `fmt` import only when the accepted edit makes
its final use unused. The `use-net-ip-equal` suggestion exercises the same
transaction with receiver precedence and fix-owned `bytes` cleanup.

## Explicit Deferrals

The roadmap does not include:

- copying Staticcheck, `go vet`, Oxlint, or another catalog wholesale;
- adding layout lint rules already owned by the formatter;
- enabling types, CFG, or SSA by default to make a rule easier to write;
- unscoped suppressions or a dynamic plugin marketplace;
- reserving public rule IDs before admission; or
- counting experimental or disabled rules as product progress.

The roadmap is revisited when dogfood produces a repeated defect class, a Go
release changes an existing tool boundary, an admitted rule accumulates a
precision problem, or a consumer proposes a rule with complete admission
evidence.
