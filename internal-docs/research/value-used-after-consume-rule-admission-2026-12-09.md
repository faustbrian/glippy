# Value Used After Consume Rule Admission, 2026-12-09

## Candidate

Rust rejects a value used after it moved and a resource used after it was
dropped. Go accepts both. Glippy covered known resource types only:
`resource-used-after-close`, `channel-used-after-close`,
`http-response-body-used-after-close` and
`sql-transaction-used-after-completion`. A domain type whose `Close`,
`Commit`, `Submit` or `Release` method ends its life had no check.
DEVELOP-6972 asks for one mechanism that covers every `io.Closer` and lets
other methods be declared or inferred as consuming. This record admits
`value-used-after-consume` to the restriction preset.

## Existing Coverage

- `resource-used-after-close` (nursery) tracks locally acquired
  `Close() error` results and reports a curated set of I/O operations,
  such as `Read`, `Write` and `Stat`, after an all-path close. Any other
  method call stops tracking.
- `channel-used-after-close`, `http-response-body-used-after-close` and
  `sql-transaction-used-after-completion` keep their own state machines
  for exact standard-library identities.

No rule reported a later use of an arbitrary type after the call that
ended its life.

## Contract

The rule tracks local variables declared in the function body, with `:=`
or `var`, and parameters, when the type's method set has a consuming
method:

- a `Close() error` method, unless the effect facts prove it a no-op;
- a method named in the `consuming-methods` option as
  `import/path.Type.Method`;
- a same-package pointer-receiver method that assigns `true`, in a
  top-level statement of its body, to a bool field of its receiver named `closed`, `completed`, `committed`,
  `disposed`, `finished`, `released`, `shutdown`, `stopped` or `submitted`,
  with an optional `is` prefix. An assignment inside a branch, such as an
  iterator's `Next` marking its last call, does not count, and neither
  does one after an earlier statement that can return, such as a
  validation error that leaves the value usable. An earlier guard that
  returns when the same field is already set is allowed.

A call of a consuming method on the value, a method whose receiver the
effect facts prove closed, or a helper whose parameter the effect facts or
a `closes` contract prove closed consumes it. Every later reference on a
path where all reaching states are consumed is reported at the reference,
with the consuming call as the related location when there is one: a
method call, a field read, an argument, a return, a store or a capture.

Not uses: a comparison with nil, a repeated consuming call, including a
helper or method with a proven close effect, assignment to the variable,
`(*sync.Pool).Put`, a `Reset` call, which stops tracking because compress
writers and similar types document it for reuse, `Name() string` and `Err() error` methods, which stay
valid after `Close` on files and iterators, and a multipart writer's
`Boundary` and `FormDataContentType`. Deferred consuming calls do not
consume at the defer statement. A branch join of consumed and live
states, an alias, a goroutine, an unknown helper or a reassignment stops
tracking. Test files are skipped unless `include-tests` is set, because
tests check closed-state errors on purpose.

The rule runs the `resource-used-after-close` propagation. That rule's
builder takes an optional consume policy, which supplies the consuming
calls and the uses; without one it keeps its original candidates,
operations and transfers.

Positives with fixtures: a method call, a field read, an argument and a
return after `Close`, a parameter closed by a helper with a close effect,
a receiver whose method closes it, an inferred `Submit` that sets
`submitted`, a configured consuming method, a use after both branches
close, a helper with a `closes` contract, an `io.ReadCloser` parameter, a
capture in a function literal, and an `isClosed` field. Near misses with
fixtures: use before close, a deferred close,
close on one branch, a nil check and a repeated close, reacquisition, a
per-iteration value, a close in a goroutine, a `false` assignment, a
method that is not configured, `Name`, `Err` and `FormDataContentType`
after close, a `consumed` start-once guard, an iterator whose `Next` sets
`finished` in a branch, a `Commit` that can fail before setting
`committed`, repeated helper and receiver closes, parenthesized
uses, `Reset` before a write, a pool `Put`, a function literal, and a
test file without `include-tests`.

## Frequency And Classification

A read-only run over 93 golib modules and ten application modules of the
external application codebase produced five findings, all in non-test
conformance harnesses of two golib modules that check closed-state
behavior on purpose (`Next`, `Liveness` and `PublishRecord` after
`Close`). An earlier form reported 243 findings: 229 in test files, now
skipped by default; `Name`, `FormDataContentType` and iterator `Err`
calls after close, now accepted; and one start-once guard that set a
`consumed` field, which is no longer a closed-state name.

The same run compared the findings of the four existing rules between
`main` and this change on every module: nine `resource-used-after-close`
findings and no others, identical in rule, path, range and message.

## Presets

The rule reports code that is often deliberate: closed-state checks,
idempotent `Close` followed by a tolerant method, and types whose
consuming method leaves accessors valid. It cannot tell those from
defects, so it goes to the restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs the shared control-flow graph and the effect facts. It
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

None. Whether the use or the consuming call should move is a program
decision.

## Compatibility

The rule is new and opt-in. It changes no profile, so this is a minor
change.

## Replacing Literals, 2026-12-13

An immediately invoked literal that assigns the consumed variable
before it reads it, as in this call, reads only the new value:

```go
run(func() *W { w = New(); return w }())
```

The rule reported it as a use. It now walks the literal's own
control-flow graph and treats it as a replacement when every path that
returns assigns the variable in a plain assignment before any other
reference to it. A path that ends in a call that does not return needs
no assignment. A literal that takes the variable as an argument reads it
before the body runs, so it is a use. A literal is also rejected when
its body, outside nested literals, assigns the variable in a select
case, because go/cfg places every case's communication in the block
before the select as if each one ran, or defers any call, because a
deferred recover lets a panic return without the assignment. A literal
in the right operand of `&&` or `||` may not run, so it replaces
nothing.

Inside the body only a plain assignment counts. A nested literal never
replaces the variable, even one invoked in place, so a replacing
literal nested inside an invoked literal that does not itself replace
the variable is still reported, as it was before. This is a known false
positive, kept because each attempt to judge nested literals mishandled
another shape: the arguments of a deferred call run at the defer
statement, while a literal on the right of `&&` or `||` may not run.

The literal counts as a replacement only when its statement references
the variable nowhere else, except as a plain assignment target such as
`w = func() *W { w = New(); return w }()`. Go orders calls, receives and
logical operations, but not operands, receivers, fields or conversion
operands against a call, and a literal passed to an earlier call may run
inside it. An earlier version judged each such reference by its
position, and review found that receives, logical operations, literals
passed to earlier calls and select cases each read the consumed value
where it skipped them. So any other reference, including an argument of
the literal's call, as in `run(w, fresh())`, `run(fresh(), w.Len())` or
`run(<-w.Done, fresh())`, keeps the literal a use. This reports some
statements whose other reference reads the new value, such as
`run(fresh(), w.Len())` in gc, but outside the indirect reads below it
misses no read the base rule reported. A call in the literal before its
assignment that reads the consumed value through a closure, pointer or
method value made earlier is not seen, as the rule already misses
indirect reads elsewhere.

The same holds in a deferred or go call's arguments, which run at the
statement, and for a deferred or go literal itself. A goroutine reads
its own write unless another goroutine races with it, which is a data
race rather than a use after consume. A literal that reads the variable
first, assigns it on only some paths, assigns it through a nested
literal, or reads it on the right of its own assignment is still a use.

`typestate` shares this consumed-use walk through its consume policy,
so a replacing literal is not reported after a transition either, and a
literal that reads the consumed value first still is.

`resource-used-after-close` never looks inside a literal: it reports
only curated operations found by a call walk that stops at nested
literals, and a literal that refers to the resource makes its state
unknown. The false positive cannot arise there, so it needs no change.
