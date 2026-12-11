# Decision Coverage

The required product decisions are covered as follows. A provisional or
deferred status is an explicit gate, not silent approval.

| Required decision | Record |
| --- | --- |
| Product, binary, and module name | ADR 0001 records immutable Gox v0.1 history; ADR 0016 owns the post-v0.1 Glippy migration and first-stable compatibility window |
| Supported Go versions | ADR 0008 and supported-version policy; Go 1.25 through Go 1.27 accepted |
| Source/trivia representation | ADR 0005 and source model specification |
| Document IR and line breaking | ADR 0002 |
| Width and tabs | ADR 0003 |
| Comment attachment | ADR 0009; initial project-owned corpus proof complete |
| Directive preservation | ADR 0009; initial project-owned corpus proof complete |
| Import organization ownership | Formatter specification; layout only. ADR 0018 permits exact fix-owned additions and cleanup caused by accepted edits |
| Gofmt fixed point | ADR 0004; product-wide fixed point rejected with recorded divergences |
| Semantic equivalence | Equivalence specification |
| Invalid-source formatting | Source model specification; diagnostic-only |
| Rule API and `go/analysis` | ADR 0006 and lint specification; native package-wide types rules plus syntax, typed DAG, package-fact, and object-fact adapters implemented |
| Analysis requirement tiers | ADR 0005; ADR 0017 owns cross-package semantic effect facts; ADR 0025 makes range-over-func loop bodies SSA callbacks |
| CI analysis target matrices | ADR 0020; typed lint, combined check, baselines, reporters, and cache identity implement the bounded matrix contract |
| Target matrix merge for dead-code rules | ADR 0024; rules that report an absence keep a finding only when every target that compiled its file reports it, and unmatched reachability roots only when no target resolves them |
| Project semantic contracts | ADR 0021; strict static contract files seed exact versioned effects without executable plugins |
| Curated lint profiles | ADR 0022; default, recommended, strict, and pedantic compose versioned policy before exact overrides |
| Organization policy rules | ADR 0023; go-analysis rules join an exact-ID-only `policy` group with typed `[lint.policy]` configuration, unchanged rule IDs, and a corpus equivalence proof |
| Suppression syntax and reasons | ADR 0006, lint specification, and public suppression reference; exact-rule grammar implemented |
| Fix safety and conflicts | ADR 0006 and fix specification |
| Configuration discovery | ADR 0007 and schema-version-1 configuration contract; strict discovery and precedence implemented |
| Composable lint policy | ADR 0014; preset unions, warning escalation, and restriction boundaries implemented |
| Deterministic lint baselines | ADR 0015; source-bound generation, stale and expiry policy, fix exclusion, and additive machine reporting implemented |
| Generated, vendor, and testdata behavior | ADR 0007 and schema-version-1 configuration contract; default policies implemented |
| Cache inputs and invalidation | ADR 0008 and cache specification; default-on typed CLI ownership, canonical configuration identity, and bounded post-run pruning implemented |
| Machine diagnostics | ADR 0011 and public machine-output reference; schema version 1 covers formatter, lint, fix, typed, rule, and opt-in statistics reports, while combined check uses schema version 2. ADR 0019 keeps observational cost outside ordinary diagnostics |
| Formatter diff output | ADR 0012; bounded text-only unified differences |
| Editor architecture | ADR 0013; stdin/stdout formatter accepted, persistent service evidence-gated |
| Extension mechanism | Syntax and audited typed `go/analysis` adapters plus ADR 0021 static semantic contracts implemented; no dynamic plugin API initially |
| Formatter and rule compatibility | ADR 0008 |

The shared frontend and single-file edit model have no open question that
currently requires replacing them. Remaining provisional decisions constrain
compatibility, naming, and later product surfaces rather than the foundational
source or edit representation.
