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
checked for that command. A label that a `goto` names, including one
of several labels on the same statement, forgets every command, since a `goto` may reach it from before or after; labels used
only by `break` and `continue` keep the state. State
set inside a body is dropped after the statement.

Before walking, the rule drops every command that something other
than the walked statements could change:

- one named other than as the receiver of a method call or field
  selection, or as an assignment or declaration target: passed to a
  call, copied to an alias or used as a range variable;
- one named inside a nested function literal, or, when the analysed
  function is itself a literal, declared outside it, since a sibling
  closure may reset it;
- one whose `Stdout` or `Stderr` field has its address taken anywhere;
- a `*exec.Cmd` variable assigned anything but `exec.Command`,
  `exec.CommandContext` or the address of an `exec.Cmd` literal, since
  it may alias a command held in a field, as in `command := r.command`.

A `*exec.Cmd` parameter is assumed not to alias any other command the
function can reach, such as another parameter, a receiver field or a
package variable; a caller that passes such a command is outside the
contract. (Superseded on 2026-12-13: that assumption let the rule
report working code; see the section of that date.) A redirect is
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
created before the redirect that clear `Stdout`, a backward `goto`
past a reset, a forward `goto` that skips the redirect, a sibling
closure that resets a command captured by the analysed literal, a
command copied from a struct field by `:=` or `var`, commands from a
helper with one or two results, and a pointer to `Stdout`, parenthesized or not, taken
before the redirect. `exec.CommandContext` and a `var` declared before its
`exec.Command` assignment are positives.
`internal/rules/exec_config_rules_test.go` covers context errors.

## False-Positive Boundary

Every report is a call that returns the "already set" error without
running the command, because the redirect is non-nil on every path that
reaches it. Until 2026-12-13 that held only for local commands: a
`*exec.Cmd` parameter could share its command with another name that
reset the field, and the rule then reported a call that runs. The
section of that date closes this. The remaining imprecision is missed
reports: interface-typed values, conditional redirects, commands in
fields and commands passed to helpers are not followed.

## Hit Run

The read-only run on 2026-12-06 covered the 10 Go modules under the private
application monorepo and all 93 `~/Developer/golib/go-*`
modules, with every module loading. It reports nothing: the corpus calls
`Output` and `CombinedOutput` only on commands whose output fields are left
unset.

## Preset

`correctness`: each report is a call that fails deterministically. Until
2026-12-13 a parameter that shared its command with another name could
make a report wrong; since then the rule cannot report code that works.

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

## Aliasing Parameters, 2026-12-13

The parameter assumption was unsound. With `func f(a, b *exec.Cmd)`,
`a.Stdout = os.Stdout` followed by `b.Stdout = nil` and `a.Output()`
was reported, but the caller may pass the same command twice and the
call then runs. A receiver field, a package variable, a struct or array
that holds the command by value, a local copied from a field, any call,
a function iterator, and a send, receive or select that hands control
to another goroutine can do the same. A `*exec.Cmd` parameter's
redirect now survives only statements made entirely of allowed forms:
expressions that run no code; assignments and increments of the
function's own variables, the parameter's fields or a new local
command's fields; ranges over integers, strings, slices, arrays,
pointers to arrays and maps; control flow; conversions; builtins other
than `append`, `copy`, `clear` and `close`, since the first three may
write a command held by value in a shared array and `close` releases
another goroutine; and the `os/exec` functions `Command`,
`CommandContext`, `LookPath`, `StdinPipe`, `StdoutPipe`, `StderrPipe`,
`String` and `Environ`. `Run`, `Start`, `Wait`, `Output` and
`CombinedOutput` on another command are not allowed, since they may call
a writer of the caller. The check also covers an `if` condition, a
switch tag, a type switch guard, and a case body's own and earlier case
expressions, or every case expression for a default body, before their
bodies run. It covers the statement that holds the call under check,
where only that call itself is exempt, and it runs again after a
statement's redirect is recorded, so `use(cmd.StdoutPipe())` or
`cmd.Stdout, other.Stdout = os.Stdout, nil` keeps nothing.

The other direction stays a deliberate boundary. A redirect set
through `b` is never carried to `a`, because the two need not point to
the same command and the report would then flag working code.
Proving that two pointers must alias needs whole-program points-to
analysis, which the rule tier does not have.

`internal/rulecatalog/exec_output_after_redirect_test.go` now reports
a parameter followed only by allowed forms. Near misses cover each
name, call, iterator, channel operation and position listed above.

## Commands Built By Helpers, 2026-12-13

A `*exec.Cmd` variable assigned from a helper declared in the same
package is now tracked like one assigned from `exec.Command`, when the
helper has one unnamed `*exec.Cmd` result and every return statement
yields an `exec.Command` or `exec.CommandContext` call, or a local
defined in the helper with one and used for nothing but being
returned. Such a command cannot alias another one, so the earlier
reason for dropping helper results does not apply. A helper with two
results, one that changes the command, may return another command, or
lives in another package is still not followed; the types tier has no
cross-package facts. The fixture reports `Output` and
`CombinedOutput` on commands from a helper, declared with `:=` and
`var`, and keeps a two-result helper as a near miss.

## Helpers In Other Packages, 2026-12-13

A helper in another package that always returns a new command is now
followed too (DEVELOP-7405). The analysis layer exports a new-command
fact for each such function, under the same rule as a same-package
helper, and the rule reads it. A helper defined in a
build-constrained, GOOS/GOARCH-suffixed or cgo file exports no fact,
and neither does one that some package variant defines differently.

Reading the fact needs the control-flow tier, so the rule moves there
from the types tier and requires effect facts. The rule body is
unchanged: it still walks each function declaration and literal. A
cold `glippy lint ./...` over this repository (2,070 Go files,
`GOMAXPROCS=4`) measured:

| Run | Before | After |
| --- | --- | --- |
| this rule only | 2.1 s, 1,134 MiB | 2.6 s, 1,230 MiB |
| default rules | 10.1 to 11.7 s | 9.9 to 13.4 s |

Run alone, the rule now loads the effect layers, which costs about
0.5 s and 95 MiB. The default rule set already runs control-flow
rules that require effect facts, so the move costs nothing
measurable there; the spread is run-to-run noise. The cost is
accepted.

`internal/rulecatalog/exec_helper_facts_test.go` reports `Output`
after a redirect on a command from an imported helper, with the helper
package loaded as a root and as a dependency. A helper that returns a
stored command and one in a `//go:build` file stay near misses, and a
cached result is not restored after the helper changes.
