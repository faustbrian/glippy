# Suppressions

Glippy suppressions waive one exact lint rule over one explicit physical source
scope. They do not disable formatting, parser or type errors, configuration
errors, other rules, or every rule at once.

Use a suppression only after confirming the diagnostic and recording why the
exception is necessary. Prefer the narrowest scope that owns the intended
diagnostic.

## Syntax

Suppression directives are exact line comments with no space between `//` and
`glippy:`. Each directive names exactly one registered rule ID.

| Directive | Scope |
| --- | --- |
| `//glippy:ignore rule-id [-- reason]` | Immediately following physical line |
| `//glippy:ignore-line rule-id [-- reason]` | Directive's physical line |
| `//glippy:ignore-start rule-id [-- reason]` | Until the matching range end |
| `//glippy:ignore-end rule-id` | Ends the open range for the same rule |
| `//glippy:ignore-file rule-id [-- reason]` | Complete file; must appear before `package` |

There is no list syntax and no disable-all directive. Use a separate comment
for each waived rule.

Until the next major release, legacy `//gox:` forms from Glippy's former name,
Gox, retain the same scope and suppression behavior but always produce a
deterministic `legacy-directive` finding. Replace the prefix with `//glippy:`; there is no
flag that silently hides this migration finding.

## Examples

Suppress one diagnostic on the following line:

```go
func run(ready bool) {
	for {
		switch {
		case ready:
			//glippy:ignore ineffective-break -- retained for protocol compatibility
			break
		}
	}
}
```

Suppress a diagnostic whose primary location is on the directive's line:

```go
func run(ready bool) {
	for {
		switch {
		case ready:
			break //glippy:ignore-line ineffective-break -- generated decision table
		}
	}
}
```

Suppress one rule within an explicit range:

```go
func run(first, second bool) {
	//glippy:ignore-start ineffective-break -- legacy state machine
	for {
		switch {
		case first:
			break
		}
		switch {
		case second:
			break
		}
	}
	//glippy:ignore-end ineffective-break
}
```

Ranges for the same rule cannot nest. The range end cannot carry a reason;
the matching start owns the waiver metadata.

A file-wide suppression must precede the package clause:

```go
//glippy:ignore-file ineffective-break -- generated compatibility adapter
package adapter
```

## Ownership

A suppression matches only a diagnostic with the same rule ID whose primary
range starts inside the directive's target. Merely overlapping the target is
not sufficient. Matching is also bound to the exact normalized source path and
source digest that produced the diagnostic, so a stale directive index cannot
hide a finding from another file version.

When more than one same-rule directive could own a diagnostic, the first valid
directive in source order owns it. Other matching directives remain unused
unless they suppress a different diagnostic.

Glippy reports every valid `//glippy:` suppression that owns no diagnostic as
unused. This makes obsolete and redundant waivers visible in `lint` and
`check` output. [Staticcheck directives](#staticcheck-directives) are
reported as unused only when `lint.suppressions.report-unused-staticcheck` is
enabled.

## Reasons

`--` separates the rule ID from a human reason:

```go
//glippy:ignore ineffective-break -- required by protocol version 1
```

Reasons are optional by default. A present separator must be followed by a
non-empty reason. Projects can require reasons:

```toml
version = 1

[lint.suppressions]
require-reason = true
```

With this policy, direct scopes and range starts without a reason are invalid
and do not suppress diagnostics. Range ends remain reasonless.

## Expiry

The first reason field can record a calendar expiry:

```go
//glippy:ignore ineffective-break -- expires=2026-09-01 remove after migration
```

The date must be a real `YYYY-MM-DD` date and must be followed by a human
reason. Glippy never reads the wall clock. A project chooses the deterministic
evaluation date in configuration:

```toml
version = 1

[lint.suppressions]
expiry-cutoff = "2026-09-01"
```

A suppression whose expiry is on or before the cutoff is reported as expired
and does not suppress its diagnostic. Omitting `expiry-cutoff` preserves the
structured expiry metadata without deciding that it has expired.

## Staticcheck Directives

Glippy also honours Staticcheck's `//lint:ignore` and `//lint:file-ignore`
directives, so code migrating from Staticcheck keeps its waivers:

```go
//lint:ignore SA4000 comparing a value with itself on purpose
return value == value
```

Each check in the comma-separated list is mapped to the Glippy rules that
report the same defect at the same position, using the table below. Checks match case-insensitively and may be
glob patterns such as `SA40*`, as in Staticcheck. Checks without a Glippy rule
are ignored.

| Directive | Scope |
| --- | --- |
| `//lint:ignore CHECKS reason` | The line on which the code it annotates starts |
| `//lint:file-ignore CHECKS reason` anywhere in a file | Complete file |

As in Staticcheck, a directive annotates the syntax node that Go's comment
map associates it with: usually the statement or declaration below it, or the
one it trails. Words are separated by single spaces, and a directive without
a reason is reported as malformed.

By default Glippy never reports a Staticcheck directive as an unused
suppression. A Glippy rule can be narrower than the check it ports, so a
waiver that Staticcheck still needs can own nothing in Glippy, and
Staticcheck reports its own unmatched ignores while it still runs.

Once a project stops running Staticcheck, enable reporting:

```toml
[lint.suppressions]
report-unused-staticcheck = true
```

Glippy then reports each `//lint:ignore` or `//lint:file-ignore` comment once
as unused when none of the rules it maps to owns a diagnostic, and only when
at least one of those rules is selected, as Staticcheck reports only ignores
for enabled checks. A comment counts as used when any of its rules owns a
diagnostic, even one an earlier directive suppressed. Unlike Staticcheck,
this also reports unmatched file directives and check lists with globs or
U1000. A comment that names only checks without a Glippy rule produces no
directive and is never reported. Where a rule is narrower than its check, a waiver for a finding only
Staticcheck made is reported too; remove it or rewrite it as a `//glippy:`
directive, which is also part of the formatter's ownership check.

A `//lint:ignore SA4019` that Staticcheck ties to the `package` line does not
reach `duplicate-build-constraint`, which reports the repeated `// +build`
line, and a `//lint:ignore ST1016` above the first method does not reach
`inconsistent-receiver-name`, which reports each method that differs. Use
`//lint:file-ignore` for those two checks.

A `//lint:ignore U1000` hides only the `unused-identifier` diagnostic on its
line. In Staticcheck it also makes the waived declaration a root, so what only
that declaration uses is not reported; Glippy still reports those and they
need their own waivers.

| Staticcheck check | Glippy rules |
| --- | --- |
| SA1000 | [`invalid-regexp`](lint-rules.md#invalid-regexp) |
| SA1001 | [`invalid-template`](lint-rules.md#invalid-template) |
| SA1002 | [`invalid-time-parse-layout`](lint-rules.md#invalid-time-parse-layout) |
| SA1003 | [`invalid-binary-write`](lint-rules.md#invalid-binary-write) |
| SA1004 | [`time-duration-unit`](lint-rules.md#time-duration-unit) |
| SA1005 | [`exec-command-shell-string`](lint-rules.md#exec-command-shell-string) |
| SA1006 | [`printf-arguments`](lint-rules.md#printf-arguments) |
| SA1007 | [`invalid-url`](lint-rules.md#invalid-url) |
| SA1008 | [`http-canonical-header-key`](lint-rules.md#http-canonical-header-key) |
| SA1010 | [`zero-regexp-match-limit`](lint-rules.md#zero-regexp-match-limit) |
| SA1011 | [`invalid-utf8-cutset`](lint-rules.md#invalid-utf8-cutset) |
| SA1012 | [`nil-context`](lint-rules.md#nil-context) |
| SA1013 | [`swapped-seek-arguments`](lint-rules.md#swapped-seek-arguments) |
| SA1014 | [`invalid-unmarshal-target`](lint-rules.md#invalid-unmarshal-target) |
| SA1016 | [`uncatchable-signal`](lint-rules.md#uncatchable-signal) |
| SA1017 | [`unbuffered-signal-channel`](lint-rules.md#unbuffered-signal-channel) |
| SA1018 | [`zero-replace-count`](lint-rules.md#zero-replace-count) |
| SA1019 | [`deprecated-identifier-use`](lint-rules.md#deprecated-identifier-use) |
| SA1020 | [`invalid-listen-address`](lint-rules.md#invalid-listen-address) |
| SA1021 | [`net-ip-bytes-equal`](lint-rules.md#net-ip-bytes-equal) |
| SA1023 | [`writer-modifies-buffer`](lint-rules.md#writer-modifies-buffer) |
| SA1024 | [`duplicate-cutset-character`](lint-rules.md#duplicate-cutset-character), [`exact-suffix-as-cutset`](lint-rules.md#exact-suffix-as-cutset) |
| SA1025 | [`timer-reset-result`](lint-rules.md#timer-reset-result) |
| SA1026 | [`unsupported-marshal`](lint-rules.md#unsupported-marshal) |
| SA1027 | [`misaligned-atomic-field`](lint-rules.md#misaligned-atomic-field) |
| SA1028 | [`non-slice-sort`](lint-rules.md#non-slice-sort) |
| SA1029 | [`context-key`](lint-rules.md#context-key) |
| SA1030 | [`invalid-strconv-argument`](lint-rules.md#invalid-strconv-argument) |
| SA1031 | [`overlapping-encoder-slices`](lint-rules.md#overlapping-encoder-slices) |
| SA1032 | [`errors-is-arguments`](lint-rules.md#errors-is-arguments) |
| SA2000 | [`waitgroup-misuse`](lint-rules.md#waitgroup-misuse) |
| SA2001 | [`empty-critical-section`](lint-rules.md#empty-critical-section) |
| SA2002 | [`goroutine-test-termination`](lint-rules.md#goroutine-test-termination) |
| SA2003 | [`deferred-lock`](lint-rules.md#deferred-lock) |
| SA3001 | [`benchmark-n-assignment`](lint-rules.md#benchmark-n-assignment) |
| SA4000 | [`identical-operands`](lint-rules.md#identical-operands) |
| SA4001 | [`ineffective-copy`](lint-rules.md#ineffective-copy) |
| SA4003 | [`impossible-comparison`](lint-rules.md#impossible-comparison) |
| SA4004 | [`single-iteration-loop`](lint-rules.md#single-iteration-loop) |
| SA4005 | [`ineffective-value-receiver-assignment`](lint-rules.md#ineffective-value-receiver-assignment) |
| SA4006 | [`ineffective-assignment`](lint-rules.md#ineffective-assignment), [`overwritten-error`](lint-rules.md#overwritten-error) |
| SA4008 | [`loop-condition-unchanged`](lint-rules.md#loop-condition-unchanged) |
| SA4009 | [`overwritten-parameter`](lint-rules.md#overwritten-parameter) |
| SA4010 | [`ignored-append-result`](lint-rules.md#ignored-append-result), [`ineffective-assignment`](lint-rules.md#ineffective-assignment) |
| SA4011 | [`ineffective-break`](lint-rules.md#ineffective-break) |
| SA4012 | [`nan-comparison`](lint-rules.md#nan-comparison) |
| SA4013 | [`double-negation`](lint-rules.md#double-negation) |
| SA4014 | [`duplicate-condition`](lint-rules.md#duplicate-condition) |
| SA4015 | [`pointless-integer-rounding`](lint-rules.md#pointless-integer-rounding) |
| SA4016 | [`ineffective-bitwise-operation`](lint-rules.md#ineffective-bitwise-operation), [`bad-bit-mask`](lint-rules.md#bad-bit-mask) |
| SA4017 | [`discarded-pure-result`](lint-rules.md#discarded-pure-result) |
| SA4018 | [`self-assignment`](lint-rules.md#self-assignment) |
| SA4019 | [`duplicate-build-constraint`](lint-rules.md#duplicate-build-constraint) |
| SA4020 | [`unreachable-type-case`](lint-rules.md#unreachable-type-case) |
| SA4021 | [`append-no-values`](lint-rules.md#append-no-values) |
| SA4022 | [`nilness`](lint-rules.md#nilness) |
| SA4023 | [`impossible-interface-nil-comparison`](lint-rules.md#impossible-interface-nil-comparison) |
| SA4024 | [`tautological-comparison`](lint-rules.md#tautological-comparison) |
| SA4025 | [`literal-division-truncates-to-zero`](lint-rules.md#literal-division-truncates-to-zero), [`integer-division-before-conversion`](lint-rules.md#integer-division-before-conversion) |
| SA4026 | [`constant-negative-zero`](lint-rules.md#constant-negative-zero) |
| SA4027 | [`ineffective-url-query-mutation`](lint-rules.md#ineffective-url-query-mutation) |
| SA4028 | [`modulo-by-one`](lint-rules.md#modulo-by-one) |
| SA4029 | [`ineffective-sort-conversion`](lint-rules.md#ineffective-sort-conversion) |
| SA4030 | [`invalid-random-bound`](lint-rules.md#invalid-random-bound) |
| SA4031 | [`nilness`](lint-rules.md#nilness), [`nil-function-comparison`](lint-rules.md#nil-function-comparison) |
| SA4032 | [`impossible-platform-comparison`](lint-rules.md#impossible-platform-comparison) |
| SA5000 | [`nil-map-write`](lint-rules.md#nil-map-write) |
| SA5001 | [`defer-before-error-check`](lint-rules.md#defer-before-error-check), [`http-response-before-error`](lint-rules.md#http-response-before-error) |
| SA5002 | [`empty-spin-loop`](lint-rules.md#empty-spin-loop) |
| SA5003 | [`defer-in-infinite-loop`](lint-rules.md#defer-in-infinite-loop) |
| SA5004 | [`busy-select-loop`](lint-rules.md#busy-select-loop) |
| SA5005 | [`finalizer-captures-object`](lint-rules.md#finalizer-captures-object) |
| SA5007 | [`infinite-recursion`](lint-rules.md#infinite-recursion) |
| SA5008 | [`invalid-struct-tag`](lint-rules.md#invalid-struct-tag), [`encoding-tag-option`](lint-rules.md#encoding-tag-option) |
| SA5009 | [`printf-arguments`](lint-rules.md#printf-arguments) |
| SA5010 | [`impossible-type-assertion`](lint-rules.md#impossible-type-assertion) |
| SA5012 | [`odd-pair-argument`](lint-rules.md#odd-pair-argument) |
| SA6000 | [`regexp-compile-in-loop`](lint-rules.md#regexp-compile-in-loop) |
| SA6001 | [`map-key-conversion-not-inlined`](lint-rules.md#map-key-conversion-not-inlined) |
| SA6002 | [`sync-pool-non-pointer`](lint-rules.md#sync-pool-non-pointer) |
| SA6003 | [`string-range-rune-conversion`](lint-rules.md#string-range-rune-conversion) |
| SA6005 | [`inefficient-string-comparison`](lint-rules.md#inefficient-string-comparison) |
| SA6006 | [`inefficient-io-string-write`](lint-rules.md#inefficient-io-string-write) |
| SA9001 | [`defer-in-loop`](lint-rules.md#defer-in-loop) |
| SA9002 | [`non-octal-file-mode`](lint-rules.md#non-octal-file-mode) |
| SA9003 | [`empty-branch`](lint-rules.md#empty-branch) |
| SA9004 | [`partially-typed-const-group`](lint-rules.md#partially-typed-const-group) |
| SA9005 | [`marshal-without-exported-fields`](lint-rules.md#marshal-without-exported-fields) |
| SA9006 | [`oversized-shift`](lint-rules.md#oversized-shift) |
| SA9007 | [`dangerous-remove-all`](lint-rules.md#dangerous-remove-all) |
| SA9008 | [`failed-type-assertion-value`](lint-rules.md#failed-type-assertion-value) |
| SA9009 | [`invalid-directive`](lint-rules.md#invalid-directive) |
| SA9010 | [`deferred-function-not-called`](lint-rules.md#deferred-function-not-called) |
| S1000 | [`single-case-select`](lint-rules.md#single-case-select), [`elaborate-sleep`](lint-rules.md#elaborate-sleep) |
| S1001 | [`manual-copy-loop`](lint-rules.md#manual-copy-loop) |
| S1002 | [`redundant-bool-comparison`](lint-rules.md#redundant-bool-comparison) |
| S1003 | [`index-for-contains`](lint-rules.md#index-for-contains) |
| S1004 | [`compare-for-equal`](lint-rules.md#compare-for-equal) |
| S1005 | [`needless-blank-identifier`](lint-rules.md#needless-blank-identifier) |
| S1006 | [`for-true-loop`](lint-rules.md#for-true-loop) |
| S1007 | [`escaped-regexp-literal`](lint-rules.md#escaped-regexp-literal) |
| S1008 | [`if-return-condition`](lint-rules.md#if-return-condition) |
| S1009 | [`redundant-nil-check`](lint-rules.md#redundant-nil-check) |
| S1010 | [`redundant-slice-length`](lint-rules.md#redundant-slice-length) |
| S1011 | [`manual-append-loop`](lint-rules.md#manual-append-loop) |
| S1012 | [`time-since`](lint-rules.md#time-since) |
| S1016 | [`struct-literal-conversion`](lint-rules.md#struct-literal-conversion) |
| S1017 | [`manual-trim`](lint-rules.md#manual-trim) |
| S1018 | [`manual-slide-loop`](lint-rules.md#manual-slide-loop) |
| S1019 | [`redundant-make-argument`](lint-rules.md#redundant-make-argument) |
| S1020 | [`redundant-assertion-nil-check`](lint-rules.md#redundant-assertion-nil-check) |
| S1021 | [`split-declaration-assignment`](lint-rules.md#split-declaration-assignment) |
| S1023 | [`redundant-jump`](lint-rules.md#redundant-jump) |
| S1024 | [`time-until`](lint-rules.md#time-until) |
| S1025 | [`unnecessary-sprintf`](lint-rules.md#unnecessary-sprintf), [`sprintf-of-stringer`](lint-rules.md#sprintf-of-stringer) |
| S1028 | [`errors-new-sprintf`](lint-rules.md#errors-new-sprintf) |
| S1029 | [`string-range-rune-conversion`](lint-rules.md#string-range-rune-conversion) |
| S1030 | [`buffer-string-conversion`](lint-rules.md#buffer-string-conversion) |
| S1031 | [`redundant-range-guard`](lint-rules.md#redundant-range-guard) |
| S1032 | [`sort-wrapper-call`](lint-rules.md#sort-wrapper-call) |
| S1033 | [`redundant-delete-guard`](lint-rules.md#redundant-delete-guard) |
| S1034 | [`type-switch-reassertion`](lint-rules.md#type-switch-reassertion) |
| S1035 | [`redundant-canonical-header-key`](lint-rules.md#redundant-canonical-header-key) |
| S1036 | [`redundant-map-access-guard`](lint-rules.md#redundant-map-access-guard) |
| S1037 | [`elaborate-sleep`](lint-rules.md#elaborate-sleep) |
| S1038 | [`print-of-sprintf`](lint-rules.md#print-of-sprintf) |
| S1039 | [`unnecessary-format`](lint-rules.md#unnecessary-format) |
| S1040 | [`redundant-type-assertion`](lint-rules.md#redundant-type-assertion) |
| ST1005 | [`error-string-format`](lint-rules.md#error-string-format) |
| ST1006 | [`generic-receiver-name`](lint-rules.md#generic-receiver-name) |
| ST1000 | [`package-comment`](lint-rules.md#package-comment) |
| ST1001 | [`dot-import`](lint-rules.md#dot-import) |
| ST1003 | [`identifier-naming`](lint-rules.md#identifier-naming) |
| ST1008 | [`error-not-last-result`](lint-rules.md#error-not-last-result) |
| ST1011 | [`duration-unit-suffix`](lint-rules.md#duration-unit-suffix) |
| ST1012 | [`error-variable-prefix`](lint-rules.md#error-variable-prefix) |
| ST1013 | [`http-status-literal`](lint-rules.md#http-status-literal) |
| ST1015 | [`default-case-position`](lint-rules.md#default-case-position) |
| ST1016 | [`inconsistent-receiver-name`](lint-rules.md#inconsistent-receiver-name) |
| ST1017 | [`yoda-condition`](lint-rules.md#yoda-condition) |
| ST1018 | [`invisible-character-literal`](lint-rules.md#invisible-character-literal) |
| ST1019 | [`duplicate-import`](lint-rules.md#duplicate-import) |
| ST1020 | [`exported-api-documentation`](lint-rules.md#exported-api-documentation) |
| ST1021 | [`exported-api-documentation`](lint-rules.md#exported-api-documentation) |
| ST1022 | [`exported-api-documentation`](lint-rules.md#exported-api-documentation) |
| ST1023 | [`redundant-type-declaration`](lint-rules.md#redundant-type-declaration) |
| U1000 | [`unused-identifier`](lint-rules.md#unused-identifier) |

## Problems And Findings

Glippy reports these suppression problems in source order:

- malformed syntax or a missing rule ID;
- an unknown rule ID;
- a missing required reason;
- an invalid or expired date;
- a file suppression after the package clause;
- a nested same-rule range;
- an unmatched range end; and
- an unclosed range start.

Invalid and expired directives do not hide diagnostics. Visible diagnostics,
suppression problems, and unused suppressions produce the findings exit
category. A valid suppression by itself does not. Under
`lint.fail-on = "error"`, a visible `warn` diagnostic alone does not either,
but suppression problems and unused suppressions still do.

Text output identifies the physical location and problem kind. JSON output
uses the versioned lint or combined-check schema and keeps visible diagnostics,
suppression problems, unused directives, and suppressed counts separate. It
does not expose suppressed diagnostic bodies by default.

## Formatting And Fixes

The formatter preserves suppression comment text and verifies ownership using
physical token relationships. If formatting would move a structurally valid
directive to a different target, Glippy rejects the complete output instead of
returning or writing altered ownership.

Lint fixes use the same source-versioned suppression index. Suppressed
diagnostics are not selected for fixing. Formatting and reanalysis after an
accepted fix must preserve the remaining suppression ownership before any file
replacement succeeds.

See the [lint engine specification](../internal-docs/spec/lint-engine.md) for the normative
ownership contract and the [configuration specification](configuration.md)
for discovery and precedence.
