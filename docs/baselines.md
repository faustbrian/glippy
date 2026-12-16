# Lint Baselines

Lint baselines support incremental adoption without weakening the policy for
new or changed code. Generate one deterministic document for a single project
root and configuration:

```sh
glippy lint --generate-baseline=.glippy-baseline.json ./...
```

Generation analyzes normally visible, unsuppressed diagnostics, writes the
baseline with same-directory atomic filesystem semantics, and exits
successfully when the document is written. It cannot be combined with fix
flags or the JSON reporter. The configured path is portable and relative to
the discovered project root, or to the go.work directory for a
[workspace member](command-reference.md#workspace-members) without its own
configuration.

Generation refuses an incomplete run. When a package fails to load or type
check, or a source file fails validation, glippy writes nothing, leaves an
existing baseline unchanged and exits with status 2, as `glippy lint` does
for the same tree. A baseline written from that run would leave out every
finding in the packages that failed, and `glippy lint` would report them as
new once they load. Glippy loads packages offline, so download module
dependencies before generating a baseline. A cgo source file analyzed with
cgo enabled does not block generation: glippy's own typed analysis is
unavailable for that file on every run, so a baseline from that run misses
nothing a later run can report. `glippy lint` still exits with status 2 on
that tree, since it reports the cgo boundary.

Enable the document explicitly:

```toml
[lint.baseline]
path = ".glippy-baseline.json"
report-stale = true
expiry-cutoff = "2027-12-31"
```

Each entry identifies an exact rule ID and message key, a slash-separated
project-relative path, a lowercase SHA-256 fingerprint, and an occurrence
count. The fingerprint covers the diagnostic's enclosing declaration and its
exact source span. A diagnostic reported at a position with no span, as
policy analyzers report them, uses the source token that starts at that
position instead. The enclosing declaration is a top-level function, such as
`func (*Cache).Load`, or a type, variable, constant or import specification,
such as `const Limit`, together with its doc comment; a position in a grouped
declaration but in none of its specifications, such as the `import` keyword,
belongs to the group. Message wording is never part of the fingerprint, so
improving a message or a position it mentions in another file keeps entries.
When a rule that reported a position starts underlining the code at fault
from that same position, an entry generated before the change still matches:
a diagnostic that no entry matches by its span is matched by the fingerprint
it had as a position.

Findings of one rule in different declarations of a file are therefore
separate entries, and moving code, adding a specification to a group, or
editing another declaration keeps them. Declarations that share a name, such
as several `func init` or `var _`, share an identity, so their identical
findings share one entry with a count. The document never stores source
snippets. Entries may carry a reason and a `YYYY-MM-DD` expiry date.

Glippy applies ordinary source suppressions before the baseline. Matching
diagnostics are counted as baselined, are omitted from visible diagnostics,
and are never selected by `--fix`. A changed source span no longer matches.
When `report-stale` is true, unmatched counts in files analyzed by the current
invocation are findings so teams can shrink the document. Entries for files
outside the current selection are not reported as stale.

An incomplete package or target-matrix result cannot prove that an unmatched
entry is stale or that an unobserved expired entry was not exercised by work
that failed to complete. Glippy therefore omits both findings from incomplete
results. It retains expired findings already observed in completed results and
reports the invocation as incomplete through the selected reporter.

Expiry is deterministic and never reads the wall clock. When
`expiry-cutoff` is configured, entries expiring on or before that date stop
hiding diagnostics and produce an expired baseline finding. Advancing the
cutoff is an explicit repository policy change.

The JSON schema is strict and versioned independently as
`schema_version: 2`. Unknown fields, unknown rules, duplicate entries,
non-portable paths, invalid dates, invalid fingerprints, and non-positive
counts fail. Canonical encoding sorts entries by path, rule, message key, and
fingerprint and ends with one newline.

## Schema version 1

Glippy 1.5 and earlier generated `schema_version: 1` documents, whose fingerprint covers
only the exact source span. Every finding of one rule with the same span text
in a file, and every finding reported at a position with no span, shares one
entry there, so a new finding can take the place of a fixed one without
failing the check. Glippy still reads and applies version 1 documents with
their original fingerprints, so upgrading does not change a result, but
version 1 is deprecated and will be removed no earlier than the next major
release. To migrate, run `glippy lint --generate-baseline=<path>` with the
same configuration and commit the version 2 document. Generation does not
carry over `reason` or `expires_on`; add them to the new entries again.
