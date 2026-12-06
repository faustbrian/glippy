# `exec-output-after-redirect` Rule Admission, 2026-12-06

## Decision

Admit `exec-output-after-redirect` to the default `correctness` preset at
warning severity. The types-tier rule reports `Cmd.Output` on a command
whose `Stdout` is already set, and `Cmd.CombinedOutput` on a command whose
`Stdout` or `Stderr` is already set, when the command is a local variable
or parameter and the redirect runs on every path to the call. No fix is
offered, because the right repair depends on whether the caller wants the
captured bytes or the redirect.

## Defect And Sources

`Cmd.Output` starts with `if c.Stdout != nil { return nil,
errors.New("exec: Stdout already set") }`, and `Cmd.CombinedOutput` checks
`Stdout` and then `Stderr` the same way (`src/os/exec/exec.go`, Go 1.27).
Neither starts the process in that case. `StdoutPipe` and `StderrPipe`
assign their pipe writers to those fields, so a pipe created earlier has
the same effect. The package documentation describes `Output` as running
the command and returning its standard output, and the field documentation
says a nil `Stdout` or `Stderr` connects to the null device. Code that sets
`cmd.Stdout = os.Stdout` for logging and then calls `Output` therefore
never runs the command; the error only appears on that path, which tests
that stub the command rarely reach.

## Contract

The rule walks each function declaration and function literal body in
statement order and tracks, per local `*exec.Cmd` or `exec.Cmd` variable,
which of `Stdout` and `Stderr` are known to be set:

- an assignment to `cmd.Stdout` or `cmd.Stderr` of a value whose static
  type is not an interface, so the field always becomes a non-nil
  interface, including a typed nil pointer;
- an `exec.Cmd` composite literal, or its address, with such a `Stdout`
  or `Stderr` key, assigned or declared into the variable;
- a `StdoutPipe` or `StderrPipe` call on the variable.

State set before an `if`, `switch`, type switch or `select` flows into
its bodies, and calls in those bodies are checked. A `for` or `range`
loop's condition and body run again after the back edge, so they are
checked only against commands the loop never changes; a loop that
resets the redirect or replaces the command anywhere in its body is not
checked for that command. A labeled statement forgets every command the
statements after it change, since a backward `goto` may reach it. State
set inside a body is dropped after the statement.

Before walking, the rule drops every command that is named in the
function other than as the receiver of a method call or field
selection, or as an assignment or declaration target: one passed to a
call, copied to an alias, used as a range variable or named inside a
function literal. An alias or closure created before the redirect could
otherwise clear `Stdout` without the walker seeing it. A redirect is
forgotten when the field is assigned again or its address is taken, and
a reassigned variable starts over. `go` and
`defer` calls are not checked, since they run later.

## Fixture

`internal/rulecatalog/exec_output_after_redirect_test.go` reports `Output`
after `Stdout = os.Stdout`, after `StdoutPipe`, after a typed nil
`*os.File`, and after a literal with `Stdout`; `CombinedOutput` after
`Stderr = &buffer`, after `Stdout = new(bytes.Buffer)`, after
`StderrPipe`, after a declared literal with `Stderr`, and with both fields
set; and calls inside `if`, `for`, `switch`, type switch, `select`,
labeled loops, function literals and on a parameter. Near misses cover a
plain command, `Output` after only `Stderr`, a field reset to nil, an
`io.Writer` parameter and `io.Discard` (interface values that may be nil),
a redirect inside an `if`, a reset in both branches, reassignment, a
helper that receives the command, a deferred closure that resets the
field, an address taken of the field, commands in struct fields and
package variables, a redirect after the call in a loop body, deferred and
`go` calls, a returned closure, a different command, a literal with
`Stdout: nil`, `StdinPipe`, a custom type with the same method names, a
retry loop that replaces the command on its back edge, a range loop and
a loop condition whose body resets `Stdout`, a closure and an alias
created before the redirect that clear `Stdout`, and a backward `goto`
past a reset.
`internal/rules/exec_config_rules_test.go` covers context errors.

## False-Positive Boundary

Every report is a call that returns the "already set" error without
running the command, because the redirect is non-nil on every path that
reaches it. The imprecision runs the other way: interface-typed values,
conditional redirects, commands in fields and commands passed to helpers
are not followed, so those defects are missed.

## Hit Run

The read-only run on 2026-12-06 covered the 10 Go modules under
`~/Developer/mono/apps` (mono at `ae64a43e27`) and all 93
`~/Developer/golib/go-*` modules, with every module loading. It reports
nothing: the corpus calls `Output` and `CombinedOutput` only on commands
whose output fields are left unset.

## Preset

`correctness`: each report is a call that fails deterministically, and the
rule cannot report code that works.

## Compatibility

A new rule in the default preset. It adds findings for code that never
runs the command, and ships in a minor release.

## Cost

A types-tier rule on function declarations and literals: one walk of each
statement and one identifier scan per tracked command per statement. No
control-flow graph or SSA.

## Revisit Triggers

Revisit if `os/exec` stops rejecting a set `Stdout` or `Stderr`, or if a
report turns out to be reachable without the redirect.
