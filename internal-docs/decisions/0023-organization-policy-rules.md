# ADR 0023: Organization Policy Rules

- Status: accepted
- Date: 2026-12-03

## Context And Evidence

Two Go analysis engines are maintained for one organization. Glippy owns
formatting, the generic lint groups, the safe fixer, baselines, and the typed
fact engine. `github.com/faustbrian/go-analysis` v1.4.0 is a separate
config-driven policy pack: 26 analyzer packages that report 27 rule IDs for
architecture, context, HTTP, lifecycle, money, messaging, idempotency, typed
identifiers, observability, safety, and secrets. It has its own driver, strict
YAML policy, suppressions, configuration exceptions, JSON and SARIF reports,
corpus runner, and advisory-to-blocking promotion records. Every new
organization rule currently raises the question of which engine it belongs in.

The only production consumer is the external application codebase. It pins
go-analysis v1.4.0 by module hash and executable SHA-256 in one installer
script, keeps one canonical application policy, runs the per-application gate
in ten application pipelines, and runs a separate corpus workflow. That
workflow analyzes each application in parallel and sequential scheduling,
requires byte-identical reports, normalizes each report to rule, package,
repository-relative file, enclosing top-level declaration, message, and count,
and compares the result with a reviewed per-application baseline and a
per-rule classification table. Two rules, `lifecycle/no-init` and
`security/sensitive-sink`, are promoted to blocking. The policy uses no
configuration exceptions, no generated-file exclusions, and no source
suppressions. A second, local-only corpus covers the reusable `go-*` modules
with its own advisory policy.

Facts about go-analysis v1.4.0 that constrain the port:

- Every analyzer is a self-contained `go/analysis` analyzer with no
  prerequisites, facts, result type, flags, or suggested fixes. Configured
  analyzers are built by `New(Options) (*analysis.Analyzer, error)` from typed
  option structs. `money/no-float-amount` and `api/backend-error-boundary`
  build a private SSA program from pass state inside their run callback.
- The driver loads root packages with `packages.LoadSyntax` and without test
  variants, so test files and external test packages are never analyzed. It
  analyzes generated files unless an exact path is both listed and carries
  the generated header.
- Each diagnostic message begins with its rule ID, for example
  `lifecycle/no-init: package init hides construction and lifecycle
  ownership`. The monorepo's normalized baselines contain these messages
  verbatim.
- Status (`disabled`, `advisory`, `blocking`) alone controls the exit status.
  Advisory findings never fail a run. Blocking status requires a semantic
  `promotion.version` and a non-empty `promotion.evidence` record. Severity
  (`info`, `warning`, `error`) only labels report descriptors.
- go-analysis builds with `golang.org/x/tools` v0.53.0; Glippy pinned
  v0.50.0 when this decision was accepted.

Glippy facts that constrain the design:

- Native rule IDs match `^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`, so the
  go-analysis `category/name` IDs are currently invalid.
- The `restriction` group already models Clippy's restriction lints: it is
  selectable only by exact rule ID, and no profile includes it
  ([ADR 0014](0014-composable-lint-policy.md),
  [ADR 0022](0022-curated-lint-profiles.md)).
- The typed `go/analysis` package adapter
  ([lint engine specification](../spec/lint-engine.md#goanalysis-interoperability))
  preserves analyzer messages verbatim and enters adapted findings into the
  native ordering, suppression, baseline, and reporting pipeline. Its option
  binding supports only boolean, integer, and string flags on fresh factory
  graphs; structured policy values cannot be bound.
- Typed CLI loads always enable test variants.
- Every visible diagnostic, at `warn` or `error`, exits with findings (1).
- Machine output identifies source by absolute path, source digest, and byte
  range; it has no package or line field.
- Rule options are per rule and scalar or string-list only. go-analysis policy
  is one shared typed document: `entrypoints` serves both
  `context/no-background` and `lifecycle/no-process-control`, and `packages`
  serves both `architecture/import-boundary` and
  `context/blocking-api-context`.

## Decision

Glippy hosts every go-analysis rule as a member of a new opt-in `policy`
group, configured by one typed `[lint.policy]` section, executed through the
existing typed `go/analysis` package adapter, and proven equivalent on the
monorepo corpus before the monorepo switches. go-analysis is then frozen with
a deprecation-only release and archived. Each default below records its
reason.

### Policy group and selection

Add the `policy` preset group. Like `restriction`, it is selectable only by
exact rule ID in `lint.rules`; `presets = ["policy"]` and wholesale
command-line selection fail, and no profile includes it.

Reason: a project must choose each organization rule deliberately, and a new
policy rule shipped in a Glippy minor release must not appear in an existing
project without a configuration change. Exact selection also makes the
`lint.rules` table the single per-rule status record, which is what the
go-analysis `rules` map is today. Wholesale selection was the closest copy of
go-analysis behavior, where every unconfigured rule runs advisory, but it
would let a pin bump silently enlarge the gated rule set.

Policy rules may also carry a secondary category (`architecture`, `context`,
`http`, `lifecycle`, `money`, and so on) taken from the go-analysis rule
metadata for documentation and `explain` output. Categories are not
selectable groups.

### Rule IDs

Keep every go-analysis rule ID unchanged as its Glippy rule ID. Extend the
rule ID grammar so a `policy` rule, and only a `policy` rule, may carry one
category prefix:
`^(?:[a-z][a-z0-9]*(?:-[a-z0-9]+)*/)?[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`.
Registry validation rejects a prefix on any other group and rejects a policy
rule without one. Suppression directives, `lint.rules` keys (quoted TOML keys),
path overrides, baselines, `explain`, `--only`, `--except`, and lint-level
directives accept the prefixed form unchanged.

Reason: the prefixed IDs are embedded in every diagnostic message and
therefore in every reviewed monorepo baseline, classification row, and
promotion record. A renamed ID would change the normalized reports or force a
second translation table into the equivalence proof. The prefix also cannot
collide with an existing unprefixed native ID.

| go-analysis ID | Glippy ID | Analyzer package |
| --- | --- | --- |
| `api/backend-error-boundary` | same | `backenderror` |
| `api/forbidden-call` | same | `forbiddenapi` |
| `api/interface-naming` | same | `interfacenaming` |
| `api/interface-placement` | same | `interfaceplacement` |
| `architecture/import-boundary` | same | `importboundary` |
| `context/blocking-api-context` | same | `blockingcontext` |
| `context/no-background` | same | `nobackground` |
| `context/no-stored-context` | same | `nostoredcontext` |
| `domain/typed-identifier` | same | `typedidentifier` |
| `http/client-timeout` | same | `httpclienttimeout` |
| `http/no-default-client` | same | `nodefaulthttp` |
| `lifecycle/cleanup-ownership` | same | `cleanupownership` |
| `lifecycle/lock-across-call` | same | `lockacrosscall` |
| `lifecycle/no-constructor-goroutine` | same | `constructorgoroutine` |
| `lifecycle/no-global-goroutine` | same | `globalgoroutine` |
| `lifecycle/no-init` | same | `noinit` |
| `lifecycle/no-process-control` | same | `noprocesscontrol` |
| `lifecycle/transaction-rollback` | same | `transactionrollback` |
| `lifecycle/unbounded-goroutine-fanout` | same | `goroutinefanout` |
| `messaging/outbox-only` | same | `outboxonly` |
| `money/no-float-amount` | same | `floatamount` |
| `observability/dynamic-label-name` | same | `metriccardinality` |
| `observability/high-cardinality-label` | same | `metriccardinality` |
| `resilience/idempotent-mutation` | same | `idempotentmutation` |
| `safety/no-mutable-global` | same | `mutableglobal` |
| `security/no-unsafe` | same | `nounsafe` |
| `security/sensitive-sink` | same | `sensitivesink` |

The overlapping native restriction rules `process-exit`, `context-background`,
and `context-todo` keep their own IDs and narrower reporting boundaries. Each
policy rule's documentation names the overlap; neither rule replaces the
other in this change.

### Status, severity, and exit status

Map go-analysis status onto Glippy severity:

| go-analysis | Glippy |
| --- | --- |
| `disabled` | `off`, or the rule omitted from `lint.rules` |
| `advisory` | `warn` |
| `blocking` | `error` |

Every policy rule's default severity is `warn`, which matches the go-analysis
`DefaultStatus` of `advisory` for all 27 rules.

Add one optional configuration field, `lint.fail-on`, with values `warn`
(the default and the current behavior) and `error`. With `fail-on = "error"`,
visible `warn` diagnostics are still reported by every reporter but do not by
themselves produce the `findings` outcome or exit status 1; visible `error`
diagnostics, baseline problems, suppression problems, and unused suppressions
still do. Warning escalation (`warnings-as-errors`, `-D warnings`) runs first,
so it continues to turn every warning into a failing error. The field affects
only the outcome, never analysis, so it is not a cache-key input.

Reason: this reproduces the go-analysis exit contract exactly (0 with advisory
findings only, 1 with blocking findings) without a new severity value, which
would be a machine-schema change, and it is Clippy's own default, where `warn`
does not fail and `-D warnings` does. The alternative, keeping today's exit
behavior and carrying accepted advisory findings in a Glippy baseline, was
rejected: it would make every new advisory finding fail the per-application
gate, which is a promotion of all 27 rules by another name, and it would
duplicate the codebase's reviewed normalized baselines in a second format.

The go-analysis `rules.<id>.severity` descriptor override has no Glippy
equivalent and is not ported. No consumer sets it.

### Promotion records

A policy rule configured at `error` in `lint.rules` requires a promotion
record; a record for a rule not at `error` is invalid:

```toml
[lint.rules]
"lifecycle/no-init" = "error"
"context/no-background" = "warn"

[lint.policy.promotions."lifecycle/no-init"]
version = "1.0.0"
evidence = "zero findings across the application corpus; see evidence file"
```

`version` is a semantic version and `evidence` is non-empty, exactly as in
go-analysis. Path overrides, command-line levels, and warning escalation are
invocation, subtree, or project-wide escalation policy and do not require
records; only the project-wide `lint.rules` severity is the promotion
decision. Records enter canonical
configuration identity and `config show`.

Reason: the records are the reviewed governance evidence for every blocking
rule today. Keeping them beside the severity keeps a promotion and its
rollback a single reviewable configuration change.

### Configuration schema

Add a typed `[lint.policy]` table that mirrors the go-analysis YAML schema
field for field. The only systematic change is spelling: every snake_case key
becomes kebab-case to match the rest of `.glippy.toml` (`sensitive_sinks`
becomes `sensitive-sinks`, `variadic_from` becomes `variadic-from`,
`rollback_method` becomes `rollback-method`). Structure, value types, list
order semantics, defaults, and validation are unchanged:

```toml
[lint.policy]
entrypoints = ["example.com/service/cmd/service"]
init-packages = ["example.com/service/internal/runtimeinit"]

[[lint.policy.transactions]]
package = "database/sql"
symbol = "DB.BeginTx"
result = 0
rollback-method = "Rollback"

[[lint.policy.sensitive-types]]
package = "example.com/security"
name = "Token"

[[lint.policy.sensitive-sinks]]
package = "log/slog"
symbol = "Logger.Log"
arguments = []
variadic-from = 3
```

Validation ports go-analysis `analysis/config.go` and the driver's
option construction rules: strict unknown-field rejection, exact package or
trailing `/...` patterns, overlap rejection, acyclic layer and context graphs
with deterministic cycle traces, kebab-case partition names, symbol syntax,
non-negative argument positions, and the reserved `adapter_roots` rejection.
Package patterns are import paths, so they do not depend on the project root.
Policy rules accept no `lint.rule-options` entries, matching the go-analysis
rejection of `rules.<id>.options`. The resolved policy enters canonical
configuration identity, so a policy change invalidates cached typed results.

Not ported, with reasons:

- `exceptions`: no consumer uses them, and they read the wall clock for
  expiry, which Glippy forbids for deterministic results. Use an exact
  reasoned `//glippy:ignore` suppression or a path override. A configuration
  that needs them can add a deterministic exception record with an explicit
  cutoff in a later minor release.
- `generated`: policy rules set `RunOnGenerated`, which matches the
  go-analysis default of analyzing generated files. An exact exclusion becomes
  a `[[lint.overrides]]` entry that sets the rule to `off` for that path.
- `//analysis:ignore` directives: no consumer uses them. Glippy suppressions
  use `//glippy:ignore <rule-id> -- reason`; projects that require reasons set
  `lint.suppressions.require-reason = true`. The analyzer-owned markers
  `//analysis:idempotent` and `//analysis:untyped-identifier` are part of
  those rules' reporting boundaries and keep their exact spelling.
- `sync-policy`, the vettool mode, and the `rules` inventory command: Glippy's
  `config check`, `config show`, `explain`, and `rules` cover inventory and
  validation; the only consumer keeps its policy in its own repository and
  does not use sync or vet.

### Execution

Port each analyzer as a `go/analysis` analyzer and run it through the typed
package adapter. Do not rewrite rules on the native fact engine during the
port.

The analyzer sources move into `internal/policy/upstream`, which mirrors the
go-analysis v1.4.0 module layout, as copies whose only changes are the
`github.com/faustbrian/go-analysis/` import prefix and Glippy's own
formatting, which Glippy's CI requires. The port verifies the source module
against its recorded `go.sum` hash. A manifest records, per file, the
SHA-256 of the upstream token stream for Go sources (layout-only differences
such as line breaks and trailing commas in broken lists are the only things
it ignores) and of the exact bytes for fixtures, and a test fails when a copy
drifts, so any later divergence is a deliberate, reviewed change. Upstream
`analysistest` fixtures move with their analyzers byte for byte and must pass
unchanged.

Reviewed divergences since the port, each recorded with its own fixture while
the upstream fixtures still pass unchanged:

- `http/no-default-client` accepts an `http.DefaultTransport` assertion into a
  new local that is only ever cloned, and a reference that a constant `fmt`
  format prints only with `%T`.
- `http/client-timeout` checks element literals whose `http.Client` or
  pointer-to-`http.Client` type comes from an enclosing slice, array or map and
  reports them at their opening brace, where go-analysis v1.4.0 panics on the
  missing type expression.
- `http/client-timeout` checks a literal whose type is a type parameter, as an
  element or written out, when every type in the parameter's type set is
  `http.Client`, or every one is `*http.Client`, including an elided pointer
  element of such a type parameter; go-analysis v1.4.0 skips them.
- `resilience/idempotent-mutation` does not inspect a go-jsonrpc method whose
  constant name declares a read: its operation, after the last `.` or `/`,
  starts with get, list, query, search, find, fetch, lookup, retrieve, read,
  count, describe, show or suggest and has no later `or` or `and` word. It
  also skips a mutating HTTP route whose handler expression, or go-router
  route whose `Handler` field, holds a go-jsonrpc `HTTPHandler`, because the
  dispatcher's methods are checked where they are registered in a governed
  package. go-analysis v1.4.0 presumes every method mutates and reports
  dispatcher mounts, which made 25 of 43 findings in one application codebase
  false positives.

Reason: identical code over an identical pass is the lowest-risk route to
identical findings. A rewrite onto native facts would make every finding a new
claim that must be re-proven. Importing the go-analysis module as a
dependency was rejected because the module is about to be archived, so no
rule could ever be fixed, and because its public API would become part of
Glippy's dependency surface. A later rewrite of an individual rule onto
native facts remains allowed when it is proven against the same
equivalence harness.

Two adapter extensions are required:

1. A policy-bound analyzer factory. The existing factory contract (two fresh
   graphs with identical topology at admission, one bound graph per typed
   invocation, contract drift fails) is kept, but the factory receives the
   resolved, immutable `[lint.policy]` value and may return a construction
   error instead of receiving flag bindings. A construction error is an
   invalid configuration (exit 3), not an internal error. This replaces the
   go-analysis driver's `buildSpecs`, which is ported as one option-mapping
   function per rule.
2. Test-variant exclusion. Policy rule metadata declares that the rule runs
   only on ordinary package variants: augmented test variants, external test
   packages, and every `_test.go` file are never analyzed or reported. This
   reproduces the go-analysis load without disabling test variants for native
   rules in the same run.

The two analyzers that build private SSA programs are admitted under the
existing read-only audit assertion: they construct a new `ssa.Program` from
the pass's file set, syntax, and type information and never mutate shared
state. They declare no SSA prerequisite, so the adapter's rejection of
declared SSA requirements does not apply. Before those rules are ported,
Glippy upgrades `golang.org/x/tools` to v0.53.0, the version go-analysis
v1.4.0 is built with, with its own corpus regression evidence, so SSA
construction and type-checker behavior cannot differ between the engines.

Those two analyzers receive every compiled file of a package in
`pass.Files`, including cgo-processed files, as the `go/analysis` checker
provides. A diagnostic in a cgo-processed file is mapped back through the line
directives cgo writes and reported in the file that imports C, when the range
covers whole tokens there whose text is the compiled text byte for byte, since
cgo's `/*line :L:C*/` comments can place generated text on unrelated columns.
A range that does not becomes a point at its start when that start's token
matches, and the diagnostic is dropped otherwise, as it is in cgo's own
generated code, which maps to no original file. Positions under a columnless
`//line f:N` directive do not map. Such diagnostics carry no fixes, which no
analyzer that sees compiled syntax suggests today. The other
policy analyzers inspect syntax and keep the editable files only, so cgo
output's own imports and file names never reach them. This deliberately
improves on parity: with only the editable files, a cgo file's package
variables had no SSA member and the two SSA analyzers panicked, aborting the
run, while go-analysis v1.4.0 also fails on such packages.

Policy rule metadata maps from go-analysis metadata: rationale becomes the
summary, remediation and the catalog entry in go-analysis `docs/rules.md`
become documentation and examples, the configuration schema becomes the
documented policy keys, and governance overlaps become documented overlaps.
The go-analysis owner field has no Glippy equivalent and is recorded in the
documentation only.

### Baselines, corpus evidence, and promotion workflow

- **Monorepo corpus baselines stay where they are, byte for byte.** They are
  consumer-owned normalized reports, not Glippy baselines, and they stay the
  drift gate. The consumer's normalizer is updated to read Glippy JSON:
  repository-relative path from the absolute `path` and the project root, the
  enclosing declaration from the range start in the digest-verified source,
  the package as module path plus directory (exact because test packages are
  excluded), and the message unchanged.
- **Glippy baselines are not used for the switch.** A consumer may later adopt
  a `.glippy-baseline.json` for policy rules as an independent decision.
- **Determinism**: go-analysis compares parallel and sequential runs. Glippy
  has no scheduling switch and guarantees deterministic ordering, so the
  consumer runs each application twice and requires byte-identical JSON.
- **Promotion** keeps the go-analysis rollout procedure (zero unexplained
  corpus findings, stable repeated output, 100% statement coverage and zero
  surviving mutants for the rule's diagnostic decisions, cost evidence, a
  rollback path) and records the result as `warn` to `error` plus a promotion
  record. Rollback returns only that rule to `warn` and removes its record.

### Equivalence proof

Add a generic harness in the nested module `tools/policyequivalence` (test-only
tooling, not shipped in the binary; a separate module so its go-analysis and
YAML dependencies never enter Glippy's own module). Given a manifest of module directories, a
go-analysis binary with a YAML policy, and a Glippy binary with the converted
TOML policy, it runs both tools on each module with the same toolchain,
`GOOS`, `GOARCH`, `CGO_ENABLED`, and `GOWORK=off`, and compares:

1. the raw multiset of rule ID, repository-relative path, line, column, and
   message, with Glippy line and column derived from the byte range in the
   digest-verified source; and
2. the normalized report produced by the consumer's normalizer from each
   tool's output.

Both comparisons must be byte-identical for every module, and each tool's
repeated run must be byte-identical. The harness also converts a go-analysis
YAML policy to the TOML schema mechanically, so the conversion itself is
tested; the converter is not a Glippy command. Every rule slice runs the harness
on the monorepo application corpus with go-analysis restricted to the rules
ported so far, and attaches the per-application result as evidence. Private
repository paths and reports stay in the consumer repository, never in
Glippy.

A known risk the raw comparison would expose: go-analysis reports positions
adjusted by `//line` directives, while Glippy ranges are physical. Any
mismatch fails the proof and is resolved before the switch, not normalized
away.

### The go-analysis v1 API promise

- Publish go-analysis v1.5.0 as a deprecation-only release: a module
  deprecation comment in `go.mod` naming Glippy, `Deprecated:` package
  documentation for every public package, a README banner, a CHANGELOG entry,
  and a DEPRECATION.md entry with the replacement, the reason, and the
  migration steps. No behavior or API change.
- Archive the GitHub repository after the monorepo switch merges. Archiving is
  read-only, not removal: the module, every tag, and the proxy and checksum
  database entries remain available, so the v1 promise that existing callers
  keep compiling and behaving the same is kept indefinitely.
- No thin shim. Glippy's policy packages stay internal, so Glippy does not
  acquire a second public Go API promise. No removal version is scheduled,
  which satisfies the go-analysis deprecation policy because nothing is
  removed.
- After archiving, go-analysis receives no further fixes, including security
  fixes; the deprecation notice says so and points to Glippy.

### Porting plan

Each slice is one pull request under about 800 non-test lines, fixtures
excluded, and meets Glippy's release bar: 100% statement coverage and zero
surviving mutants for the new diagnostic decisions, fuzzing for new decoders,
and updated docs.

1. This decision.
2. `policy` group, prefixed rule IDs in registry, configuration, suppression
   parsing, baselines, `explain`, and CLI selection. No rules yet.
3. `lint.fail-on`: configuration, outcome and exit mapping in every command
   and reporter, `config show`, documentation.
4. Upgrade `golang.org/x/tools` to v0.53.0 with corpus regression evidence.
5. `[lint.policy]` schema: decoding of every key, canonical identity, and the
   document-level checks go-analysis makes before constructing analyzers.
   Because go-analysis validates each field inside its analyzer constructor,
   field validation moves into the rule slices with those constructors.
6. Promotion records and a policy summary in `config show`.
7. Adapter extensions: the policy-bound factory and test-variant exclusion,
   with the upstream provenance check.
8. Equivalence harness and the YAML-to-TOML converter.
9. Rules `lifecycle/no-init`, `security/no-unsafe`,
   `lifecycle/no-global-goroutine`, `context/no-background`,
   `lifecycle/no-process-control`, `context/no-stored-context`, and
   `http/no-default-client`.
10. `security/sensitive-sink` and `http/client-timeout`. Both blocking rules
    are ported and proven by this point.
11. `api/interface-placement`, `lifecycle/no-constructor-goroutine`, and
    `safety/no-mutable-global`.
12. `context/blocking-api-context`, `api/forbidden-call`, and
    `api/interface-naming`.
13. `lifecycle/cleanup-ownership` and `messaging/outbox-only`.
14. `observability/high-cardinality-label` and
    `observability/dynamic-label-name`.
15. `lifecycle/transaction-rollback`.
16. `domain/typed-identifier`.
17. `api/backend-error-boundary`.
18. `lifecycle/lock-across-call`.
19. `money/no-float-amount`.
20. `architecture/import-boundary` with its layer and context option mapping.
21. `resilience/idempotent-mutation`.
22. `lifecycle/unbounded-goroutine-fanout`.
23. Full-corpus equivalence evidence for all 27 rules, catalog and roadmap
    updates, and the Glippy minor release.
24. go-analysis v1.5.0 deprecation release.
25. Monorepo switch (below), then a separate monorepo change for the reusable
    module corpus, then the go-analysis archive.

Slices split further where needed to keep each pull request within the
800-line review limit, which counts copied upstream fixtures. For example,
slice 9 ships as three pull requests, and `safety/no-mutable-global` follows
slice 11. Rules whose copied package alone exceeds that limit
(`messaging/outbox-only`, `domain/typed-identifier`,
`money/no-float-amount`, `lifecycle/unbounded-goroutine-fanout`, and
`resilience/idempotent-mutation`) need an explicit size exception and may land
after the later rules; every slice still carries its equivalence evidence.

The golangci-lint overlap mapping is a separate proposal on the tracking
issue and changes nothing in this plan.

### Monorepo switch

One pull request, with no change to any baseline or classification file:

- Replace the pinned installer with a Glippy installer that keeps the same
  subcommands (`install`, `check`, `module-env`, `analysis-env`, `version`)
  and pins the Glippy module, version, module hash, toolchain, and
  linux/amd64 executable SHA-256. It runs
  `glippy lint --config=<policy> --format=json ./...` from each application
  root. Glippy exits 0 and 1 map unchanged; every other Glippy exit status
  maps to the script's existing analyzer-failure status 2.
- Replace the YAML application policy with the converted TOML policy, which
  sets `analysis.goos = "linux"`, `analysis.goarch = "amd64"`, and
  `analysis.cgo-enabled = false`, `lint.presets = []`,
  `lint.fail-on = "error"`, all 27 policy rule IDs in `lint.rules` (`error`
  with promotion records for `lifecycle/no-init` and
  `security/sensitive-sink`, `warn` for the rest), and the typed policy.
- Update the normalizer and the blocking-rule report printer to read Glippy
  JSON; their output format is unchanged.
- Corpus script: run twice per application and require byte-identical JSON in
  place of the parallel and sequential pair.
- CI: the policy workflow validates with `glippy config check` in place of
  `validate-config`; the ten application pipelines call the new installer.
  Make target behavior is unchanged.
- Attach the harness evidence for every application.

Directory renames from `go-analysis` to `glippy` follow in a later change so
the switch diff shows the baselines untouched.

## Alternatives

- Keep two engines: rejected by the consolidation goal; it doubles baselines,
  evidence, and release machinery.
- Move Glippy's generic rules into go-analysis: rejected because Glippy owns
  the formatter, the fixer, the fact engine, and the stronger baseline and
  machine-output contracts.
- Map IDs to unprefixed Glippy names: rejected because messages, baselines,
  classifications, and promotion evidence embed the prefixed IDs.
- Port the YAML schema unchanged as a separate policy file: rejected because
  Glippy has one discovered configuration per project and a second file
  would need its own discovery, identity, and precedence rules.
- Rewrite rules on the native fact engine now: rejected for risk; allowed per
  rule later under the same equivalence proof.
- Make the `policy` group selectable wholesale: rejected so that new rules
  never enter a gate without a configuration change.
- Represent advisory status with a new severity value: rejected because
  severity values are part of machine schema version 1.

## Consequences

Glippy gains a second rule ID shape, a shared typed policy section, a
non-failing warning threshold, and 27 opt-in rules whose behavior is fixed to
go-analysis v1.4.0 until a reviewed change alters it. Projects that do not
configure the policy group see no difference: the default `lint.fail-on`
keeps the current exit behavior, and no profile selects a policy rule.

The adapter carries two more contracts to maintain. The verbatim provenance
check makes accidental drift visible, but it also keeps the upstream code
style inside `internal/policy/analyzers` until a rule is deliberately
rewritten.

go-analysis stops changing. New organization rules, including the planned
domain-value bypass and carrier error classification rules, are added to the
Glippy `policy` group.

## Revisit Trigger

Revisit when a consumer needs configuration exceptions or the vettool mode,
when a policy rule is rewritten on native facts, when a second consumer needs
policy sync across repositories, or when the equivalence proof finds a
difference that cannot be resolved without changing a reviewed baseline.
