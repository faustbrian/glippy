# Cross-Package Purity Facts, 2026-12-04

## Decision

Glippy derives staticcheck's purity fact for the functions and methods of the
selected modules, exports it to dependent packages through the native effect
facts, and exposes it to rules as `ControlFlowContext.Pure` and
`SSAContext.PureCall`. It is the prerequisite for porting SA4017. No rule
reads it yet, so no finding changes.

## Definition

A function is pure when all of the following hold. The rules copy
staticcheck v0.8.1 `analysis/facts/purity`, with three stricter checks
marked below.

- It has a declared object, a body, and at least one result. A function with
  no results does work glippy cannot see.
- It is not a stub whose body only returns or panics with fixed values.
- Every parameter, including the receiver, has a basic type or is a struct
  whose fields recursively have basic types.
- Its SSA body has no `go`, `select`, send, receive, or panic, no heap
  allocation, and no load or store through an address other than its own stack
  frame. Staticcheck does not reject a receive.
- Every call is static and targets `len`, `cap`, the function itself, or
  another pure function, and passes no function value. Interface calls,
  function values, closures, and other builtins are impure. Staticcheck accepts
  a function-value argument, so it calls `strings.Map(f, s)` pure even when `f`
  writes a global.
- It is not declared in a file with a build constraint or a GOOS or GOARCH
  filename suffix, because the selected build cannot prove that other
  variants agree. Staticcheck exports such facts.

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

The rule contexts apply the same argument check, so `ControlFlowContext.Pure`
and `SSAContext.PureCall` also reject a call that passes a function value.
A `fmt.Sprint`-family call through a `String` method with side effects is
still pure, as in staticcheck.

On the purity fixture in `internal/analysis/purity_test.go`, glippy and
staticcheck agree on every function except the three that the stricter checks
reject. Over 14 golib modules, the only other disagreements were the receiver
spill above and calls into other modules.

## Standard Library

Glippy does not analyze standard-library source. `purity_stdlib.go` lists the
313 exported, importable functions and methods that staticcheck v0.8.1 marks
pure when it analyzes `std` under Go 1.27.4, keyed by `types.Func.FullName`.
The list was produced by running staticcheck's purity analyzer over `std`
without test variants (`-test=false`) through a `go/analysis` single-checker
driver and keeping exported entries outside `internal` and `vendor` packages. A function from a package path whose
first element contains a dot never matches the table. Regenerate the table
when glippy's toolchain or the staticcheck reference changes. Its answers are
staticcheck's: `strings.TrimSpace`, `strings.HasPrefix`, `fmt.Sprintf`,
`time.Now`, and `(time.Time).Add` are pure, while `strings.Contains`,
`strconv.Itoa`, `math.Abs`, and `fmt.Println` are not, because their bodies
reach assembly, unsafe conversions, or I/O.

## Propagation And Recursion

Dependency layers are analyzed deepest first, as for the other effect facts.
Within a layer, and for the linted packages, packages are ordered so each one
follows the packages it imports, then split into waves bounded like the SSA
rule tier: at most 64 packages and 8 MiB of source per program. Each wave
builds one SSA program with its packages' syntax and type-only imports and
exports its facts before the next wave starts. A call into a package outside
the wave reads those facts and then the standard-library table; anything
else is impure. Cancellation is checked between package builds and between
functions.
Facts use the stable `types.ObjectString` identity, so independent loads agree.
Test variants of one package must agree before a fact is kept, across every
wave of one analysis.

Direct self-recursion does not change purity. Mutual recursion is impure: the
function reached a second time while its own summary is in progress counts as
impure, as in staticcheck. A parameter of type-parameter type is not basic, so
most generic functions are impure, and a call to an instantiation reads the
fact of its generic origin. Glippy does not analyze cgo bodies, which have no SSA, so
a cgo call is impure.

## Cost And Cache

Purity needs SSA programs that effect loading otherwise never builds, so it is
built only on demand. A rule declares `RequiresPurityFacts`, which the registry
accepts only together with `RequiresEffectFacts`. The package driver then sets
`PackageLoadOptions.LoadPurityFacts`, which `LoadPackages` rejects without
`LoadEffectFacts`, and the dependency layers and package-session rebuilds
derive purity. The control-flow and SSA tiers derive it for the linted
packages only when an active rule declares the requirement. Runs without such
a rule do no purity work, so their cost is unchanged. The package-session
identity and native cache rule snapshot include the requirement.

The effect fact schema moves to version 18 and the cache component to
`native-effects-v19`. The effect digest includes every pure identity, so any
change in a dependency's purity invalidates cached results of rules that read
effect facts.

## Consumers

SA4017 reports a discarded call to a pure function and is the first consumer.
SA4009, which reports an argument overwritten before first use, does not read
purity in staticcheck; it only needs SSA parameter referrers.
