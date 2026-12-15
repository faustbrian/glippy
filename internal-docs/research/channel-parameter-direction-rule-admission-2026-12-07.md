# Channel Parameter Direction Rule Admission, 2026-12-07

## Candidate

Audit row B17 of DEVELOP-6714. The
[expert guidance survey](go-expert-guidance-2026-12-04.md) recorded the
Google style guide's advice that channel parameters declare a direction and
counted 4 bidirectional production parameters as an upper bound, "until SSA
shows one-way use". Zero confirmed hits is not a reason to leave a rule out,
so this record admits `channel-parameter-direction` to the restriction
preset.

## Existing Coverage

None. `go vet`, Staticcheck and the golangci-lint floor do not check
channel parameter directions.

## Contract

The rule checks each parameter of a function declaration, not a method,
whose type is written as an unnamed bidirectional `chan T`. It reports the
parameter when every use of it in the body, including inside function
literals, is one of:

- a send, or a `close` call, which a `chan<- T` parameter allows; or
- a receive, including a `range` over it and the receive cases of a
  `select`, which a `<-chan T` parameter allows;

apart from `len`, `cap` and comparisons with `nil`, which both directions
allow, and the uses are not mixed. Any other use, such as passing the
channel on, assigning it, returning it, capturing it in a returned literal,
or comparing it with another channel, leaves the parameter alone, because
the code it reaches may need both directions. The message names the
direction to declare.

Methods, function literals and functions that the package uses other than by
calling them, as a function value, are not reported, because an interface, a
function type or the value's destination may fix their signature. The rule
runs once per package and reads those uses from the package's in-package
test variant when the load includes it, so a use in a `_test.go` file of the
same package counts; when the test variant does not type-check, nothing is
reported, because its syntax may have lost the use. Files the build excludes
are never read, so a function used as a value only there is still reported,
without a fix. A named channel type is not reported, because its direction
belongs to the type.

Positives with fixtures: a producer that sends and closes, a consumer that
ranges, a `select` with receive and send parameters, a receive with an ok
result alongside `len`, `cap` and nil comparisons on either side, a send
inside a goroutine literal, and generic parameters, including generic
functions called with explicit type arguments. Near misses with fixtures: a
function used as a value in a same-package test file, a test variant that
does not type-check, and the fix withheld without tests, with a tag-excluded
test file, and with a tag-excluded package file; also already directed
parameters, mixed use, a channel passed on, assigned, returned or captured
in a returned literal, a receive and a close, a named channel type, unused
and blank parameters, a channel compared with another, a function used as a
value, a method, and a function literal.

## Frequency And Classification

The same capped run reports one finding, in a golib test helper that only
closes its `chan struct{}` parameter from a `sync.Once`. It is correct
code that matches the contract: `chan<- struct{}` states the helper's
side. Applications A–D report none.

## Presets

Restriction. The bidirectional parameter is correct code, and declaring a
direction is a style the sources do not all require.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits function declarations. It skips generated
files, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

`declare-channel-direction` inserts `<-` before or after `chan`. It is a
suggestion, not safe: every caller that passes a bidirectional channel keeps
compiling and behaving the same, but code in another package that uses the
function as a `func(chan T)` value stops compiling. It is withheld when the
parameter shares its type with another name, as in `in, out chan string`,
where one edit would change both. It is also withheld when the load has no
test variant, or when a `_test.go` file beside the package, in any build
configuration, was not type-checked with it, because such a file may use the
function as a value and stop compiling. It is withheld as well when the
build excludes any non-test `.go` file of the package, which may use the
function as a value under other tags.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
