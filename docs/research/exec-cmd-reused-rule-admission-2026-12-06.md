# `exec-cmd-reused` Rule Admission, 2026-12-06

## Decision

Admit `exec-cmd-reused` to the default `correctness` preset at warning
severity. The control-flow rule reports a `Run`, `Start`, `Output` or
`CombinedOutput` call on a local `exec.Cmd` variable or parameter that
a path reaches after an earlier one of these calls on the same
variable, with no assignment to the variable in between. Generated
files and ill-typed packages are excluded, and no fix is offered.

## Defect And Sources

An `exec.Cmd` runs once. The Go source of `Cmd.Start` in
`$GOROOT/src/os/exec/exec.go` (Go 1.27) checks a `startCalled` flag
before anything else and returns `exec: already started` when it is
set, with the comment "It is an error to call Start twice even if the
first call did not create a process". `Run`, `Output` and
`CombinedOutput` all call `Start`. A retry loop around `cmd.Run()`, or
a `Start` followed by `Output`, therefore fails on the second call
every time and never runs the command again. The `os/exec` package
documentation states that a `Cmd` cannot be reused after calling its
`Start`, `Run`, `Output` or `CombinedOutput` methods.

## Existing Coverage

`exec-pipe-run` reports `Run` after `StdoutPipe` or `StderrPipe`, and
`exec-command-shell-string` reports a command line used as the program
name. Neither looks at a second start.

## Contract

Candidates are calls of the four starting methods on an identifier
whose object is a function-local variable or parameter; fields,
container elements and package variables are not followed. From each
such call the rule walks the shared control-flow graph. A path stops at
any assignment to the variable, including `*cmd = ...`, and at the head
of a range loop whose key or value is the variable, because each
iteration then holds a new `Cmd`. The first starting call on the same
variable that a path reaches is reported, once per call. Calls inside
function literals are checked in the literal's own graph, and calls in
`go` and `defer` statements are not used as the first call. A variable
whose address is taken, or that a function literal assigns, is skipped,
because it may be replaced where the path does not show it.

## Fixture

`internal/rulecatalog/exec_cmd_lifecycle_test.go` reports a retry loop
over one `Cmd`, `Start` followed by `Output` on a parameter, `Run` in
the error branch of `CombinedOutput`, a second run after only its
`Env` field changed, which is the shape the hit run found, and a
second run inside a function literal. Near misses cover a new `Cmd` per loop iteration, a
reassignment between runs, `Start` and `Run` in exclusive branches,
`Start` followed by `Wait`, a range loop over `Cmd` values, an address
taken, a function literal that reassigns the variable, a pointer
dereference assignment, a field and a package variable.

## False-Positive Boundary

Every report is a call that `Start` rejects with `exec: already
started`. The remaining imprecision is missed reports: fields,
aliases, helpers that run the same `Cmd`, and variables whose address
is taken are not followed.

## Hit Run

A read-only run with `exec-start-not-waited` and `exec-cmd-reused`
enabled, on an otherwise empty preset set, covered all 10 modules
under `~/Developer/mono/apps` at `ae64a43e27` and all 93
`~/Developer/golib` `go-*` modules. Every module loaded. 28 of their
files import `os/exec` and call a `Start` method. The rule reported one
finding, a real defect: `go-library-tools`
`internal/repository/prepare_dependencies_test.go:188` calls
`wrapper.CombinedOutput()` a second time on the same `Cmd` to rehearse
a failure. The call returns `exec: already started` without running
anything, the test expects an error and passes, and the failure
rehearsal it was written for never runs. It is filed as DEVELOP-6659
under DEVELOP-6419.

## Preset

`correctness`. Every report is a call that fails at run time, so the
rule meets the bar for a default-reachable preset.

## Compatibility

A new rule in the default `correctness` preset; it ships in a minor
release, never a patch.

## Cost

One pass over the graph nodes for starting calls, and one forward walk
of the graph per call. No SSA.
