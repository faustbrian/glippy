# Log And Return Error Rule Admission, 2026-12-04

## Defect

An error that is logged and then returned is handled twice:

```go
if err != nil {
	log.Printf("load config: %v", err)
	return fmt.Errorf("load config: %w", err)
}
```

The caller usually logs the returned error again, so one fault produces
several entries at different layers and the log no longer shows where the
error was handled. The [Uber](https://github.com/uber-go/guide/blob/master/style.md#handle-errors-once)
and [Google](https://google.github.io/styleguide/go/best-practices#logging-errors)
style guides, [Dave Cheney](https://dave.cheney.net/practical-go/presentations/qcon-china.html#_only_handle_an_error_once),
[Ardan Labs](https://www.ardanlabs.com/blog/2017/05/design-philosophy-on-logging.html),
and [100 Go Mistakes #52](https://100go.co/#handling-an-error-twice-52) all
say to handle an error once. Ardan treats logging as handling and the others
prefer returning, but every source forbids doing both, which is the only
shape this rule reports. This is rank 2 of the
[expert guidance survey](go-expert-guidance-2026-12-04.md).

## Existing Coverage

The compiler, `go vet`, and Staticcheck do not report it, and no Glippy rule
covers it.

## Contract

In a block, `case` clause, or `select` clause, the rule reports a logging
call statement, at its source range, when its arguments or the receiver
chain before the method, as in `logger.With("err", err).Error(...)`,
mention a variable of an error type and a later `return` statement in the
same statement list has a result of an error type that mentions the same
variable. Mentions include wrapping, such as `fmt.Errorf("...: %w", err)`,
`slog.Any("error", err)`, and `err.Error()`. A variable that a statement in
between assigns, uses as a range target, or takes the address of is treated
as a different error and is not reported. Struct fields are not followed.

The survey's prototype looked only inside `if err != nil` blocks. The rule
checks any statement list, because logging an error and then returning it is
double handling wherever it happens, including an unconditional
`logger.Debug("done", "err", err); return err`. The dogfood run of this
wider shape found no hits.

Logging calls are:

- `log.Print`, `Printf`, and `Println`, as functions or `*log.Logger`
  methods;
- the `log/slog` level functions and `Log` and `LogAttrs`, as functions or
  `*slog.Logger` methods; and
- methods named `Trace`, `Debug`, `Info`, `Warn`, `Warning`, `Error`,
  `Print`, `Log`, and their `f`, `ln`, `w`, and `Context` forms where they
  exist, on a named type or interface called `Logger`, `SugaredLogger`, or
  `Entry`, which covers the zap and logrus logger methods and our own logger
  interfaces. Third-party package-level functions, such as `logrus.Errorf`,
  and interfaces that only embed another logger interface are not
  recognized.

## Near Misses

These do not report, and each has a fixture: logging without returning,
returning without logging, returning a different sentinel after logging,
logging one error and returning another, an error reassigned or passed by
address between the log and the return, error-typed struct fields,
`log.Fatal`, look-alike `Printf`
methods on other types, other methods on a type named `Logger`,
`fmt.Println`, a return before the log call, a return after the enclosing
block, an error captured only by a returned function literal, and a returned
`err.Error()` string.

## False-Positive Boundary

A report is the shape every source forbids. A codebase that deliberately
logs at the boundary where it also returns, for example for an audit trail,
needs a reasoned suppression. A type named `Logger`, `SugaredLogger`, or `Entry` whose
`Error` or `Info` method is not a logging call would be a false positive;
none was seen.

## Preset

The rule joins the opt-in `suspicious` preset with the suspicious and
maintainability categories, as the survey recommends.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve logging functions and error-typed variables.
It visits blocks and clauses, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions. The
survey listed the tier as types and CFG; the same-list shape needs no control
flow graph, and a log on one branch followed by a return after the branch is
left to a later CFG version if the preventive rule ever finds hits.

## Fix

No fix is offered. Whether to keep the log or the return is a design
decision.

## Frequency, Cost, And Dogfood

The survey's syntactic prototype and a multiline `rg` search found no
instance. A read-only run of the implemented rule over the private
application monorepo's Go applications at `34d19cd7f0` and every module
under the local `go-*` checkouts reported nothing. Eight local library
checkouts had type errors from work in progress and were skipped. The rule
is preventive.

Each visited statement list is scanned once, and each logging call's
arguments and each return's results are walked once, with no extra package
loading. The focused benchmark is `BenchmarkLogAndReturnErrorPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
