# Setting Up Glippy In A Repository

This guide takes a Go repository from no Glippy configuration to a CI gate.
Follow the steps in order. Each step names the file it changes and the command
that confirms it worked. Run every command from the repository root, the
directory that holds `go.mod` or `go.work`. In a `go.work` workspace, keep
`.glippy.toml` and the baseline beside `go.work`.

## 1. Install A Pinned Version

Download the archive for your platform from the
[v1.15.0 release](https://github.com/faustbrian/glippy/releases/tag/v1.15.0),
verify it, and put `glippy` on your `PATH`. On an Apple silicon Mac:

```sh
base=https://github.com/faustbrian/glippy/releases/download/v1.15.0
curl -fsSLO "$base/glippy_v1.15.0_darwin_arm64.tar.gz"
curl -fsSLO "$base/glippy_v1.15.0_checksums.txt"
grep "  glippy_v1.15.0_darwin_arm64.tar.gz$" glippy_v1.15.0_checksums.txt | shasum -a 256 -c -
tar -xzf glippy_v1.15.0_darwin_arm64.tar.gz glippy
sudo mv glippy /usr/local/bin/
glippy version
```

Archives exist for `darwin_amd64`, `darwin_arm64`, `linux_amd64`, and
`linux_arm64`. Windows is not supported. Or build from source with Go 1.27:

```sh
go install github.com/faustbrian/glippy/cmd/glippy@v1.15.0
```

Glippy checks source for Go 1.25 through 1.27, and needs the `go` command on
`PATH` to load packages for type-aware rules. Every developer and CI job
should use the same Glippy version; formatting and findings can change
between releases.

## 2. Create The Configuration

```sh
glippy init --profile=recommended
glippy config check .
```

`glippy init` writes `.glippy.toml` and refuses to overwrite an existing file.
It produces:

```toml
version = 1

[format]
line-width = 100
tab-width = 8

[lint]
profile = "recommended"
warnings-as-errors = false
```

`glippy config check .` prints `configuration valid: <path> (discovered)` when
the file loads. Unknown keys, unknown rule IDs and invalid values fail with the line and
column of the problem.

## 3. Choose A Profile

A profile selects a curated set of rule groups. Set it with `profile` under
`[lint]`:

| Profile | Enables | Use it when |
| --- | --- | --- |
| `default` | `correctness` | You want only findings that are almost certainly bugs. |
| `recommended` | `correctness` plus a reviewed low-noise `suspicious` set | Most repositories. This is the suggested starting point. |
| `strict` | `correctness`, `suspicious`, `performance`, `complexity`, `style` | The codebase is already clean under `recommended`. |
| `pedantic` | `strict` plus `pedantic` | You want every stylistic simplification. |

The [rule index](rules.md) shows which profiles enable each rule. To compare
profiles on your code before choosing, run `glippy lint` against a temporary
configuration:

```sh
for profile in default recommended strict pedantic; do
  printf 'version = 1\n\n[lint]\nprofile = "%s"\n' "$profile" > /tmp/glippy-$profile.toml
  echo "$profile: $(glippy lint --config /tmp/glippy-$profile.toml --reporter=short ./... | wc -l) lines"
done
```

`profile` cannot be combined with `preset` or `presets`. To pick groups by hand
instead of using a profile, replace `profile` with a list:

```toml
[lint]
presets = ["correctness", "suspicious", "performance"]
```

## 4. Adjust Individual Rules

`[lint.rules]` sets one rule's severity to `off`, `warn` or `error`. It applies
after the profile, so it can both add and remove rules. A configuration has a
single `[lint.rules]` table: when a later step shows more `[lint.rules]` keys,
add them to that table instead of repeating the header.

```toml
[lint.rules]
nilness = "off"              # turn off a rule the profile enables
discarded-error = "warn"     # add a rule from a group the profile leaves out
excessive-nesting = "error"  # add a rule and make it fail as an error
```

Rules with options take them from `[lint.rule-options."<rule>"]`. The rule's
entry in the [catalog](lint-rules.md), or `glippy explain <rule>`, lists its
options and defaults:

```toml
[lint.rule-options."excessive-nesting"]
maximum = 4
```

To relax rules for part of the tree, such as tests or fixtures, add path
overrides. Later entries win:

```toml
[[lint.overrides]]
paths = ["**/*_test.go", "testdata/**"]

[lint.overrides.rules]
discarded-error = "off"
```

## 5. Enable Restriction Rules

Restriction rules enforce choices that are right for some codebases and wrong
for others, such as banning `panic` or requiring documentation on exported
API. No profile enables them, and the group cannot be enabled as a whole.
Enable each one by ID:

```toml
[lint.rules]
direct-panic = "error"
context-todo = "warn"
exported-api-documentation = "warn"

[lint.rule-options."exported-api-documentation"]
include-main = true
```

Most restriction rules skip test files unless their `include-tests` option is
`true`. The [restriction section of the rule index](rules.md#restriction)
lists them all.

## 6. Enable Policy Rules

Policy rules check organization rules such as import boundaries, denied
modules or package layouts. Each one is enabled by its quoted ID in
`[lint.rules]` and reads its settings from `[lint.policy]`. Configuring a
`[lint.policy]` key on its own enables nothing.

```toml
[lint.rules]
"lifecycle/no-init" = "warn"
"architecture/module-dependency-deny" = "error"

[[lint.policy.denied-modules]]
module = "github.com/pkg/errors"
reason = "use the standard errors package"

[lint.policy.promotions."architecture/module-dependency-deny"]
version = "1.0.0"
evidence = "no findings on main"
```

`architecture/module-require` and `architecture/module-require-deny` report
in go.mod instead of Go source. The first reports a main module whose go.mod
does not require a module from `[[lint.policy.required-modules]]`; the second
reports a go.mod `require` line for a module in `denied-modules`, even when
no code imports it. Both are enabled separately, and a `//glippy:ignore`
comment on the line above a go.mod line suppresses its finding, as in Go
source. Editors show only the Go findings.

```toml
[lint.rules]
"architecture/module-require" = "warn"
"architecture/module-require-deny" = "warn"

[[lint.policy.required-modules]]
module = "github.com/faustbrian/go-telemetry/v4"
reason = "every service reports through the shared telemetry module"
```

A policy rule set to `error` needs a promotion record under
`[lint.policy.promotions."<rule>"]` with a semantic `version` and non-empty
`evidence`. Rules left at `warn` need none. The
[configuration reference](configuration.md#organization-policy) lists
every `[lint.policy]` key, and the [policy section of the rule
index](rules.md#policy) lists the rules.

### Keep Wall-Clock Reads Out Of Domain Code

Domain code that calls `time.Now`, `time.Since` or `time.Until` cannot be
tested at a fixed time and drifts from the clock the rest of a request
uses. `api/forbidden-call` keeps those reads out of domain packages: forbid
the three functions, turn the rule off everywhere, and turn it back on for
the domain paths. Later overrides win, so the domain entry comes last.

```toml
[lint.rules]
"api/forbidden-call" = "warn"

[[lint.policy.forbidden-apis]]
package = "time"
symbol = "Now"
replacement = "the injected clock"

[[lint.policy.forbidden-apis]]
package = "time"
symbol = "Since"
replacement = "the injected clock"

[[lint.policy.forbidden-apis]]
package = "time"
symbol = "Until"
replacement = "the injected clock"

[[lint.overrides]]
paths = ["**"]

[lint.overrides.rules]
"api/forbidden-call" = "off"

[[lint.overrides]]
paths = ["internal/*/domain/**"]

[lint.overrides.rules]
"api/forbidden-call" = "warn"
```

Test files are never checked, so tests can still read the clock. The path
overrides apply to every `forbidden-apis` entry, so other forbidden APIs
are then checked only in the domain paths too; when that is too narrow,
leave the overrides out: each entry then applies everywhere except in the
caller packages its `allowed-packages` lists, such as the clock adapter.
Those are exact import paths; a trailing `/...` matches nothing, so list
every package that may read the clock. A reference
such as `now: time.Now`, which passes the function without calling it, is
not reported.

### Keep Environment Reads In Configuration Code

A service that calls `os.Getenv` wherever it needs a setting reads its
configuration lazily: nothing validates it at startup, nothing lists it in
one place, and a missing variable fails deep inside a request.
`api/forbidden-call` keeps those reads in the entrypoints and the
configuration package: forbid the environment functions, then turn the
rule off for those paths. Later overrides win, so the exempt entry comes
last.

```toml
[lint.rules]
"api/forbidden-call" = "warn"

[[lint.policy.forbidden-apis]]
package = "os"
symbol = "Getenv"
replacement = "the configuration loaded at startup"

[[lint.policy.forbidden-apis]]
package = "os"
symbol = "LookupEnv"
replacement = "the configuration loaded at startup"

[[lint.policy.forbidden-apis]]
package = "os"
symbol = "Environ"
replacement = "the configuration loaded at startup"

[[lint.policy.forbidden-apis]]
package = "os"
symbol = "ExpandEnv"
replacement = "the configuration loaded at startup"

[[lint.policy.forbidden-apis]]
package = "syscall"
symbol = "Getenv"
replacement = "the configuration loaded at startup"

[[lint.policy.forbidden-apis]]
package = "syscall"
symbol = "Environ"
replacement = "the configuration loaded at startup"

[[lint.policy.forbidden-apis]]
package = "golang.org/x/sys/unix"
symbol = "Getenv"
replacement = "the configuration loaded at startup"

[[lint.overrides]]
paths = ["cmd/**", "internal/config/**"]

[lint.overrides.rules]
"api/forbidden-call" = "off"
```

Test files are never checked. A `main` package outside `cmd/`, and a
package that passes the environment to a child process with
`os.Environ()`, are reported too; add each one's path to the exempt entry.
A reference that passes a function without calling it, such as
`os.Expand(text, os.Getenv)` or `lookup := os.LookupEnv`, is not reported.
As with the clock recipe, the overrides apply to every `forbidden-apis`
entry; without them, list the configuration packages in each entry's
`allowed-packages` by exact import path instead.

## 7. Format The Repository

```sh
glippy fmt --diff .
glippy fmt --write .
glippy fmt --check .
```

`fmt` takes files and directories and recurses into directories. Glippy must be
the only formatter for the files it owns: remove gofmt, gofumpt or golines
from editor save hooks, Makefiles and CI in the same change. The
[migration guide](migration-from-go-formatters.md) explains the differences.

## 8. Fix What Can Be Fixed

```sh
glippy lint --fix ./...
glippy lint --fix-suggestions --diff ./...
```

`--fix` applies safe fixes only. Suggestion and unsafe fixes need
`--fix-suggestions` or `--fix-unsafe`; add `--diff` to preview them without
writing. Every fix is validated before any file is replaced.

## 9. Record Existing Findings In A Baseline

If findings remain that you won't fix now, record them so CI fails only on new
ones:

```sh
glippy lint --generate-baseline=.glippy-baseline.json ./...
```

Then point the configuration at it:

```toml
[lint.baseline]
path = ".glippy-baseline.json"
report-stale = true
```

Commit both files. A baselined finding stays hidden until its source changes.
With `report-stale = true`, entries that no longer match anything are reported,
so the baseline shrinks as code is fixed. Regenerate it with the same command
after a deliberate cleanup. See [baselines](baselines.md) for expiry dates and
the file format.

An alternative for pull requests is to report only findings on changed lines,
without a baseline: `glippy check --new-from=origin/main ./...`.

## 10. Suppress Single Findings With A Reason

For a finding that is intended, suppress that one rule at that one place and
say why:

```go
//glippy:ignore direct-panic -- unreachable after the switch above validates kind
panic("unknown kind")
```

| Directive | Scope |
| --- | --- |
| `//glippy:ignore <rule> -- <reason>` | The next line |
| `//glippy:ignore-line <rule> -- <reason>` | The same line |
| `//glippy:ignore-start <rule> -- <reason>` | Until `//glippy:ignore-end <rule>` |
| `//glippy:ignore-file <rule> -- <reason>` | The whole file; place it before `package` |

Each directive names exactly one rule; there is no way to suppress every rule.
To make reasons mandatory:

```toml
[lint.suppressions]
require-reason = true
```

Glippy reports suppressions that no longer match a finding. See
[suppressions](suppressions.md) for ranges and expiry dates.

## 11. Run It In CI

`glippy check` reports formatting differences and lint findings together and
never writes source. Exit code 0 means clean, 1 means findings, and any other
nonzero code is a tool, source, configuration or filesystem failure that must
also fail the job.

In GitHub Actions, this job installs the pinned release with
`go install` and runs the check:

```yaml
name: Glippy

on:
  pull_request:
  push:
    branches: [main]

permissions:
  contents: read

jobs:
  glippy:
    runs-on: ubuntu-24.04
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - uses: actions/setup-go@b7ad1dad31e06c5925ef5d2fc7ad053ef454303e # v7.0.0
        with:
          go-version: "1.27"
      - run: go install github.com/faustbrian/glippy/cmd/glippy@v1.15.0
      - run: go mod download
      - run: glippy check --reporter=github ./...
```

Glippy loads packages offline and never downloads a missing module, so the
job runs `go mod download` first. Skip that step when dependencies are
vendored. `--reporter=github` turns findings into pull request annotations.
Other reporters are `text` (the default), `short`, `json` and `sarif`.

The [CI guide](ci-and-precommit.md) installs the verified release archive
instead of building from source, keeps the analysis cache between runs, and
has Woodpecker and pre-commit setups.

## 12. Verify The Setup

```sh
glippy config check .
glippy config show .
glippy check ./...
```

`glippy config show .` prints the selected profile, every enabled rule with
the reason it is enabled, rule options, the baseline and the suppression
policy. Check that the rules you enabled appear there. `glippy check ./...`
should exit 0 before you merge the configuration.

## Complete Example

A repository on the `recommended` profile, with two restriction rules, one
policy rule, relaxed tests, mandatory suppression reasons and a baseline:

```toml
version = 1

[format]
line-width = 100
tab-width = 8

[lint]
profile = "recommended"

[lint.rules]
discarded-error = "warn"
direct-panic = "error"
exported-api-documentation = "warn"
"architecture/module-dependency-deny" = "warn"

[[lint.policy.denied-modules]]
module = "github.com/pkg/errors"
reason = "use the standard errors package"

[lint.suppressions]
require-reason = true

[lint.baseline]
path = ".glippy-baseline.json"
report-stale = true

[[lint.overrides]]
paths = ["**/*_test.go", "testdata/**"]

[lint.overrides.rules]
discarded-error = "off"
```
