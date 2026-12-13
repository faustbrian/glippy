# `exec-start-not-waited` Rule Admission, 2026-12-06

## Decision

Admit `exec-start-not-waited` to the opt-in `restriction` preset at
warning severity. The control-flow rule reports a `Start` on an
`exec.Cmd` built in the function when a normally returning path after a
successful `Start` reaches neither `Cmd.Wait`, `Cmd.Process.Wait` nor
`Cmd.Process.Release`, and the `Cmd` never leaves the function.
Generated files and ill-typed packages are excluded, and no fix is
offered.

## Defect And Sources

The documentation of `Cmd.Start` in `$GOROOT/src/os/exec/exec.go`
(Go 1.27) says: "After a successful call to Start the Cmd.Wait method
must be called in order to release associated system resources."
`Cmd.Wait` documents that it "releases any resources associated with
the Cmd". Until `Wait` (or `Process.Wait`) runs, an exited child stays
a zombie in the process table, and the pipes and copying goroutines
that `Start` created for non-file `Stdin`, `Stdout` and `Stderr` stay
open. `os.Process.Release` documents that it "only needs to be called
if Process.Wait is not", so a deliberate detach that calls `Release`
is accepted.

## Existing Coverage

`exec-pipe-run` reports `Run` after `StdoutPipe` or `StderrPipe`, and
`resource-not-closed` follows closers, which `exec.Cmd` is not. Nothing
followed `Start` to `Wait`.

## Contract

Candidates are `Start` calls on a variable declared in the function and
assigned there only from `exec.Command`, `exec.CommandContext` or an
`exec.Cmd` literal. A range key or value is never a candidate, because
it holds an existing element. The function is skipped when the `Cmd` is
used in any other way than calling its methods, reading its fields,
reading through `cmd.Process`, comparing it or `cmd.Process` with nil,
or assigning it: returning it, storing it, passing it or `cmd.Process`
to a call, sending it, taking a method value such as `cmd.Wait`, or
using it in a function literal all hand it to a new owner. A deferred
`Wait`, `Process.Wait` or `Process.Release` anywhere in the function
also skips it. From the `Start` call the rule walks the shared
control-flow graph and reports when a normally returning path reaches
none of `cmd.Wait()`, `cmd.Process.Wait()` or `cmd.Process.Release()`,
or when the variable is reassigned first. A `go cmd.Wait()` counts as
waiting. Paths on which `Start` failed are dropped: an `err != nil` or
`err == nil` comparison of its unchanged error, or a comparison of the
`Start` call itself with nil. Paths that end in `panic` or another call
that does not return are not returning paths. `main.main` is excluded,
because the process exits when it returns.

## Fixture

`internal/rulecatalog/exec_cmd_lifecycle_test.go` reports an early
return after `Start`, `return cmd.Start()` with a `var`-declared `Cmd`,
a discarded `Start` on an `exec.Cmd` literal, a path that returns before
`Wait`, a reassignment before `Wait`, and an error that is reassigned
before its check. Near misses cover `Start` followed by `Wait`, range
variables started in one loop and waited in another, a range variable
assigned with `=`, a deferred `Wait` after and before `Start`,
`Process.Wait` after a direct `Start() != nil` check, `Process.Release`,
`go cmd.Wait()`, a returned `Cmd`, a `Cmd` appended to a slice, captured
by a goroutine, assigned to a package variable, or whose `Process` or
`Wait` method value is handed on, a parameter, a `Cmd` built by a
helper, copied from another variable or from an indexed builder, a
panicking path and `main.main`.

## False-Positive Boundary

Starting a helper program and deliberately leaving it running, such as
opening a browser or spawning a detached daemon from a short-lived
command, is legitimate. The child is reaped when the parent exits, and
in a command that exits right away nothing leaks. The rule cannot tell
that intent from a leak unless the code says so with
`Process.Release`, so it would report such code. Every other report is
a process that is never reaped while the function's caller keeps
running.

## Hit Run

A read-only run with `exec-start-not-waited` and `exec-cmd-reused` enabled, on
an otherwise empty preset set, covered all 10 modules under the private
application monorepo and all 93 `~/Developer/golib` `go-*`
modules. Every module loaded. 28 of their files import `os/exec` and call a
`Start` method. The rule reported no findings, before and after the review
fixes.

## Preset

`restriction`. The corpus has no findings, but the deliberate detach
above is a known legitimate use that the rule reports, so it does not
meet the bar for a default-reachable preset. Projects whose long-lived
services start helper processes can enable it, and a detach that is
meant can call `Process.Release` to say so.

## Compatibility

A new rule in the opt-in `restriction` preset. It adds findings only
for projects that enable that preset and ships in a minor release.

## Cost

One pass over the function body per `Start` candidate to check its
construction and uses, and the shared obligation walk. No SSA.

## Commands Built By Helpers, 2026-12-13

The rule now follows a `Cmd` returned by a helper declared in the same
package, closing the "built by a helper" false negative. A helper
counts when it has one unnamed `*exec.Cmd` result and every return
statement, outside function literals, yields an `exec.Command` or
`exec.CommandContext` call, or a local defined in the helper with
one and used for nothing but being returned. The walk stops at the
first return that yields anything else, so a later `return local`
cannot accept the helper. The caller then
holds a new command that nothing else references, exactly as after a
direct `exec.Command`, so every report keeps the existing contract: a
process that is never reaped. Helpers are found once per package
through the package syntax the rule tier already shares.

`internal/rulecatalog/exec_cmd_lifecycle_test.go` reports helpers that
return the call directly, through a local, from two fresh branches, as
a method and as a generic function. Near misses cover a helper that
may return a cached command or nil, mutates the command, hands it to a
call or a function literal, recurses, calls another helper, returns it
with an error or through a named result, returns an `exec.Cmd`
literal or a parameter, declares the local without a value, or
replaces it with another command, returns a field, a package
variable, a parameter or nil before `return local`, or returns a type
switch variable, and a helper in another package.

Helpers in other packages stay a boundary of this change. The
control-flow tier has cross-package effect facts, such as
`OwnedHTTPResponseResult`, so the rule could follow them, but that
needs a new fact kind in the analysis layer and its cache records.
Recursion and helper chains are not followed, because a helper that
returns another helper's result is treated like any other call.

## Helpers In Other Packages, 2026-12-13

The boundary above is closed (DEVELOP-7405). The analysis layer
exports a new-command fact for each function that always returns a new
command, decided exactly as for a same-package helper, and the rule
follows a call to an imported helper that carries it. The fact is
withheld when any package variant defines the function differently and
for every function in a build-constrained, GOOS/GOARCH-suffixed or cgo
file, because a sibling file of another build may return a stored
command. It does not take part in a target matrix's variant facts, so
such a helper stays unfollowed even when every target agrees.

The rule now requires effect facts. Run alone over this repository
(2,070 Go files, cold, `GOMAXPROCS=4`) it went from 1.9 s and
1,105 MiB to 2.5 s and 1,220 MiB, the cost of loading the effect
layers. Presets that already select a rule requiring effect facts pay
nothing extra.

`internal/rulecatalog/exec_helper_facts_test.go` reports `Start` on
commands from an imported function and method, with the helper package
loaded as a root and as a dependency, and keeps a helper that returns
a stored command and one in a `//go:build` file as near misses.
`internal/analysis/exec_command_results_test.go` covers the fact's
package-variant intersection, its removal by a later layer, ill-typed
packages, clones and the cache digest, and every build-variant and cgo
file shape.
