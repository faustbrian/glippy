# Pedantic Control Rule Admission, 2026-08-15

## Decision

Admit three warning-level rules to the opt-in `pedantic` preset:

| Rule | Tier | Contract |
| --- | --- | --- |
| `empty-branch` | syntax | Report a direct empty `if` or `else` block unless the block contains a comment; since 2026-12-07 also empty loop bodies, switch bodies, and plain blocks |
| `manual-min-max` | types | Report a one-statement integer bound update over two exact variables |
| `redundant-type-declaration` | types | Report a one-variable declaration whose initializer infers the identical type; since 2026-12-07 also a zero-value initializer |

None enters the default correctness preset. All three exclude generated files
and packages with type errors do not run the two typed rules.

## Clippy And Go Toolchain Boundary

Current Clippy source was reviewed at
[`e52501913b75235e3d41422566a2d05d6f00b699`](https://github.com/rust-lang/rust-clippy/tree/e52501913b75235e3d41422566a2d05d6f00b699).
Its `needless_ifs` lint establishes the empty-branch analogue while preserving
condition side effects, and `redundant_type_annotations` establishes the
explicit-type policy with conservative inference bounds. Go's `min` and `max`
built-ins make a direct Go-specific replacement available for integer bound
updates; this rule is not presented as a port of Clippy's differently scoped
`min_max` lint.

The Go compiler and the Go 1.26.6 default vet catalog accept all three shapes.
They are readability and maintainability findings rather than proof of a
runtime defect, which is why the complete batch remains pedantic and opt-in.

## Precision And Fixes

`empty-branch` treats explicit empty statements as empty and treats any comment
inside the block as deliberate documentation. It does not report loops,
switches, selects, or an `else if` wrapper as an empty direct alternative. No
fix is offered because removing the branch can discard condition evaluation or
change the surrounding alternative.

`manual-min-max` requires `<` or `>`, two distinct plain identifiers with the
same integer type, and one direct assignment between those exact objects. It
excludes floats because NaN behavior differs, and excludes initializers,
alternatives, fields, indexed values, compound assignments, and additional
statements. No fix is offered because comment placement and the preferred
assignment spelling remain review choices.

`redundant-type-declaration` requires one `var`, one initializer, and an
identical inferred type. Constant declarations, tuples, untyped nil, and
default-constant type changes remain excluded. Its `remove-redundant-type` fix
is safe only when the removed source gap contains no comment; the product
coordinator still reformats, reparses, reanalyzes, and typed-validates the
complete result.

## Evidence And Cost

Focused fixtures cover direct and alternative branches, comments, explicit
empty statements, integer directions and named types, float and structural
exclusions, typed and untyped constants, named conversions, nil, comment-owned
fix refusal, exact ranges, metadata, source versions, generated files, type
errors, suppressions, and safe-fix idempotency. The explicit-empty-statement
regression failed before the block classifier was expanded and passes after the
change.

One-iteration proportional probes on Go 1.26.6, Darwin arm64, Apple M4 Max
measured:

| Rule | Time | Bytes | Allocations |
| --- | ---: | ---: | ---: |
| `empty-branch` syntax | 0.100 ms | 24,056 | 80 |
| `manual-min-max` package | 65.644 ms | 249,328 | 1,705 |
| `redundant-type-declaration` package | 36.721 ms | 217,512 | 1,317 |

Exact-rule non-mutating dogfood found five genuine `manual-min-max` candidates
in Glippy at `358d080` plus this batch and one in
`go-libraries/pkg/prompts` at `e38bab8`. The other two rules produced no
findings. The six findings were inspected as ordinary integer bound updates;
neither repository was modified.

## Empty Loop, Switch, And Plain Blocks, 2026-12-07

DEVELOP-6747 extends `empty-branch` to cover revive's `empty-block` rule,
which the golangci-lint overlays of the external application codebase
enable. revive v1.17.0 reports every empty block except function bodies,
function literal bodies, select bodies, a `for` loop whose only clause is
a call condition, and a range loop without variables. The rule now also
reports, with its own message key:

- `empty-loop-body`: the body of a `for` loop with an init or post
  statement, and of a range loop with a key or value;
- `empty-switch-body`: a switch or type switch without cases;
- `empty-block`: a plain `{ }` block standing as a statement, labeled or
  not, in a block, case clause, or select clause.

Deliberate differences from revive:

- A comment inside the block still exempts it, as for `if` blocks.
- Empty function literals are not reported. The ticket listed them, but
  revive skips them too: an empty `func() {}` is a deliberate no-op
  callback.
- A `for` loop with neither an init nor a post statement, such as
  `for {}` or `for x < y {}`, is left to `empty-spin-loop`, which reports
  the spinning ones in the suspicious preset, so the two rules never
  report the same loop. revive reports these unless the condition is a
  call.
- Case clause bodies are not reported, as in revive, whose walker sees no
  block there: an empty case selects a value to ignore.

The new nodes are `for`, `range`, `switch`, type switch, block, case
clause, and select clause statements, still at the syntax tier. The
fixture in `empty_branch_blocks_test.go` covers each shape, a labeled
block, blocks inside a case, a select clause, and a function literal,
and near misses for function bodies, function literals, the spin-loop
shapes, a variable-free range, commented blocks, a switch with only a
comment, cases with empty bodies, and `select {}`. The pedantic catalog
fixtures gave their `for _, _ = range values {}` loops a comment, since
those loops exist to exercise `needless-blank-identifier`.

A read-only run of all seven new and changed rules together, one module at a
time, over the Go modules of the external application codebase, apart from two
applications under rework, and all 256 golib modules reports
three new empty blocks, all loop bodies, and none in the external application
codebase. One is in production: `go-search` takes the only key of a
one-entry map with `for index = range payload {}`. Two are test loops that
raise a shared maximum with compare-and-swap, with all the work in the loop
header. Each is an empty body under the contract and a deliberate idiom, the
kind of placeholder a comment documents; none is a defect. Seven golib modules, six in go-identity and go-passkey, reported load errors from in-progress work and were not fully analyzed.
The rule stays in `pedantic`.

## Revisit Triggers

Empty switch bodies are covered since 2026-12-07; revisit select bodies
only with a separate control-flow contract. Revisit type-parameter min/max only when the built-in constraint and
inference behavior can be expressed without false positives. Broaden redundant
type inference only when `go/types` can prove the omitted declaration's exact
type rather than reflecting its existing contextual type.

## Zero-Value Initializers, 2026-12-07

DEVELOP-6747 extends `redundant-type-declaration` to cover the second
half of revive's `var-declaration` rule. revive v1.17.0 reports a
one-name `var` with an explicit type whose initializer is a zero literal
or `nil`, as in `var count int = 0`, with "should drop = 0 from
declaration of var count; it is the zero value". The rule now reports
that case with the message key `zero-value-initializer` and revive's
message, at the initializer, instead of the redundant type. The safe fix
`remove-zero-value-initializer` deletes ` = 0` and is withheld when a
comment sits in the removed text.

The initializer must be a basic literal whose constant value is zero,
the predeclared `false`, or the predeclared `nil`, in parentheses or not.
Deliberate differences from revive:

- revive matches literal text, so it misses `false`, which is not a basic
  literal in Go's syntax tree; the rule reports it. It also reports any
  zero-valued literal spelling, such as `0x0`.
- A literal or `false` assigned to an interface variable, as in
  `var value any = 0`, stores a value and is not a zero value, so it is
  not reported; revive agrees for `any` and interface literals but not
  for named interface types.
- A literal assigned to a type parameter is not reported.
- `var count = 0`, which the ticket named, is not reported: without a
  type the initializer cannot be dropped, and revive does not report it
  either.

Blank identifiers and specs with several names stay excluded, as in
revive. The fixture in `redundant_type_zero_value_test.go` covers every
literal kind, named and imported types, slices, error and `any` with
`nil`, parentheses, locals, and a commented initializer, and near misses
for an untyped declaration, non-zero values, a named zero constant, a
conversion, `-0`, `true`, literals stored in `any`, the blank
identifier, two names, and a type parameter. The earlier fixture's
`var absent []int = nil`, a near miss for the redundant type, is now a
zero-value report and moved to the new fixture.

A read-only run of all seven new and changed rules together, one module at a
time, over the Go modules of the external application codebase, apart from two
applications under rework, and all 256 golib modules found no
zero-value initializers, so the extension is preventive. The rule stays in
`pedantic`. Seven golib modules, six in go-identity and go-passkey, reported load errors
from in-progress work and were not fully analyzed.
