# Glippy Documentation

Pages in the first part are for people using Glippy in their repositories.
Pages under [Project internals](#project-internals) record how Glippy is built,
decided and released; you don't need them to use it.

## Get Started

- [Setup guide](setup.md): install Glippy and configure it for a repository,
  step by step.
- [Migrating from gofmt, gofumpt or golines](migration-from-go-formatters.md):
  make Glippy the only formatter without churn.

## Configure

- [Configuration reference](spec/configuration.md): every `.glippy.toml` key,
  profiles, presets, rule options, path overrides and `[lint.policy]`.
- [Suppressions](suppressions.md): `//glippy:ignore` directives, reasons and
  expiry dates.
- [Baselines](baselines.md): record existing findings so CI fails only on new
  ones.
- [Project semantic contracts](spec/project-contracts.md): describe your own
  APIs' no-return, ownership and result behavior to the analysis.

## Rules

- [Rule index](rules.md): every rule by group, with its profiles, fixes and a
  one-line summary.
- [Rule catalog](lint-rules.md): each rule's full documentation, options,
  known limitations and examples. `glippy explain <rule>` prints the same
  entry.
- [Formatter rules](formatter-rules.md): the layout the formatter produces.
- [Go vet compatibility](go-vet-compatibility.md): which `go vet` analyzers
  Glippy covers and which it does not.
- [Staticcheck parity](staticcheck-parity.md): which Glippy rule covers each
  Staticcheck check, and the harness that compares their findings.

## Integrate

- [CI and pre-commit](ci-and-precommit.md): GitHub Actions, Woodpecker,
  generic shell CI and a versioned Git hook.
- [Editor integration](editor-integration.md): format on save and the
  `glippy lsp` language server.
- [Machine output](machine-output.md): the JSON, GitHub annotation and SARIF
  reporters.
- [Shell completion](shell-completion.md): Bash, Zsh and Fish.

## Reference

- [Command reference](command-reference.md): every command, flag and exit code.
- [Support policy](support-policy.md) and
  [supported Go versions](supported-go-versions.md).
- [Compatibility policy](compatibility-policy.md): what may change between
  releases.
- Release notes: [v1.2.0](releases/v1.2.0.md), [v1.1.0](releases/v1.1.0.md),
  [v1.0.0](releases/v1.0.0.md).

## Project Internals

These pages are for contributors and maintainers.

- [Contributing](contributing.md): architecture, design principles and the
  rule admission workflow.
- [Architecture decisions](decisions/README.md): the ADRs behind the design.
- [Specifications](spec/): the normative CLI, cache, formatter, lint engine,
  fix safety and source model contracts.
- [Research](research/): rule admission records, audits and release evidence.
- [Rule roadmap](rule-roadmap.md), [v1 roadmap](v1-roadmap.md) and
  [risk register](risk-register.md).
- [Release artifacts](release-artifacts.md): how release archives are built
  and verified.
- [Benchmarks](../benchmarks/README.md): performance methodology and results.
