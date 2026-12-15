# Staticcheck SA1015 Time Tick Leak, 2026-12-05

DEVELOP-6525 asked for a port of Staticcheck SA1015, which reports
`time.Tick` outside tests, commands, and functions that never return,
because the ticker behind it can never be stopped. This record rejects the
port for the [Staticcheck catch-up queue](../../docs/rule-roadmap.md#staticcheck-catch-up-queue).

## The Defect No Longer Exists In Supported Programs

Before Go 1.23 an unstopped ticker stayed in the runtime's timer heap
forever, so each `time.Tick` call in a function that returns leaked memory. Go
1.23 made timers and tickers that the program no longer references eligible
for garbage collection even when nobody stops them. Staticcheck v0.8.2
follows that: its SA1015 skips every function whose standard library
version is go1.23 or later. Glippy supports Go 1.25 and later, so a faithful
port never reports, which is why the
[standard-library misuse audit](standard-library-misuse-audit-2026-08-13.md)
rejected it in August.

## Why The Old-Timer Opt-Out Is Not Enough For A Rule

The Go 1.23 behavior is tied to the `asynctimerchan` setting. A main program
can restore the old timers with `asynctimerchan=1`, set through `GODEBUG`,
a `godebug` line or `default=go1.22` or older in `go.mod` or `go.work`, or a
`//go:debug` directive, and a module whose `go.mod` has no `go` directive is
treated as `go 1.16`. Scoping SA1015 to those programs was considered and
rejected:

- The setting belongs to the main package that is finally built, so a
  library package cannot know whether it runs with old timers; reporting
  every `time.Tick` in a library would bring the pre-1.23 noise back for the
  programs that never opt out.
- `GODEBUG` in the environment is invisible to static analysis.
- The setting is short-lived. Go 1.27 removed `asynctimerchan` (the
  `internal/godebugs` table marks it `Removed: 27`), so it only matters for
  programs built with the Go 1.25 and 1.26 toolchains.
- `timer-channel-len` and `obsolete-timer-drain` face the same setting and
  document it as a limitation rather than detecting it; a third
  detection would be the only one in Glippy.

## Decision

SA1015 is not applicable to Glippy's supported Go versions, and no rule is
added. A program that opts back into old timers with `asynctimerchan=1` can
still use Staticcheck for this check until it moves to Go 1.27.
