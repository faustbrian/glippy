# Hidden Sum Type Rule Admission, 2026-12-09

## Candidate

In Rust, a payment that is pending, completed with a transaction ID or
failed with an error is an enum, so a completed payment with an error
cannot exist. In Go it is often a struct with a status field and optional
fields:

```go
type Payment struct {
	Status        string
	TransactionID *string
	Error         *string
}
```

Nothing stops a value with both a transaction ID and an error. This record
admits `hidden-sum-type`, which reports such structs from the module's own
writes and reads.

## Existing Coverage

`missing-sum-type-case` checks type switches over sealed interfaces and
`missing-enum-switch-case` checks switches over enums. Nothing looked at a
struct whose status field selects which of its other fields hold data.

## Contract

A discriminator is a struct field whose type is a named string or integer
type with at least two constants of that type in its package, or a plain
string field named `kind`, `type`, `typ`, `status`, `state`, `op`,
`operation`, `phase`, `mode`, `outcome` or `variant`, alone or as the last
word of its name. Fields named for identifiers, names or messages, such as `Name`,
`ID` or `MessageKey`, are not discriminators even when the code writes a
different constant for each value.

The rule reads every non-test file of the struct's module. A context is a
place where the discriminator gets a constant value:

- A composite literal that sets it. The fields the literal sets to a value
  other than their zero value are set for that value; every other field is
  absent, because nothing else completes the literal.
- A local variable built from such a literal, from a literal without the
  discriminator, or from a zero `var` declaration, and assigned the
  discriminator later. Writes to its fields count when one execution can
  pass through both them and the discriminator write: they are not in
  different branches of one `if`, `switch` or `select`, the earlier one is
  not in a branch that ends in `return`, `break`, `continue`, `goto` or
  `panic`, and a write after the discriminator write counts only until the
  discriminator is written again. Writes into a field, such as
  `value.Meta.Hops[0] = 1`, `&value.Field`, `value.Count++`, a write to a
  field promoted from an embedded struct, which sets the embedded field,
  and a call of a pointer-receiver method on a field, set it. A field the
  variable never gets is absent unless the variable may change out of
  sight: its address is taken, a method with a pointer receiver is called
  on it, it is reassigned, it is a pointer used other than through its
  fields, or it is written inside a loop it outlives, where a later
  iteration may add the other state's field.
- Any other variable, such as a receiver or parameter, that is assigned the
  discriminator. Fields written there are set; a field is absent only where
  the code assigns it its zero value, as in `t.Reference = ""`.
- A `switch` on the discriminator or an `if` whose condition, or one of its
  `&&` operands, is `value.Discriminator == Constant`. Fields read or written in
  the case or body are set for that value; this evidence only ties fields
  to values and never makes them absent.

A field is excluded from a value when some context leaves it absent and no
context sets or reads it for that value. The rule reports the struct when
two fields are each set for a value the other is excluded from, and no
value sets both. The message names the discriminator and, for each field
taking part, the values it is set for and excluded from, up to three of
each. It suggests a sealed interface with one type per value, which
`missing-sum-type-case` then checks, or separate types.

Positives with fixtures: literals in another package that build a payment
for each status, methods that set the status and clear the other state's
field, a builder that returns early from one branch, an `if` and `else`, a
`switch` with a case that returns, a `select` with a case that returns, a
literal bound to a variable completed later, a zero variable assigned the
discriminator, a named integer enum, plain `state` strings, bool and int
fields compared with their zero values, and a nested write into a struct
field, and a variable declared inside a loop. Near misses with fixtures,
each on its own struct so that it reports when its guard is removed: a
status machine whose constructor builds only the pending value and whose
methods add fields; a field set for both values; one optional field;
variables whose address is taken, which are passed as pointers, whose
pointer-receiver method is called or which are reassigned; a variable
written in a loop it outlives; a field set through a promoted field or a
pointer-receiver method on the field; guarded reads that tie a field to
the other value; a discriminator written twice in sequence; a `Name`
field, a plain `int` field and a named type with one constant used as
discriminators; fields both set for a shared value; a struct declared in a
function; evidence only in test files; `file=` queries; and a module with
a package whose field writes do not type-check, which reports nothing.

## Frequency And Classification

A read-only run over Glippy itself, 92 golib modules and the ten
application modules of the external application codebase reports 93
findings, 65 in Glippy and golib and 28 in the applications. Every module
loaded completely. Each finding was read:

- 55 in Glippy and golib and 26 in the applications are tagged unions
  kept in one struct: JSON, rule-engine and attribute values whose kind
  selects the field holding the value, syntax tree and instruction nodes,
  results and outcomes whose status decides between a value, a digest and
  an error, job envelopes whose type selects the payload, and wire structs
  whose type selects the vendor's fields. Most keep the fields unexported
  behind constructors, which already keep each value valid. All are
  correct by the contract.
- 9 in golib are observation and event records whose kind decides which
  measurements they carry, a flat shape kept on purpose for metrics.
- 1 in Glippy is a chance correlation in a large table of struct literals:
  the only rule that sets a maximum Go version happens to use one
  requirement.
- 2 in the applications are workflow snapshots whose state decides
  whether an action is pending, a sum type spread over the steps of a
  multi-step workflow.

None is a defect: no code builds a value with both of a pair's fields.
The first run reported 136 findings. Reading them found two precision
gaps, now fixed with fixtures: plain string fields holding names,
identifiers, messages or package paths, such as test-vector names and
rule IDs, acted as discriminators, and fields that a shared value sets
together, such as an event's duration and size, counted as exclusive.
Counting writes in loops, through promoted fields and through
pointer-receiver methods on fields then removed three more.

Linting Glippy with only this rule took 10 seconds and each application
at most 3.3 seconds, dominated by package loading.

## Presets

A flat struct with a status is often deliberate: a wire format, a database
row or an observation record keeps one shape, and the rule cannot tell. It
goes to the opt-in restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information and the syntax of every package of the
struct's module in the load, so its scope is the run. Only the packages in
the load count, so the whole module should be linted: a partial load can
miss the writes and reads that keep a struct from being reported, or that
report it. It reports nothing
for loads without test variants and for modules with a type error in any
package. It skips generated files and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Splitting a type is a design decision.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
