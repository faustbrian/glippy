# Strict Rules Survey, 2026-12-03

## Goal

Glippy should catch as much of what the Rust compiler rejects as Go allows,
plus the footguns that strict tooling in Rust, Go, and Haskell reports. This
survey lists candidate checks from those tools, maps each to Go, records
existing coverage, estimates hits on our code, and ranks a shortlist. It
implements nothing; each shortlisted check still needs its own admission
record under the [roadmap's admission bar](../rule-roadmap.md#admission-evidence).

Sources surveyed:

- Rust: rustc lints (`unused_must_use`, `unreachable_patterns`,
  `unconditional_recursion`), the borrow checker's aliasing and move rules,
  `Send` and `Sync`, clippy's restriction and pedantic groups, and Miri.
- Go: `go vet`, Staticcheck (SA, S, ST, QF), NilAway, the golangci-lint
  catalog, semgrep's Go rules, and typical race detector findings.
- Haskell: GHC `-Wall`, `-Wincomplete-patterns`, `-Wincomplete-uni-patterns`,
  `-Wname-shadowing`, HLint, and Liquid Haskell refinements.

## Coverage Baseline

A candidate counts as covered when one of these already reports it:

- Glippy's catalog in [lint rules](../lint-rules.md), including the policy
  group from ADR 0023.
- `go vet` with every analyzer except `fieldalignment` and `shadow`, which is
  how the private application monorepo configures it.
- Staticcheck's default SA, S, ST, and QF checks.
- The application monorepo's golangci-lint floor: `bodyclose`,
  `contextcheck`, `errcheck`, `errorlint`, `exhaustive`, `gochecksumtype`,
  `gosec`, `govet`, `ineffassign`, `noctx`, `nolintlint`, `staticcheck`,
  `unused`, and `wrapcheck`. Its `std-error-handling` exclusion preset hides
  unchecked `Close` and `Flush` errors from `errcheck`.

Every application module declares Go 1.27, so per-iteration loop variables
(Go 1.22) and collectable unstopped timers and tickers (Go 1.23) close those
defect classes without a rule.

Already planned elsewhere and excluded from this ranking:

- Constructor bypass and zero-value construction of domain types, including
  `exhaustruct`-style required fields and refinement-typed values:
  DEVELOP-6365.
- Absent, null, and present JSON field states: DEVELOP-6366.
- Carrier error classification: DEVELOP-6367.
- Clippy catch-up ports: DEVELOP-6386 and the
  [clippy catch-up review](clippy-catch-up-2026-12-03.md).
- Policy rules ported from go-analysis: DEVELOP-6381.

## Method

Hits were estimated read-only over the private application monorepo's
applications and the reusable `go-*` modules: 18,178 Go files with vendor,
`testdata`, and generated files excluded. A throwaway `go/parser` walker
matched each syntactic shape, and `rg` covered the rest. Neither used type
information, so counts are upper bounds where a rule needs types. Hits were
sampled and read by hand where noted. "Prod" means non-test files. Module
hits include Glippy's own source.

Analysis tiers use Glippy's names: syntax, types, CFG, SSA, and facts
(interprocedural summaries).

## Candidate Catalog

### Memory and aliasing

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Pooled value escapes its `Put` | Miri use-after-free; borrow checker | A slice or view of a `sync.Pool` object is returned or kept after the object goes back to the pool, so another goroutine can reuse and overwrite it | Exact `sync.Pool.Put(x)`, including deferred, followed by `return x.Bytes()`, `x[:...]`, or later use of `x` | None | types, CFG | 1 prod, confirmed: `go-queue` `recovery.go` defers `bufferPool.Put(buf)` and returns `buf.Bytes()`. Near zero false positives |
| Append through a reslice into another variable | Borrow checker aliasing; gocritic `appendAssign` | `b := append(a[:i], x)` overwrites `a`'s backing array | Exact pattern where the appended slice is a slice expression of a different variable | None | types | 1 syntactic hit, over an array, so 0 real |
| Pointer into slice kept across `append` | Borrow checker | `p := &s[i]; s = append(s, v); p.f = 1` writes to a stale array | Address of an element live across a growing `append` of the same slice | None | SSA | Not prototyped; needs SSA |
| Field write to a range value copy | Borrow checker; Staticcheck SA4005 only covers receivers | `for _, v := range xs { v.f = 1 }` changes a copy | Range value of struct type assigned and never read or stored back | Glippy `ineffective-value-receiver-assignment` covers receivers only | types, SSA | 384 prod syntactic; sampled hits were pointer elements or clone-then-store idioms. High false positives without SSA |
| Unsafe and pointer arithmetic | Miri; rustc `unsafe_code` | Undefined behavior through `unsafe` | `unsafe.Pointer` misuse | Policy `security/no-unsafe`; `go vet` `unsafeptr`; `govet` `atomicalign` | Covered | |
| Lifetimes and use after move | Borrow checker | Dangling references and moved values | Not applicable: Go is garbage collected and has no moves. The pooled-value check covers the reuse case that does exist | | | |

### Concurrency and data races

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Mixed atomic and plain access | `Send`/`Sync`; race detector | A field updated with `sync/atomic` and also read or written plainly | Same field object passed as `&x.f` to `atomic` and accessed directly elsewhere in the package | Glippy `atomic-update-assignment` only covers `x = atomic.AddInt64(&x, 1)` | types | 0 prod, 3 test. Low false positives |
| Goroutine leak on abandoned unbuffered send | Race detector and goleak findings | A goroutine sends on an unbuffered channel that the parent stops reading after `ctx.Done()` or a timeout | `make(chan T)` sent from a `go` closure and received only in a `select` with an escape case | None | types, CFG | 0 prod, 1 test. Low false positives |
| Re-entrant locking | Clang thread safety; gVisor `checklocks` | A method calls another method that locks the same mutex while still holding it, which deadlocks | Lock state at a same-receiver call | Glippy `lock-held-across-blocking-call`, `lock-not-released`; policy `lifecycle/lock-across-call` | CFG, facts | 150 prod by a lock-anywhere heuristic; every sampled hit had released the lock first. Needs Glippy's lock-state CFG; true hits expected to be few |
| Unsynchronized write to captured variable | `Send`/`Sync`; race detector | A goroutine writes a captured variable the parent reads without synchronization | Writes inside `go` and errgroup closures to outer variables | `go vet` `copylocks` for lock copies only | SSA, facts | 5 prod field writes, all sampled synchronized through a channel close or wait; distinct-index slice writes are safe. Static precision is poor; the race detector is the better tool |
| Shared non-thread-safe value | `Send`/`Sync` | `*rand.Rand`, `strings.Builder`, or `bytes.Buffer` shared across goroutines | Known non-thread-safe types captured by more than one goroutine | None | SSA | Not prototyped |
| Context derived in a loop | golangci `fatcontext` | `ctx = context.WithValue(ctx, ...)` in a loop grows the chain every iteration | Reassigning the loop's own context from `context.With*` | None | types | 0 prod, 84 test |
| WaitGroup, testing goroutine, loop capture, lock copies | rustc, vet | | | `go vet` `waitgroup`, `testinggoroutine`, `copylocks`, `loopclosure`; Glippy `waitgroup-misuse`, `testing-goroutine-call`, `copied-lock`, `loop-capture`, `busy-select-loop` | Covered | |
| Goroutine without a panic boundary | Rust thread panics are contained in the `JoinHandle`; semgrep | A panic in a `go` closure kills the whole process | `go func` whose body does not start with a deferred recover | Policy goroutine rules cover placement, not recovery | syntax | 58 of 138 prod `go func` closures. High false positives: crashing is often intended |

### Nil and zero values

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Nil returned with nil error | golangci `nilnil`; NilAway | `return nil, nil` from `(*T, error)`, which callers dereference | Exact two-result pointer and error signatures | None | types | 269 prod; sampled hits are deliberate optional values. High false positives |
| Interprocedural nil dereference | NilAway | A possibly nil result dereferenced in another function | Nil facts across calls | Glippy `nilness` with returned nil and error facts; `go vet` `nilness` | facts | NilAway was not run; Glippy's fact work already owns this class |
| Typed nil in an interface, nil map writes | rustc (no null) | | | Glippy `typed-nil-error-return`, `nil-map-write`, `impossible-interface-nil-comparison` | Covered | |
| Zero-value construction | rustc `invalid_value` | | | DEVELOP-6365 | Excluded | |

### Error handling

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Swallowed error | golangci `nilerr` | `if err != nil { return nil }` in a function that returns `error` | Exact error-result functions returning only nil after a non-nil check | None | types, CFG | 3 prod: one swallowed decryption failure, two deliberate with comments. Low false positives with a reasoned marker |
| Ignored `Close` error on a written file | rustc `unused_must_use`; errcheck | Data loss when closing a written `*os.File` fails | `defer f.Close()` after `os.Create` or a write-mode `os.OpenFile` | Glippy `unchecked-writer-error` and `writer-not-finalized` cover buffered and encoded writers; mono's errcheck preset excludes `Close` | types, CFG | Not counted: the multiline search found none, and the shape needs types |
| Unchecked, unwrapped, and compared errors | errcheck, errorlint, wrapcheck | | | Floor linters; Glippy `discarded-error`, `blank-error-discard`, `shadowed-error`, `overwritten-error`, `nil-error-wrap`, `errors-as-target` | Covered | |
| Result discarded | rustc `unused_must_use`, GHC `-Wunused-do-bind` | | | Glippy `must-use-result`, `unused-result` | Covered | |
| Error classification | | | | DEVELOP-6367 | Excluded | |

### Exhaustiveness and closed sets

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Unchecked type assertion | golangci `forcetypeassert`; clippy `unwrap_used`; GHC `-Wincomplete-uni-patterns` | `v := x.(T)` panics when `x` holds another type | Single-result type assertions outside type switches | Glippy `failed-type-assertion-value` covers a different shape | types, facts | 226 prod, 887 test; 121 prod assert JSON-shaped types. Sampled hits mostly follow schema validation or read self-built documents. High false positives unless limited to values decoded from untrusted input |
| Incomplete switch over enums and sealed types | GHC `-Wincomplete-patterns`; rustc exhaustiveness | | | `exhaustive` (switches and maps, default not exhaustive) and `gochecksumtype` | Covered | |
| Unreachable cases | rustc `unreachable_patterns`; GHC `-Woverlapping-patterns` | | | Compiler for duplicate constants; Staticcheck SA4020 for type switches; Glippy `duplicate-condition`, `subsumed-condition` | Covered | |
| Inconsistent sort comparator | Rust 1.81 sort panics on non-total orders | `sort.Slice` with `<=` breaks strict weak ordering and gives unstable results | Less functions returning `<=` or `>=` | None | syntax, types | 0. Near zero false positives |

### Ownership and resource lifetimes

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Read before finalize in one return | clippy `mixed_read_write_in_expression` | `return buf.Bytes(), w.Close()` reads the buffer before `Close` flushes into it | Same-statement results that read a buffer and finalize its writer, in source order | Glippy `writer-not-finalized` checks that finalization happens, not its order | types | 0. Near zero false positives |
| Closers, HTTP bodies, transactions, rows, cancel functions | Rust `Drop` | | | Glippy `resource-not-closed`, `http-response-body-not-closed`, `sql-transaction-not-completed`, `unchecked-rows-error`, `context-cancel-leak`; `bodyclose`; `go vet` `lostcancel`; policy lifecycle rules | Covered | |
| Query per loop iteration | semgrep performance rules | N+1 database round trips | `database/sql` and pgx query calls inside loops | None | types | 100 prod. Medium false positives: migrations and bounded batches |

### Immutability

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Mutable package state | rustc `static mut` | | | Policy `safety/no-mutable-global` | Covered | |
| Returning internal slices and maps | Rust shared references | Callers mutate an object's internals through a getter | Exported methods returning a receiver's slice or map field | None | types | Not shortlisted: the defensive copy is a design choice, and false positives dominate |
| Shadowing | GHC `-Wname-shadowing` | | | `go vet` `shadow` is disabled on the floor for noise; Glippy `shadowed-error` covers errors | Not applicable beyond errors | |

### Numeric safety

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Narrowing and sign-changing conversions | clippy `cast_possible_truncation`, `cast_sign_loss` | | | `gosec` G115 | Covered | |
| String truncation inside a rune | clippy `string_slice` | `s = s[:n]` can split a multi-byte UTF-8 sequence | Byte slicing a `string` after a length check | None | types | 9 prod; ASCII-only values such as dates are false positives. Medium |
| Unchecked index after split | clippy `indexing_slicing`; GHC `-Wincomplete-uni-patterns`; Liquid Haskell bounds | `strings.Split(s, sep)[1]` panics when the separator is missing | Index above 0 into a `strings.Split`, `SplitN`, or `Fields` result not dominated by a length check | None | types, CFG | 2 direct prod hits, both on known input; 35 variable-based syntactic hits, every sampled one guarded by a length check. Low false positives with CFG; near zero true hits today |
| Division or modulo by a length | Liquid Haskell nonzero divisors | Divide-by-zero panic on an empty slice | `/ len(x)` and `% len(x)` without a dominating nonempty check | None | CFG | 19 prod, mostly fixed-size rings. High false positives |
| Inclusive length bound | clippy `indexing_slicing` | `for i := 0; i <= len(s); i++ { s[i] }` | Loop condition `<= len(s)` indexing `s[i]` | None | syntax | 3 prod, all correct retry or sentinel loops. No true hits |
| Float equality and money floats | clippy `float_cmp` | | | Policy `money/no-float-amount`; Glippy `nan-comparison` | Covered for money; 2 literal comparisons elsewhere | |
| Integer overflow | rustc overflow checks | Go wraps silently | | `gosec` G115 for conversions; arithmetic overflow needs value ranges | Not applicable without range analysis | |

### API misuse

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Ineffective `omitempty` on structs | serde `skip_serializing_if` | `omitempty` never omits a struct such as `time.Time`, so zero values like `0001-01-01T00:00:00Z` are written | `json` tag `omitempty` on a non-pointer struct field; suggest `omitzero` | None | types | 10 prod. Low false positives: the tag is provably ineffective |
| `http.Error` without `return` | semgrep `go.lang.security` handler rules | The handler keeps writing after an error response | `http.Error(...)` not followed by a return | None | syntax, CFG | 0 prod, 1 test. Low false positives |
| Standard library contracts | Staticcheck SA1xxx, `go vet` | | | Glippy standard-library, regexp, time, HTTP, and slog rules; Staticcheck | Covered | |
| Security sinks | semgrep, `gosec` | | | `gosec`; policy `security/sensitive-sink` | Covered | |

### Code smell

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Sleep in tests | semgrep; HLint-style test hygiene | Flaky timing-dependent tests | `time.Sleep` in `_test.go` files | None | syntax | 258 test sites in 145 files. Medium false positives |
| Simplifications | HLint; gopls modernize | `slices.Contains` loops, `strings.Cut`, `min`/`max` | | Glippy pedantic simplifications and `manual-min-max`; Staticcheck S checks | Partly covered; modernize was not run | |
| Laziness, fusion, and kind warnings | GHC, HLint | | | Not applicable to Go | | |

## Ranked Shortlist

The order is defects prevented in our code per unit of false-positive cost.
The one confirmed defect comes first, then low-noise checks with real hits,
then low-noise preventive checks, then noisier checks with real hits. Every
item still needs its own admission record.

| Rank | Candidate | Source | Defect class | Estimated hits |
| ---: | --- | --- | --- | --- |
| 1 | `pooled-value-escape` | Miri use-after-free | Memory and aliasing | 1 prod, confirmed |
| 2 | `ineffective-omitempty` | serde field skipping | API misuse | 10 prod |
| 3 | `swallowed-error` | golangci `nilerr` | Error handling | 3 prod, 1 likely real |
| 4 | `read-before-finalize` | clippy `mixed_read_write_in_expression` | Ownership and resource lifetimes | 0 |
| 5 | `mixed-atomic-access` | `Send`/`Sync`, race detector | Concurrency | 0 prod, 3 test |
| 6 | `abandoned-unbuffered-send` | race detector and goleak findings | Concurrency | 0 prod, 1 test |
| 7 | `non-strict-sort-comparator` | Rust 1.81 sort order checks | Exhaustiveness and closed sets | 0 |
| 8 | `http-error-without-return` | semgrep handler rules | API misuse | 0 prod, 1 test |
| 9 | `unchecked-split-index` | clippy `indexing_slicing`, GHC incomplete patterns | Numeric safety | about 0 after CFG |
| 10 | `string-rune-truncation` | clippy `string_slice` | Numeric safety | 9 prod |
| 11 | `query-in-loop` | semgrep performance | Ownership and resource lifetimes | 100 prod |
| 12 | `reentrant-lock` | Clang thread safety, gVisor `checklocks` | Concurrency | few expected; heuristic 150 all false |
| 13 | `unchecked-type-assertion` on untrusted data | golangci `forcetypeassert`, clippy `unwrap_used` | Exhaustiveness and closed sets | 121 prod upper bound |
| 14 | `sleep-in-test` | semgrep test hygiene | Code smell | 258 test |
| 15 | `goroutine-without-recover` | Rust contained thread panics | Concurrency | 58 prod |

Not shortlisted: range value field writes, division by length, `nil, nil`
returns, captured goroutine writes, and inclusive length bounds, because
sampled hits were almost all false positives, plus `fatcontext` and the
alias-based checks that need SSA before any estimate.

The shortlist does not overlap DEVELOP-6365, 6366, 6367, 6386, or 6381:
none constructs domain values, models JSON field presence, classifies
carrier errors, ports a clippy change already queued, or duplicates a policy
rule.

## Defect Found

The prototype found one real defect, which belongs in its own ticket:
`go-queue`'s `stack` function in `recovery.go` returns `buf.Bytes()` after
deferring `bufferPool.Put(buf)`. The caller keeps a slice that a concurrent
`stack` call can reset and overwrite, so panic stack traces can be corrupted
under concurrency.
