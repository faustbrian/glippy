# ADR 0024: Target Matrix Merge For Dead-Code Rules

- Status: accepted
- Date: 2026-12-04

## Context And Evidence

ADR 0020 runs package analysis once per `[[analysis.targets]]` entry and
reports the union of the findings. A union is right for a rule that proves a
defect: if one build selection has the defect, the code has it. It is wrong for
a rule that proves an absence. `unused-identifier`, `unreachable-from-main` and
the other dead-code rules report what one selection does not use, so a helper
called only from a `_windows.go` file, a `//go:build integration` file or a
`//go:build cgo` file is reported by every target that excludes that file. A
union then reports live code, and adding targets makes it worse.

The same applies to configuration that names code. An `unreachable-from-main`
root declared only in a Windows file does not resolve on Linux, and the Linux
target reports it as unmatched.

Staticcheck solves this with `-matrix` and `-merge`. It runs once per build
configuration and keeps an unused finding only when every run that saw the
object agrees that it is unused.

## Decision

Each rule's metadata declares its target matrix merge. The default is the
union of ADR 0020, deduplicated by diagnostic identity. A rule that proves an
absence declares intersection, and the matrix keeps one of its findings only
when every target that compiled the finding's file reported it. A file that
only some targets compile is judged by those targets alone, so a helper in a
Windows-only file that Windows never uses is still reported, attributed to the
Windows target.

The intersection keys a finding by its rule, file, range, message and other
diagnostic fields, which identify the declaration the way Staticcheck's object
identity does. It runs on the merged reported and suppressed findings, before
baselines, `--new-from` and the exit policy, so those see the same merged view
a single-target run produces.

A rule may also name message keys for findings about a configured entry. Such a
finding is valid when any target resolves the entry, so the matrix keeps it
only when every target that compiled the finding's package reported it, in any
of the package's files. The finding is then reported once, attributed to all of
those targets, and placed in a file every one of them compiled when such a file
carries it; otherwise it stays in the first file that does.
`unreachable-from-main` uses this for `unmatched-root`.

The rules that intersect are `unused-identifier`, `unreachable-from-main`,
`unused-interface-or-generic`, `constant-or-unread-parameter` and
`unreachable-code`. The last proves that no path reaches a statement, and a
no-return helper can differ between targets. Every new rule that reports an
absence must declare intersection. The rule catalog, `glippy explain` and the
explain JSON report each rule's merge.

Entries in `[lint.policy]` need no merge, because a package or symbol that
matches nothing is ignored rather than reported. Suppressions already merge
this way. A suppression is unused only when no
target used it, so one that waives a finding on a single target stays valid.
Baselines match the merged findings, so an entry for a finding that the merge
drops becomes stale. A matrix baseline generated before this change can hold
such entries, and stale entries fail the run by default; regenerate the
baseline once after upgrading.

Single-target runs and runs without a matrix are unchanged, because a finding
reported by the only target that compiled its file passes the intersection.
Each target keeps its own cache identity under ADR 0020, so a matrix run reuses
every target's cached result.

## Alternatives

- Intersect every rule: rejected because a defect that one target has is real,
  and the union is the established contract.
- Intersect by package rather than file: rejected because a declaration in a
  file that only one target compiles would be dropped whenever another target
  compiles the package, hiding dead platform code.
- Let each rule merge its own facts across targets: rejected because targets
  are analysed independently and cached separately, and the merged view would
  need a second analysis contract.
- Let dead-code rules skip files with build constraints: rejected because it
  hides dead code in those files even when every target agrees.

## Consequences

Dead-code rules can run over a matrix without reporting platform, tag or cgo
code as unused. A finding that some target does not report is dropped silently,
which is the intended trade-off: a matrix reports less dead code than its
noisiest target. A target that fails to analyse contributes nothing and fails
the run, as before.

A package rule can abstain from a package it cannot judge under one target,
and the matrix then judges the rule's findings in that package by the other
targets alone. `unreachable-from-main` abstains under a target that loads no
main package, or none in the package's module, so a Linux target does not
hide what Windows reports when the only main package builds on Windows. The
abstentions are cached with the target's findings, so cached and uncached
runs agree.

Semantic contracts still resolve per target. A contract symbol that only one
target declares fails the other targets.

## Revisit Trigger

Revisit when a rule needs a merge that is neither union nor intersection, or
when a configured entry other than a reachability root must resolve across
targets.
