# Configuration Contract

This document defines stable configuration schema version 1. Public
compatibility follows the [compatibility policy](compatibility-policy.md);
unknown schema versions and fields fail rather than receiving guessed meaning.

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHALL NOT",
"SHOULD", "SHOULD NOT", "RECOMMENDED", "NOT RECOMMENDED", "MAY", and
"OPTIONAL" in this document are to be interpreted as described in BCP 14
[RFC2119] [RFC8174] when, and only when, they appear in all capitals, as shown
here.

[RFC2119]: https://www.rfc-editor.org/rfc/rfc2119
[RFC8174]: https://www.rfc-editor.org/rfc/rfc8174

## Format And Version

The canonical configuration file is `.glippy.toml` under ADR 0016. It MUST
contain `version = 1`. Unknown keys, duplicate semantic
keys, unknown rule IDs, and invalid values MUST fail with a source-located
diagnostic where the TOML decoder permits it.

Glippy was formerly named Gox. Until the next major release, automatic
discovery MUST accept the legacy `.gox.toml` only when no `.glippy.toml`
exists in the searched project scope. Automatic discovery MUST fail when both
names occur rather than choosing one. An explicit `--config=<path>` MUST
select only that exact path and MUST bypass automatic-name ambiguity.
Selecting the legacy filename does not itself emit a migration finding;
configuration commands report the exact selected path. Legacy `//gox:`
suppression migration findings remain governed by the [suppression
contract](suppressions.md).

`glippy init [--profile=<profile>] [directory]` creates this canonical starter
policy through exclusive atomic creation and refuses to replace any existing
file or symlink:

```toml
version = 1

[format]
line-width = 100
tab-width = 8

[lint]
profile = "default"
warnings-as-errors = false
```

`glippy config check [path]` validates the complete selected schema without
running analysis. `glippy config show [path]` renders the fully defaulted rule
selection and its provenance, source language, analysis tier and build inputs,
file policies, baseline status, suppression policy, and cache limits. Both
commands accept `--config=<path>` for exact selection. The reported migration
target remains unset until a migration rule target is part of the schema.

```toml
version = 1

[format]
line-width = 100
tab-width = 8

[analysis]
build-tags = []
goos = "linux"
goarch = "amd64"
cgo-enabled = true
contract-files = [".glippy-contracts.toml"]

[lint]
profile = "strict"
warnings-as-errors = false
fail-on = "warn"
fix-formatter = "glippy"

[lint.suppressions]
require-reason = false
report-unused-staticcheck = false

[lint.baseline]
path = ".glippy-baseline.json"
report-stale = true
expiry-cutoff = "2026-08-13"

[lint.rules]
no-unexplained-suppression = "error"

[lint.rule-options."no-unexplained-suppression"]
require-ticket = true

[cache]
enabled = false
max-entries = 65536
max-bytes = 536870912
```

`lint.profile` MAY select one curated policy:

| Profile | Selection |
| --- | --- |
| `default` | complete `correctness` group |
| `recommended` | `correctness` plus the documented low-noise suspicious set |
| `strict` | complete `correctness`, `suspicious`, `performance`, `complexity`, and `style` groups |
| `pedantic` | `strict` plus the complete `pedantic` group |

Omitting `lint.profile`, `lint.preset`, and `lint.presets` MUST select the
`default` profile. The `recommended` exact-rule set is `almost-swapped`,
`defer-before-error-check`, `defer-in-infinite-loop`, `errors-is-arguments`,
`http-response-body-not-closed`, `identical-branches`,
`ignored-append-result`, `ineffective-value-receiver-assignment`,
`nil-error-wrap`, `nilness`, `overwritten-error`,
`shadowed-error`, `subsumed-condition`,
`suspicious-range`, `suspicious-string-conversion`, `time-duration-unit`,
`typed-nil-error-return`, `unchecked-rows-error`, and `unchecked-scanner-error`.

A configuration MUST NOT combine `lint.profile` with `lint.preset` or
`lint.presets`. Selecting either preset field explicitly disables profile
composition, including when `lint.presets = []`. Nursery rules are explicit
opt-ins and no profile includes them. Restriction and policy rules remain
exact-ID-only and migration rules remain unavailable without an explicit
target; no profile includes any of these groups.

`lint.presets` MUST be an order-independent list of unique preset groups. Glippy
MUST canonicalize configured groups in this order: `correctness`, `suspicious`,
`performance`, `complexity`, `style`, `pedantic`, then `nursery`. Omission
defaults to the `default` profile; an explicitly empty list selects no group
and permits only rules enabled through `lint.rules`. A rule belonging to any
selected group is enabled once at its metadata severity before exact profile or
explicit rule policy applies.

`lint.preset` remains a compatibility alias for selecting one group. A
configuration MUST NOT specify both singular and plural fields. The `nursery`
group MAY be selected explicitly. Version 1 freezes the IDs, membership,
reporting boundaries, severities, and fix contracts that it ships. New nursery
rules and promotions follow the
[compatibility policy](compatibility-policy.md#lint-rules-and-presets). A
`restriction` rule MUST be enabled only through its exact ID in `lint.rules`;
the restriction group MUST NOT be selected wholesale. A `policy` rule follows
the same exact-ID-only boundary, and its category-prefixed ID is written as a
quoted key such as `"lifecycle/no-init" = "error"`. The `migration` group
remains unavailable until configuration supplies an explicit migration target.
Unknown groups, duplicates, wholesale `restriction` or `policy`, and
untargeted `migration` MUST fail.

`lint.warnings-as-errors` MUST default to `false`. When `true`, Glippy MUST
escalate every enabled rule whose final severity after group selection and
per-rule overrides is `warn` to `error`. It MUST NOT enable an `off` rule or
alter an existing `error`. The resolved escalation policy and normalized group
set MUST contribute to configuration and cache identity.

`lint.fail-on` MUST be `warn` or `error` and MUST default to `warn`. It names
the lowest visible diagnostic severity that produces the `findings` outcome.
With `warn`, every visible diagnostic is a finding. With `error`, a visible
`warn` diagnostic MUST still be reported by every reporter but MUST NOT by
itself produce the `findings` outcome or exit status 1; visible `error`
diagnostics, baseline problems, suppression problems, and unused suppressions
still do. In fix modes, a validated preview change and a rejected selected fix
also remain findings whatever the threshold, because each reports pending
source work rather than a diagnostic severity. Warning escalation and command-line lint levels apply first, so
`warnings-as-errors = true` or `-D warnings` makes every enabled warning fail
again. Because the field decides only the outcome, it MUST NOT contribute to
configuration or cache identity. It maps go-analysis advisory status onto
`warn` and blocking status onto `error` (ADR 0023).

`lint.fix-formatter` MUST be `glippy` or `gofmt` and MUST default to `glippy`.
It selects how `lint --fix` and editor code actions normalize a file after
applying fixes. `glippy` formats the complete file with `glippy fmt`, so a
fixed file also receives glippy's formatting outside the fixed lines. `gofmt`
formats the file with `go/format`, so a file that already matches gofmt
changes only on the fixed lines and where gofmt itself normalizes them, and
a file that does not is gofmt'd as a whole. The formatter adds or removes no
import; an import a fix requires is added the way goimports adds a missing
one, which may merge import declarations.
`--fix-formatter=glippy|gofmt` on `lint` overrides the key for one run, and
`--diff` previews use the same formatter as writes. Fix validation runs on
the result either way. Because the field shapes only fixed output, it MUST NOT
contribute to configuration or cache identity. `glippy config show` reports
it as `fix-formatter`.

Policy precedence is profile composition, explicit `lint.rules`, matching
`lint.overrides` in declaration order, `--only` and `--except` filtering,
command-line lint-level directives, then warning escalation. Exact user policy
therefore always overrides a profile selection. Configuration identity MUST
retain both the profile name and its resolved exact-rule policy so a profile
catalog change cannot reuse stale analysis results.

`lint.rule-options` MUST use one rule-ID table per configured rule. The
documented canonical spelling quotes the rule ID even where TOML also permits a
bare key.
Every field MUST be declared by that rule's canonical metadata as a boolean,
integer, string, or string list. Unknown rule IDs, unknown fields, and values
of the wrong type MUST fail configuration loading. A required option MUST be
present whenever its rule is enabled and MUST NOT declare a default. Every
optional option MUST declare one canonical metadata default of the same type.
Integer options MAY declare inclusive minimum and maximum bounds. Bounds MUST
apply only to integer options, the minimum MUST NOT exceed the maximum, and any
default or configured value outside the declared range MUST fail before source
discovery. The bounds MUST appear in human and machine rule documentation.
A string-list option MAY declare choices, the only values its items may take.
Choices MUST apply only to string-list options and MUST be non-empty and
unique. A default or configured list naming a value outside the choices, or
naming one value twice, MUST fail before source discovery. The choices MUST
appear in human and machine rule documentation. A rule MAY also validate its
whole resolved option set, defaults included, when it is enabled; a rejected
combination MUST fail rule resolution, so `glippy config check` and `glippy
lint` refuse it as invalid configuration before analysis starts.
Options for disabled rules MAY remain in configuration so preset changes do not
require destructive edits. Each run MUST bind one immutable option snapshot,
including resolved defaults, to every callback for that rule across syntax,
types, CFG, and SSA execution.

`lint.overrides` MUST be an ordered array of path-scoped exact rule-severity
overrides. Every entry MUST contain a non-empty `paths` array and non-empty
`rules` table:

```toml
[[lint.overrides]]
paths = ["**/*_test.go", "testdata/**"]

[lint.overrides.rules]
discarded-error = "off"
blank-error-discard = "warn"
```

Patterns MUST be normalized, project-relative `/`-separated globs. `*`, `?`,
and character classes match within one segment; a complete `**` segment
matches zero or more segments. Empty segments, `.`, `..`, absolute paths,
backslashes, invalid character classes, and duplicate patterns in one entry
MUST fail. Pattern order within one entry is irrelevant and MUST be
canonicalized; override entry order is significant. Every matching entry MUST
apply in declaration order, and a later entry MUST replace an earlier severity
for the same exact rule ID. Unknown rules, invalid severities, empty entries,
and unknown fields MUST fail configuration loading.

Path overrides control rule severity only. Rule options, presets, warning
escalation, suppressions, baselines, build selection, formatter policy, and
cache policy remain project-wide. A path override MAY enable a rule that is
globally off. The scheduler MUST plan the union of every potentially enabled
rule so a path-only typed, CFG, or SSA rule receives its required shared
representation. After analysis, each physical file MUST retain only its exact
resolved rules and severities before suppressions, baselines, reporters, or
fix selection consume diagnostics. The ordered override policy MUST contribute
to configuration and cache identity.

`lint.suppressions.require-reason` MUST be a boolean and MUST default to
`false`. When it is `true`, every direct suppression and range start MUST carry
a non-empty reason after `--`; a missing or empty reason MUST produce a finding,
and the invalid directive MUST NOT suppress diagnostics. The policy MUST apply
equally to syntax-only and package-aware lint, combined check, and syntax fix
planning. Range ends remain reasonless because the matching start owns the
waiver.

`lint.suppressions.report-unused-staticcheck` MUST be a boolean and MUST
default to `false`. When it is `true`, a Staticcheck `//lint:ignore` or
`//lint:file-ignore` comment that suppresses nothing MUST be reported as an
unused suppression under the
[suppression contract](suppressions.md#staticcheck-directives). Only an
enabled setting contributes to configuration and cache identity.

`lint.suppressions.expiry-cutoff` MAY be omitted. When present, it MUST be a
quoted, valid `YYYY-MM-DD` calendar date. Glippy MUST NOT read the wall clock to
evaluate suppressions. Instead, a directive whose structured `expires` date is
on or before the configured cutoff MUST be reported as expired and MUST NOT
suppress diagnostics. This explicit input keeps local and CI results
reproducible; advancing the cutoff is a project policy decision.

```toml
[lint.suppressions]
expiry-cutoff = "2026-08-11"
```

`lint.baseline.path` MAY select one portable path relative to the discovered
project root. When omitted, no baseline is loaded. `report-stale` defaults to
`true` and `expiry-cutoff` is optional. The cutoff has the same deterministic
calendar-date contract as suppression expiry and does not read the wall clock.
The baseline path, stale policy, and cutoff contribute to canonical
configuration and cache identity. See the [baseline reference](baselines.md).

Formatter configuration MUST remain limited to adoption-significant choices.
Brace placement, individual whitespace rules, and alternative layout dialects
MUST NOT be configurable.

Persistent analysis caching MUST default to enabled; a project turns it off
with `cache.enabled = false`. `cache.max-entries` and `cache.max-bytes` MUST be
non-negative integers; zero leaves that dimension unlimited, and an enabled
cache MUST retain at least one positive limit. Defaults are 65,536 entries and
512 MiB. These limits govern disposable storage rather than diagnostic or
formatting behavior and MUST NOT contribute to cached-result identity.
Syntax-only linting, formatting, and fix planning MUST NOT open or prune the
typed analysis cache.

`analysis.build-tags` MUST be a list of Go build-tag identifiers. Glippy sorts
and deduplicates the list before package loading and cache identity. The
`analysis.goos` and `analysis.goarch` values MUST use lowercase Go target
identifier syntax, and `analysis.cgo-enabled` MUST be a boolean. When omitted,
the resolved defaults are the binary's runtime `GOOS` and `GOARCH`, no custom
build tags, and the Go build context's cgo default. Package-aware `lint`,
combined `check`, typed fix planning and reselection, and post-fix validation
MUST use this one resolved selection whether persistent caching is disabled or
enabled. `GOOS`, `GOARCH`, and `CGO_ENABLED` environment variables MUST NOT
override it. Package loads set `GOENV=off`; unsupported but syntactically valid
targets remain package-loading errors rather than configuration-schema errors.
All four resolved fields MUST contribute to result configuration identity.

`analysis.contract-files` MAY select up to 32 strict, versioned semantic
contract files using normalized portable paths relative to the selected project
root. Glippy MUST sort the paths, reject duplicates and root escapes, read exact
regular-file snapshots without following symlink escapes, and include both the
paths and canonical contract contents in configuration identity. Missing,
malformed, unsupported, oversized, or conflicting contract files MUST fail
configuration loading.

Contract parsing does not select an analysis tier. Lexical and syntax-only lint
MUST remain file-oriented when contracts are configured. An enabled CFG or SSA
effect consumer resolves exact contract symbols and validates their signatures
against its already-required typed package graph. `glippy config show` MUST
list the canonical files, function count, wire-type count, normalized effects
and each wire type with its field count. The complete
schema and resolution policy are defined by the
[project semantic contract specification](project-contracts.md).

`analysis.targets` MAY define an explicit CI-oriented package-analysis matrix:

```toml
[[analysis.targets]]
goos = "linux"
goarch = "amd64"
tags = ["integration"]

[[analysis.targets]]
goos = "darwin"
goarch = "arm64"
cgo-enabled = true
```

Each entry MUST contain `goos` and `goarch`, MAY contain `tags`, and MAY set
`cgo-enabled`; omission of cgo defaults to `false` for that target. Target tags
have the same syntax as `analysis.build-tags` and MUST be sorted and
deduplicated. Target identities use `GOOS/GOARCH`, followed by `+cgo` when
enabled and `+tags=<comma-separated-tags>` when tags are present. Glippy MUST
sort targets by that identity and MUST reject duplicate identities. A matrix
MUST contain no more than 32 targets.

When the selected rule policy requires package analysis, non-writing `lint`,
combined `check`, and baseline generation MUST analyze every configured target.
Identical diagnostics and prerequisite problems MUST be emitted once with the
sorted union of target identities; target-specific findings MUST remain
distinct. A rule whose metadata declares an intersecting target matrix merge,
such as a dead-code rule, MUST keep a finding only when every target that
compiled the finding's file reported it, and a finding under one of the rule's
package message keys only when every target that compiled its package reported
it, once, attributed to those targets
([ADR 0024](../internal-docs/decisions/0024-target-matrix-dead-code-merge.md)). Syntax-only lint remains file-oriented and MUST NOT execute the
matrix. The base `[analysis]` selection remains authoritative for LSP analysis
and typed fix validation. Every fix mode MUST reject a configured matrix before
mutation because one source transaction cannot safely choose among
target-dependent fixes.

`analysis.targets` contributes to canonical configuration identity, but not to
the configuration digest in analysis cache keys. Each individual
package load and persistent cache entry MUST instead bind its resolved target
fields, so results from two matrix entries cannot collide and adding or
removing a target keeps the other targets' cached results. The repeatable
`--target` flag of `lint` and `check` replaces the configured matrix.

## Organization Policy

`[lint.policy]` configures the `policy` rule group
([ADR 0023](../internal-docs/decisions/0023-organization-policy-rules.md)). The keys of the
ported rules mirror the go-analysis v1 YAML schema field for field; each
snake_case key is spelled in kebab-case, and structure, value types, and
meaning are unchanged. Native policy rules add keys that have no go-analysis
equivalent. Package values are exact import paths or trailing `/...` package
trees, except in the native structural keys, whose package patterns also
accept `*` and `{package}` for any one path segment. Package values never
depend on the project root. Configuring a key never enables a rule; policy
rules are still selected by exact ID in `lint.rules`.

| Key | go-analysis key | Shape |
| --- | --- | --- |
| `entrypoints` | `entrypoints` | package list |
| `init-packages` | `init_packages` | package list |
| `context-owners` | `context_owners` | package list |
| `http-timeout-exceptions` | `http_timeout_exceptions` | package list |
| `interface-provider-packages` | `interface_provider_packages` | package list |
| `classified-adapter-packages` | `classified_adapter_packages` | package list |
| `idempotent-consumer-packages` | `idempotent_consumer_packages` | package list |
| `idempotent-mutation-packages` | `idempotent_mutation_packages` | package list |
| `outbox-relay-packages` | `outbox_relay_packages` | package list |
| `typed-identifier-packages` | `typed_identifier_packages` | package list |
| `typed-identifier-allowed-packages` | `typed_identifier_allowed_packages` | package list |
| `constructor-only-types` | none (native) | type list, each `import/path.Name` |
| `constructor-only-packages` | none (native) | package list |
| `constructor-only-allowed-packages` | none (native) | package list |
| `backend-error-boundaries` | `backend_error_boundaries` | package list |
| `[[packages]]` | `packages` | `pattern`, `layer`, `context`, `allow-imports`, `deny-imports`, `blocking-functions` |
| `[[layers]]`, `[[contexts]]` | `layers`, `contexts` | `name`, `may-import` |
| `[[constructors]]` | `constructors` | `package`, `symbols` |
| `[[resource-constructors]]` | `resource_constructors` | `package`, `symbol`, `cleanup-result`, `allowed-packages` |
| `[[transactions]]` | `transactions` | `package`, `symbol`, `result`, `rollback-method` |
| `[[lock-sensitive-calls]]` | `lock_sensitive_calls` | `package`, `symbol`, `allowed-packages` |
| `[[sensitive-types]]` | `sensitive_types` | `package`, `name` |
| `[[sensitive-sinks]]` | `sensitive_sinks` | `package`, `symbol`, `arguments`, `variadic-from`, `allowed-packages` |
| `[[forbidden-apis]]` | `forbidden_apis` | `package`, `symbol`, `replacement`, `allowed-packages` |
| `[[backend-clients]]` | `backend_clients` | `package`, `allowed-packages` |
| `[[mutable-globals]]` | `mutable_globals` | `package` |
| `[[interface-names]]` | `interface_names` | `package`, `required-prefix`, `required-suffix`, `allowed-names` |
| `[[metric-label-types]]`, `[[metric-label-name-types]]` | `metric_label_types`, `metric_label_name_types` | `package`, `name` |
| `[[metric-label-sinks]]`, `[[metric-label-name-sinks]]` | `metric_label_sinks`, `metric_label_name_sinks` | `package`, `symbol`, `arguments`, `variadic-from` |
| `[[backend-error-sources]]` | `backend_error_sources` | `package`, `symbol`, `result` |
| `[[backend-error-passthroughs]]` | `backend_error_passthroughs` | `package`, `symbol`, `result`, `arguments`, `variadic-from` |
| `[[goroutine-fanout]]` | `goroutine_fanout` | `package`, `max-static` |
| `[[forbidden-types]]` | none (native) | `packages`, `types`, `reason` |
| `[[denied-modules]]` | none (native) | `module`, `reason`, `transitive` |
| `[[required-modules]]` | none (native) | `module`, `reason` |
| `[[package-layouts]]` | none (native) | `pattern`, `required-files`, `optional-files`, `required-subpackages`, `subpackages`, `closed`, `[[contents]]` with `files`, `require`, `deny` |

`constructor-only-packages` governs every exported non-interface type of a
package, including its configuration, command and result structs, which
callers build as literals on purpose. List the invariant types explicitly
instead wherever a package holds anything else:

```toml
[lint.policy]
constructor-only-types = [
  "example.com/service/internal/money.Amount",
  "example.com/service/internal/shipment.ShipmentID",
]
constructor-only-allowed-packages = ["example.com/service/internal/adapter/wire/..."]
```

Unknown keys MUST fail. The reserved `adapter-roots` key MUST fail with a
pointer to `backend-clients`. A `[[packages]]` entry MUST fail when it allows
imports without denying any, or when it declares no layer, context, denied
import, or blocking function. Each policy rule validates the keys it owns when
it is constructed from the policy, so `glippy config check` reports invalid
policy for every registered policy rule. The go-analysis `version`,
`exceptions`, and `generated` keys have no `[lint.policy]` equivalent: the
version is the configuration version, and the other two are replaced as ADR
0023 describes. go-analysis `rules.<id>.status` becomes the rule's severity in
`lint.rules`, and its promotion record becomes a `[lint.policy.promotions]`
entry.

A policy rule that `lint.rules` sets to `error` is blocking and MUST have a
promotion record keyed by its rule ID; a record for a rule that `lint.rules`
does not set to `error`, or for a rule outside the policy group, MUST fail.
`version` MUST be a semantic version and `evidence` MUST be non-empty:

```toml
[lint.rules]
"lifecycle/no-init" = "error"
"context/no-background" = "warn"

[lint.policy.promotions."lifecycle/no-init"]
version = "1.0.0"
evidence = "zero findings across the application corpus"
```

Path overrides and command-line lint levels are subtree or invocation policy,
not promotions, and need no record. `lint.warnings-as-errors` is an escalation
of every warning, not a promotion, and also needs none; a project that keeps
policy rules advisory under `fail-on = "error"` therefore leaves it off. Rolling a promotion back sets the rule to
`warn` and removes its record in the same change. `glippy config show` prints
`lint.policy: configured` and every promotion record when a policy is
configured, and nothing about policy otherwise. A configured policy MUST
contribute to configuration and cache identity; an absent table, an empty
table, or a table of only empty lists MUST NOT change it.

## Discovery And Precedence

Without `--config`, Glippy discovers one project configuration by walking upward
from each input to the nearest module, workspace, or repository root and then
selecting the nearest configuration at or above that boundary. Inputs that
resolve to different project configurations form separate deterministic runs.
Schema version 1 does not provide implicit parent merging or nested
configuration.

An explicit `--config` selects exactly that file and disables discovery.
Precedence is built-in defaults, selected configuration, matching ordered path
overrides, then explicit command-line lint levels and warning escalation.
`--except` remains an absolute exclusion and a command-line `forbid` cannot be
lowered. Override paths remain relative to each input's discovered project
root even when one explicit configuration is reused across multiple roots. If
an explicit configuration is used without any project boundary, its directory
is the override root and outside inputs fail instead of receiving guessed path
ownership. Environment
variables MUST NOT silently override formatter or lint policy. Build tags,
GOOS, GOARCH, and cgo selection come from `[analysis]`; toolchain and
module/workspace state remain explicit analysis inputs and cache keys.

`GLIPPY_CACHE_DIR` MAY select the normalized absolute cache root when persistent
analysis caching is enabled. It does not change whether caching is enabled and
MUST NOT override the configured retention limits. Without the variable, the CLI MUST use the
platform user-cache directory beneath `glippy/analysis`. The store resolves and
validates the prospective target outside the selected project before creation,
then opens each resolved path component through pinned rooted handles so a
later symlink change cannot redirect cache operations into the project.

The persistent cache stores native rule results and the results of adapted
analyzers that use facts; adapted analyzers without facts are never cached.
It does not record the directories an analyzer lists. An adapted analyzer whose
result depends on directory listings, such as package-layout, therefore MUST
NOT use facts in any step, and only the adapted analyzer itself, not a
prerequisite, MAY report directory reads; adaptation refuses both. Such an
analyzer runs on every invocation, and the editor revalidates its retained
results by listing the recorded directories again.

Nested configuration or inheritance MAY be introduced only after a concrete
multi-root journey demonstrates that typed path overrides are insufficient.
Any such addition MUST define cycle handling, boundary rules, and a migration
decision.

## File Policies

Defaults:

- generated files are readable and diagnosable but not writable;
- vendor, module-cache, and VCS metadata trees are excluded;
- `testdata` and fixtures are included only when explicitly selected or
  matched by a configured path policy;
- symlinks are not followed for recursive discovery and explicit symlink
  writes are refused until race-safe semantics are proven;
- files outside the authorized project root require explicit selection and
  are never reached through traversal; and
- invalid configuration aborts the complete run before any write.

Rules and formatter behavior MAY define test-file or generated-file
eligibility, but a rule MUST NOT construct its own discovery policy.
