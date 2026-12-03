# Clippy Catch-Up Review, 2026-12-03

## Scope

Glippy last reviewed rust-clippy source at
[`095336b`](https://github.com/rust-lang/rust-clippy/commit/095336b1d5511dd5e81cd3922925a48f8777b662)
(2026-08-24), recorded in the
[v0.9 reference refresh](v0.9-reference-refresh-2026-08-25.md). That review
covered lint levels and groups, not new lints, and no research record
itemized the lints added in the Rust 1.99 cycle even though they had merged
before that commit. This review therefore covers:

- the Rust 1.99 changelog (released 2026-10-01, merged by 2026-08-07);
- the Rust 1.100 changelog (released 2026-11-12, merged by 2026-09-17);
- all 73 pull requests merged to rust-clippy `master` after the 1.100 cut,
  which will ship as Rust 1.101; and
- a lint-to-group diff of `declare_clippy_lint!` declarations between
  `095336b` and current `main`
  [`3de4326`](https://github.com/rust-lang/rust-clippy/commit/3de432653c83ad8aafdd320e2754d2d6f54e40cb)
  (2026-12-02), plus the `deprecated_lints.rs` diff over the same range.

Glippy now tracks rust-clippy `main` at `3de4326`, which is Rust 1.100 stable
plus the unreleased 1.101 cycle.

The declaration diff found 10 new lints, one rename with a group move, and no
other group moves or deprecations. The catalog grew from 831 to 841 lints.

## Dispositions

| Disposition | Items |
| --- | ---: |
| Ported | 0 |
| Planned | 11 |
| Already covered | 2 |
| Not applicable to Go | 94 |
| Total | 107 |

Nothing is ported in this review. Implementation follows after the policy
group consolidation (ADR 0023), one rule per pull request, at the ordinary
[admission bar](../rule-roadmap.md#admission-evidence).

Coverage was checked against Glippy's catalog in
[lint rules](../lint-rules.md), `go vet` with all analyzers except
`fieldalignment` and `shadow`, Staticcheck, and the golangci-lint linters that
`shipitfi/mono` enables in `tools/go/golangci.yml`: `bodyclose`,
`contextcheck`, `errcheck`, `errorlint`, `exhaustive`, `gochecksumtype`,
`gosec`, `govet`, `ineffassign`, `noctx`, `nolintlint`, `staticcheck`,
`unused`, and `wrapcheck`.

## Catalog Changes

| Clippy lint | Release, group | Disposition | Reason |
| --- | --- | --- | --- |
| `assert_is_empty` | 1.99, pedantic | Planned | Go tests often write `if len(x) != 0 { t.Fatal("...") }`, which hides the unexpected contents. Candidate `test-failure-omits-value`. |
| `nonnull_unchecked_on_box_ptr` | 1.99, complexity | Not applicable | Rust raw pointers and `Box` have no Go counterpart. |
| `block_scrutinee` | 1.99, suspicious | Not applicable | Concerns Rust temporary drop order in block scrutinees; Go has no destructors. |
| `definition_in_module_root` | 1.99, restriction | Not applicable | `mod.rs` layout policy; Go packages have no module root file. |
| `rest_pattern_accessible_field` | 1.99, restriction | Not applicable | Rust struct patterns; Go has no destructuring. |
| `unnecessary_rest_pattern` | 1.99, restriction | Not applicable | Rust struct patterns; Go has no destructuring. |
| `manual_bit_width` | 1.99, pedantic | Planned | `64 - bits.LeadingZeros64(x)` is `bits.Len64(x)`. Candidate `manual-bit-length`. |
| `mismatched_bit_width_type` | 1.99, suspicious | Planned | `32 - bits.LeadingZeros64(x)` mixes widths and is a likely defect. Candidate `mismatched-bit-width`. |
| `option_zip_none` | 1.100, suspicious | Not applicable | `Option::zip`; Go has no option type. |
| `needless_nonzero_get` | 1.100, complexity | Not applicable | Rust `NonZero` wrappers. |
| `bufreader_stdin` | 1.101, pedantic | Not applicable | `os.Stdin` is unbuffered, and `bufio.NewReaderSize` already returns an existing large enough `*bufio.Reader` instead of double buffering. |
| `deprecated_attributes_without_note` | 1.101, restriction | Planned | A `// Deprecated:` paragraph with no text gives no replacement. Candidate `empty-deprecation-notice`. |
| `deprecated_attributes_without_since` | 1.101, pedantic | Not applicable | Go's deprecation convention has no version field, and module versions already date it. |
| `ifs_as_logical_ops` | 1.101, pedantic | Planned | `if c { return e }; return false` is `return c && e`. Candidate `if-as-logical-operator`. |
| `must_use_without_reason` | 1.101, restriction | Not applicable | Go has no attributes. Glippy's `must-use-result` contracts are configuration, and a reason field would be a schema change, not a lint. |
| `new_instead_of_clear` | 1.101, perf | Not applicable | `m = make(map[K]V)` and `clear(m)` differ when the old map is still aliased, so the rewrite is unsafe in Go. The prototype found no reassignment of a live map that `clear` could replace. |
| `try_from_instead_of_from_str` | 1.101, style | Not applicable | Rust trait choice; Go has no conversion traits. |
| `undocumented_may_panic_call` | 1.101, pedantic | Planned | Restriction-style policy that runtime calls to configured `Must*` functions carry a justification comment. Candidate `undocumented-must-call`. |
| `unnecessary_as_slice` | 1.101, complexity | Planned | `s[:]` on a value that is already a slice is a no-op. Candidate `redundant-full-slice`; needs types because arrays are the common, valid case. |
| `unnecessary_box_pin` | 1.101, perf | Not applicable | Rust pinning. |
| `large_stack_frames` renamed to `large_unopt_stack_frames`, nursery to suspicious | 1.101 | Not applicable | Glippy has no stack-frame rule; Go stacks grow dynamically. |

## Behavior Changes To Existing Lints

Glippy mirrors few of these lints. Each item is listed once; the two 1.100
items that were backported again after the cut (#17731 and #17752) are not
counted twice.

### Planned or covered

| Clippy change | Disposition | Reason |
| --- | --- | --- |
| `regex_creation_in_loops` skips code paths that break out of the loop (1.100) | Planned | Glippy's `regexp-compile-in-loop` still reports a helper call on a path that leaves the loop and therefore runs at most once. Candidate precision change, fixture-backed. |
| `match_str_case` handles or-patterns (#17759) | Planned | Glippy has no counterpart. `switch strings.ToLower(x) { case "Foo": }` can never match. Candidate `case-folded-literal-mismatch`. |
| `imprecise_flops` suggests `hypot` (1.100) | Planned | `math.Sqrt(x*x + y*y)` overflows where `math.Hypot` does not. Candidate `manual-hypot`. |
| `approx_constant` adds `EULER_GAMMA` and `GOLDEN_RATIO` (1.99) | Planned | Glippy has no counterpart; truncated `3.14159` style literals can use `math.Pi`, `math.E`, `math.Phi`. Candidate `approximate-math-constant`. |
| `needless_bool` lints the early-return guard form (1.100) | Covered | Staticcheck S1008 reports `if c { return true }; return false`. |
| `useless_conversion` skips derived code (1.100) | Covered | Go has no derives; Glippy's `unnecessary-conversion` already excludes generated files. |

### Not applicable

Each of these concerns Rust-only syntax, types, attributes, macros, Cargo, or
compiler crashes, or a lint Glippy does not mirror and that has no Go defect
class worth a rule:

- Rust 1.99 enhancements (11): `redundant_pattern_matching`,
  `unwrap_or_default`, `clone_on_copy`, `manual_div_ceil` (Go has no
  `div_ceil`), `float_cmp_const` (assertion macro), `duration_suboptimal_units`
  (message text only), `min_ident_chars` (trait naming), `unnecessary_safety_comment`,
  the three endian-bytes lints, `branches_sharing_code` (Go `switch` cases have
  no value, and full duplicates are already `identical-branches`), and the
  `#[must_use]` algorithm change for `double_must_use`,
  `let_underscore_must_use`, and `must_use_candidate` (Glippy's
  `must-use-result` uses explicit contracts).
- Rust 1.99 false-positive, crash, documentation, and performance fixes (9):
  `doc_paragraphs_missing_punctuation`, `multiple_unsafe_ops_per_block`,
  `non_zero_suggestions`, `infinite_loop` in generators,
  `unnecessary_unwrap_unchecked`, the `cargo_common_metadata` link,
  `manual_c_str_literals`, lint page labels, and `nonstandard_macro_braces`.
- Rust 1.100 enhancements (16): `suboptimal_flops` and `manual_swap` in const
  contexts, `unwrap_used` in integration tests, `map_unwrap_or`,
  `unnecessary_self_imports`, `redundant_clone`, `unnecessary_fold`,
  `unnecessary_map_or`, `integer_division_remainder_used` on compound
  assignment, `used_underscore_binding` and `used_underscore_items` (a leading
  underscore is an ordinary Go identifier), `cargo_common_metadata`,
  `doc_markdown`, the `lint_groups_priority` message typo, the
  `nonnull_unchecked_on_box_ptr` suggestion, and `cargo clippy --explain`.
- Rust 1.100 false-positive, crash, and documentation fixes (12): `map_clone`,
  `integer_division_remainder_used` in macros, `needless_pass_by_value`,
  `unused_async_trait_impl`, `double_must_use` and `must_use_unit`,
  `manual_contains`, `let_and_return`, `semicolon_if_nothing_returned`,
  `needless_borrows_for_generic_args`, `large_futures`,
  `unnecessary_rest_pattern`, and the `mixed_read_write_in_expression` link.
- Changes merged after the 1.100 cut (32):
  `arbitrary_source_item_ordering` (#17941), `double_comparisons` suggestion
  parentheses (#17907), `wildcard_imports` (#17898, #17828),
  `missing_const_for_fn` (#17892), `try_from_instead_of_from_str` (#17881,
  #17843), `nonstandard_macro_braces` (#17879), documentation lints in external
  macros (#17866), `useless_attribute` (#17865), `allow_attributes` (#17863),
  `needless_lifetimes` (#17850), `module_name_repetitions` re-exports (#17848),
  `unnecessary_lazy_evaluations` (#17847), the deprecated
  `lint-inconsistent-struct-field-initializers` option (#17841),
  `unconditional_recursion` speed (#17835; Glippy's `infinite-recursion` has its
  own cost budget), `manual_range_patterns` (#17817), `items_after_test_module`
  (#17816), `manual_filter` (#17810), `needless_collect` and
  `double_ended_iterator_last` (#17807), `unnecessary_self_imports` (#17785),
  `swap_ptr_to_ref` (#17777), `from_str_radix_10` (#17715), panic macros as
  macro arguments (#17704; Go has no macros, and `direct-panic` already sees
  every call), `let_unit_value` (#17701), proc-macro documentation lints
  (#17678), `while_let_loop` labels (#17614), `too_long_first_doc_paragraph`
  configuration (#17476), `multiple_unsafe_ops_per_block` (#17457),
  `needless_borrowed_reference` (#17012), `collapsible_match` (#16951),
  `uninlined_format_args` (#16885), `extend_with_drain` (#16778), and
  `manual_is_multiple_of` (#16585).

## Prototype Method

Each candidate was estimated read-only over `shipitfi/mono/apps` and
`~/Developer/golib`: 18,178 Go files with vendor, `testdata`, and generated
files excluded. A throwaway `go/parser` walker matched the syntactic shapes,
with `rg` for the remainder. Neither used type information, so counts are
upper bounds for typed rules, and samples were read by hand where noted. Hits
in `golib` include Glippy's own source.

## Ranked Candidates

Ranking follows the roadmap priorities: precision of admitted rules first,
then correctness, suspicious, and opt-in groups, with hits ordering
candidates within a class. The first three have no current hits, so their
value is preventive; only `test-failure-omits-value` and
`if-as-logical-operator` have measurable yield today.

| Rank | Candidate | Clippy source | Group | Hits | False-positive estimate |
| ---: | --- | --- | --- | --- | --- |
| 1 | `regexp-compile-in-loop` exit-path precision | `regex_creation_in_loops` | performance | 0: the 14 `regexp.Match*` helper calls are all outside loops | Removes reports only; the precision gap is proven by clippy's fixtures, not local code |
| 2 | `case-folded-literal-mismatch` | `match_str_case` | correctness | 0 across 80 `switch strings.ToLower/ToUpper` statements and 6 case-folded `==` comparisons | None expected: a literal that changes under the same case mapping provably never matches |
| 3 | `mismatched-bit-width` | `mismatched_bit_width_type` | suspicious | 0; one `N - bits.LeadingZeros*` site, which uses matching widths | Low; width constants written as expressions need types |
| 4 | `test-failure-omits-value` | `assert_is_empty` | pedantic | 68 in 60 files (12 in mono, 56 in golib) | About 1 in 8 sampled hits guards a secret, such as an ID token, where hiding the value is intended |
| 5 | `if-as-logical-operator` | `ifs_as_logical_ops` | pedantic | 118 short forms (16 `&&`, 102 `\|\|`); 375 negated forms excluded | High readability noise on long guard chains; limit to short conditions and nonnegated forms |
| 6 | `approximate-math-constant` | `approx_constant` | style | 1, in a test, a full-precision pi literal | Low |
| 7 | `manual-bit-length` | `manual_bit_width` | style | 0 | Low |
| 8 | `manual-hypot` | `imprecise_flops` | suspicious | 0 | Low |
| 9 | `redundant-full-slice` | `unnecessary_as_slice` | style | 5,808 syntactic `x[:]`; 24 of 24 sampled were arrays such as digests | Needs types; slice hits are near zero |
| 10 | `empty-deprecation-notice` | `deprecated_attributes_without_note` | pedantic | 0 of 300 `Deprecated:` paragraphs | Low |
| 11 | `undocumented-must-call` | `undocumented_may_panic_call` | restriction | 1,816 `.Must*(` calls, mostly tests and package-level initialization; one production `regexp.MustCompile` with a non-literal argument | High unless limited to function bodies and non-constant arguments |

These names are working labels, not reserved rule IDs. Each candidate still
needs its own admission record before it enters the catalog.
