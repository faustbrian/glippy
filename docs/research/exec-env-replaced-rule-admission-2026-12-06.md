# `exec-env-replaced` Rule Admission, 2026-12-06

## Decision

Admit `exec-env-replaced` to the opt-in `restriction` preset at warning
severity. The types-tier rule reports an assignment to `Cmd.Env`, or an
`Env` key in an `exec.Cmd` literal, whose value is a non-empty slice
literal or an `append` of at least one element onto a slice literal, a nil
slice or a `make` call. No fix is offered.

## Defect And Sources

The `Cmd.Env` documentation says: "If Env is nil, the new process uses the
current process's environment." Any other value is the whole environment
of the child (`src/os/exec/exec.go`, Go 1.27). Code that writes
`cmd.Env = []string{"GOFLAGS=-mod=mod"}` to add one variable instead drops
`PATH`, `HOME`, `TMPDIR`, locale, proxy and credential variables. The
command itself still starts, because `exec.Command` resolves the program
with the parent's `PATH`, but whatever it runs in turn is not found and its
configuration disappears. The failure usually shows up only in a container
or CI job whose defaults differ from a developer's shell.
`append(os.Environ(), ...)` and `cmd.Environ()` keep the inherited
variables.

## Contract

Only the expression written directly as the `Env` value is inspected:

- a slice literal with at least one element is reported;
- `append(base, values...)` with at least one appended argument is
  reported when `base` is itself reported, or is an empty slice literal, a
  conversion of nil such as `[]string(nil)`, or a `make` call;
- an `append` that spreads another slice with `...` is reported only
  when the spread slice is itself a literal, a nil slice or a `make`
  call, because `append([]string(nil), os.Environ()...)`,
  `append([]string{"LANG=C"}, cmd.Environ()...)` and a spread helper
  result copy the inherited environment, and an empty base with an
  empty spread such as `append([]string(nil), []string{}...)` evaluates
  to nil, which inherits the environment, so it is not reported either;
  a spread onto a base that is not itself new, such as
  `append(os.Environ(), []string{"A=1"}...)`, keeps the inherited
  variables and is not reported;
- an empty slice literal is accepted as a deliberate empty environment;
- `nil`, `os.Environ()`, `cmd.Environ()`, appends onto them, variables,
  helper calls and any other expression are not reported.

Deliberate minimal environments, such as a sandboxed child given only
`PATH` and `HOME`, need a `//glippy:ignore exec-env-replaced -- <reason>`
directive. The ticket asked how to treat them; an empty slice is the one
shape that unambiguously says "no environment", while a non-empty literal
is how the defect is written, so only the empty slice is exempt.

## Fixture

`internal/rulecatalog/exec_env_replaced_test.go` reports a literal, appends
onto `[]string{}`, `[]string(nil)`, `make` and a literal, a literal that
copies `PATH` by hand, an `exec.Cmd` literal's `Env`, a command reached
through a struct field, and a parenthesized value in a multiple
assignment. Appends that spread `[]string{"A=1"}...` or `[]string{}...` onto a fresh
base are reported. Near misses cover `os.Environ()`, appends onto
`os.Environ()`
and `cmd.Environ()`, nil, an empty literal, a bare `make`, an `append`
with no values, variables, slices of variables, helper calls, a different
struct's `Env` field, an anonymous struct, appends that spread
`os.Environ()...`, `command.Environ()...` or a helper's result onto a
fresh base, `append([]string(nil), []string{}...)`, literal spreads onto
`os.Environ()`, `command.Environ()` and a nested append onto
`os.Environ()`, and an `exec.Cmd` literal with
`os.Environ()` or an empty slice. `internal/rules/exec_config_rules_test.go`
covers context errors.

## False-Positive Boundary

A report is never a misreading of the code: the value always replaces the
inherited environment. It is still opt-in, because a deliberately minimal
environment for a sandboxed or reproducible child is legitimate and
looks the same. Slices built in a variable or a helper are not followed,
so those replacements are missed.

## Hit Run

The read-only run on 2026-12-06 covered the 10 Go modules in the private
application monorepo (at `ae64a43e27`) and all 93 `~/Developer/golib/go-*`
modules, with every module loading. It reports one site, which is intended:

- `internal/adapter/pdf/processor.go:228` in application A runs a PDF helper
  bound to an absolute path and a pinned SHA-256 with `LANG=C`, `LC_ALL=C` and
  `TZ=UTC` only. The hermetic environment is deliberate, and the site is the
  kind of deliberate minimal environment the suppression directive is for.

Every other `Cmd.Env` in the corpus is built from `os.Environ()` or
`Cmd.Environ()`. No defect is filed.

## Preset

`restriction`, per the policy for correct but noisy rules with legitimate
uses.

## Compatibility

A new rule in an opt-in preset. It adds findings only for projects that
enable `restriction` and ships in a minor release.

## Cost

A types-tier rule on assignment statements and composite literals; each
inspects only the `Env` value expression.

## Revisit Triggers

Revisit if variable-built environments prove common in hit runs, which
would justify following one local variable.
