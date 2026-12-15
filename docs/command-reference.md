# Command Reference

Glippy uses its stable product and binary identity. This reference documents
the v1 command surface; installation and release support are documented
separately.

## Command Summary

| Command | Purpose | Writes source |
| --- | --- | --- |
| `glippy fmt [path]` | Format standard input or one explicit file to standard output | No |
| `glippy fmt --check [paths...]` | Report files whose canonical formatting differs | No |
| `glippy fmt --diff [paths...]` | Print unified formatting differences | No |
| `glippy fmt --write [paths...]` | Validate and replace changed files | Yes |
| `glippy lint [paths...]` | Report enabled lint diagnostics | No |
| `glippy lint -W<target> -Dwarnings [paths...]` | Apply ordered command-line lint levels | No |
| `glippy lint --only=<rules> [paths...]` | Run only exact rule IDs after project policy | No |
| `glippy lint --except=<rules> [paths...]` | Exclude exact rule IDs after project policy | No |
| `glippy lint --new-from=<git-ref> [paths...]` | Report diagnostics on changed lines | No |
| `glippy lint --target=<goos>/<goarch>[+cgo][+tags=<tags>] [paths...]` | Analyze a build target matrix instead of `analysis.targets` | No |
| `glippy lint --fix [paths...]` | Apply safe fixes | Yes |
| `glippy lint --fix --diff [paths...]` | Preview validated safe fixes as unified differences | No |
| `glippy lint --generate-baseline=<path> [paths...]` | Write a deterministic adoption baseline | Baseline only |
| `glippy lint --stats[=text\|json] [paths...]` | Report opt-in rule and analysis cost statistics | No |
| `glippy check [paths...]` | Check formatting and lint diagnostics together | No |
| `glippy check -D warnings [paths...]` | Check with command-line warning denial | No |
| `glippy check --new-from=<git-ref> [paths...]` | Check changed-line formatting and diagnostics | No |
| `glippy check --target=<goos>/<goarch>[+cgo][+tags=<tags>] [paths...]` | Check a build target matrix instead of `analysis.targets` | No |
| `glippy check --stats[=text\|json] [paths...]` | Check while reporting opt-in analysis statistics | No |
| `glippy lsp [flags]` | Serve live diagnostics, formatting, and validated code actions over stdio | No |
| `glippy init [--profile=<profile>] [directory]` | Create a starter `.glippy.toml` without overwriting | Configuration only |
| `glippy config check [path]` | Validate discovered or explicit configuration | No |
| `glippy config show [path]` | Explain effective configuration and rule selection | No |
| `glippy rules [filters]` | Discover compiled rule metadata | No |
| `glippy explain <rule>` | Print canonical rule documentation | No |
| `glippy explain <rule> --json` | Print versioned canonical rule metadata | No |
| `glippy wire [--config=<path>] [directory]` | Print the wire contract of the struct types under a directory | No |
| `glippy version` | Print the resolved Glippy version | No |
| `glippy completion <shell>` | Generate Bash, Zsh, or Fish completion | No |
| `glippy help [command]` | Print the top-level summary or exact command usage | No |

Running `glippy` with no arguments is equivalent to `glippy --help`,
`glippy -h`, or `glippy help` and exits successfully. Command usage is available
through `glippy help <command>`, `glippy <command> --help`, and
`glippy <command> -h`; help is written to standard output without loading a
project or rule registry.

## Inputs

Formatting is file-oriented. Lint and combined check accept explicit `.go`
files, directories, and recursive filesystem patterns whose final component is
`...`, such as `./...`. Commands that accept paths use the current directory
when their contract documents a default; `lint` and `check` default to `.`.

Typed lint and check selections must resolve to one project root and one
configuration. A heterogeneous typed selection fails instead of silently
analyzing only part of the request. Package loading includes test variants and
uses the build tags, GOOS, GOARCH, and cgo policy selected by configuration.
When the effective module or workspace declares Go 1.14 or newer and has a
matching `vendor/modules.txt`, typed commands use that vendor tree. They
otherwise use offline read-only module resolution. An inconsistent selected
vendor tree is reported as a source error; Glippy never falls back to
mutation-enabled module resolution or downloads a missing dependency.

For CI, `[[analysis.targets]]` can select up to 32 explicit GOOS, GOARCH,
build-tag, and cgo combinations. Package-aware lint, check, and baseline
generation analyze every target, deduplicate identical findings, and label
target-specific output. Syntax-only lint and the LSP continue using their
single file or base-analysis policy. Fix and fix-preview modes reject a target
matrix.

A matrix target's run reads every build-variant and cgo function's
effect facts, such as whether a `foo_windows.go` helper never returns,
because its findings are labeled with the target. A run without a
matrix, and the LSP, still ignore those facts, since a build they did not
load may behave differently. Findings of control-flow and SSA rules are
kept only when every target that compiles the file reports them, unless
the rule's `glippy explain` output says its target matrix merges by
union. When upgrading, a finding that the base analysis reports because
a build-variant helper was ignored can disappear under a matrix, which
then reports its suppression or baseline entry as unused while the LSP
still needs it.

### Workspace Members

The project root of an input is the nearest directory above it that holds
`go.work`, `go.mod`, or `.git`. Package loading, file discovery, and source
writes use that root. The baseline path, baseline entry keys, relative
`contract-files` paths, and `[[lint.overrides]]` paths use the go.work
directory instead when all of these hold, so `glippy check` run from the
workspace, from inside the member, `glippy config show`, and the language
server key the member's entries alike, as `a/x.go`, and an override for
`a/**` matches the member's files:

- the project root holds `go.mod` and no `go.work`;
- the nearest `go.work` on disk above the module lists the module in a `use`
  directive; the `GOWORK` environment variable is ignored, so CI and editors
  agree whatever it is set to;
- no `.glippy.toml`, legacy `.gox.toml`, or `.git` exists in the module or in
  a directory between it and the go.work directory;
- `--config` was not given.

Otherwise the module directory is used. A `go.work` that cannot be parsed is a
source error. Baseline generation rejects a selection whose files resolve to
different baseline roots.

## Format

### Standard input and one file

With no path, `fmt` reads one complete Go file from standard input and writes
only its formatted bytes to standard output:

```sh
glippy fmt < source.go > source.formatted.go
```

One explicit file may be formatted to standard output without changing it:

```sh
glippy fmt source.go
```

Use `--stdin-filepath` to supply project, configuration, and source-version
context for editor input. The named file is not read or written:

```sh
glippy fmt --stdin-filepath=/project/source.go < buffer.go
```

Incomplete editor buffers are not accepted as complete files. Explicit
declaration, statement, and expression fragments use an equals-form flag:

```sh
glippy fmt --fragment=declaration < declaration.go
glippy fmt --fragment=statement < statement.go
glippy fmt --fragment=expression < expression.go
```

Fragment mode and `--stdin-filepath` cannot be combined with filesystem
operands or a write, check, or diff mode.

### Check, diff, and write

```sh
glippy fmt --check .
glippy fmt --diff .
glippy fmt --write .
```

`--check` prints changed paths and exits with findings when any selected file
differs. `--diff` prints deterministic three-context unified differences.
Neither mode changes source or metadata.

`--write` validates the complete selection before replacement starts, formats
changed files through the canonical formatter, preserves ordinary permissions,
and does not replace an unchanged file. It refuses generated files and paths
that traverse symlinks. Replacement uses the documented stale-source and
same-directory atomic-write boundary.

`--write`, `--check`, and `--diff` are mutually exclusive. Multiple filesystem
inputs require one of these modes.

### Format options

| Option | Accepted with | Meaning |
| --- | --- | --- |
| `--config=<path>` | All format modes | Use one explicit configuration instead of discovery |
| `--reporter=text\|json` | Path-based check and write | Select human or schema-version-1 output |
| `--stdin-filepath=<path>` | Standard input | Supply non-writing filepath context |
| `--fragment=<kind>` | Standard input | Select `declaration`, `statement`, or `expression` |

`--reporter=text` is also accepted with `--diff`; JSON is rejected when
standard output contains formatted source or a unified diff.

## Lint

```sh
glippy lint .
glippy lint ./...
glippy lint --reporter=short ./...
glippy lint --reporter=json ./...
glippy lint --reporter=github ./...
glippy lint --reporter=sarif ./...
```

Ordinary lint is non-writing. Fix-class flags may write source, while
`--generate-baseline` writes only its named baseline document. The `default`
profile enables the `correctness` group; `lint.profile` selects a stronger
curated profile, and projects that want their own composition list groups in
`lint.presets` instead. Projects escalate every
resolved warning with `lint.warnings-as-errors`, and retain final per-rule
control through `lint.rules`. `lint.fail-on = "error"` keeps warnings visible
but lets only `error` diagnostics fail the run, the advisory model used by the
organization policy rules. The legacy singular `lint.preset` remains
accepted for v0.1 configuration compatibility but cannot be combined with
`lint.presets`. Ordered `[[lint.overrides]]` entries apply exact rule
severities to matching project-relative paths before command-line lint levels;
for a [workspace member](#workspace-members) without its own configuration the
paths are relative to the go.work directory:

```toml
[[lint.overrides]]
paths = ["**/*_test.go", "testdata/**"]

[lint.overrides.rules]
discarded-error = "off"
blank-error-discard = "warn"
```

`*`, `?`, and character classes match within one path segment; a complete
`**` segment matches zero or more segments. Paths use `/` on every supported
platform. Later matching entries replace earlier severities for the same rule.
Unknown rules, invalid globs, absolute or parent-traversing patterns, duplicate
patterns, empty path sets, and empty rule sets fail configuration loading. Use
`glippy explain <rule>` to inspect a rule's prerequisites, configuration, fix
safety, examples, and known limitations. The
[suppression reference](suppressions.md) defines exact-rule waivers, scopes,
reasons, expiry, unused directives, and formatter ownership.

### Fix classes

| Option | Authorized fixes |
| --- | --- |
| `--fix` | Safe only |
| `--fix-suggestions` | Suggestion only |
| `--fix-unsafe` | Unsafe only |

Add `--diff` to one or more fix-class flags to preview the complete validated,
formatter-normalized result without writing:

```sh
glippy lint --fix --diff ./...
glippy lint --fix-suggestions --diff ./...
glippy lint --fix --fix-suggestions --diff ./...
```

Preview uses the same selection, stale-source, conflict, parsing, formatting,
changed-line ownership, and post-fix analysis boundaries as replacement. Typed
package previews accumulate accepted candidate bytes in an in-memory overlay,
so every later file is reselected and validated against earlier previewed
changes. Changed files are emitted as deterministic three-context unified
diffs from `<path>.orig` to `<path>` in canonical path order. Rejected fixes
retain their ordinary text diagnostics. Unchanged files are silent. Exit 1
means validated changes would occur; conflicts and failures retain their
ordinary exit categories.

`--diff` requires at least one fix-class flag, accepts only the text reporter,
and cannot be combined with baseline generation. It never replaces source,
changes permissions, or updates modification times.

### Fix formatter

After applying fixes, Glippy normalizes each changed file with the formatter
that `lint.fix-formatter` selects, or `--fix-formatter=glippy|gofmt` for one
run:

| Value | Normalization after fixes |
| --- | --- |
| `glippy` (default) | `glippy fmt` over the whole file |
| `gofmt` | `go/format` over the whole file |

Use `gofmt` in a codebase that keeps gofmt or goimports formatting. A file
that already matches gofmt then changes only on the fixed lines, plus any
normalization gofmt itself applies to them; a file that does not is gofmt'd
as a whole. The formatter adds or removes no import. An import a fix needs
is added where goimports adds a missing one, which may merge import
declarations the way goimports does, and an import the fix leaves unused is
removed as in every mode. Glippy refuses the fix when gofmt would change a
comment's text or order or the code a suppression owns.

That check is conservative in a file that is not already gofmt-clean, so
gofmt mode refuses fixes there that glippy mode applies:

- gofmt rewrites a number literal such as `0X1F` to `0x1F` under a
  suppression;
- gofmt drops carriage returns from a raw string under a suppression;
- a file with only `// +build` lines gets a `//go:build` line from gofmt,
  which changes the file's comments.

Run gofmt on such a file once, then apply the fix.
`--diff` previews use the same formatter, so a preview shows exactly what a
write produces. Editor code actions from `glippy lsp` follow
`lint.fix-formatter`.

```sh
glippy lint --fix --fix-formatter=gofmt ./...
```

The flags are independently composable. Enabling unsafe fixes does not enable
safe or suggestion fixes. Glippy refuses ambiguous alternatives, stale source,
overlapping edits, generated files, and symlink-traversing write targets.
Accepted edits are reparsed, formatted, reanalyzed, and validated before one
file is replaced. Fix transactions are single-file and do not claim multi-file
atomicity.

A retained cgo source that is unavailable to typed analysis does not block
fixes in a different package. Glippy still refuses every fix in the affected
cgo package because it cannot complete that package's post-fix typed
validation. Other parse, source-capture, package-load, and type-checking
failures remain fix-wide prerequisites.

Lint accepts `--config=<path>` and
`--reporter=text|short|json|github|sarif`. Text is the default and renders
bounded physical-source frames with primary underlines. A rule may label a
span with why it matters; the label follows the span's carets. Every related
location is drawn as code with `-` markers and its label, or its message when
it has none: in the finding's frame when it is on one line within three
lines of the finding, and otherwise, or when its line is longer than 160
bytes, in a frame introduced by `::: path:line:column`. Such frames follow
in source order, related spans within three lines of each other share one,
and every frame of a finding uses the same gutter width. Under each
finding it
names every fix with its safety, the flag that applies it and any import it
needs, then shows the lines the fix changes: removed lines marked `-`, added
lines marked `+`, and text inserted inside one line underlined with `~`. Each
run of nearby changed lines is a separate hunk, separated by `...`, and a fix
shows at most six lines. The snippet shows the fix's raw edits before
formatting; `--fix` then formats the file, adds the imports the fix needs and
removes imports it leaves unused, so the written file can differ in layout
and imports. A withheld fix states why it is withheld. The first finding of each rule in a
run also says why the rule's findings matter, as a `note`, and points at
`glippy explain <rule>` for details; a help that is only a link reads "for
further information visit <link>". The first finding of each rule and level
origin also says where the level came from: a profile or `lint.preset(s)`
group, a `[lint.rules]` or `[[lint.overrides]]` entry, each in the
configuration file that was loaded, a command-line lint level or `--only`,
and whether `lint.warnings-as-errors` raised it. Two help lines follow: the
`//glippy:ignore` directive that allows the one finding, and the change that
turns the rule off where its level was set. That change is the
`[lint.rules]` or override entry, with the policy promotion record to remove
for a promoted policy rule; `-A` after a command-line level, or
`--except=<rule>` after `-F`; leaving the rule out of `--only`; or, when no
configuration file was loaded, a new `.glippy.toml` beside `go.mod` (or the
project root). The default profile that applies because the configuration
chose none names no file.
`short` retains one
source-free location line plus notes, help, and fix names with the flag that
applies each, for log-oriented human use. In `check` output the flag is named
with the command that applies it, as `glippy lint --fix`. JSON uses Glippy's schema-version-1 envelope; GitHub emits
workflow-command annotations; SARIF emits SARIF 2.1.0. Machine reporters omit
source snippets and replacement text.

`--color=auto|always|never` controls colour in the text and short
reporters, in the style of rustc: severities in red or yellow, bold rule
IDs and messages, and a blue gutter. The default, `auto`, colours output
only when standard output is a terminal; a non-empty `NO_COLOR` turns colour
off, and a non-empty `CLICOLOR_FORCE` or `FORCE_COLOR` other than `0` turns it
on. Glippy detects terminals only on Darwin and Linux, so elsewhere `auto`
is plain unless forced. `always` and `never` override the environment. Machine reporters and
`--diff` previews never contain colour codes.
Combined `check --reporter=json` uses schema version 2; other diagnostic JSON
uses schema version 1. See the [machine output reference](machine-output.md) for
field, range, completeness, ordering, and fix-provenance semantics.

### Execution statistics

`glippy lint --stats` and `glippy check --stats` append a human statistics
report to standard error after a complete analysis. `--stats=json` emits the
schema-version-1 statistics document instead. The selected diagnostic reporter
continues to own standard output, including when both documents use JSON:

```sh
glippy lint --reporter=json --stats=json ./... \
	> diagnostics.json 2> statistics.json
```

Statistics include package-loading and analysis cost, process-local
allocations, selected tiers and their rule reasons, rule callback cost and
finding dispositions, cache hits, misses, semantic invalidations and writes,
the reasons the whole-run cache could not key a run or store its result, and
the exact rules that required dependency syntax or effect facts. Timings
and allocation counts are observations rather than deterministic values; the
schema, ordering, identities, and counts derived from the analyzed result are
deterministic for the same inputs.

A run restored from the analysis cache runs no rule callbacks, so its rule
cost is near zero; profile rules with the cache off, or with
`GLIPPY_CACHE_DIR` pointing at an empty directory. Allocation counts exclude the Go command and other
package-loading subprocesses. Rule callbacks are timed without counting their
allocations, so per-rule allocation counts are zero except for in-process fact
rules, whose dependency and root passes are measured as a whole; totals, phases
and tiers count every allocation. Cache invalidations count entries found under the current key but
rejected by semantic validation; ordinary key changes are misses. Failed or
canceled incomplete runs do not emit a statistics document.

Stats are non-mutating and may be combined with diagnostic reporters,
lint-level directives, `--only`, `--except`, baselines, suppressions, and
`--new-from`. Lint stats cannot be combined with fix flags, fix previews, or
baseline generation because those modes perform repeated or writing analysis
whose costs would need a separate transaction profile.

### Command-line lint levels

`lint` and `check` accept ordered Clippy-style diagnostic policy:

| Short | Long | Result |
| --- | --- | --- |
| `-A <target>` or `-A<target>` | `--allow=<target>` | Disable matching rules |
| `-W <target>` or `-W<target>` | `--warn=<target>` | Enable matching rules as warnings |
| `-D <target>` or `-D<target>` | `--deny=<target>` | Enable matching rules as errors |
| `-F <target>` or `-F<target>` | `--forbid=<target>` | Enable matching rules as errors and prevent later lowering |

A target is an exact rule ID, one of `correctness`, `suspicious`,
`performance`, `complexity`, `style`, `pedantic`, or `nursery`, or the special
target `warnings`. Comma-separated targets are accepted without whitespace.
`restriction` and `policy` must use exact rule IDs, and `migration` remains
unavailable without an explicit migration target.

Directives apply in command-line order after configured presets, global
per-rule overrides, and matching path overrides. `--only` determines the
eligible rule set first, lint-level
directives update that set, `--except` remains an absolute exclusion, and
configured warning escalation runs last. `warnings` changes only rules that
are warnings at that point and never enables disabled rules. Lowering a rule
after it has been forbidden is an invalid invocation instead of a silent
override. The resolved severity is shared by text, JSON, GitHub, SARIF,
baseline generation, fix planning, and combined check.

The opt-in `complexity` group currently provides `excessive-nesting`,
`too-many-lines`, `too-many-parameters`, and `too-many-results`. Every rule has
one bounded `maximum` integer option and excludes `_test.go` files unless its
`include-tests` option is enabled:

```toml
[lint]
presets = ["correctness", "complexity"]

[lint.rule-options."excessive-nesting"]
maximum = 5

[lint.rule-options."too-many-lines"]
maximum = 100
include-tests = true
```

Complexity findings are advisory and never enabled by the default correctness
policy. None currently offers a fix because splitting functions or changing an
API requires design judgment.

`--only=<id[,id...]>` restricts the resolved project policy to exact rule IDs.
It temporarily re-enables a configured-off rule at its metadata default
severity, or at warning severity when the rule is disabled by default.
`--except=<id[,id...]>` removes exact rule IDs after
`--only`; exclusion wins when an ID appears in both filters. Unknown,
duplicate, empty, or whitespace-padded IDs are invalid. Both filters apply to
ordinary diagnostics, baselines, and every enabled fix class.

`--generate-baseline=<path>` writes a strict source-free JSON adoption
baseline relative to one project root. It analyzes visible diagnostics before
baseline application and cannot be combined with fix flags or a non-text
reporter. See the [lint baseline reference](baselines.md).

### Changed-code adoption

`--new-from=<git-ref>` resolves the deterministic merge base shared by the
named ref and `HEAD`, analyzes the complete selected files and packages, and
reports only diagnostics intersecting lines changed from that merge base.
Modified renames retain line ownership; pure renames introduce no diagnostics.
Untracked files are wholly changed. JSON summary fields distinguish visible
diagnostics from `preexisting_diagnostics` hidden by this filter.

Fix modes remain available. A fix is offered only when every edit is on owned
lines, and the complete formatter-normalized result is rejected if it changes
any pre-existing line. `--new-from` cannot be combined with baseline
generation. The command invokes the local `git` executable without network
access, external diff drivers, text conversions, pagers, or optional Git
locks. Inherited Git repository overrides are removed, global and system Git
configuration is ignored, and repository-configured clean, smudge, or process
filters are neutralized so analyzing an untrusted checkout cannot execute a
filter command. The selected paths must belong to the resolved repository.

### Build target matrix

`--target=<goos>/<goarch>[+cgo][+tags=<tags>]` adds one build target to analyze,
written as the target identities reporters print, for example
`--target=windows/amd64` or `--target=linux/amd64+tags=integration`. Repeat it
for a matrix of up to 32 targets. Command-line targets replace
`analysis.targets` from the configuration; without the flag the configured
matrix applies. Each target is analyzed separately, and when `[cache]` is
enabled each is cached separately, so adding a target reuses the cached results
of the others. Fix modes reject the flag.

## Combined Check

```sh
glippy check .
glippy check --reporter=short ./...
glippy check --reporter=json ./...
glippy check --reporter=github ./...
glippy check --reporter=sarif ./...
```

`check` is the non-mutating CI entry point. It compares canonical formatting
and runs every enabled lint tier over the same immutable source identity. Exit
code 1 means formatting differences or lint findings; tool and source failures
use distinct nonzero categories. Text output is buffered until the invocation
has a complete result, while machine reporters preserve their documented
completion or failure signal.

`check` accepts `--config=<path>`,
`--reporter=text|short|json|github|sarif` and `--color=auto|always|never`, as
`lint` does, and defaults to the current directory.
It accepts the same ordered lint-level directives as `lint`; they affect only
the lint half of the combined non-mutating result.

With `--new-from`, formatting differences are actionable only when the full
formatter transformation is owned by changed lines. A difference touching an
unchanged line is reported in JSON as `format_status: "preexisting"` and does
not change the exit status. Lint diagnostics use the same changed-line filter.

## Rule Documentation

```sh
glippy rules
glippy rules --preset pedantic --fixable
glippy rules --preset nursery
glippy rules --tier ssa
glippy explain duplicate-condition
glippy explain duplicate-condition --json
```

`rules` lists rule IDs in deterministic order with default severity, preset
membership, exact analysis tier, and fix safety. Filters compose by metadata.
The `nursery` filter exposes opt-in rules undergoing corpus validation; no
curated profile enables them. Accepted tier values are `lexical`, `syntax`,
`types`, `cfg`, and `ssa`.

`explain` accepts exactly one registered rule ID and an optional `--json` flag
before or after the ID. Its text and schema-version-1 JSON derive from the same
immutable metadata used for rule registration and scheduling. Neither command
performs project discovery or configuration loading. The
[published rule catalog](lint-rules.md) is generated from the same metadata.

## Wire Contract

```sh
glippy wire > wire.toml
glippy wire --config=.glippy.toml ./services/orders > services/orders/wire.toml
```

`wire` loads the packages under one directory, `.` by default, with the
discovered or explicit configuration and prints a deterministic project
contract file that records the encoded shape of every exported, non-generic
struct type marked `//glippy:wire`, or declared in a package that the
`wire-contract-out-of-date` rule's `packages` option matches and carrying at
least one wire tag on its own fields. Under `json` it records the fields
`encoding/json` writes, including untagged exported fields under their Go
name and fields promoted from untagged embedded structs by their path, such as
`Base.ID`; under `xml`, `yaml`, `toml`, `db`, `bson` and `msgpack` it records
the struct's own exported fields tagged for the key, and the fields of a
field tagged `,inline` by path. Each entry gives the encoded name, the tag
options that change the encoding, sorted, and the field's type. Packages load
once for every `analysis.targets` entry when a target matrix is configured,
and for the resolved base `analysis` selection otherwise; the contract is the
union, and a type several targets compile is recorded as the first target in
identity order sees it. Test
files are not read; generated files are. The command writes standard output
only; select the saved file in `analysis.contract-files` so that
`changed-wire-tag`, `changed-wire-type` and `wire-contract-out-of-date`
compare the code with it, and regenerate it to accept a deliberate change. A
package with type errors fails the command.

## Version

```sh
glippy version
```

The command writes exactly `glippy <version>` followed by a newline. A local build
without version metadata reports `devel`. Version inspection does not load a
project or configuration.

## Shell Completion

```sh
glippy completion bash
glippy completion zsh
glippy completion fish
```

Completion generation includes the commands, supported options, enum values,
filesystem operands, and rule IDs compiled into that binary. See the
[shell-completion guide](shell-completion.md) for shell-specific setup.

## LSP

```sh
glippy lsp
glippy lsp --fix-suggestions
glippy lsp --fix-suggestions --fix-unsafe --config=/project/.glippy.toml
```

The server uses LSP 3.17-compatible `Content-Length` framing over standard
input/output, accepts absolute local `file:` URIs, and advertises full-document
synchronization, document formatting, and code actions. Opening or replacing a
buffer publishes diagnostics for that exact document version. One editor event
captures all open Go buffers under the workspace root, uses them together as
typed package overlays, batches compatible same-package documents into one
package load, and republishes dependent open-document diagnostics. Analysis is
asynchronous; rapid replacements debounce, cancel older work, and publish only
the latest complete snapshot. Closing a document removes its overlay and clears
its diagnostics. Typed, CFG, and SSA selections also participate in the
configured persistent cache. Rule diagnostics include a canonical documentation
link matching `glippy explain`.

The retained typed session reparses and re-typechecks compatible changes in the
selected package without a complete package load. A changed active dependency
in the main module, an active workspace module, or a local filesystem
replacement also rechecks its retained reverse dependency closure and refreshes
selected-module effect facts. Imports added by a changed local dependency reuse
a compatible retained package or use a bounded exact types load before that
recheck. Newly loaded mutable local layers preserve compatible retained
transitive type identities. Source or build-selection changes, project-control
changes, cgo-generated inputs, unresolved dependency imports, parse or type
failure, and ambiguous or immutable dependency state fall back to the complete
loader.

Individual safe actions and `source.fixAll.glippy` are available by default.
Suggestion actions require `--fix-suggestions`; unsafe actions require
`--fix-unsafe`. Every action returns one version-bound whole-document edit only
after source identity, edit conflicts, parsing, canonical formatting, and
syntax or typed reanalysis against the same open-buffer snapshot succeed. The
server never writes the document or any project source. Request cancellation
returns the LSP request-canceled error and cannot publish the canceled result.
Code actions received during analysis wait for that exact snapshot. A later
document change rejects the queued request with LSP `ContentModified`.

Malformed source, configuration, package, or analysis state is published as a
Glippy diagnostic for the current version. Incremental edits, stale document
versions, non-file URIs, oversized messages, ambiguous framing, and invalid
UTF-16 ranges are refused. See the [editor guide](editor-integration.md).

## Configuration

Glippy discovers `.glippy.toml` at the selected project boundary unless `--config`
names one exact file. Configuration requires `version = 1`; unknown fields,
unknown rules, duplicate semantic keys, and invalid values fail rather than
being ignored. See the [configuration contract](configuration.md) for the
current schema and discovery policy.

Create a conservative starter policy in the current or selected directory:

```sh
glippy init
glippy init --profile=recommended
glippy init --profile=strict ./module
glippy init ./module
```

Initialization uses exclusive atomic creation with mode `0600`. An existing
regular file or symlink is a conflict and remains unchanged. Profiles are
`default`, `recommended`, `strict`, and `pedantic`; omission selects `default`.

Validate the policy selected for a path, or one exact configuration file:

```sh
glippy config check .
glippy config check --config ./policy/glippy.toml .
```

Explain the same effective policy:

```sh
glippy config show .
glippy config show --config ./policy/glippy.toml ./module
```

The deterministic text output identifies the project root, the policy root
when a [workspace member](#workspace-members) uses the go.work directory,
selection origin, source language, formatter widths, profile, presets, warning
escalation, enabled rules and their enablement reasons, resolved options,
maximum analysis tier, file and type-error policies, base build selection,
canonical analysis targets, project semantic contract files and effects,
baseline status, suppression policy, and cache limits. The migration target is
reported as unset until migration rules have an explicit target contract.

## Memory Limit

On Linux, when `GOMEMLIMIT` is unset, glippy reads the memory limit of its
cgroup and gives the Go runtime a soft limit of 80% of it, so garbage
collection works harder before the container's limit would kill the process.
It reads cgroup v2 `memory.max` first, then the cgroup v1 memory controller's
`memory.limit_in_bytes`, and takes the tightest limit on its own cgroup and the
cgroups above it under the mount. It does not read the mount table. That
works when the cgroup mount shows the hierarchy from its root, as in a private
cgroup namespace, and when the mount root is the process's own cgroup, as in
an ordinary container. Under a mount whose root is some other cgroup, such as
docker-in-docker on cgroup v1, a same-named directory can supply another
cgroup's limit, and a cgroup outside the namespace root gets no limit. The
soft limit covers the memory of one glippy process; child processes, such as `go list`, are charged to the same
cgroup but not counted in it. Near the limit, garbage collection can use up to
about half of the CPU.

Set `GOMEMLIMIT` to choose a limit yourself, or `GOMEMLIMIT=off` to turn the
limit off; either skips cgroup detection. If a cgroup file cannot be read or
holds a malformed value, glippy exits with code 6 and names the file; setting
`GOMEMLIMIT` avoids that. Other systems are unchanged.

## Exit Codes

| Code | Meaning |
| ---: | --- |
| 0 | Success with no actionable findings |
| 1 | Formatting differences or lint findings |
| 2 | Parse, source-version, or required type errors |
| 3 | Invalid invocation or configuration |
| 4 | Stale or conflicting fixes |
| 5 | Discovery, read, write, or replacement filesystem failure |
| 6 | Internal invariant or unexpected tool failure |
| 130 | Cancellation or deadline exceeded |

Machine output includes both the symbolic outcome category and numeric code.
Callers should distinguish findings from failures instead of treating every
nonzero result as the same outcome.

## Contract References

- [CLI specification](../internal-docs/spec/cli.md)
- [Configuration specification](configuration.md)
- [Formatter rules](formatter-rules.md)
- [Rule index](rules.md)
- [Lint rule catalog](lint-rules.md)
- [Suppression reference](suppressions.md)
- [Fix safety](../internal-docs/spec/fix-safety.md)
- [Machine output reference](machine-output.md)
- [Machine reporting decision](../internal-docs/decisions/0011-machine-reporting-schema.md)
- [Supported Go versions](supported-go-versions.md)
- [Editor integration](editor-integration.md)
- [CI and pre-commit setup](ci-and-precommit.md)
- [Contributor architecture and rule authoring](contributing.md)
