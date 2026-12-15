# Editor Integration

The stable boundary and the evidence gate for any future persistent service are
recorded in
[ADR 0013](../internal-docs/decisions/0013-editor-integration-architecture.md).

Repositories replacing gofmt, gofumpt, or golines should complete the
[formatter migration workflow](migration-from-go-formatters.md) before enabling
format-on-save. Glippy must be the only active formatter for the selected files.

Glippy's stable editor boundary is a complete Go file on standard input and the
formatted file on standard output:

```sh
glippy fmt --stdin-filepath=/absolute/path/to/source.go
```

`--stdin-filepath` supplies project-root and `.glippy.toml` discovery context. It
may name a file that does not exist yet, and Glippy never writes that path in
standard-input mode. Omit the option when no meaningful project path exists;
the default formatter configuration is then used. Fragment buffers require an
explicit `--fragment=declaration`, `--fragment=statement`, or
`--fragment=expression` argument.

The same path selects the source language according to the
[supported-version contract](supported-go-versions.md). Unsupported or
malformed project language directives fail without formatted output.

On success Glippy writes only the complete formatted source to stdout and exits
zero. Parse, configuration, and pre-output cancellation failures write a
diagnostic to stderr, exit nonzero, and produce no formatted source. A stdout
failure can expose a partial stream, so editors must retain the original buffer
on every nonzero exit. Do not combine standard-input formatting with `--write`,
`--check`, `--diff`, or the JSON reporter.

## Conform.nvim

This configuration uses Glippy for Go buffers and disables a second LSP formatting
pass:

```lua
require("conform").setup({
  formatters_by_ft = {
    go = { "glippy" },
  },
  formatters = {
    glippy = {
      command = "glippy",
      args = { "fmt", "--stdin-filepath", "$FILENAME" },
      stdin = true,
    },
  },
  format_on_save = {
    timeout_ms = 500,
    lsp_format = "never",
  },
})
```

Conform.nvim sends the buffer on stdin by default and expands `$FILENAME` to
its resolved buffer filename. For an unnamed Go buffer it currently fabricates
an `unnamed_temp.go` path under Neovim's working directory, so configuration
selection follows that directory until the buffer is saved.

The example is based on Conform.nvim
[`619363c`](https://github.com/stevearc/conform.nvim/tree/619363c30309d29ffa631e67c8183f2a72caa373).
Its current help defines custom commands and arguments, stdin formatting,
format-on-save, and the default `lsp_format = "never"` behavior; its runner
defines `$FILENAME` and unnamed-buffer expansion.

## Helix

Add the formatter override to `languages.toml`:

```toml
[[language]]
name = "go"
auto-format = true
formatter = { command = "glippy", args = ["fmt", "--stdin-filepath", "%{buffer_name}"] }
```

Helix gives the formatter the current buffer on stdin, replaces the buffer from
stdout after success, and expands `%{buffer_name}` in formatter arguments. Save
an unnamed buffer before relying on project-specific configuration; without a
stable filename, invoke `glippy fmt` without `--stdin-filepath` instead.

The example is based on Helix
[`079a789`](https://github.com/helix-editor/helix/tree/079a789e8cb08ead67f19e1971a1b7438b37354b),
whose current language configuration documents `formatter`, `auto-format`, the
stdin/stdout contract, and `%{buffer_name}` expansion.

## Diagnostics And Code Actions

Start the stdio language server with:

```sh
glippy lsp
```

Configure it beside `gopls`, leaving Go language intelligence to `gopls` and
assigning Glippy diagnostics, code actions, and formatting to Glippy. Do not
also run the one-shot formatter for the same save event. The client must send
absolute local `file:` URIs and full-document synchronization updates with
strictly increasing versions.

The server publishes syntax diagnostics without package loading. When enabled
rules require types, CFG, or SSA, it loads the containing package with the
current buffer as an overlay and uses the configured persistent cache. Invalid
source or project state is a document diagnostic rather than a fallback to a
different policy. Closing the buffer clears its diagnostics.

Clients may also send `go.mod` buffers. Glippy only reports diagnostics for
them: the enabled go.mod rules check the current buffer with the same
suppressions and baseline as `glippy check`, a formatting request returns no
edits, and no code actions are offered. The buffer never replaces the go.mod on
disk in the package loads of open Go documents, so an unsaved go.mod edit does
not change their analysis.

A go.mod buffer gets findings only when `glippy check ./...` run from a
workspace folder would check it: the go.mod of a main module that owns a
package of that run. Glippy asks every folder that contains the go.mod or lies
in its directory, so a testdata fixture, a nested module, a go.work member
below its root, a module without packages, and a dependency's go.mod outside
every folder get none. When no folder's check reaches the go.mod because a
check cannot run, or the client names no local folder, the check runs from the go.mod's own directory; a go.mod
whose check cannot run gets none. The check that reaches the go.mod supplies
its rules, configuration and baseline, so a configuration nested in that folder
applies to the go.mod as it does for `glippy check`. When several folders'
checks reach it, the innermost folder wins, whatever order the client lists
the folders in; among folders at the same depth, the first by path wins.

Analysis runs asynchronously from protocol message handling. Full-document
changes are briefly debounced, supersede and cancel older analysis, and can
publish only the exact current workspace versions. A code-action request that
arrives during analysis waits for that snapshot; another document change
rejects it with LSP `ContentModified` instead of using stale diagnostics.

One server session retains at most eight validated typed package results within
a deterministic 256 MiB accounted-memory budget. Format-capable source is
charged at sixteen times its exact bytes and compact dependency source at twice
its bytes. This weight drives deterministic eviction; it is not a process RSS
measurement. A changed open package invalidates itself and every cached open
reverse dependant; unrelated open packages reuse their result while code actions
receive the new complete workspace overlay. Captured disk-source contents,
Go-file directory membership, module and workspace control files, configured
baselines, and configuration identity are revalidated before reuse. The edited
package is reparsed and re-typechecked from retained compact dependency types,
then receives fresh CFG, SSA, effects, and diagnostics. A changed active source
in the main module, an active workspace module, or a local replacement also
rechecks its retained reverse dependency closure without a full package load.
An import added by a changed local dependency reuses a compatible retained
package or may use one bounded exact types load before the reverse closure and
selected-module effects are rebuilt. Newly loaded mutable local layers preserve
compatible retained transitive type identities. Source membership,
build-selection, module/workspace-control, cgo, parse, type, or unresolved
dependency-import changes fall back to the complete loader.

When the client advertises dynamic watched-file registration, the server
registers `workspace/didChangeWatchedFiles` for Go sources, module and workspace
control files, Glippy configuration, and TOML or JSON policy inputs. A valid
created, changed, or deleted local file notification cancels superseded
analysis, invalidates the matching cached package and open reverse dependants
from the retained package graph, and republishes the exact current open-document
snapshot. Notifications are bounded, normalized to sorted unique absolute paths,
and never replace editor overlays with disk contents.

Rule diagnostics carry a documentation link to the canonical generated rule
catalog; `glippy explain <rule>` renders the same metadata locally.
When a declared rule fix cannot be offered safely for the exact buffer, the
published diagnostic carries `data.withheld_fixes` entries with stable `name`,
`reason`, and `message` fields. The initial `comments` reason means the rewrite
would discard comments. This is diagnostic provenance, not a code action or an
authorization to edit the document.

Safe quick fixes and a `source.fixAll.glippy` action are available by default.
Launch with one or both explicit flags to broaden the offered action classes:

```sh
glippy lsp --fix-suggestions
glippy lsp --fix-suggestions --fix-unsafe
```

Each action is bound to the exact open document version and returns one
whole-document replacement. Glippy rejects stale, overlapping, ambiguous, or
invalid fixes; reparses, formats, and reanalyzes the complete in-memory result;
and never writes the source file. Suggestion and unsafe authorization are
independent, and the fix-all action always includes safe fixes only. Canceled
requests return the protocol request-canceled error without publishing their
result.

Each document resolves the configuration, baseline, and `[[lint.overrides]]`
paths that `glippy check` uses for its path, including the go.work directory
root of a [workspace member](command-reference.md#workspace-members). For Go
documents, the server does not use the client's workspace folders for this;
go.mod buffers follow the workspace-folder check above.

The server rediscovers configuration for each analysis or formatting request,
so later requests observe a changed configuration without weakening an
in-flight request's snapshot. An explicit policy can be pinned for the complete
session with `--config=/absolute/path/to/.glippy.toml`.
