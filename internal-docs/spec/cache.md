# Persistent Cache Contract

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHALL NOT",
"SHOULD", "SHOULD NOT", "RECOMMENDED", "NOT RECOMMENDED", "MAY", and
"OPTIONAL" in this document are to be interpreted as described in BCP 14
[RFC2119] [RFC8174] when, and only when, they appear in all capitals, as shown
here.

[RFC2119]: https://www.rfc-editor.org/rfc/rfc2119
[RFC8174]: https://www.rfc-editor.org/rfc/rfc8174

## Identity

A cache key MUST identify one result namespace and MUST include the Glippy tool
version, build Go toolchain, selected source language version, canonical
configuration digest, build tags, GOOS, GOARCH, cgo selection, and formatter
compatibility mode. Every enabled lint rule MUST contribute its rule ID,
severity, and canonical options digest.

The options digest MUST be derived from the resolved typed option snapshot,
including canonical metadata defaults, ordered by option name and encoded with
the `glippy-rule-options-v1` schema. A cache caller MUST NOT substitute an
unrelated digest for the values delivered to the rule callback.

A consumer MUST add one named, digested component for every applicable source,
module file, workspace file, overlay, package/build selection, result-changing
environment input, dependency export, and imported fact. A dependency fact key
covers its dependency exports and imported facts through the digest of the
sources that produce them, as described below. Component identity MUST
distinguish different paths, packages, environment fields, and fact producers.
A consumer MUST NOT use the cache until it can enumerate every input capable of
changing its result.

The key schema is `glippy-cache-key-v1`. Fields are length-prefixed before hashing
with SHA-256. Unordered build tags, rules, and components are canonicalized
without mutating caller input. Duplicate rule IDs and duplicate component
kind/identity pairs MUST fail. Missing required scalar values or digests MUST
fail rather than collapsing to an ambiguous key.

## Storage

The store MUST use a caller-selected normalized absolute root. Every operation
MUST remain beneath that root even when an untrusted symlink appears in a cache
shard. Entries are partitioned by store schema and key prefix; those paths are
an internal format and MUST NOT be treated as a compatibility API.

One entry MUST embed its complete key, exact payload length, and SHA-256 payload
digest. A read MUST verify all three before returning independently owned
bytes. Missing, truncated, oversized, misplaced, or digest-invalid entries MUST
be cache misses so the caller can recompute. Filesystem access failures MAY be
reported separately; they MUST NOT become cached success.

One decoded entry MUST NOT exceed 16 MiB. Writers MUST create a mode `0600`
temporary file in the final shard, write and sync the complete entry, and
publish it only through an atomic create-if-absent operation, except for the
replacement below. Temporary entries
MUST be removed after success or failure. Concurrent writers of equal values
MAY converge successfully. Different valid values for one key MUST produce a
conflict and MUST NOT overwrite the existing value, with one exception: a
caller that read the stored value and could not restore it, because it no
longer decodes or fails the caller's validation, MAY replace it through an
atomic rename, so the entry does not miss on every later run. A different
value that does restore still conflicts.

Corrupt entries MAY be removed when a recomputed value is ready to publish.
Cache content MUST remain safe to delete and MUST NOT be the only source of
diagnostics, facts, formatted output, or configuration. A cache miss or corrupt
entry MUST therefore degrade to normal computation.

Callers MAY explicitly prune canonical entries by a positive maximum entry
count, encoded-byte count, or both. Pruning MUST first check the limits from
directory listings and file sizes alone, and MUST NOT read any entry when they
already hold; a corrupt entry left in place remains a miss. When a limit does
not hold, pruning MUST remove canonical corrupt entries first, then evict valid
entries by oldest modification time with canonical key order as the
tie-breaker until every supplied limit holds with a tenth of it, rounded
down, to spare, so a full cache that one later write takes over its limit is
not read in full again on the next run. A read hit, or a write of the value
already stored, MUST refresh an entry's modification time when it is more than
an hour old, so eviction follows last use rather than publication and keeps
the entries runs still read.
Zero leaves one dimension unlimited; negative limits and a request with no
positive limit MUST fail. Counts and byte totals cover only canonical entry
files, including their storage headers. A caller MAY also supply an explicit
stale-publication cutoff. Pruning then removes only regular files whose names
match the complete Glippy key-and-random-suffix temporary grammar and whose
modification times are strictly older than that cutoff. Newer temporaries,
malformed names, unknown files, and directories MUST remain untouched. A
writer suspended beyond the cutoff can fail visibly if its temporary is
removed; it cannot publish partial or incorrect bytes. Concurrent pruning MAY
turn a hit into a miss but MUST NOT produce invalid bytes or make cached state
authoritative.

## Current Boundary

Fact-bearing typed `go/analysis` execution is the first integrated consumer.
It is on by default for the CLI and uses a caller-owned store and explicit
tool, build-toolchain, source-language, configuration, rule-option, cgo, and
formatter identities.
Cache-enabled package loading MUST also receive explicit GOOS and GOARCH,
`GOENV=off`, and an exact `CGO_ENABLED` value. This prevents an unrecorded Go
environment file or platform default from changing a reused result.

The fact-bearing adapter consumer builds one canonical run manifest over the
reachable loaded graph, then derives one key per adapted native rule and
analyzer package. Package keys include the run manifest and each direct
dependency's key, either its package key or its dependency fact key, so
imported package and object facts invalidate dependency-first. Location-only build-cache paths, unrelated process
environment, and dependency export-file locations are not semantic identity;
export bytes remain digested under package identity.

Dependency facts are also cached under keys built from package metadata
alone, so a warm run restores them before loading any dependency. One go list
run over the dependencies and the requested patterns supplies each package's
compiled sources, imports and module. A dependency's key digests its compiled
source bytes and, recursively, its imports' digests, plus the rule and filter
identity, the run's cache identities, and an environment digest of the go
command environment, the overlay, the build request, every module's
metadata, `go.mod` and `go.sum`, and the workspace and vendor files the
module identity reads. A package with list errors or an unreadable
source, or one that imports such a package, is not keyed. When that identity
cannot be built, for example in vendor mode without a main module, the
dependency fact cache is off for the run; the run itself does not fail.

Only a complete dependency is restored or stored: one whose every import
has complete facts in the store when it runs. A root that a dependency imports
runs as a dependency first, so it counts like any other import. An import that
is missing from the fact schedule, or is scheduled after its importer, makes
the importer incomplete, because the importer's facts would then depend on the
run's schedule and not only on the sources its key covers. An import that the
analyzer's dependency filter rules out is complete only when its own imports
are, since importers still see those facts through it.

Each package's listed files and directory, and every file the environment
digest reads, and each searched directory's absent `go.work`, are stamped with
their size and modification time. After the
dependency waves, a computed dependency is stored, and can key the roots'
package entries, only when no stamp in its closure has changed; until then it
is uncacheable. A file whose modification time is
not at least two seconds before the metadata go list run started, including
one in the future, is too recent for its stamp to show a later change: its
package, or for an environment file the whole run, is not keyed. Fact values
are re-encoded on restore, because gob numbers types in the order a process
first uses them. A write that conflicts with an existing entry leaves it in
place when the entry holds the same facts, replaces it when it does not decode
or fails restore's checks, and fails the run when it holds different facts. A dependency restored for every analyzer
that admits it is not loaded, so per-wave source limits do not count it.

Native types, control-flow, and SSA execution MAY use the same explicit cache
identity. One native entry covers the complete selected native tier set for one
error-free loaded graph and stores canonical diagnostics before suppression.
The entry MUST bind the complete ordered rule set even when a rule reports no
diagnostics, including severity, requirement, execution shape, node interests,
generated and type-error policies, minimum Go version, declared fix identity,
and resolved options. Restore MUST compare that snapshot to the current
registry and revalidate each diagnostic's exact source digest, physical owner
package, ranges, offered and withheld fixes, exact required-import bindings,
and canonical order before returning any result. A missing, corrupt, malformed,
stale, or unowned entry MUST fall back to complete
native execution. A valid warm entry MAY bypass native callbacks and CFG or SSA
construction because the key and payload bind every selected rule and
loaded-graph input.

Every native entry MUST include the `nilability-models-v1` component, the
SHA-256 digest of the paths and bytes of the library nilability model files
embedded in the binary, so an entry computed with different models never
hits. An effect-aware native entry MUST include the `native-effects-v78` component.
Its digest binds the effect schema version, canonically ordered no-return
identities, testing-skip identities, testing-failure identities,
process-exit identities, and every
exported parameter-effect identity, parameter index,
known/always state, possible effect-kind bitset, independently guaranteed
effect-kind bitset, rebound state, read-only pointer state, and borrowed
pointee state, plus every
receiver-effect method identity and the same summary fields other than the
read-only pointer and borrowed pointee states, plus every exact source-proven no-op Close method identity. A
no-op Close identity MUST be present only when selected source proves the
version-13 return-field contract and all package variants agree. It also binds
every returned-state function identity, value
and error result index, and nilness under nil and non-nil error states,
including exact bounded static tuple delegation through selected local-source
packages. It also binds every unconditionally proven nil-capable result
identity, result index, and
nilness across all explicit normal returns whose named binding is neither
captured nor address-taken, including exact bounded static delegation through
selected local-source packages. It also binds configured must-use
result indexes, blocking identities, result-to-argument
aliases, and exact cleanup-managed function result indexes, including
nil-guarded registrations, inferred from
selected local-source modules, including bounded exact static delegation, and
every receiver-copy method result index inferred from the same modules. It
also binds every interface-result typedness identity, its triviality, and the
outer and stored-value nilness of each of its results, every owned HTTP
response result index inferred from selected local-source modules, every
identity of a function that always returns a new `*exec.Cmd`, every
identity of a function that calls the built-in `recover` directly or
returns such a function, and, when
a selected rule requires nilability facts, every nilability fact's package
path, objectpath and canonical encoding, and the package path and
objectpath of every exported package variable recorded non-nil after
initialization in every variant. A
dependency or project-contract change that
alters a borrow, guaranteed completion, invocation, testing-skip or
testing-failure classification, ownership transfer,
returned relationship, receiver effect, no-op close classification,
unconditionally nil in-memory Write result, synchronous writer-borrow result, must-use
requirement, blocking contract, unconditional result state, alias,
cleanup-managed result, owned HTTP response result, or new command result MUST therefore invalidate the native result even when
the root source and registry are unchanged.

This proves cold population, independent-load hits, source invalidation,
corruption-as-recomputation, and transactional restore for the implemented
fact-bearing adapter and native-tier boundaries. Owned analyzer and native-tier
workload benchmarks prove zero callbacks on warm independent loads; their
timing remains directional because package loading dominates and the reference
host is not isolated.

The CLI enables this cache by default; a project configuration turns it off
with `cache.enabled = false`. An enabled invocation MUST own one store for each
analyzed build target of a typed `lint`, `check`, baseline-generation or
editor analysis run, place it under `GLIPPY_CACHE_DIR` or the platform user-cache
directory, pass the resolved canonical configuration digest, and close the
store before reporting. A versioned build MUST use its product version as tool
identity; a `devel` build MUST bind the SHA-256 digest of its executable so two
different local binaries cannot share results under one generic version. It
MUST set explicit GOOS, GOARCH, and CGO selection, force `GOENV=off`, and bind
those values into the cache identity. It MUST prune after every non-canceled
run to the configured positive entry or encoded-byte limits. Syntax-only
linting, formatting, and fixing MUST NOT open this store.
Cache writes remain outside the selected source tree and MUST NOT be required
for correctness. The configuration digest includes result-affecting formatter,
lint, and suppression values; cache enablement and retention limits are
lifecycle policy and MUST NOT invalidate otherwise compatible results. The
store resolves the prospective root once, validates that immutable target
against the selected project before creating directories, and opens every
resolved component through pinned rooted handles without following a mutable
symlink. A later change to the user-supplied symlink therefore cannot redirect
the validated store into the project. The CLI removes canonical publication
temporaries strictly older than 24 hours during the same non-canceled pruning
pass; newer or unrecognized files remain untouched. Platform evidence for
hard-link publication beyond the recorded Darwin/APFS and Linux/overlayfs
filesystems and a product-wide warm-performance claim remain open. The
[Linux cache-platform rehearsal](../research/cache-platform-evidence-2026-08-12.md)
exercises root pinning, symlink containment, store lifecycle, and the CLI cache
boundary on the recorded Linux pair.

A run for one target of a configured matrix keeps build-variant effect
facts that other runs withhold (ADR 0017), so its whole-run and root
keys MUST carry a configured-target marker, and its effect-fact digest
MUST differ from a guarded run's over the same facts.

An explicit `analysis.targets` matrix MUST reuse the invocation-owned store but
MUST execute one package load per canonical target. GOOS, GOARCH, sorted build
tags, and cgo selection remain independent key inputs for each load. A warm
entry from one target MUST NOT satisfy another target unless every target field
is identical, which configuration rejects as a duplicate. Statistics aggregate
lookups, hits, misses, invalidations, and writes across the complete matrix.

Persistent object identity is the owning package path plus the canonical
x/tools `objectpath`. It is proven across independent type checks for package
objects, named types, methods, fields, type parameters, parameters, and results.
Objects without a stable API path fail closed. A persisted identity MUST resolve
against a newly loaded package with the same package path; process-local
`types.Object` pointers MUST NOT be serialized as cache identity.

## Analysis Fact Snapshots

One fact snapshot owns one analyzer-package pair. It embeds a schema version,
analyzer name, package path, package-owned facts, canonical object identities,
stable fact type package/name pairs, and deterministic Gob values. Imported
facts remain separate dependency inputs rather than being duplicated into the
package snapshot.

Encoding MUST be byte-deterministic and bounded by the cache entry limit.
Decoding MUST require exact canonical JSON, declared fact types, canonical Gob
values, sorted unique records, and resolvable package-owned object paths before
merging any value. A different existing value MUST be a conflict. An object
without a stable path MUST make the snapshot uncacheable; it MUST NOT disappear
from a partial snapshot that could change warm-run analyzer behavior. The one
exception is a dependency fact entry, which holds the importable snapshot that
importers receive within a run, so a warm run sees the same facts a cold run
hands on, and whose Gob values are re-encoded on restore rather than required
to be canonical.

One analyzer-package cache entry MUST bind its schema version, native rule ID,
opaque package ID, package path, canonical diagnostics, and one fact snapshot
for every prerequisite step. Diagnostic restore MUST revalidate source digest,
ownership, severity, ranges, related locations, offered and withheld fixes,
exact required-import bindings, and canonical order.
Fact snapshots and diagnostics MUST validate into an isolated candidate before
any live fact state changes. A malformed or stale entry is a miss and normal
analysis remains authoritative. If any package-owned object lacks stable
identity, that package and every dependent package MUST run uncached rather
than publish a partial fact graph.
