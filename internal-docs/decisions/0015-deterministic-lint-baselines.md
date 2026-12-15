# 0015: Deterministic Lint Baselines

- Status: accepted
- Date: 2026-08-13

## Context

Composable Clippy-style policy makes strict analysis easy to enable, but an
established repository may have existing findings that cannot be resolved in
one change. Disabling rules or adding source suppressions would also weaken
new-code enforcement. PHPStan baselines demonstrate a useful adoption surface,
but Glippy must preserve exact source identity, deterministic operation, safe fix
selection, and source privacy.

## Decision

Glippy uses a strict JSON baseline with its own schema version. An entry binds an
exact rule ID, stable message key, portable project-relative path, SHA-256 of
the exact diagnostic source span, and occurrence count. Optional reason and
expiry fields are metadata. Absolute offsets and source snippets are excluded.

Baseline application follows source suppression and precedes reporting or fix
selection. A match hides only the counted diagnostic instances. Changed spans
remain visible. Stale and expired entries are findings for analyzed files;
entries outside the current selection remain unexamined. Expiry depends on an
explicit configured cutoff rather than wall-clock time.

`glippy lint --generate-baseline=<path>` generates from visible diagnostics for
one project root and configuration. It cannot run with fixes or JSON output.
Creation and update use the shared rooted, stale-aware, same-directory atomic
filesystem boundary.

Schema-version-1 machine reports gain additive `baselined` and
`baseline_problems` fields. Existing consumers are already required to ignore
unknown fields within that schema version.

## Alternatives

- Rule-wide disablement was rejected because it permits new defects.
- Line-number identity was rejected because harmless movement creates churn
  and offsets are not semantic source identity.
- Message text identity was rejected because wording is not a stable rule
  contract.
- Wall-clock expiry was rejected because identical inputs would produce
  different results on different dates.
- Automatically rewriting the baseline during ordinary lint was rejected
  because non-writing analysis must remain non-mutating.

## Consequences

Repositories can enable strict groups immediately while keeping every changed
or newly introduced finding actionable. Baseline documents are reviewable,
source-free, deterministic, and safely replaceable. Identical diagnostic spans
within one file intentionally aggregate by count, so reducing occurrences
produces a stale count instead of depending on unstable offsets.

## Revisit Trigger

Revisit if multi-root generation, editor-managed baseline actions, or evidence
for a stronger semantic fingerprint is required without sacrificing
determinism or source privacy.

## Amendment: Schema Version 2

- Status: accepted
- Date: 2026-12-07

The revisit trigger fired. Findings reported at a position with no span, as
policy analyzers report them, all hashed the empty span, and repeated span
text in one file, such as two calls to the same function, also shared an
entry. A new finding anywhere in the file could then take the place of a fixed
one without failing the check.

Baseline schema version 2 binds an entry to the finding's enclosing
declaration and its exact source span. A finding without a span uses the
source token that starts at its position. The declaration is a top-level
function, or the type, variable, constant or import specification that holds
the finding, including its doc comment; a position in a grouped declaration
but in no specification belongs to the group. Identical spans now aggregate by
count only within one declaration, and declarations that share a name, such
as several `func init`, share an identity. Message text stays out of the
identity, as the alternatives above require. Movement and edits to other
declarations keep entries, so the identity is still free of offsets.

Glippy keeps applying schema-version-1 documents with their original span
fingerprints, so upgrading changes no result, and generation writes version 2.
Version 1 is deprecated; the compatibility policy's Lint Baselines section
states the terms for this and later schema changes.
