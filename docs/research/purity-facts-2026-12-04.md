# Cross-Package Purity Facts, 2026-12-04

## Decision

Glippy derives staticcheck's purity fact for the functions and methods of the
selected modules, exports it to dependent packages through the native effect
facts, and exposes it to rules as `ControlFlowContext.Pure` and
`SSAContext.Pure`. It is the prerequisite for porting SA4017. No rule reads it
yet, so no finding changes.

## Definition

A function is pure when all of the following hold. The rules copy
staticcheck v0.8.1 `analysis/facts/purity`.

- It has a declared object, a body, and at least one result. A function with
  no results does work glippy cannot see.
- It is not a stub whose body only returns or panics with fixed values.
- Every parameter, including the receiver, has a basic type or is a struct
  whose fields recursively have basic types.
- Its SSA body has no `go`, `select`, send, or panic, no heap allocation, and
  no load or store through an address other than its own stack frame.
- Every call is static and targets `len`, `cap`, the function itself, or
  another pure function. Interface calls, function values, closures, and other
  builtins are impure.

Glippy evaluates these rules over `golang.org/x/tools/go/ssa`, while
staticcheck uses its own IR. One builder difference is bridged: x/tools builds
an array literal through constant-index element addresses that staticcheck's IR
does not emit, so those addresses count as stack addresses. Two differences
remain. When a struct parameter is used as a method receiver and read again in
a later block, staticcheck's IR spills it to a heap allocation and calls the
function impure, while x/tools SSA does not. Glippy therefore proves a few more
functions pure than staticcheck does, and each of them is actually pure.
Staticcheck also analyzes every dependency module, while glippy only analyzes
the selected modules, so a call into a third-party module is impure here.

On the purity fixture in `internal/analysis/purity_test.go`, glippy and
staticcheck agree on every function. Over 14 golib modules, the only
disagreements were the receiver spill above and calls into other modules.

## Standard Library

Glippy does not analyze standard-library source. `purity_stdlib.go` lists the
347 exported, importable functions and methods that staticcheck v0.8.1 marks
pure when it analyzes `std` under Go 1.27.4, keyed by `types.Func.FullName`.
The list was produced by running staticcheck's purity analyzer over `std`
through a `go/analysis` single-checker driver and keeping exported entries
outside `internal` and `vendor` packages. A function from a package path whose
first element contains a dot never matches the table. Regenerate the table
when glippy's toolchain or the staticcheck reference changes. Its answers are
staticcheck's: `strings.TrimSpace`, `strings.HasPrefix`, `fmt.Sprintf`,
`time.Now`, and `(time.Time).Add` are pure, while `strings.Contains`,
`strconv.Itoa`, `math.Abs`, and `fmt.Println` are not, because their bodies
reach assembly, unsafe conversions, or I/O.

## Propagation And Recursion

Dependency layers are analyzed deepest first, as for the other effect facts.
Each layer builds one SSA program with its packages' syntax and type-only
imports. A call into a package outside the layer reads the facts exported by
earlier layers and then the standard-library table; anything else is impure.
Facts use the stable `types.ObjectString` identity, so independent loads agree.
Test variants of one package must agree before a fact is kept.

Direct self-recursion does not change purity. Mutual recursion is impure: the
function reached a second time while its own summary is in progress counts as
impure, as in staticcheck. A parameter of type-parameter type is not basic, so
most generic functions are impure, and a call to an instantiation reads the
fact of its generic origin. Glippy does not analyze cgo bodies, which have no SSA, so
a cgo call is impure.

## Cost And Cache

Dependency-layer purity is computed whenever effect facts load. Root-package
purity needs a second SSA program for the linted packages, so the control-flow
and SSA tiers build it only when a selected rule sets `RequiresPurityFacts`,
which the registry accepts only together with `RequiresEffectFacts`. Default
lint runs therefore pay only for dependency layers.

The effect fact schema moves to version 18, and the effect digest includes
every pure identity, so any change in a dependency's purity invalidates cached
results of rules that read effect facts.

## Consumers

SA4017 reports a discarded call to a pure function and is the first consumer.
SA4009, which reports an argument overwritten before first use, does not read
purity in staticcheck; it only needs SSA parameter referrers.
