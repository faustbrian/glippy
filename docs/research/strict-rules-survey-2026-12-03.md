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

Coverage is measured against that floor. Several applications extend it in
their own `.golangci.yml`: `nilerr` runs in checkout, document, forex,
identity, postal, rate, and ship; `forcetypeassert`, `gocritic`, and
`modernize` run in checkout, document, forex, and rate; and `fatcontext` also
runs in identity. Those rows say so, because promoting a linter to the floor
can be cheaper than a port. Golib modules keep their own configurations,
which differ from the floor, so a "covered" claim holds for the applications
only.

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
information. Where the matcher is broader than the rule, the count is an upper
bound; where it is narrower, the row names the shapes it missed and the
count is a lower bound. Hits were sampled and read by hand where noted. "Prod" means non-test files. Module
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
| Field write to a range value copy | Borrow checker | `for _, v := range xs { v.f = 1 }` changes a copy | Range value of struct type assigned and never read | `go vet` `unusedwrite` on the floor | Covered | The 384 syntactic matches are the prototype's noise, not a gap |
| Unsafe and pointer arithmetic | Miri; rustc `unsafe_code` | Undefined behavior through `unsafe` | `unsafe.Pointer` misuse | Policy `security/no-unsafe`; `go vet` `unsafeptr` | Covered | |
| Lifetimes and use after move | Borrow checker | Dangling references and moved values | Not applicable: Go is garbage collected and has no moves. The pooled-value check covers the reuse case that does exist | | | |

### Concurrency and data races

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Mixed atomic and plain access | `Send`/`Sync`; race detector | A field updated with `sync/atomic` and also read or written plainly | Same field object passed as `&x.f` to `atomic` and accessed directly elsewhere in the package | Glippy `atomic-update-assignment` only covers `x = atomic.AddInt64(&x, 1)` | types | 0 prod, 3 test, matched per file by field name, so a lower bound for package scope. Low false positives |
| Goroutine leak on abandoned unbuffered send | Race detector and goleak findings | A goroutine sends on an unbuffered channel that the parent stops reading after `ctx.Done()` or a timeout | `make(chan T)` sent from a `go` closure and received only in a `select` with an escape case | None | types, CFG | 0 prod, 1 test. Low false positives |
| Re-entrant locking | Clang thread safety; gVisor `checklocks` | A method calls another method that locks the same mutex while still holding it, which deadlocks | Lock state at a same-receiver call | Glippy `lock-held-across-blocking-call`, `lock-not-released`; policy `lifecycle/lock-across-call` | CFG, facts | 150 prod by a lock-anywhere heuristic; every sampled hit had released the lock first. Needs Glippy's lock-state CFG; true hits expected to be few |
| Unsynchronized write to captured variable | `Send`/`Sync`; race detector | A goroutine writes a captured variable the parent reads without synchronization | Writes inside `go` and errgroup closures to outer variables | `go vet` `copylocks` for lock copies only | SSA, facts | 5 prod field writes, all sampled synchronized through a channel close or wait; distinct-index slice writes are safe. Static precision is poor; the race detector is the better tool |
| Shared non-thread-safe value | `Send`/`Sync` | `*rand.Rand`, `strings.Builder`, or `bytes.Buffer` shared across goroutines | Known non-thread-safe types captured by more than one goroutine | None | SSA | Not prototyped |
| Context derived in a loop | golangci `fatcontext` | `ctx = context.WithValue(ctx, ...)` in a loop grows the chain every iteration | Reassigning the loop's own context from `context.With*` | `fatcontext` in five applications, not on the floor | types | 0 prod, 84 test. Low false positives |
| WaitGroup, testing goroutine, loop capture, lock copies | rustc, vet | | | `go vet` `waitgroup`, `testinggoroutine`, `copylocks`, `loopclosure`; Glippy `waitgroup-misuse`, `testing-goroutine-call`, `copied-lock`, `loop-capture`, `busy-select-loop` | Covered | |
| Goroutine without a panic boundary | Rust thread panics are contained in the `JoinHandle` | A panic in a `go` closure kills the whole process | `go func` whose body does not start with a deferred recover | Policy goroutine rules cover placement, not recovery | syntax | 58 of 138 prod `go func` closures. High false positives: crashing is often intended |

### Nil and zero values

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Nil returned with nil error | golangci `nilnil`; NilAway | `return nil, nil` from `(*T, error)`, which callers dereference | Exact two-result pointer and error signatures | None | types | 269 prod; sampled hits are deliberate optional values. High false positives |
| Interprocedural nil dereference | NilAway | A possibly nil result dereferenced in another function | Nil facts across calls | Glippy `nilness` with returned nil and error facts; `go vet` `nilness` | facts | Not estimated: NilAway runs advisory for forex and some golib modules, but it was not run here and its baselines were not read. Glippy's fact work already owns this class |
| Typed nil in an interface, nil map writes | rustc (no null) | | | Glippy `typed-nil-error-return`, `nil-map-write`, `impossible-interface-nil-comparison` | Covered | |
| Zero-value construction | rustc `invalid_value` | | | DEVELOP-6365 | Excluded | |

### Error handling

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Swallowed error | golangci `nilerr` | `if err != nil { return nil }` in a function that returns `error` | Exact error-result functions returning only nil after a non-nil check | `nilerr` in seven applications, not in location, mcp, or track | types, CFG | 7 prod: two clean shutdowns on `ctx.Err()`, two already suppressed with `nolint:nilerr`, one test helper, one SCIM audit skip, and one swallowed decryption failure in track. Medium false positives without a reasoned marker |
| Ignored `Close` error on a written file | rustc `unused_must_use`; errcheck | Data loss when closing a written `*os.File` fails | `defer f.Close()` after `os.Create` or a write-mode `os.OpenFile` | Glippy `unchecked-writer-error` and `writer-not-finalized` cover buffered and encoded writers; the floor's errcheck preset excludes `Close` | types, CFG | 7 candidate prod files open a file for writing and defer a `Close`; the 3 read close the written file explicitly and check the error. About 0 |
| Unchecked, unwrapped, and compared errors | errcheck, errorlint, wrapcheck | | | Floor linters; Glippy `discarded-error`, `blank-error-discard`, `shadowed-error`, `overwritten-error`, `nil-error-wrap`, `errors-as-target` | Covered | |
| Result discarded | rustc `unused_must_use`, GHC `-Wunused-do-bind` | | | Glippy `must-use-result`, `unused-result` | Covered | |
| Error classification | | | | DEVELOP-6367 | Excluded | |

### Exhaustiveness and closed sets

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Unchecked type assertion | golangci `forcetypeassert`; clippy `unwrap_used`; GHC `-Wincomplete-uni-patterns` | `v := x.(T)` panics when `x` holds another type | Single-result type assertions outside type switches | `forcetypeassert` in four applications; Glippy `failed-type-assertion-value` covers a different shape | types; SSA taint for the untrusted-input variant | 222 prod and 868 test in assignments; returns and call arguments were not counted, so a lower bound; 121 prod assert JSON-shaped types. Sampled hits mostly follow schema validation or read self-built documents. High false positives unless limited to values decoded from untrusted input |
| Incomplete switch over enums and sealed types | GHC `-Wincomplete-patterns`; rustc exhaustiveness | | | `exhaustive` (switches and maps, default not exhaustive) and `gochecksumtype` | Covered | |
| Unreachable cases | rustc `unreachable_patterns`; GHC `-Woverlapping-patterns` | | | Compiler for duplicate constants; Staticcheck SA4020 for type switches; Glippy `duplicate-condition`, `subsumed-condition` | Covered | |
| Unconditional recursion | rustc `unconditional_recursion` | | | Glippy `infinite-recursion`; Staticcheck SA5007 | Covered | |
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
| Ineffective `omitempty` on structs | serde `skip_serializing_if` | `omitempty` never omits a struct such as `time.Time`, so zero values like `0001-01-01T00:00:00Z` are written | `json` tag `omitempty` on a non-pointer struct field; suggest `omitzero` | The `modernize` `omitzero` analyzer, run by `go fix` since Go 1.26 and enabled in four applications | types | 10 prod for `time.Time` alone; other struct types need types, so a lower bound. Low false positives: the tag is provably ineffective. This concerns encoding existing fields, not the absent, null, and present field type of DEVELOP-6366 |
| `http.Error` without `return` | semgrep handler rules | The handler keeps writing after an error response | `http.Error(...)` not followed by a return, including as the last statement of an `if` body with code after the `if` | None | types, CFG | 0 prod, 1 test. Low false positives |
| Standard library contracts | Staticcheck SA1xxx, `go vet` | | | Glippy standard-library, regexp, time, HTTP, and slog rules; Staticcheck | Covered | |
| Security sinks | semgrep, `gosec` | | | `gosec`; policy `security/sensitive-sink` | Covered | |

### Code smell

| Candidate | Source | Catches | Go mapping | Coverage | Tier | Hits and false positives |
| --- | --- | --- | --- | --- | --- | --- |
| Sleep in tests | semgrep; HLint-style test hygiene | Flaky timing-dependent tests | `time.Sleep` in `_test.go` files | None | types | 258 test sites in 145 files. Medium false positives |
| Simplifications | HLint; gopls modernize | `slices.Contains` loops, `strings.Cut`, `min`/`max` | | Glippy pedantic simplifications and `manual-min-max`; Staticcheck S checks; `modernize` and `gocritic` in four applications | Partly covered; modernize was not run here | |
| Laziness, fusion, and kind warnings | GHC, HLint | | | Not applicable to Go | | |

## Ranked Shortlist

The order is defects prevented in our code per unit of false-positive cost.
The one confirmed defect comes first, then low-noise checks with real hits,
then low-noise preventive checks, then noisier checks whose hits are real
instances of the pattern but whose harm is unconfirmed. A check is left out
when sampled hits were not instances of the pattern at all. The last column
names a cheaper route where a linter already does the job in some
applications. Every item still needs its own admission record.

| Rank | Candidate | Source | Defect class | Estimated hits | Cheaper route |
| ---: | --- | --- | --- | --- | --- |
| 1 | `pooled-value-escape` | Miri use-after-free | Memory and aliasing | 1 prod, confirmed | None |
| 2 | `ineffective-omitempty` | serde field skipping | API misuse | 10 prod, lower bound | `modernize` `omitzero` on the floor |
| 3 | `swallowed-error` | golangci `nilerr` | Error handling | 7 prod, 1 to 2 likely real | `nilerr` on the floor |
| 4 | `read-before-finalize` | clippy `mixed_read_write_in_expression` | Ownership and resource lifetimes | 0 | None |
| 5 | `mixed-atomic-access` | `Send`/`Sync`, race detector | Concurrency | 0 prod, 3 test | None |
| 6 | `abandoned-unbuffered-send` | race detector and goleak findings | Concurrency | 0 prod, 1 test | None |
| 7 | `non-strict-sort-comparator` | Rust 1.81 sort order checks | Exhaustiveness and closed sets | 0 | None |
| 8 | `http-error-without-return` | semgrep handler rules | API misuse | 0 prod, 1 test | None |
| 9 | `context-grows-in-loop` | golangci `fatcontext` | Concurrency | 0 prod, 84 test | `fatcontext` on the floor |
| 10 | `unchecked-split-index` | clippy `indexing_slicing`, GHC incomplete patterns | Numeric safety | about 0 after CFG | None |
| 11 | `string-rune-truncation` | clippy `string_slice` | Numeric safety | 9 prod | None |
| 12 | `query-in-loop` | semgrep performance | Ownership and resource lifetimes | 100 prod | None |
| 13 | `unchecked-type-assertion` on untrusted data | golangci `forcetypeassert`, clippy `unwrap_used` | Exhaustiveness and closed sets | 121 prod JSON-shaped, lower bound | `forcetypeassert` on the floor, without the untrusted-input limit |
| 14 | `sleep-in-test` | semgrep test hygiene | Code smell | 258 test | None |
| 15 | `goroutine-without-recover` | Rust contained thread panics | Concurrency | 58 prod | None |

Not shortlisted, because sampled hits were not instances of the defect:
re-entrant locking (150 heuristic hits, all released before the call),
division by length, `nil, nil` returns, captured goroutine writes, and
inclusive length bounds. Field writes to range copies are covered by `go vet`
`unusedwrite`. The alias checks that need SSA have no estimate yet.

The shortlist does not overlap DEVELOP-6365, 6366, 6367, 6386, or 6381:
none constructs domain values, models JSON field presence on decode,
classifies carrier errors, ports a clippy change already queued, or
duplicates a policy rule.

## Defect Found

The prototype found one real defect, which belongs in its own ticket:
`go-queue`'s `stack` function in `recovery.go` returns `buf.Bytes()` after
deferring `bufferPool.Put(buf)`. Its production callers log caller traces for
fatal log entries, so a concurrent `stack` call can reset and overwrite the
returned bytes and corrupt that trace.
