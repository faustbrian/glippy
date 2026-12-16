# Project Semantic Contract Specification

This document defines Glippy project semantic contract schema version 1. These
contracts describe application and dependency APIs whose behavior cannot be
derived from Go export data alone. They are data inputs to built-in analysis,
not executable plugins or replacement type declarations.

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHALL NOT",
"SHOULD", "SHOULD NOT", "RECOMMENDED", "NOT RECOMMENDED", "MAY", and
"OPTIONAL" in this document are to be interpreted as described in BCP 14
[RFC2119] [RFC8174] when, and only when, they appear in all capitals, as shown
here.

[RFC2119]: https://www.rfc-editor.org/rfc/rfc2119
[RFC8174]: https://www.rfc-editor.org/rfc/rfc8174

## Configuration And Files

Projects MAY select up to 32 explicit contract files:

```toml
version = 1

[analysis]
contract-files = [
  ".glippy-contracts.toml",
  "internal/analysis/library-contracts.toml",
]
```

Every configured path MUST be a normalized, portable, project-relative path.
Absolute paths, `..`, backslashes, duplicate paths, missing files, non-regular
files, final symlinks, and paths that escape through a symlinked directory MUST
fail configuration loading. Glippy resolves paths against the discovered
project root, or against the explicit configuration directory when no project
root exists.

File order MUST NOT affect semantics. Glippy sorts the configured paths and
parses their exact immutable bytes before command execution. One file is
limited to 1 MiB, the complete snapshot is limited to 4 MiB, and the snapshot
is limited to 4,096 function declarations. Configuration and contract contents
MUST contribute to canonical configuration and persistent-cache identity.

Every contract file MUST declare its own schema version:

```toml
version = 1
```

Unknown fields, duplicate TOML keys, missing versions, unsupported versions,
invalid types, and malformed values MUST fail. Decoder failures carry their
physical TOML location. Function-level semantic failures carry the location of
their `[[functions]]` declaration where that marker can be identified safely.

## Function Identity

Each declaration targets one exact package-qualified function, declared
method or method an interface declares:

```toml
[[functions]]
symbol = "example.com/project/log.Fatal"
noreturn = true

[[functions]]
symbol = "example.com/project/resource.Handle.CloseAndStop"
noreturn = true
```

Function spelling is `package/path.Function`. Method spelling is
`package/path.Type.Method`; pointer and value receivers use the same declared
type name. A method an interface declares uses the same spelling with the
interface's name, such as `example.com/project/store.Store.Get`. Glippy MUST
reject a method spelled through an interface that embeds it, or through a
type defined from the declaring interface, as `type Again Store`, and name
the declaring interface in the error. A package loaded from export data
that defines a type from another package's interface is an exception:
export data does not record which interface declared such a copied
method, so it resolves there and fails strict loading from source, and a
contract on the declaring interface does not cover calls through the
defined type there. Glippy MUST
resolve identities through loaded `go/types` packages and objects. It MUST NOT match import aliases,
suffixes, bare names, promoted method names, or naming conventions such as
`Fatal`, `Must`, or `Close`.

A call through an interface has no static callee, so a declaration on an
interface method covers calls through that interface only for `noreturn`,
`returns` and the nilability fields other than `nil-error` and
`writes-nothing`. Glippy MUST reject `must-use`, `closes`,
`takes-ownership`, `completes-transaction`, `invokes-cancellation`,
`blocking`, `nil-error`, `writes-nothing` and `returns-alias` on an
interface method.

A declaration takes precedence over the embedded library nilability model
entry for the same function or interface method: it replaces each result or
parameter entry it names, keeps the model's entries for the others, and,
with `returns = true`, retracts the model's `noreturn`, as in:

```toml
[[functions]]
symbol = "go.uber.org/zap.Logger.Fatal"
returns = true
```

Leaving `noreturn` and `returns` out asserts nothing about whether the call
returns, so the model's entry stands; `noreturn = false` is the same as
leaving it out and does not retract the model's.

A declaration for a package present in the loaded type graph MUST resolve to an
exact function, declared method or interface method and MUST validate against
every loaded test variant of that package. A missing object or incompatible
signature MUST fail analysis. A declaration for a package absent from a partial package load
remains deferred; this permits one repository contract snapshot to serve file,
package, LSP, and whole-repository selections without forcing unrelated
package loads.

Duplicate declarations for one symbol are prohibited, including identical
declarations in different files. Every declaration MUST assert at least one
effect.

## Schema Version 1 Effects

```toml
version = 1

[[functions]]
symbol = "example.com/project/openResource"
must-use = [0, 1]
blocking = true
nil-error = [
  { value = 0, error = 1, when-error-nil = "non-nil", when-error-non-nil = "nil" },
]

[[functions]]
symbol = "example.com/project/consume"
closes = [0]
takes-ownership = [0]

[[functions]]
symbol = "example.com/project/finishTransaction"
completes-transaction = [0]

[[functions]]
symbol = "example.com/project/invokeCancel"
invokes-cancellation = [0]

[[functions]]
symbol = "example.com/project/view"
returns-alias = [{ result = 0, argument = 0 }]
```

| Field | Contract |
| --- | --- |
| `noreturn` | The call has no normal continuation when `true` |
| `returns` | The call returns normally when `true`, which retracts an embedded library model's `noreturn` for it, as for a logger whose fatal hook returns. It does not change calls glippy treats as never returning by definition, such as `os.Exit`, `log.Fatal`, `runtime.Goexit` and the `testing` failure and skip methods `FailNow`, `Fatal`, `Fatalf`, `SkipNow`, `Skip` and `Skipf`, including through `testing.TB`. A function MUST NOT declare both `noreturn` and `returns` |
| `must-use` | Each listed zero-based result must be consumed; `must-use-result` diagnoses an exact discarded result |
| `closes` | Every normally returning path closes the listed zero-based parameter |
| `takes-ownership` | Every normally returning path transfers ownership of the listed parameter away from the caller |
| `completes-transaction` | Every normally returning path commits or rolls back the listed parameter |
| `invokes-cancellation` | Every normally returning path invokes the listed cancellation parameter |
| `blocking` | The call may block when `true` |
| `nil-error` | Relates one nil-capable result to one exact built-in-error result |
| `returns-alias` | One result aliases the listed parameter rather than creating independent ownership |

All indexes are zero-based signature indexes. A parameter index excludes the
method receiver. Index lists MUST contain at most 64 unique non-negative
values. `nil-error` and `returns-alias` lists MUST contain at most 64 unique
relationships. Glippy sorts all lists and relationships before constructing
their semantic identity.

`must-use` indexes MUST exist in the function result tuple. Parameter-effect
indexes MUST exist in the parameter tuple. A `nil-error.error` result MUST be
assignable to the built-in `error` interface, its `value` result MUST be
nil-capable, and the two result indexes MUST differ. Each conditional state MAY
be omitted for unknown or MUST be exactly `"nil"` or `"non-nil"`; at least one
state is REQUIRED. Alias indexes MUST exist and their result and parameter
types MUST be assignment-compatible.

`noreturn = false`, `returns = false` and `blocking = false` do not assert an effect. Glippy MUST
NOT infer unstated effects from a configured symbol or combine separate
declarations for the same symbol.

### Nilability

A declaration MAY also state how a function behaves around nil. These fields
use the same spelling as glippy's embedded library models, so a contract can
replace a model entry or describe a project's own library:

```toml
version = 1

[[functions]]
symbol = "example.com/project/config.Store.Lookup"
nil-results = [{ result = 0, state = "may-nil" }]
requires-non-nil = [0]
receiver-requires-non-nil = true

[[functions]]
symbol = "example.com/project/codec.Decode"
may-leave-nil = [1]

[[functions]]
symbol = "example.com/project/testutil.MustBeNil"
returns-only-if = [{ param = 1, state = "nil" }]

[[functions]]
symbol = "example.com/project/testutil.Present"
true-only-if = [{ param = 1, state = "non-nil" }]
assumes-only-if = [{ param = 1, state = "non-nil" }]
```

| Field | Contract |
| --- | --- |
| `nil-results` | One nil-capable result is `non-nil`, `may-nil`, `unknown`, `from-params`: nil only when one of the listed nil-capable `params` is nil, or `from-all-params`: nil only when every listed parameter is nil, each element of a variadic one counted |
| `non-nil-beside` | Each entry `{ result = r, error = e, sentinel = "package/path.Name" }` states that nil-capable result `r` is not nil whenever `errors.Is(e, sentinel)` holds for `error` result `e`, so the function MUST NOT return a nil `r` beside the package variable `sentinel` or any error that wraps it, as for a function that returns its current state beside a rejection error. The sentinel MUST be a package variable whose type is assignable to `error`. Where the function resolves, a sentinel missing from a complete loaded copy of its package fails strict loading, and one whose package has no complete loaded copy stays deferred. The result and error indexes MUST differ, a relation MUST NOT repeat, the field MUST contain at most 64 entries, and it MUST NOT name a result that a `nil-error` relation makes nil beside every non-nil value of the same error. Library models cannot declare it yet. `nil-flow` then reads the result as not nil wherever the error is known to be the sentinel, by `errors.Is(err, sentinel)` or `err == sentinel`, or to be nil or the sentinel, as past `if err != nil && !errors.Is(err, sentinel) { return }` |
| `requires-non-nil` | Each listed nil-capable parameter must not be nil |
| `receiver-requires-non-nil` | The method's receiver must not be nil when `true` |
| `may-leave-nil` | The call may leave the value each listed parameter points to nil, even when it returns no error, as `json.Unmarshal` does for the JSON `null`. Each parameter MUST be a pointer to a nil-capable type or an empty interface. Nilability analysis also infers it for a parameter that a function passes straight to a `may-leave-nil` parameter, as a decode wrapper does, so a contract is needed only where the body cannot show it. A declared `may-leave-nil` outranks that inference: it asserts that a failed call never leaves the target nil, so a wrapper that can fail after a successful decode, such as one that validates afterwards, should be left to inference rather than declared. `nil-flow` reads a local or struct field whose address the call takes as possibly nil after it (for a field, until any later call that could change it), whatever it held before, until a nil check or a store. Where the call's final `error` result is known not to be nil, the local keeps what it held before the call, so do not declare it for a decoder that clears its target before it fails |
| `returns-only-if` | The call returns normally only when each listed condition holds |
| `true-only-if` | The call's single `bool` result is true only when each listed condition holds. An entry with `when-non-nil = n` holds unless parameter `n` is known to be nil on the facts at the call: the nil constant, or a value with a dominating nil fact from a comparison or a nil assertion |
| `nil-error-only-if` | The call's final `error` result is nil only when each listed condition holds |
| `assumes-only-if` | The call continues when a listed condition fails, but analysis assumes the condition after it |
| `writes-nothing` | When `true`, the call is taken to write no memory its caller can reach, including through the methods it calls on its arguments, so a map read before a static call of it and repeated after reads the same entry. A library model file MAY set it at the top level for every entry |

`params` MUST be present exactly when the state is `from-params` or
`from-all-params`. The `value`
result of a `nil-error` relation MUST NOT also appear in `nil-results`, and a
result or parameter MUST NOT repeat within one field. `nil-results` and each
condition list MUST contain at most 64 entries. `nil-error-only-if` MUST name a
function whose final result is `error`. `nil` and `non-nil` conditions
MUST name nil-capable parameters, `true` and `false` conditions `bool`
parameters, and `pointee-non-nil` conditions, which say the value the
parameter points to is not nil, pointer or empty interface parameters.
A `pointee-non-nil` condition also states that the callee keeps no
pointer to its target: nilability analysis treats a local whose address
only such calls receive as written only at those calls, as for
`errors.As`, so a contract on a function that stores the pointer would
hide later writes through it. `may-leave-nil` states the same: a
local whose address only such calls, or `pointee-non-nil` calls,
receive is taken as written only at those calls. A parameter MUST NOT
be listed in `may-leave-nil` and also have a `pointee-non-nil`
condition. For a call through an interface that analysis resolves to
one concrete method, the interface method's declaration adds to the
concrete method's: their `may-leave-nil` lists join, and where one
declares `may-leave-nil` and the other `pointee-non-nil` on the same
parameter, `may-leave-nil` wins, as the state that hides no nil.
`pointee-non-nil` MAY appear only in `true-only-if` and `nil-error-only-if`,
and `nil-error-only-if` MUST contain only `pointee-non-nil` and `non-nil`
conditions.
`when-non-nil` MUST name another nil-capable parameter that is not an empty
interface and MAY appear only on
a `nil` or `non-nil` entry of `true-only-if`.
The compared states relate the parameter to the parameter `other = n`
names, which MUST be present exactly on them and MUST name another
parameter: `equal` and `not-equal` say the two are or are not equal as
testify's `ObjectsAreEqual` compares them, so a nil constant on one side
settles an interface on the other; `greater` and `at-least` say the
parameter is greater than, or at least, the other, so a `len(s)` compared
above zero settles `s` as non-nil; and `length` says the parameter's
length is the other, so a positive constant settles it as non-nil. Both
parameters of a compared state MUST be empty interfaces, except that the
other parameter of `length` MAY be an integer. `non-empty` says the
parameter, which MUST be an empty interface, is neither nil nor `false`,
as testify's `NotEmpty` checks by reflection, which sees through a typed
nil. `passes` says the parameter, which MUST be an empty
interface, is a passing gotest.tools comparison: a `bool` passed to it is
true, and an interface value implementing `error` passed to it is nil.
Compared states, `non-empty` and `passes` MUST NOT appear in
`nil-error-only-if`.
A `nil`, `non-nil`, `true` or `false` entry MAY name a symbol with `when`,
together with `other`: it then holds only when the argument for `other` is
the package-level variable read, or the function, that the symbol names,
as goconvey's `So(actual, ShouldBeNil)` checks what its assertion
argument says. Such a `true` or `false` entry MAY name an empty interface
parameter holding a `bool`. A parameter MAY repeat within one field only
in entries with distinct `when` symbols. `receiver-requires-non-nil` MUST name a method, and `true-only-if`
a function returning exactly one `bool`. Nilability analysis also infers
`true-only-if` and false-only-if conditions for a function whose first
result is a `bool` beside other results, such as a `(bool, error)` helper,
but a contract or library model cannot declare them for such a function.
`receiver-requires-non-nil = false` does not assert an effect. Nor does `writes-nothing = false`: writes-nothing holds
when the contract or the model declares it, and a contract cannot retract a
model's.

For one function, nilability analysis takes the first source that states a
result or parameter: the project contract, the embedded library model, the
inferred summary, the convention for error- and ok-returning callees, then
unknown. A contract replaces only the result or parameter entries it names.
A snapshot without nilability fields keeps its earlier canonical identity.
Until a rule that reads nilability is enabled, these fields are validated and
bound into the contract identity but change no finding.

## Fields

A contract file MAY declare the nilability of struct fields, for fields that
nothing in their package stores into, so it cannot be inferred:

```toml
version = 1

[[fields]]
symbol = "example.com/project/config.Config.Parent"
state = "nilable"

[[fields]]
symbol = "example.com/project/config.Config.Logger"
state = "non-nil"
```

`symbol` names the field as `package/path.Type.field`, where `Type` is a named
struct type of that package and `field` one of its fields, exported or not.
`state` is `nilable` or `non-nil`. A symbol MUST NOT be declared twice across
the snapshot, and one snapshot is limited to 4,096 field declarations. A
declaration whose package is loaded but whose type or field is missing fails
strict loading; one whose package is not loaded stays deferred. A declared
field MUST be able to hold nil, and two declarations that name one field, as
through a defined type with the same struct, MUST NOT disagree. A type
defined from or aliased to an instance of a generic type of the same
package, such as `type A G[int]`, owns that instance's fields, so a
declaration of `A.Next` covers `Next` read through `A`, and through
`G[int]` in the declaring package, while a declaration of `G.Next` covers
the field in every instance; declarations on both MUST NOT disagree. A
generic type defined from or aliased to an instance over its own type
parameters, as `type A[T any] G[T]`, gets new fields in each instance,
so a declaration of `A.Next` fails strict loading and names `G` instead. A type
defined from or aliased to a struct of another package shares that
package's fields, so a declaration through it fails strict loading and
names the package whose type to declare instead. Field
declarations contribute to the canonical contract identity only when present.

`nil-flow` reads a declared field where nothing in the function says more,
such as an earlier store in it: a read of a `nilable` field may be nil, and a
read of a `non-nil` field is not nil. A value that may be nil stored into a
`non-nil` field is reported with the `nil-annotation-contract` class, and a
parameter stored there is demanded non-nil of the function's callers. A
composite literal or `new` that leaves a `non-nil` field unset is not
reported.

## Wire Types

A contract file MAY record the encoded shape of struct types:

```toml
version = 1

[[wire-types]]
symbol = "example.com/project/api.Order"
fields = [
  { field = "ID", key = "json", name = "order_id", type = "string" },
  { field = "Note", key = "json", name = "note", options = ["omitempty"], type = "string" },
  { field = "Total", key = "db", name = "total_cents", type = "int64" },
]
```

`symbol` uses the function spelling `package/path.Type`. Each field names an
exported Go field, one key from `json`, `xml`, `yaml`, `toml`, `db`, `bson`
and `msgpack`, the encoded name, the tag options after the name, and the
field's type as `types.TypeString` writes it with package paths. Field names,
keys, encoded names and types are REQUIRED; options MAY be omitted. A field
MUST NOT be declared twice under one key, an option MUST NOT repeat, and a
symbol MUST NOT be declared twice across the snapshot. One snapshot is limited
to 4,096 wire types and one wire type to 1,024 fields. Glippy sorts fields by
field name and key and options by name. Wire types contribute to the canonical
contract identity only when present, so existing function-only snapshots keep
their identity.

A field is the Go field name or, for a field `encoding/json` promotes from an
untagged embedded struct, its dotted path such as `Base.ID`, whose last
element is exported. `glippy wire` generates these declarations for types
marked `//glippy:wire` and for types in the packages that the
`wire-contract-out-of-date` rule's `packages` option matches. Three rules
compare loaded struct types with the declarations whose package they analyze,
matching each recorded entry first by key and encoded name and then by key and
field: `changed-wire-tag` reports removed types and removed or renamed
`json` fields, but not a type declared only in a file the build selection
excludes; `changed-wire-type` reports changed field types, compared after
resolving a top-level alias and writing `interface{}` as `any`, changed
options, compared after dropping unknown `json` and `xml` options,
`omitempty` on a non-pointer struct and `json`'s `string` where it has no
effect, and renamed or removed fields under the other keys; and `wire-contract-out-of-date` reports encoded fields and selected types that
the contract does not record and recorded types that are no longer selected.
`glippy config show` lists each wire type and its field count. Wire types are
not resolved against the type graph for effect analysis and MUST NOT affect
function contracts.

## Analysis Semantics

Contract parsing is part of strict configuration loading. Symbol and signature
resolution is demand-driven: lexical and syntax-only lint MUST NOT start typed
package loading merely because contract files are configured. When an enabled
CFG or SSA rule declares effect-fact requirements, Glippy resolves the same
immutable contract snapshot against the selected type graph.

Configured effects seed the shared native effect set before source-derived
selected local-source module inference. An exact configured parameter or
returned-state record is authoritative for that record; source-derived analysis
MAY fill only unstated records. No-return, must-use, blocking, and alias records
are additive exact facts. External dependency contracts resolve through export
type information and MUST NOT require dependency source loading solely for
contract resolution.

The default-correctness `must-use-result` rule MUST treat call statements,
`go` and `defer` calls, and blank assignment or declaration destinations as
discarding the corresponding configured results. Direct non-blank assignment,
return, and argument use count as consumption. Dynamic calls and function
values MUST remain unmatched because their exact contracted identity is not
statically proven. When selected `must-use-result` and either
`discarded-error` or `deferred-function-not-called` produce diagnostics with
the same source identity and exact call range, the contract-specific diagnostic
MUST own the condition and supersede each matching generic diagnostic before
suppression or baseline policy is applied.

An exact `returns-alias` relationship MUST preserve an outstanding resource,
transaction, or cancellation obligation when the contracted result is
assigned directly back to the same tracked object whose argument it aliases
and the same call does not expose that argument through another nonblank
binding. A secondary alias MUST retain the conservative ownership-transfer
boundary until the analysis owns a bounded dynamic alias model. It MUST NOT,
however, classify the final tracked binding as a replacement: a separately
guaranteed close or transaction-completion effect remains observable through
that binding. A guaranteed close, transaction-completion, or
cancellation-invocation effect still discharges the obligation. Assigning the
result only to a different object MUST remain conservative. Returned identity
alone MUST NOT prove that a resource's open or closed state is unchanged.

When one configured parameter declares both a specific terminal effect and
generic ownership transfer, the specific close, transaction completion, or
cancellation effect MUST take precedence. Configured effects describe
simultaneous guarantees; inferred effect-kind unions MAY instead describe
different terminal paths and MUST NOT be interpreted as guaranteeing each
listed kind independently.

The base `[analysis]` build selection and the LSP use the same contract
snapshot. Every `[[analysis.targets]]` package run uses that snapshot while
validating the signature selected by its target. Identical target findings
retain the ordinary deterministic target-union behavior. Fix modes retain the
existing target-matrix prohibition.

Contract changes MUST invalidate affected persistent native results. The
`native-effects-v18` component binds no-return, testing-skip, testing-failure,
parameter, receiver, returned-state, unconditional result-state, must-use,
blocking, and alias facts through stable
package-qualified function identities, including the distinction between
possible terminal effect kinds
and effects independently guaranteed on every returning path. Contract source
paths and process-local `types.Object` pointers MUST NOT become semantic
identities.

The version-14 component additionally binds selected local-source testing-skip
wrapper identities so disabled-test provenance survives independent package
loads. It also binds inferred receiver effects, exact source-proven no-op Close
method identities, cleanup-managed result indexes,
and unconditional nilness for nil-capable results across every explicit normal
return whose named binding is neither
captured nor address-taken, including exact bounded static delegation through
selected local-source packages. A syntactic return followed by a deferred call
proven not to return, or belonging to a function already proven not to return,
contributes no result fact. Exact nil/error return relationships may cross the
same bounded static tuple-delegation boundary. Cleanup-managed results may also
cross exact static single-result and same-arity tuple delegation through that
bounded traversal. Project contracts do not declare those relationships; they
are proven only from selected local-source modules and exact source or
control-flow behavior.

The version-15 component additionally binds selected local-source
testing-failure wrappers whose every terminal path reaches an exact
`testing.FailNow`, `Fatal`, or `Fatalf` call. Mixed panic, exit, skip, dynamic,
or unresolved terminal paths remain unclassified.

The version-16 component additionally binds selected local-source exact
`Write([]byte) (int, error)` methods whose error result is nil on every normal
return through bounded static delegation rooted in `bytes.Buffer.Write` or
`strings.Builder.Write`. Package variants must agree. Interface dispatch,
recursive or unavailable definitions, and fallible or unknown delegates remain
unclassified.

The version-17 component additionally binds selected local-source functions
whose exact `io.Writer` parameter is borrowed synchronously through direct
`Write`, the non-retaining `fmt.Fprint` family, `io.WriteString`, or another
proven borrower. Returning, storing, closing over, asynchronously using,
type-asserting, aliasing, or passing the writer to an unknown consumer rejects
the fact. Package variants must agree, and consumers MUST NOT apply the fact to
deferred or asynchronous call sites.

A source-derived no-op Close fact MUST identify an exact selected-module
`Close() error` method whose complete body consists of one return statement for
a field reached directly from its receiver. Returning nil or another
expression, mutation, calls, additional statements, unavailable source, and
disagreement between package variants MUST leave that fact absent.

The version-36 component exports no inferred fact of a function defined
in a build-constrained, GOOS/GOARCH-suffixed or cgo file except its
no-op Close, writer-borrow and cleanup-managed facts, which only hide
reports. An unloaded platform, tag or `!cgo` sibling MAY implement the
function with a different contract, so the loaded variant MUST NOT stand
for every target. The no-return, testing-skip, testing-failure,
parameter, receiver and nilability facts of an unexported one MAY apply
in its own package only when every static reference to it there is in a
file with the same constraint. Declared contracts still apply.

## Safety And Extension Boundary

Contract files are untrusted data. Glippy MUST NOT execute commands, load Go
plugins, evaluate Go expressions, contact a network, or mutate source while
parsing or resolving them. Ordinary package loading retains its documented
offline, module-mode, cancellation, resource, and target policies.

Incorrect contracts can hide a defect or create a false diagnostic. Projects
SHOULD review contract changes as analysis-policy changes and SHOULD pair
non-obvious declarations with API documentation or behavioral tests. Glippy
validates schema and signature compatibility but cannot prove a user assertion
about runtime behavior.

Runtime Go plugin APIs and arbitrary executable configuration remain outside
this contract. A future statically compiled analyzer extension MAY consume the
same immutable facts only after a separate compatibility decision.
