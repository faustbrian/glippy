# Fix Safety Model

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHALL NOT",
"SHOULD", "SHOULD NOT", "RECOMMENDED", "NOT RECOMMENDED", "MAY", and
"OPTIONAL" in this document are to be interpreted as described in BCP 14
[RFC2119] [RFC8174] when, and only when, they appear in all capitals, as shown
here.

[RFC2119]: https://www.rfc-editor.org/rfc/rfc2119
[RFC8174]: https://www.rfc-editor.org/rfc/rfc8174

## Classes

- **Safe:** semantics-preserving under a documented and tested rule contract;
  eligible for ordinary `--fix`.
- **Suggestion:** useful but requiring review; available through explicit
  `--fix-suggestions` selection or editor code action.
- **Unsafe:** capable of changing behavior or public contracts; requires an
  explicit `--fix-unsafe` selection.

Severity and safety are independent. Imported or incompletely audited fixes
MUST NOT default to safe.

The coordinator MUST receive an explicit diagnostic and named-fix selection.
Selecting among multiple named fixes is driver policy and MUST NOT be inferred
from edit order. Ordinary coordination MUST accept safe fixes only. Suggestion
and unsafe fixes MUST require independent explicit authorization.

The ordinary CLI driver selects safe fixes only under `--fix`, suggestions only
under `--fix-suggestions`, and unsafe fixes only under `--fix-unsafe`. The flags
MAY be combined, but one flag MUST NOT implicitly authorize another safety
class. For each diagnostic, the driver selects a fix only when the enabled
classes expose exactly one named alternative. It selects none when no enabled
fix exists. When multiple enabled alternatives exist it MUST select none of
them and MUST report each as rejected with the `ambiguous` reason, because
choosing one is a review decision an editor code action makes, not a
deterministic first-choice policy. The rest of the run proceeds. A finding
MUST offer at most one safe fix; finding validation rejects more as a rule
failure.

## Edit Identity

Every edit MUST identify one physical source file, exact source digest, and
half-open byte range. Replacement bytes are opaque data until the full result
passes validation. Ranges MUST be checked against UTF-8 byte boundaries and the
exact source length when required by the edit contract.

The coordinator MUST refuse a syntactically invalid input file. Lint fixing
MUST NOT become an invalid-source recovery mechanism.

Half-open replacements MAY coexist with insertions at their start or end.
Insertions inside a replacement, overlapping replacements, and multiple
insertions at one byte offset MUST conflict. A conflict in any edit MUST reject
the complete named fix that owns it.

## Coordination Transaction

For one source version, the coordinator MUST:

1. validate source identity, digest, and every range;
2. sort by start, end, stable rule ID, and stable fix name;
3. reject overlapping replacements and incompatible same-offset insertions;
4. report every rejected fix and MUST NOT select a winner silently;
5. apply accepted edits from highest offset to lowest;
6. parse the complete edited result;
7. add an import only when an accepted fix declares its exact path and local
   name, that binding is absent, no accepted fix or source binding conflicts,
   and the insertion preserves existing import comments and groups; under
   the `gofmt` fix formatter the import goes where goimports adds a missing
   import, beside the existing import with the longest shared path prefix;
8. remove an import only when the original source used that exact path and
   local name, accepted edits removed its final selector use, and its physical
   declaration can be deleted without changing another import, unless another
   accepted fix requires that exact binding;
9. format through the selected fix formatter: the canonical formatter by
   default, or `go/format` when `lint.fix-formatter = "gofmt"` or
   `--fix-formatter=gofmt` selects it, rejecting gofmt output that changes
   any comment's text or order or the code a suppression owns;
10. reparse and run normalized syntax, comment, directive, and fix-specific
   validation;
11. recheck the on-disk source identity and digest;
12. replace atomically while preserving permissions where supported; and
13. report diagnostics, coordinator-owned import changes, and fixes left
    unapplied with stable provenance.

Any validation failure or replacement failure before rename MUST preserve the
original file. A post-rename durability failure MAY leave the validated new
content in place and MUST be reported as possibly written. A single-file
transaction MUST NOT claim multi-file atomicity. Multi-file fixes remain
prohibited until recovery from partial filesystem failure has an accepted
design and integration evidence.

The in-memory coordinator MAY apply independent fixes after rejecting every
fix in a conflict group. If the complete edited source does not parse or fails
formatter validation, it MUST reject every otherwise accepted fix and return
the original bytes. Applied and rejected records MUST retain stable rule, fix,
range, and reason provenance.

The disk transaction MUST begin from a validated regular-file snapshot and
MUST recheck identity, digest, permissions, and authorized-root ownership before
replacement. A stale-source result MUST be reported as not written. Any other
replacement error that cannot prove whether rename occurred MUST be reported
as possibly written. Reporters MUST NOT collapse coordinated bytes, confirmed
replacement, and possible replacement into one success state.

Before the first CLI replacement, every selected source MUST load, parse, pass
generated-file policy, and resolve through a non-symlink path inside its
authorized root. For package-aware fixing, a generated file with no selected
fix MAY remain in the read-only package input, but a generated file with any
selected fix MUST cause complete prevalidation to fail before the first write.
Generated source MUST NOT become writable merely because another file in its
package has an eligible fix. After coordination and formatting, syntax-only fixes MUST run
the same enabled syntax analysis against the final source. Typed, CFG, and SSA
fixes MUST run a fresh cache-independent package analysis with the candidate
bound through an exact-path overlay, recover the target file and result from
that load, and reject package diagnostics, source-model problems, or identity
mismatches. After each successful package-aware write or preview, the driver
MAY refresh all remaining file selections with one package analysis. It MUST
reselect against the current package state before applying each changed file
and MUST NOT reuse stale diagnostics merely to avoid package loading. A
validation failure rejects every otherwise accepted fix in that
file and preserves the original bytes. A failure of the analysis engine itself
retains its tool-failure or cancellation category; it MUST NOT be represented
only as an actionable lint finding. Typed fixing MUST perform one final fresh
package analysis for reporting after all serialized writes.

Formatter normalization after fixes MUST NOT make a semantic rewrite appear to
be formatter behavior. Fix provenance remains attached to the resulting
diagnostic outcome. Import coordination belongs to the fix coordinator, not the
formatter. A fix MAY require ordinary imports only by declaring exact path and
local-name bindings. The coordinator MUST reject invalid, duplicate, or
incompatible requirements, a conflicting existing import or package binding,
and a newly introduced selector that resolves to a local source binding. It
MUST reuse an existing exact binding. It MAY append to one safely represented
grouped declaration; otherwise it MUST add independent declarations without
sorting, merging, renaming, or otherwise organizing existing imports. The
`gofmt` fix formatter is the exception: it adds a required import the way
goimports adds a missing one, which may merge or group import declarations,
and gofmt then sorts the specifications within each import block. The
formatter itself adds or removes no import; the coordinator still adds
required imports and prunes newly unused ones as above.

Import coordination MUST NOT remove blank imports, cgo imports,
pre-existing unused imports, two imports that bind the same name, or one
import from multiple specifications sharing a physical line. It MAY remove a
dot import that the fix left unused only when typed analysis recorded the
exported names of the imported package: the original file used one of them
unqualified, no unqualified identifier in the fixed file resolves to one,
and the file does not dot-import that path twice. A selector name, a local
binding that shadows an export, and an object of the file's own package are
not uses, while an embedded field of an exported type and a name the file
leaves unresolved that the import exports, such as an array length, are. With
types but without recorded exports, the coordinator keeps the dot import for
typed validation. Without types no exports are recorded, so the coordinator
MUST reject each fix that, applied alone, removes an unqualified identifier
the file does not resolve on its own, since that identifier may have been the
dot import's last use; the file's other fixes still apply. An import's name
is known when the import writes it, typed analysis recorded the imported
package's name, or the path is in the standard library table generated from
`go list std`, which gives the name its package clause declares. A path the
table lacks, such as one a newer toolchain adds, is not known. The shape of a
path proves nothing: a module such as `app` has dotless import paths of its
own, and `math/rand/v2` declares package `rand`.

Otherwise the coordinator assumes the path's last element. It MAY remove an
import whose name is assumed only when the fix removed its last use under
that name and every selector qualifier left in the fixed file resolves,
neither to a predeclared name nor to another import whose name is assumed;
a qualifier that fails any of these may be the import's real name. When a
fix removes the last use of a qualifier that could be such a real name, or
removes the last use under an assumed name while a qualifier stays
unresolved, the coordinator keeps the import. With type information, final
typed validation then decides whether the kept import is still used.
Without it, nothing would catch an import left unused, so the coordinator
MUST reject the fix instead, reporting that it cannot prove whether the
import is still used. It MAY remove the complete declaration when every
import in that declaration became unused. A withheld cleanup therefore
remains visible through final validation instead of broadening into general
import organization.

A rule that declares a fix but cannot construct it safely for one exact source
MUST attach a structured withheld-fix record to the diagnostic. The record MUST
name canonical fix metadata, contain one supported reason and a nonempty human
message, and MUST NOT name a fix also offered by that diagnostic. Names MUST be
unique and canonically ordered. The `comments` reason means the
transformation would discard comment text or ownership, and the `semantics`
reason means it would change what the code means in that context, such as
making a constant expression non-constant. Rule-level withholding
happens before selection and MUST remain distinct from coordinator rejection of
a fix that was actually selected. Text, JSON, cached diagnostics, and editor
diagnostic data MUST preserve the same record.

Lint fix preview uses the same coordinator and validation callback but stops
before atomic replacement. A preview MUST validate that every filesystem
snapshot is still current, and a typed preview MUST carry earlier accepted
candidate bytes through the package overlay used for later reselection and
final analysis. Preview output is advisory only: a later writing invocation
MUST repeat source-version and validation checks rather than treating a prior
preview as authorization or reusable transaction state.
