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
logging one error and returning another, an error reassigned or passed
by address between the log and the return, error-typed struct fields,
`log.Fatal`, look-alike `Printf` methods on other types, other methods
on a type named `Logger`, `fmt.Println`, a return before the log call,
an error captured only by a returned function literal, and a returned
`err.Error()` string. A return after the enclosing block was a near miss
until the 2026-12-12 update below made it a report.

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
instance. A read-only run of the implemented rule over the external
application codebase's Go applications at `34d19cd7f0` and every module
under the local `go-*` checkouts reported nothing. Eight local library
checkouts had type errors from work in progress and were skipped. The rule
is preventive.

Each visited statement list is scanned once, and each logging call's
arguments and each return's results are walked once, with no extra
package loading. The focused benchmark is
`BenchmarkLogAndReturnErrorPackageAnalysis`. Since the 2026-12-12
update, each visited list also walks the if, switch, select, and block
statements inside it for branch logs, so a statement nested d levels
deep is walked again by each of its d enclosing lists, and each
statement between a branch log and the return is walked once for each
pending candidate. The set of variables that may change out of sight is
built once per file.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.

## Update, 2026-12-12: Logs In Branches

The tier section left a log on one branch followed by a return after the
branch to a later version. That shape is now reported:

```go
if err != nil {
	log.Printf("load: %v", err)
}
return err
```

The rule stays at the types tier and keeps its node interests. Moving it
to the control-flow tier would change its tier in the rule contract for
a shape that a conservative walk over the syntax tree can decide, so the
walk is syntactic. When a statement list reaches an `if`, `switch`, type
switch, `select`, or nested block, the rule collects the logging calls
inside it from which every path leaves that statement. A logging call
leaves its statement list when no later statement in the list could end
or divert the path, and leaves an enclosing statement when its list
does. The candidates then follow the outer list to its next `return`,
and are reported when that return has an error result that mentions the
logged variable. A return of `nil`, of another error, or a bare return
ends the candidate without a report, as does the end of the function.

A statement stops a candidate when it contains a `return`, `break`,
`continue`, `goto`, or `fallthrough` statement, a call to `panic` or a
selector call named `Exit`, `Fatal*`, `Panic*`, `FailNow`, `Skip*`, or
`Goexit`, a loop without a condition, or an empty `select`, outside
function literals, or when it assigns the variable or takes its address
outside function literals.

A branch log is never followed for a variable that may change out of
sight, because a call between the log and the return could replace it
without a write the walk sees. That set holds package-level variables,
which any function may assign; variables whose address is taken anywhere
in the file, such as `defer ignoreClosed(&err)` before the log, which a
callee may write through; and variables that any function literal in the
file assigns, which a call on the way may run.

Loops and labeled statements are not entered, so a log in a loop body
that can come round again and replace the error is not reported. Logs in
the init statement or condition of an `if` or `switch`, and logs in
`defer` or `go` statements, are not followed out of a branch. These
checks are deliberately coarse: a `break` that only leaves an inner loop
or a `switch` case also stops the candidate. Same-list reports are
unchanged and do not use these checks.

A log in one arm whose other arm returns without the error is reported,
because no path from the log runs through that other arm. Every path
that starts at the log still reaches the return of the error, which is
the double handling the rule forbids.

Reports share the existing message key and message, "error err is logged
and then returned", because the fault and its fix are the same whether
the log sits in the same block or in a branch before the return.

New fixtures report a log in an `if` body, an `else` branch, an
`else if`, two blocks deep, a `switch` case, a type switch case, a
`select` clause, a bare block, before a call that takes a function
literal, and in the arm opposite an early `return nil`. New near misses
cover the variable reassigned after the branch or inside it after the
log, its address taken after the branch or inside the return, a function
literal that writes it, a return of another error, a `return nil` inside
the arm or between the branch and the return, a loop that reassigns the
error before its logging branch, `os.Exit`, `panic`, a loop without a
condition, an empty `select`, `fallthrough`, a labeled statement, the
end of the function, a bare return, a deferred log, a log of another
variable, and a log inside a function literal. Further near misses cover
an error whose address a deferred call takes, a package-level error
reset by a call, an `err :=` shadowed inside the arm, an `if` init `err`
beside a different outer `err`, a type switch's symbolic variable, logs
in an `if` or `switch` init statement, and a `break` inside a `switch`
case or a `select` clause.

A read-only run over 248 Golib modules and nine private application
modules after the change reports no finding, as before.

## Update, 2026-12-13: Same-List Logs Of Errors Changed Out Of Sight

A log followed by a return of the same error in one statement list was
reported even when the error could change between them without a write
the walk sees. With `defer ignoreClosed(&err)` or
`defer func() { err = nil }()` earlier in a function with a named
`err` result, followed by `log.Print(err)` and `return err`, the
deferred call can clear `err` after the return, so the caller may get
`nil` and the error is handled only once. A package-level error that a
named function resets between the log and the return has the same gap.

Same-list candidates now consult the out-of-sight set that branch logs
already use: package-level variables, variables whose address is taken
anywhere in the file, and variables that a function literal in the
file assigns. Unlike branch logs, a same-list candidate in that set is
dropped only when something can change it between the log and the
return:

- a call other than a conversion runs in a statement between them, or
  in the return results without taking the variable, as in
  `return errors.Join(errLast, load())`;
- a channel receive or send, a `select` with cases, or a `range` over a
  channel or a function runs between them, since each lets other code
  run as a call does; or
- the variable is a named result of a function in the file, which a
  deferred call may change after the return sets it.

A package-level variable is never a named result, so an adjacent
`log.Printf("%v", ErrInvalid)` and `return ErrInvalid` is still
reported, as is `return fmt.Errorf("wrapped: %w", errLast)`, whose
only call takes the variable. An address-taken local logged and
returned with nothing in between, a function literal between the log
and the return that is never called, and a named result outside the
set are still reported too.

New near misses cover a deferred named function that takes `&err`, a
deferred function literal that writes `err`, a package-level error
reset by a call between the log and the return, a return that calls
another function beside the logged error, and a receive, a send, a
`select`, and a `range` over a channel or a function between the log
and the return. A `range` over a slice or a negation between them
still leaves the report.

Cases still lost, all in the safe direction of no report:

- Any call, channel operation, `select` with cases, or `range` over a
  channel or a function between the log and the return drops an
  out-of-sight candidate, even one that cannot change it, such as a
  second log call, `fmt.Sprint`, or a `select` with only a `default`.
- A named result in the out-of-sight set is never reported in the same
  list, even when no deferred call in its function touches it.
- Branch logs of out-of-sight variables are still never followed; the
  call and named-result refinement applies only to the same list.

A deferred call that clears a named result while a different variable
is logged and returned is still reported. That false positive is a
separate follow-up.

A read-only run of `log-and-return-error`,
`malformed-deprecation-notice`, and `persisted-iota-enum` over 248
Golib modules and nine private application modules at `e6c39b73` found
33 findings, the same as main, with no differences.

## Update, 2026-12-13: Breaks That Leave A Switch Or Select

The branch follow used to stop at any `break`. A `break` that only
leaves the `switch`, type switch, or `select` whose clause holds the log
lands at the end of that statement, the same place the clause would
reach by running to its end, so the follow now treats it as completing
the statement and carries on to the later return. The same holds for a
`break` inside a `switch`, type switch, or `select` that sits between
the branch and the return: that statement still completes.

A `break` counts only when it has no label and its nearest enclosing
`for`, `range`, `switch`, type switch, or `select` is one of the latter
three inside the statement being followed. A labeled `break`, a `break`
that leaves a loop, a `break` at the top of the statement list that
holds the return, `continue`, `goto`, and `fallthrough` still stop the
follow. A `break` nested in an `if` inside the clause is followed too,
but the statements it skips in the clause still have to pass, so they
can only drop a report.

New fixtures report a log followed by `break` in a `switch` case, a log
before an `if` that breaks out of a `select` clause, a log and `break`
inside an `if` in a type switch case, a log before a `switch` and a type
switch whose cases break, a log before a `select` whose clause breaks,
and a log and `break` in a `switch` inside a loop body followed by a
return in that body. New near misses cover a `break` that leaves a loop
inside the clause, a log and `break` in an `if` inside a loop body, a
`break` in an `if` between the branch and a return in a loop body, a
labeled `break` of an outer loop, a `break` from an inner `switch` in a
loop with the return after the loop, the same loop inside a `switch`
case, `continue`, `goto`, and a `break` path beside a `return nil`.

A read-only run over 248 Golib modules and nine private application
modules on 7b750120 reports no `log-and-return-error` finding, as on
main.

## Update, 2026-12-13: Returns Into Named Results Changed Out Of Sight

The follow-up named above is closed. A return copies each result into
the result variables of its enclosing function before deferred calls
run, so in `func f() (err error)` with `defer func() { err = nil }()`,
`cerr := load()`, `log.Print(cerr)`, and `return cerr`, the caller gets
nil and the error is handled once. The earlier named-result check only
looked at the logged variable, `cerr`, and so reported it.

The rule now maps every return statement in the file to the result
variables of its innermost enclosing function declaration or literal.
An error-typed result counts as returning the logged error only when
its own result variable is not out of sight: written by a function
literal in the file or address-taken anywhere in it, the same set the
same-list and branch checks use. This applies to same-list and branch
candidates alike, whatever variable is logged. Unnamed results are
never out of sight, so they keep reporting.

The check is positional. In `func f() (count int, err error)` with a
deferred literal that only resets `count`, a log of `cerr` and
`return 1, cerr` is still reported. A function literal's returns use
the literal's own results, so a literal with an unnamed error result
inside a function whose named `err` is cleared is still reported.

New near misses cover a deferred literal that clears the named result
in the same list and in a branch, a deferred named function given
`&err` in the same list and in a branch, the same shape in a method,
in a function literal, and as the second result. New fixtures still
report unnamed results in the same list and in a branch, named results
nothing touches in the same list and in a branch, a cleared result in
another position, and an inner literal with unnamed results.

Cases still lost, in the safe direction of no report: a named result
that a function literal writes or whose address is taken anywhere in
the file drops every report at that position, even when the write
cannot run after the return, such as `err = nil` in a literal that is
only called before the log.

A read-only run over 248 Golib modules and nine private application
modules on `d458bac0` reports no `log-and-return-error` finding, as on
main.
