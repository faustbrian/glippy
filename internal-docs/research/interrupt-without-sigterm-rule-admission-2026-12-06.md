# Interrupt Without SIGTERM Rule Admission, 2026-12-06

## Defect

Kubernetes, Docker, systemd and most other process managers stop a process
by sending SIGTERM and kill it after a grace period. A program that asks
only for the interrupt signal,

```go
ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
```

runs its graceful shutdown on Ctrl-C and never on a deploy. Go's runtime
keeps SIGTERM's default action for a program that doesn't ask for it, which
ends the process at once
([os/signal, default behavior](https://pkg.go.dev/os/signal#hdr-Default_behavior_of_signals_in_Go_programs)),
so requests and messages in flight are dropped and the shutdown code never
runs. It works locally, so nobody notices. The case was added to
DEVELOP-6610 in a comment, next to the rejected
[undrained shutdown](undrained-shutdown-rule-admission-2026-12-06.md)
candidate.

## Existing Coverage

No Glippy rule, `go vet` check, Staticcheck check or gosec check looks at
the signal list. `shutdown-with-done-context` checks the context a
`Shutdown` receives, not whether the shutdown runs.

## Contract

Both rules report a `signal.Notify` or `signal.NotifyContext` call in a
production file whose signals include `os.Interrupt`, `syscall.SIGINT` or
`unix.SIGINT` but not `syscall.SIGTERM` or `unix.SIGTERM`, when no other
call in the package's production files asks for SIGTERM or for signals the
rule can't resolve.

- `server-ignores-sigterm` reports the call when the package also starts an
  HTTP or gRPC server: `net/http`'s `ListenAndServe`, `ListenAndServeTLS`,
  `Serve` or `ServeTLS`, as a function or an `http.Server` method, or a
  `grpc.Server`'s `Serve`, called or passed as a method value such as
  `g.Go(server.ListenAndServe)`. A server's process is the one a process manager
  stops, so every report is a shutdown that never runs on a deploy.
- `interrupt-without-sigterm` reports the call in every other package.

The split keeps each call in exactly one rule. A signal resolves when it is
`os.Interrupt`, `os.Kill`, or a constant of type `syscall.Signal`, which
`golang.org/x/sys/unix.Signal` aliases, identified by its value: 2 is
SIGINT and 15 is SIGTERM, so a named constant such as
`const sigterm = syscall.SIGTERM` and a conversion such as
`syscall.Signal(15)` count. A signal held in a variable, a list spread with
`...`, or a constant of another type doesn't resolve; such a call may ask
for SIGTERM, so it is never reported and no other call in its package is
either. A call with no signals asks for all of them.

## Near Misses

Each has a fixture: `NotifyContext` and `Notify` lists with SIGTERM; a
named SIGTERM constant and `syscall.Signal(15)`; `NotifyContext` with no
signals; a spread list and a signal held in a variable, each next to an
interrupt-only call in a server package; a call for SIGHUP only; a package
that asks for SIGINT and SIGTERM in two separate calls; and a test file.
The positives cover `NotifyContext` with `os.Interrupt` in a server package
using `http.Server.ListenAndServe`, one using `http.Server.Serve`, and one
passing `server.ListenAndServe` as a method value; `Notify` with
`syscall.SIGINT` and SIGHUP in a package calling `http.ListenAndServe`; a
package with no server; a list with `os.Kill` and SIGQUIT; `unix.SIGINT`
alone in a server package, with `unix.SIGINT` and `unix.SIGTERM` as the
near miss; and a `grpc.Server`'s `Serve`, using stub `golang.org/x/sys`
and `google.golang.org/grpc` modules loaded through `replace` directives.

## False-Positive Boundary

A server process that is never stopped by a process manager, such as a
developer tool run by hand, handles Ctrl-C correctly without SIGTERM, and
`server-ignores-sigterm` still reports it; adding SIGTERM costs nothing. A
command-line tool without a server is correct without SIGTERM, which is why
`interrupt-without-sigterm` is opt-in. A server started in another package,
such as a bootstrap or platform library, moves the call from
`server-ignores-sigterm` to `interrupt-without-sigterm`.

## Frequency And Classification

A read-only run over the 10 application modules under the codebase's
`apps` and the 92 golib `go-*` modules found 39 production
`signal.Notify` and `signal.NotifyContext` calls. Every service entrypoint
already asks for SIGTERM, and `go-service` passes its default signals as a
spread list. The rules report one call:

| Location | Rule | Classification |
| --- | --- | --- |
| `go-international/cmd/international-generate/main.go:14` | `interrupt-without-sigterm` | a code generator run by hand, stopped with Ctrl-C; correct |

`server-ignores-sigterm` reports nothing, and no defect was found. The rule
is preventive: the corpus keeps the SIGTERM handling it guards.

## Presets

`server-ignores-sigterm` is admitted to `suspicious` with the correctness
and suspicious categories: in a package that serves requests, an interrupt
handler without SIGTERM means the graceful shutdown it was written for
never runs in production. `interrupt-without-sigterm` is the broad form in
the opt-in `restriction` preset, enabled by exact ID, for a codebase whose
every process runs under a process manager.

## Tier, Generated Files, Versions, And Suppressions

Both rules need types to identify the `os/signal` functions, the signal
constants and the server methods. They visit calls, read the package's
production files once to find servers and SIGTERM handling, skip test
files, generated files and packages with type errors, support Go 1.25 and
later, and honor ordinary suppressions.

## Fix

None is offered automatically. The fix is to add `syscall.SIGTERM` to the
list, which also needs the `syscall` import.

## Compatibility

These are new rules and change no existing rule. `interrupt-without-sigterm`
is in the opt-in `restriction` preset. `server-ignores-sigterm` is in the
`suspicious` preset, which the `strict` and `pedantic` profiles enable, so
those profiles report it from this release; the `default` and
`recommended` profiles don't change. A new rule in an existing opt-in
profile is a minor change under the
[compatibility policy](../../docs/compatibility-policy.md).
