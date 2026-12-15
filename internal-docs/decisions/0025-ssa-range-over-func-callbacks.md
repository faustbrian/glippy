# ADR 0025: SSA Callbacks For Range-Over-Func Loop Bodies

- Status: accepted
- Date: 2026-12-06

## Context And Evidence

ADR 0005 maps each source function declaration and literal to its SSA
function and excludes synthetic wrappers and range-over-function helpers
as separate callbacks. Since Go 1.23, go/ssa builds the body of a
range-over-func loop as a synthetic yield function whose `Syntax` is the
loop's `*ast.RangeStmt`. The loop body's code is in that function and in
no other, so under ADR 0005 every SSA rule skipped it.

Staticcheck adds these yield functions to its source functions and reports
inside them, for example a Reset-and-drain (SA1025) or a goroutine calling
`t.Fatal` (SA2002) inside a `for range seq` loop. `timer-reset-result`,
`goroutine-test-termination` and `loop-condition-unchanged` were ported
from Staticcheck and missed those findings. DEVELOP-6552 requires SSA
rules to run on these yield functions, with findings mapped inside the
loop.

## Decision

The SSA runner runs each eligible rule once on the yield function of every
range-over-func loop, in canonical source order with the declarations and
literals, and gives the rule the loop's range statement as its source.
Loops over integers, slices, arrays, strings, maps and channels have no
yield function and are not separate callbacks. Other synthetic functions,
such as wrappers, bound-method thunks and instantiation helpers, remain
excluded.

A rule that walks syntax analyses only the syntax whose code SSA builds
into its function. The yield function owns the loop's key, value and body.
The enclosing function owns the range expression and skips the key, value
and body, as it already skips nested function literals. No source is
analysed by two callbacks, so no finding is reported twice.

A yield function's parameters are synthetic, so rules about source
parameters skip it. A return statement in the loop body returns from the
enclosing function, so rules about returned values check it against the
enclosing function's results. Variables the yield function captures are
treated as captured variables of a function literal are: they are not
followed.

## Alternatives

- Keep excluding yield functions: rejected because the loop body's code
  exists only there, so every SSA rule misses it while Staticcheck reports
  it.
- Analyse the loop body as part of the enclosing function's callback:
  rejected because the enclosing function's SSA does not contain the
  body's instructions, so each rule would have to search the yield
  function itself and the callback would no longer map to one SSA
  function.

## Consequences

SSA rules report inside range-over-func loops as they do in ordinary
loops. A rule that reads syntax must use the shared ownership walk, or it
can analyse a loop body under both functions. Captured variables remain a
shared limitation of function literals and loop bodies.

A loop body that reads a captured variable no longer sees facts the
enclosing function proves about it. `narrowing-integer-conversion`
therefore reports a conversion inside a range-over-func loop whose range
check sits before the loop, as it already did inside a function literal,
while the same code in a loop over a slice is not reported. This is a
false positive that the rule documents as a limitation.
