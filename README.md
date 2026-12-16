# Glippy

Glippy is a formatter, linter and safe fixer for Go, in one binary. The
formatter makes deterministic, width-aware layout decisions that gofmt leaves
alone. The linter groups its rules the way Clippy does, ships curated profiles
from a low-noise default up to pedantic, and only applies fixes that pass
conflict, parse and type validation.

```go
if _,err:=client.Discover(nil);!errors.Is(err,ErrContextRequired){t.Fatal(err)}
```

becomes

```go
if _, err := client.Discover(nil); !errors.Is(err, ErrContextRequired) {
	t.Fatal(err)
}
```

Glippy runs on macOS and Linux (amd64 and arm64) and checks Go 1.25 through
1.27 source.

## Install

```sh
go install github.com/faustbrian/glippy/cmd/glippy@v1.13.1
glippy version
```

Installing from source needs Go 1.27. Prebuilt archives with checksums and
provenance attestations are on the
[GitHub release](https://github.com/faustbrian/glippy/releases/tag/v1.13.1).
Pin the same version for every developer and CI job.

## Quickstart

Run these from the root of your module:

```sh
glippy init                 # write a starter .glippy.toml
glippy fmt --diff .         # preview formatting changes
glippy fmt --write .        # apply them
glippy lint ./...           # report lint findings
glippy lint --fix ./...     # apply safe fixes
glippy check ./...          # formatting and lint together, never writes
```

`glippy check` exits 0 when everything is clean, 1 when there are formatting
differences or findings, 2 to 6 for tool, source, configuration or filesystem
failures, and 130 when it is cancelled or exceeds its deadline. Use it in CI
and pre-commit hooks. The [command reference](docs/command-reference.md)
lists every exit code.

Glippy replaces gofmt, gofumpt and golines; don't run another formatter after
it. The [migration guide](docs/migration-from-go-formatters.md) covers the
switch.

## Configure

Glippy reads `.glippy.toml` from the project root. A profile picks a curated
set of rules, and `[lint.rules]` adjusts single rules on top of it:

```toml
version = 1

[lint]
profile = "recommended"

[lint.rules]
discarded-error = "warn"     # add a rule the profile leaves out
nilness = "off"              # turn off a rule the profile enables
direct-panic = "error"       # restriction rules are enabled by ID only
"lifecycle/no-init" = "warn" # policy rules use their quoted ID
```

| Profile | Enables |
| --- | --- |
| `default` | The `correctness` group: code that is almost certainly wrong. |
| `recommended` | `default` plus a reviewed low-noise set of `suspicious` rules. |
| `strict` | The `correctness`, `suspicious`, `performance`, `complexity` and `style` groups. |
| `pedantic` | `strict` plus the `pedantic` group. |

No profile enables `nursery`, `restriction` or `policy` rules. Restriction
rules, such as `direct-panic` or `exported-api-documentation`, and policy
rules, such as `architecture/import-boundary`, are enabled one by one by ID.
Policy rules also read their settings from the `[lint.policy]` table.

Run `glippy config show` to see the resolved rule set, and
`glippy explain <rule>` for any rule's documentation.

## CI

```yaml
- uses: actions/setup-go@v5
  with:
    go-version: "1.27"
- run: go install github.com/faustbrian/glippy/cmd/glippy@v1.13.1
- run: go mod download
- run: glippy check ./...
```

Glippy never downloads modules itself, so download the project's
dependencies first unless they are vendored.

For a repository with existing findings, record them in a baseline with
`glippy lint --generate-baseline=.glippy-baseline.json ./...`, or gate only
changed code with `glippy check --new-from=origin/main ./...`. The
[CI guide](docs/ci-and-precommit.md) has pinned GitHub Actions, Woodpecker and
pre-commit setups.

## Documentation

- [Setup guide](docs/setup.md): install and configure Glippy in a repository,
  step by step.
- [Rule index](docs/rules.md): every rule by group, with its profiles, fixes
  and a one-line summary.
- [Editor integration](docs/editor-integration.md): format on save and the
  `glippy lsp` language server.
- [Documentation index](docs/README.md): configuration, suppressions,
  baselines, editors, machine output and the command reference.

## Reporting Issues And Contributing

Report bugs, false positives and feature requests as
[GitHub issues](https://github.com/faustbrian/glippy/issues). Include the
Glippy version, the command you ran, and the smallest source that shows the
problem. Report security issues privately as described in
[SECURITY.md](SECURITY.md).

Pull requests are welcome. Run `scripts/install-hooks.sh` once per clone; each
worktree then runs its own `.githooks/pre-push`, which runs CI's format check
and self-lint before each push. The [contributor guide](docs/contributing.md)
covers the architecture and how new rules are admitted.

## License

Glippy is released under the [BSD Zero Clause License](LICENSE).
