# gosec Taint Rule Admission, 2026-12-07

## Candidate

DEVELOP-6739 asked for the gosec v2.29.0 rules that a golangci-lint
configuration runs and Glippy lacks. This record covers the taint rules
G702 (command injection) and G704 (server-side request forgery), and G107,
gosec's older variable-URL check for HTTP requests. It admits two
restriction rules.

| gosec | Glippy rule | Preset |
| --- | --- | --- |
| G702 | `command-injection` | restriction |
| G704, G107 | `request-forgery` | restriction |

## Existing Coverage

`path-traversal`, `path-traversal-flow`, and `open-redirect` already track
request input through a function with the shared untrusted input tracker,
for file paths and redirect targets. `exec-command-shell-string` reports a
shell command built from a string, without taint. Nothing reported request
input reaching a command or an outgoing request's URL.

## Shared Tracking

Both rules reuse the tracker `path-traversal` uses: request input from the
function's `*http.Request` parameters, and from those of function literals
inside it, followed through assignments, concatenation, conversions,
selectors, methods called on them, and the string functions of `fmt`,
`strings`, `path`, `path/filepath`, and `net/url`, within one function
declaration. Numeric and boolean values carry no taint, so a count parsed
with `strconv.Atoi` is not reported. gosec's taint engine follows values
across functions through SSA, which this tracker does not; its limits are
listed in each rule's documentation. gosec also treats `os.Args`,
`os.Getenv`, and data read through `bufio` readers as sources; here only
request input is, since a server's own arguments and environment are
configuration rather than attacker input.

Neither rule recognizes a sanitizer. A command chosen from an allow list,
or a URL whose host is checked before the call, still carries the taint
when the value itself flows to the call, so those calls need a suppression
with the reason. This is the reason both rules are restriction rules, as
the ticket suggests for the taint rules.

## `command-injection` (G702)

The rule reports a program or argument of `exec.Command` or
`exec.CommandContext`, and the program or argument list of
`os.StartProcess`, `syscall.Exec`, `syscall.ForkExec`, and
`syscall.StartProcess`, that carries request input; an argument list
written as a slice literal is checked element by element. A
request-chosen program runs anything on the `PATH`, `sh -c` with request
text runs arbitrary shell, and even a plain argument can be an option.
Positives with fixtures also include a handler function literal registered
inside a declaration, and a command run only after an allow-list check,
which pins that no sanitizer is recognized. Near misses with fixtures:
constant commands, a request context passed to `CommandContext`, a number
parsed from the request, `exec.LookPath`, builtins, a function without a
request, and test files.

## `request-forgery` (G704, G107)

The rule reports the URL or address argument of `http.Get`, `Head`,
`Post`, `PostForm`, `NewRequest`, `NewRequestWithContext`, and the matching
`http.Client` methods, of `net.Dial`, `DialTimeout`, and `LookupHost`, and
of `httputil.NewSingleHostReverseProxy`, reached through `url.Parse`, when
it carries request input, including the request's `Host`. It also reports
the request passed to `http.Client.Do` when request input reaches it,
except a variable this function assigned from `NewRequest` or
`NewRequestWithContext`, whose URL argument is already reported. Near
misses with fixtures: a constant URL or address, a request built from a
constant URL, `http.Header.Get` and `url.Values.Get`, which share method
names, other `Client` methods, builtins, a function without a request, and
test files.

G107 reports any `http.Get`, `Head`, `Post`, or `PostForm` whose URL is a
variable, whether or not it comes from a request. Nearly every outgoing
request in a service is built from configuration, so that broad form
reports correct code far more often than it finds forgery. This rule
replaces it with the taint check above rather than porting it.

## Partly Covered gosec Checks

The ticket also lists G116, G120, G602, and G701 as partly covered. They
keep the coverage the gap report describes: `invisible-character-literal`
for G116, `unbounded-body-read` for G120, the unchecked index rules for
G602, and `sql-value-interpolation` and `sql-string-building` for G701.
Widening them is not part of this group.

## Frequency And Classification

A capped, read-only run of both rules over the 10 application modules in
the external application codebase and the 248 golib modules, nested modules
included, found no findings: no handler passes request input to
`exec.Command` or to an outgoing request's URL.

## Tier, Generated Files, Versions, And Suppressions

Both rules need types and visit function declarations. They skip test
files, generated files, and packages with type errors, support Go 1.25 and
later, and honor ordinary suppressions.

## Fix

None. The allow list and the URL policy depend on the application.

## Compatibility

Both rules are new opt-in restriction rules. None changes a profile, so
this is a minor change.
