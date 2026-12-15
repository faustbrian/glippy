# Invalid Logr Arguments Rule Admission, 2026-12-12

## Defect

logr's `Info`, `Error` and `WithValues` take alternating string keys and
values after the message. An odd number of them leaves the last key
without a value, and a non-string key shifts every pair after it, so the
record is malformed. golangci-lint's loggercheck reports these for logr,
one of the defect-value checks DEVELOP-6751 ports.

## Existing Coverage

`invalid-slog-arguments` adapts the `go vet` slog analyzer and covers
only log/slog; no compiler, `go vet`, Staticcheck or Glippy check looks
at logr calls. The slog rule is in `correctness` and tied to the vet
analyzer, so logr gets its own rule rather than a change to that one.

## Contract

`invalid-logr-arguments` checks calls of the `Info`, `Error` and
`WithValues` methods of `github.com/go-logr/logr.Logger`, through `V`
and other methods that return a Logger, an embedded Logger, or a method
expression such as `logr.Logger.Info(l, ...)`, whose pairs it counts
after the fixed parameters of the call's own signature. It skips a call
with a `...` argument or an argument that expands into several values.
It reports, on the last argument, a key and value list of odd length,
and, on the key, each argument in key position that can never hold a
plain string: anything but `string`, an interface a string satisfies
such as `any`, or a type parameter. An `error` or a named string type in
key position is reported, since logr's sinks such as funcr render such
keys as non-string keys.

Differences from loggercheck: the non-string key check is added, as the
slog analyzer has it; loggercheck's options requiring inlined ASCII
constant keys and rejecting printf-style messages, and its check for nil
pointers whose element type is a `fmt.Stringer`, are not ported.

## Near Misses

Fixtures cover even lists with string and interface keys, a type
parameter key, a spread list, a multi-value argument to `WithValues` and
to `Error`, a call without pairs, an `Error` call with pairs, a correct
method expression, a method that is not in the list, a same-named method
on another type and a local type named `Logger`. Positive fixtures cover
odd lists on `Info`, `Error`, `WithValues` through `V`, a method
expression and an embedded Logger, an odd list ending in an integer,
reported once, and integer, struct, `error` and named string keys.

## False-Positive And False-Negative Boundaries

A reported list is malformed for logr. Keys of type `any`, spread lists,
multi-value arguments, LogSink implementations and wrappers around
Logger are not checked.

## Preset, Tier And Fix

The rule joins `restriction`, as an opt-in companion to the slog rule.
It needs types, skips generated files and packages with type errors,
supports Go 1.25 and later, honors ordinary suppressions, and offers no
fix.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules, seven of which did not load, and
nine private application modules reports nothing: logr appears only as
an indirect dependency there, with no direct calls. On logr v1.4.3
itself, a public logr user, a run over the module and its tests takes
0.5 seconds and reports one call,
`l.V(1).Error(errors.New("foo"), "a", 123)` in `discard_test.go`, whose
value has no key. The rule is admitted for logr users elsewhere, since
Glippy is public.

## Compatibility

The rule is in `restriction`, which only exact rule selection enables,
so this is a minor change.