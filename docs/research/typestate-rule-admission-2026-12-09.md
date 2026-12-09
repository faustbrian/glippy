# Typestate Rule Admission, 2026-12-09

## Candidate

Rust's typestate pattern makes a call that is wrong for an object's state
fail to compile, and each transition consumes the old value. Go can
express the first half: a generic struct with a phantom state parameter,
such as `Order[S any]`, and transitions written as functions or methods,
such as `func Pay(o Order[Pending], p Payment) (Order[Paid], error)`.
`Ship(pending)` is then a compile error. Go has no moves, so four
mistakes still compile: reusing a transition's input, discarding its
result, building a state directly and sharing a state by pointer.
DEVELOP-6973 asks glippy to report them. This record admits `typestate`
to the restriction preset with the first two checks; the construction and
pointer checks are admitted by the change stacked on this one.

## The Pattern

```go
type Pending struct{}
type Paid struct{}
type Shipped struct{}

// Order carries its state in S, which no field uses.
type Order[S any] struct{ id string }

func New(id string) Order[Pending]
func Pay(o Order[Pending], p Payment) (Order[Paid], error)
func Ship(o Order[Paid]) Order[Shipped]
```

Methods cannot be specialized by type argument, so a transition is a
function, or a method on `Order[S]` that returns a fixed state such as
`Cancel() Order[Cancelled]`. Separate per-state types, such as
`PendingOrder` and `PaidOrder`, mark their transitions with a
`//glippy:transition` line in the doc comment.

## Existing Coverage

- `value-used-after-consume` reports uses after a consuming call, but no
  method or contract marks a transition's input as consumed.
- `must-use-result` reports discarded results that a project contract
  marks, and no contract describes inferred transitions.
- `domain/constructor-only` reports construction of configured types
  outside their package, not inside it, and needs every state listed.

## Contract

A function or method is a transition when a value input, the receiver
first, looking through a pointer receiver, and then the parameters, has a
generic named type `T[A]` and a
result has `T[B]` with a different type argument in a phantom parameter,
one that no field type of `T`'s struct names. A function or method whose
doc comment has a `//glippy:transition` line is a transition between
per-state types: its input is a value receiver of a named type, else the
first parameter that is a value of a named non-interface type, else a
pointer receiver, and its non-error results of named types are the new
states. A type is a state type when it instantiates a generic
type that has a transition among its methods or its package's functions,
or when a directive transition takes or returns it.

The rule reports:

- **Reuse.** A local variable or parameter of a state type passed to a
  transition, or used as its receiver, is consumed, through the
  `value-used-after-consume` propagation. Any later reference on a path
  where every reaching state is consumed is reported, including a second
  transition. When the transition's last result is an error assigned to a
  variable, the branch of `if err != nil` (or the else branch of
  `if err == nil`) restores the old state, because a failed transition
  keeps it. The transition must be the last assignment to that variable
  before the condition, by `:=`, `=` or `var`, and must run before it on
  every path: the if statement's init or an earlier statement of the same
  list. Switch statements do not restore.
- **Discarded result.** A call statement, `go`, `defer` or blank
  assignment that discards a transition's new state, through
  `must-use-result`'s collector with a transition predicate.

Positives with fixtures: reuse after a successful transition, a repeated
transition, reuse after a method transition, a discarded function and
method result, reuse of a per-state directive input, `defer` and `go`
discards, a pointer-receiver directive transition, a directive transition
whose first parameter is a context, reuse after a later transition
reassigned the error variable, reuse when a branch reassigned the error
before the check, and reuse in another package. Near misses with fixtures: straight-line
transitions, returning the old state on the error branch with
`err != nil` and with `err == nil`, a transition in one branch and the
old state on the other, a generic container whose parameter a field uses,
a pointer-receiver method on a state value, an error bound with `var`,
and a generic struct whose parameter only an interface field's method
uses.

## Frequency And Classification

A read-only run over 93 golib modules and ten application modules of the
private application monorepo found no typestate APIs and no findings. In
the same run the findings of `resource-used-after-close`,
`channel-used-after-close`, `http-response-body-used-after-close`,
`sql-transaction-used-after-completion`, `must-use-result` and
`value-used-after-consume` matched those of the base branch on every
module.

## Presets

The rule asks code to adopt the pattern's discipline, which correct code
outside the pattern need not follow. It goes to the restriction preset, for teams that adopt typestate
APIs.

## Tier, Generated Files, Versions, And Suppressions

The rule needs the shared control-flow graph and the effect facts. It
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

None. Whether to use the transition's result or restructure the branch is
a program decision.

## Compatibility

The rule is new and opt-in. It changes no profile, so this is a minor
change.
