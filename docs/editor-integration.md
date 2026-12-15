# Editor Integration

Glippy plugs into an editor in two ways:

- **Format on save** runs `glippy fmt` on the buffer through standard input and
  output. Every editor that can run an external formatter supports this.
- **The language server** `glippy lsp` publishes lint diagnostics, offers quick
  fixes, and formats documents. Run it beside `gopls`: `gopls` keeps
  completion, navigation, and type information, and Glippy adds its findings.

Glippy must be the only formatter for a Go file. Turn off format-on-save from
gopls, gofmt, gofumpt, goimports, or golines for the files Glippy formats, or
the two formatters will undo each other's layout. Repositories moving from
another formatter should follow the
[formatter migration guide](migration-from-go-formatters.md) first.

## Format On Save

The editor sends the complete file on standard input and replaces the buffer
with standard output:

```sh
glippy fmt --stdin-filepath=/absolute/path/to/source.go
```

`--stdin-filepath` tells Glippy where the buffer lives, so it can find the
project root, `.glippy.toml`, and the Go version of the containing module. The
file does not have to exist yet, and Glippy never writes it. Leave the option
out for a buffer with no meaningful path; Glippy then uses the default
configuration. To format a fragment rather than a whole file, add
`--fragment=declaration`, `--fragment=statement`, or `--fragment=expression`.

On success Glippy writes the formatted file to standard output and exits 0.
On a parse error, configuration error, or unsupported Go version it writes a
message to standard error and exits nonzero. Editors must keep the original
buffer whenever the exit code is nonzero. Do not combine standard-input
formatting with `--write`, `--check`, `--diff`, or the JSON reporter.

### Neovim With Conform.nvim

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

`lsp_format = "never"` stops gopls from formatting the same buffer a second
time. Conform.nvim gives an unnamed buffer a temporary `unnamed_temp.go` path
in Neovim's working directory, so Glippy uses that directory's configuration
until the buffer is saved.

### Helix

Add this to `languages.toml`:

```toml
[[language]]
name = "go"
auto-format = true
formatter = { command = "glippy", args = ["fmt", "--stdin-filepath", "%{buffer_name}"] }
```

When `formatter` is set, Helix uses it instead of a language server's
formatting. Save a new buffer before relying on project configuration; an
unsaved buffer has no stable path.

### Zed

Add this to `settings.json`:

```json
{
  "languages": {
    "Go": {
      "format_on_save": "on",
      "formatter": {
        "external": {
          "command": "glippy",
          "arguments": ["fmt", "--stdin-filepath", "{buffer_path}"]
        }
      }
    }
  }
}
```

## Language Server

Start the server over standard input and output:

```sh
glippy lsp
```

The server supports:

- diagnostics for open Go files and `go.mod` files, published as you type;
- quick-fix code actions and a `source.fixAll.glippy` action for Go files;
- document formatting for Go files, with the same output as `glippy fmt`.

It has no completion, hover, navigation, rename, or symbol features; keep
`gopls` for those. The client must send absolute `file:` URIs and full-document
changes. Glippy advertises full-document sync, so standard clients do this
without extra configuration.

By default the server offers only safe fixes. Launch it with extra flags to
offer more:

```sh
glippy lsp --fix-suggestions
glippy lsp --fix-suggestions --fix-unsafe
glippy lsp --config=/absolute/path/to/.glippy.toml
```

`--config` pins one configuration file for the whole session instead of
discovering it per file. See [fix classes](command-reference.md#fix-classes)
for what separates safe, suggestion, and unsafe fixes.

### Neovim

With Neovim 0.11 or later and
[nvim-lspconfig](https://github.com/neovim/nvim-lspconfig) or the built-in
client:

```lua
vim.lsp.config("glippy", {
  cmd = { "glippy", "lsp" },
  filetypes = { "go", "gomod" },
  root_markers = { "go.work", "go.mod", ".git" },
})
vim.lsp.enable("glippy")
```

With an older Neovim, register Glippy as a custom nvim-lspconfig server:

```lua
local configs = require("lspconfig.configs")
if not configs.glippy then
  configs.glippy = {
    default_config = {
      cmd = { "glippy", "lsp" },
      filetypes = { "go", "gomod" },
      root_dir = require("lspconfig.util").root_pattern("go.work", "go.mod", ".git"),
    },
  }
end
require("lspconfig").glippy.setup({})
```

Both gopls and Glippy offer formatting, so `vim.lsp.buf.format()` alone may
run both. Format with Conform.nvim as shown above, or call
`vim.lsp.buf.format({ name = "glippy" })`.

### Helix

Define the server and attach it next to gopls in `languages.toml`. Limit
Glippy to diagnostics and code actions, and keep formatting on the `formatter`
command from [the Helix format-on-save example](#helix):

```toml
[language-server.glippy]
command = "glippy"
args = ["lsp"]

[[language]]
name = "go"
language-servers = ["gopls", { name = "glippy", only-features = ["diagnostics", "code-action"] }]
```

### VS Code

There is no official Glippy extension for VS Code. A generic LSP client
extension that can launch a command over standard input and output can run
`glippy lsp` for the `go` language. Use it for diagnostics and code actions,
and select it as the default formatter for Go only if you want Glippy to
format on save instead of the Go extension.

### Zed

There is no Glippy extension for Zed, and Zed only starts language servers
that an extension registers. Use the [external formatter](#zed) for format on
save and run `glippy check` from the terminal or a task for diagnostics.

### GoLand And Other JetBrains IDEs

There is no official Glippy plugin. The third-party
[LSP4IJ](https://plugins.jetbrains.com/plugin/23257-lsp4ij) plugin can launch
a user-defined language server: set the command to `glippy lsp` and map it to
Go files. Turn off GoLand's own reformat-on-save for Go files if you let
Glippy format them.

## How The Server Behaves

Analysis runs in the background. Rapid edits are debounced, and a newer edit
cancels older analysis, so diagnostics always match the current buffer. A
code action requested while analysis runs waits for it; a further edit
rejects the request with the LSP `ContentModified` error rather than applying
a fix to stale text. Closing a buffer clears its diagnostics.

Syntax-only rules run without loading packages. When enabled rules need type
information, the server loads the containing package with your unsaved
buffers in place of the files on disk, and uses the persistent analysis
cache. Invalid source or configuration appears as a diagnostic on the
document. The server keeps a bounded set of recently analyzed packages in
memory, so an edit rechecks only the affected packages.

When the client supports watched-file registration, the server watches Go
sources, `go.mod`, `go.sum`, `go.work`, `.glippy.toml`, and policy inputs, and
rechecks open documents when one of them changes on disk.

Each Go document uses the same configuration, baseline, and
`[[lint.overrides]]` that `glippy check` would use for its path, including the
`go.work` root of a [workspace member](command-reference.md#workspace-members).
The configuration is rediscovered for every request, so edits to
`.glippy.toml` take effect on the next analysis.

### Fixes

Each code action is tied to the exact document version and returns one edit
that replaces the whole document. Glippy rejects stale, overlapping, or
ambiguous fixes, and reparses, formats, and reanalyzes the result before
offering it. The server never writes files. The fix-all action applies safe
fixes only, whatever flags the server was started with. Fixed files are
normalized by the formatter that `lint.fix-formatter` selects.

When a rule's fix cannot be offered safely for the current buffer, the
diagnostic's `data.withheld_fixes` lists each withheld fix with `name`,
`reason`, and `message` fields. The `comments` reason means the rewrite would
drop comments. Each rule diagnostic also links to the rule's documentation;
`glippy explain <rule>` shows the same text locally.

### go.mod Files

The server reports diagnostics for `go.mod` buffers but offers no fixes for
them, and a formatting request returns no edits. An unsaved `go.mod` buffer
never replaces the file on disk when Go packages are loaded.

A `go.mod` buffer gets findings only when `glippy check ./...`, run from a
workspace folder, would check it: the `go.mod` of a main module that owns a
package in that run. Testdata fixtures, nested modules, `go.work` members
below the folder, modules without packages, and dependencies outside every
folder get none. When several workspace folders reach the same `go.mod`, the
innermost folder supplies the rules, configuration, and baseline. When the
client names no local folder, or no folder's check can run, the check runs
from the `go.mod` file's own directory.
