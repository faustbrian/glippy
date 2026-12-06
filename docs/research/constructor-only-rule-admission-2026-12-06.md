# Constructor-Only Rule Admission, 2026-12-06

## Defect

Every Go type has a zero value, and any package can build a value of an
exported type with a composite literal or a conversion. `money.Amount{}`,
`ShipmentID("")` and `var a money.Amount` all compile, so an invariant a
constructor enforces, such as a valid currency, a non-empty identifier or a
positive amount, can be skipped anywhere the type is visible. Comparing Go
with Rust for the forex proof of concept (DEVELOP-6298) found this the
largest correctness gap for domain code: money, carrier contracts and
identifiers. The gap grows with the domain, because each new invariant type
is one more type that can be bypassed (DEVELOP-6365).

## Existing Coverage

`domain/typed-identifier` asks for named identifier types instead of bare
strings; it says nothing about how values of those types are built.
`exhaustruct` and similar linters ask for every field in a literal, which is
the opposite of what a constructor-only type wants. No rule on main reports
construction outside a type's package.

## Contract

`domain/constructor-only` is a native policy rule, inactive until
`[lint.policy]` governs at least one type:

- `constructor-only-types` lists types as `import/path.Name`, the spelling
  `forbidden-types` uses. A type must be exported, listed once, and outside
  every governed package.
- `constructor-only-packages` lists exact packages or `/...` trees; every
  exported non-interface named type a matching package declares is
  governed.
- `constructor-only-allowed-packages` lists exact packages or `/...` trees
  that may build governed values directly, such as generated code and wire
  mappers. It needs at least one governed type or package.

Package entries are validated as `typed-identifier` validates its own: an
import path or a trailing `/...` tree, no `*` or `{package}`, and no two
entries in one list that overlap. Allowed packages are consumers rather than
subsets of the governed packages, so unlike `typed-identifier` they need not
lie inside them.

Outside the type's declaring package, outside test files and outside allowed
packages, the rule reports:

- a composite literal of a governed type, including `&T{}`, a literal whose
  type is elided inside another literal (`[]money.Amount{{}}`), and an
  instantiation of a generic type (`money.Box[int]{}`);
- a conversion `T(x)` to a governed type from any other type, including a
  constant and another governed type;
- a `var` declaration of a governed type without an initializer, at package
  level or in a function, other than the blank identifier;
- `new(T)` of a governed type (Go 1.26 `new(expr)` copies an existing value
  and is not reported);
- an untyped constant, or a constant expression built only from untyped
  constants, that becomes a governed value in a declaration, an `=` or `:=`
  assignment, a composite literal, a call argument, a return or a send, as in
  `Order{ID: "x"}` or `lookup("x")`. A parenthesized constant is reported
  once.

Each message names the type and its package and says how to exempt the site.

### Decisions

- **Implicit constant conversions are reported.** For a string or integer
  identifier type the common bypass is not `ShipmentID("x")` but
  `Order{ID: "x"}` or `find(ctx, "x")`; leaving those out would let the most
  common form through. A comparison, a switch case, an index expression and
  arithmetic only use the constant and are not reported, nor is `c += 1`.
- **A conversion between two governed types is reported.** Converting an
  `OrderID` into a `ShipmentID` skips the `ShipmentID` constructor as surely
  as converting a string does. A conversion of a value that already has the
  type, other than a constant, changes nothing and is not reported.
- **Exact zero values callers discard are not reported.** An empty literal
  `T{}`, or a local variable declared without an initializer and read only
  as such a result, returned beside a non-nil error or the constant `false`
  follows the Go convention that the other results are unspecified on that
  path. A zero constant such as `return "", err` for an identifier type is
  still reported, as are a non-empty literal there and any zero value
  returned beside `nil` or `true`. A zero variable that is also assigned,
  addressed or returned on success keeps its declaration report. Without any
  such exemption the monorepo run below reported 1,906 sites instead of
  1,023.
- **Aliases name the aliased type.** `type Amt = money.Amount; Amt{}` is
  reported as `money.Amount`. A governed package's own alias of another
  package's type does not govern that type.
- **Interfaces are never governed.** They carry no constructor invariant, and
  `var c Currency` or `Currency(nil)` is not a bypass.
- **Generics.** A literal or conversion of an instantiated governed generic
  type is reported through its origin. A type parameter instantiated with a
  governed type, as in `var t T` inside `zero[money.Amount]()`, is not
  reported; that would need inter-procedural instantiation tracking.

### Out of scope, documented as limitations

- Zero values that arrive without a literal or a declaration: `make([]T, n)`,
  a missed map lookup, a named result, an array or struct that contains a
  governed value, and a type parameter instantiated with a governed type.
- A value of an unnamed type assigned to a governed type with the same
  underlying type, such as a `[]byte` passed to a governed byte-slice
  parameter. Only untyped constants are followed.
- Values built through reflection, `unsafe`, `encoding/json` or database
  scanning.
- A constant group that repeats a governed type implicitly is reported once,
  at its first value.

### Markers

The ticket asks for `//analysis:<marker> <reason>`. The rule uses
`//analysis:constructor-bypass <reason>` on its own line directly above the
reported line, the placement `typed-identifier` and
`classified-adapter-error` use. A marker without a reason is reported
wherever it stands in an analyzed package and exempts nothing; a trailing
marker on a code line and a longer word such as `constructor-bypassing`
count for nothing.

### Preset and severity

The rule joins the opt-in `policy` group, selected only by exact ID, with
severity `warn` by default, matching `typed-identifier`'s advisory status.
Test files and external test packages are never analyzed, like every policy
rule. Generated code is analyzed, as every policy rule analyzes it; list
generated packages in `constructor-only-allowed-packages` or set the rule to
`off` for their paths with a `[[lint.overrides]]` entry.

## Near Misses

The fixture `internal/policy/analyzers/constructoronly/testdata` keeps each
of these unreported:

- the declaring package building its own values;
- allowed packages, test files, and unrelated packages' own types;
- constructor and other function calls, method calls, type assertions, and a
  typed constant of the governed package such as `ids.Unknown`;
- struct fields of a governed type and a literal of the enclosing struct that
  leaves them zero;
- `var p *money.Amount`, `var a = f()`, `var t money.Amount = f()`,
  `var _ money.Amount`, and declarations of interface and ungoverned types;
- conversions to interface and pointer types, a same-type conversion, and a
  conversion away from a governed type such as `string(id)`;
- comparisons, switch cases, map index expressions and arithmetic with
  constants;
- empty literals and zero constants returned beside a non-nil error or
  `false`;
- `zero[money.Amount]()`, `make`, a named result and a missed map lookup,
  pinned as documented limitations;
- a site with a reasoned marker on the line above.

## Frequency And Classification

The rule reports nothing until configured, so the golib modules are empty by
construction. A read-only run over the monorepo at `79b641fe0f` (a `git
archive` of origin/main) governed each app's core model packages plus
`github.com/faustbrian/go-money/v3.Money` and `.Amount`, with

```toml
version = 1

[lint]
profile = "default"

[lint.rules]
"domain/constructor-only" = "warn"

[lint.policy]
constructor-only-types = [
  "github.com/faustbrian/go-money/v3.Money",
  "github.com/faustbrian/go-money/v3.Amount",
]
constructor-only-packages = ["<module>/<package>", ...]
```

and `glippy lint --config=<file> --only=domain/constructor-only
--reporter=short ./...` in each app directory. The `internal/domain/...`
layout the ticket names no longer exists on main, so each app's model
packages were chosen by hand. ship and rate were skipped because they are
being reworked, and identity has no domain package.

| App | Governed packages | Reports | Files |
| --- | --- | --- | --- |
| checkout | `internal/money`, `internal/ordering` | 9 | 7 |
| document | `internal/document`, `internal/media`, `internal/barcode` | 114 | 31 |
| forex | `internal/forex`, go-money | 10 | 7 |
| location | `internal/location` | 103 | 38 |
| mcp | `internal/commodity` | 0 | 0 |
| postal | `internal/location`, `internal/validation` | 16 | 6 |
| track | `internal/track`, `internal/tracking` | 771 | 162 |

By form, track has 322 conversions, 10 implicit constants, 14 zero
declarations and 425 literals; document has 66 conversions, 27 implicit
constants and 21 literals of `barcode.Input`; location has 8 conversions, 10
implicit constants, 10 zero declarations and 75 literals, mostly of
`ServicePoint`, `Location` and opening-hour values in adapters. The implicit
constants in location and track are mostly `return "", err` or `return "",
false` for identifier types, which the rule reports by design.

Spot checks found no analysis errors: each site does build a governed value
without a constructor. What the counts measure is configuration breadth.
Governing a whole package governs its request, command, configuration and
result structs too. Those types are inputs to constructors or outputs of
services, built by literal on purpose. In track, most literal reports are
types such as `IngestBatchConfig`, `QueryEventsResult` and
`InboundWebhookDecision`, and the 322 conversions are mostly carrier status
tables such as `tracking.EventStatus("IN_CUSTOMS")`. An app that adopts the
rule should list its invariant types in `constructor-only-types` and use
package entries only for packages that hold nothing else, for example:

```toml
[lint.policy]
constructor-only-types = [
  "github.com/faustbrian/go-money/v3.Money",
  "github.com/faustbrian/mono/apps/checkout/internal/money.Amount",
  "github.com/shipitfi/mono/apps/track/internal/track.CarrierAccount",
]
```
 The two
`money.Amount{}` literals in checkout's ecwid and httpapi adapters are the
kind of site the rule exists for.

No app was promoted; promotion is a separate change to the monorepo policy.

## Fix

None. Which constructor to call, and how to handle its error, depends on
the site.

## Compatibility

This is a new policy rule and three new `[lint.policy]` keys. Configuring
the keys never enables the rule; it is selected by its exact ID in
`lint.rules`, so existing configurations are unaffected. This is a minor
change.
