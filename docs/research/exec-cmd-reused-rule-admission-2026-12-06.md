# `exec-cmd-reused` Rule Admission, 2026-12-06

## Decision

Admit `exec-cmd-reused` to the default `correctness` preset at warning
severity. The control-flow rule reports a `Run`, `Start`, `Output` or
`CombinedOutput` call on a local `exec.Cmd` variable or parameter that
a path reaches after an earlier one of these calls on the same
variable, with no assignment to the variable in between. It applies to
Go 1.26 and later. Generated files and ill-typed packages are excluded,
and no fix is offered.

## Defect And Sources

An `exec.Cmd` runs once. From Go 1.26, the source of `Cmd.Start` in
`$GOROOT/src/os/exec/exec.go` checks a `startCalled` flag before
anything else and returns `exec: already started` when it is set, with
the comment "It is an error to call Start twice even if the first call
did not create a process". `Run`, `Output` and `CombinedOutput` all call
`Start`. A second `Output` or `CombinedOutput` fails even earlier, with
`exec: Stdout already set`, because the first one set `Stdout`. Go 1.25
only checked `c.Process != nil`, so there a retry after a `Start` that
created no process, for example after clearing an `exec.ErrDot` error,
still worked. The rule therefore requires Go 1.26. A retry loop around
`cmd.Run()`, or a `Start` followed by `Output`, therefore fails on the
second call every time and never runs the command again. The `os/exec`
package documentation states that a `Cmd` cannot be reused after calling
its `Start`, `Run`, `Output` or `CombinedOutput` methods.

## Existing Coverage

`exec-pipe-run` reports `Run` after `StdoutPipe` or `StderrPipe`, and
`exec-command-shell-string` reports a command line used as the program
name. Neither looks at a second start.

## Contract

Candidates are calls of the four starting methods on an identifier whose
object is a function-local variable or parameter; fields, container
elements and package variables are not followed. From each such call the
rule walks the shared control-flow graph. A path stops at any assignment
to the variable, including `*cmd = ...`, at a `var` declaration of it,
which runs again on each loop iteration, and at the head of a range loop
whose key or value is the variable, because each iteration then holds a
new `Cmd`. The first starting call on the same variable that a path
reaches is reported, once per call. Calls inside function literals are
checked in the literal's own graph, and calls in `go` and `defer`
statements are not used as the first call. A variable whose address is
taken, or that a function literal assigns, is skipped, because it may be
replaced where the path does not show it.

## Fixture

`internal/rulecatalog/exec_cmd_lifecycle_test.go` reports a retry loop
over one `Cmd`, declared with `:=` and with `var`, `Start` followed by
`Output` on a parameter, `Run` in the error branch of `CombinedOutput`,
a second run after only its `Env` field changed, which is the shape the
hit run found, and a second run inside a function literal. Near misses
cover a new `Cmd` per loop iteration, declared with `:=`, with `var
command = exec.Command(...)` and with a zero `var command exec.Cmd`, a
reassignment between runs, `Start` and `Run` in exclusive branches,
`Start` followed by `Wait`, a range loop over `Cmd` values, an address
taken, a function literal that reassigns the variable, a pointer
dereference assignment, a field and a package variable. A Go 1.25 module
reports nothing, and the message text is asserted.

## False-Positive Boundary

Every report is a call that fails without running the command, with
`exec: already started` or `exec: Stdout already set`. The remaining
imprecision is missed reports: fields, aliases, helpers that run the
same `Cmd`, and variables whose address is taken are not followed.

## Hit Run

A read-only run with `exec-start-not-waited` and `exec-cmd-reused` enabled, on
an otherwise empty preset set, covered all 10 modules under the private
application monorepo and all 93 `~/Developer/golib` `go-*`
modules, and was repeated after the review fixes with the same result. Every
module loaded. 28 of their files import `os/exec` and call a `Start` method. The
rule reported one finding, a real defect: `go-library-tools`
`internal/repository/prepare_dependencies_test.go:188` calls
`wrapper.CombinedOutput()` a second time on the same `Cmd` to rehearse a
failure. The module declares Go 1.27. The call fails with `exec: Stdout already
set` without running anything, the test expects an error and passes, and the
failure rehearsal it was written for never runs. It is filed as DEVELOP-6659
under DEVELOP-6419.

## Preset

`correctness`. On Go 1.26 and later every report is a call that fails
at run time, so the rule meets the bar for a default-reachable preset.

## Compatibility

A new rule in the default `correctness` preset; it ships in a minor
release, never a patch.

## Cost

One pass over the graph nodes for starting calls, and one forward walk
of the graph per call. No SSA.

## Overwritten Commands, 2026-12-13

A run is no longer reported after the command may have been
overwritten. A `*exec.Cmd` parameter, or a local that is copied,
passed to a call, assigned anything but a new command or otherwise
leaves the function, may share its command with another name. Writing
`*other = *exec.Command("deploy")` through that name, or calling a
helper such as `reset(cmd)` that does it, gives the variable a fresh
command, and the second run succeeds.

Such a variable now reuses the allowlist that
`exec-output-after-redirect` applies to a `*exec.Cmd` parameter. Its
earlier run survives only statements made entirely of forms that cannot
overwrite a command: expressions that run no code, assignments to
targets whose type cannot hold an `exec.Cmd` in place, harmless ranges,
control flow, conversions, non-writing builtins, the harmless `os/exec`
functions, `time.Sleep` and the starting calls on the variable itself.
A new variable, including a type switch binding, is a harmless target.
Anything else forgets the run, including a node that holds the second
call. An `exec.Cmd` value, and a `*exec.Cmd` local that is assigned
only new commands and never escapes, cannot be reached through another
name when the function declares it, so they keep the earlier walk, and
a call between their runs still reports. A function literal that runs
a command declared in an enclosing function shares it with every other
literal there, one of which may overwrite it, so such a command counts
as shared.

`time.Sleep` takes only a `Duration`, runs no code of the caller and
does not synchronize with another goroutine, so a retry loop that
sleeps between runs on a parameter still reports.

A starting call in a node that also assigns the variable is no longer
treated as the first run, since the assignment follows the call and
replaces the command.

The fixture adds near misses that overwrite through an alias, a copy
whose address is taken, a pointer parameter, a helper call, a struct,
an array, a type parameter, a range target, a range over a channel, a
select, a type switch whose every case resets the command, a closure
that resets a command declared outside it, and a node that runs and
then resets or assigns the command.
Retries on a parameter, harmless statements between runs on a
parameter and an unused alias, a type switch and a new copy on a
parameter, a retry that sleeps on a parameter, a closure with nothing
between its runs, a logged retry on a local, and an `exec.Cmd` value
parameter still report. The known limitation that
named this false positive is replaced by the allowlist above.

## Commands Built By Helpers, 2026-12-13

The "commands built by helpers" limitation recorded for the `os/exec`
rules does not apply here. The rule follows any local variable or
parameter whatever built its value, so a `Cmd` returned by a helper is
already followed; the parameter fixture above is the evidence. The
recorded miss is a helper that runs a `Cmd` it receives, which needs
callee summaries and stays a boundary.
