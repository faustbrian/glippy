# Odd Pair Argument Rule Admission, 2026-12-05

## Defect

Some functions take a slice of alternating values and panic when it has an
odd number of elements. `strings.NewReplacer` takes old and new strings in
pairs, and structured loggers often take key and value pairs:

```go
strings.NewReplacer("a", "b", "c") // panics: odd argument count
```

Staticcheck reports this as SA5012. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

No Glippy rule tracks which parameters need an even length. go vet's printf
check covers format strings, not pairs.

## Contract

The rule learns which slice parameters need pairs, in the analyzed packages
and every dependency, including the standard library, as Staticcheck's
`evenElements` facts do:

- a parameter needs pairs when a top-level `if` of the function body,
  reached before any `return` or `goto`, tests `len(p)%2 != 0` or
  `len(p)%2 == 1`, in either operand order, and its body runs straight to
  `panic`; and
- a parameter also needs pairs when a top-level statement reached the same
  way passes it unchanged to a parameter that needs pairs, within the
  package or across packages.

It then reports a static call that passes such a parameter a slice whose
length is known and odd: the variadic elements of a call, a slice literal,
`make` with a constant length, a slice of an array, a slice expression with
constant bounds, or a local variable defined once from one of these and
never reassigned or addressed. Methods, method expressions, generic
functions, calls in package-level initializers and calls inside function
literals are covered.

## Near Misses

These do not report, and fixtures pin each: checks reached only after an
early return, checks in a nested block, checks that return an error
instead of panicking, checks whose body branches before the panic,
parameters the function reassigns, forwarding only on the right of `&&` or
`||` or in a `defer`, calls through interfaces, slices whose length is
unknown, locals grown with `append` or whose address is taken, and a single
multi-value argument.

## Parity With Staticcheck

On Staticcheck's SA5012 fixture, which includes `strings.NewReplacer` from
the standard library's own syntax, the rule reports exactly the 16 lines
Staticcheck marks. Staticcheck works on its SSA form, so it learns checks in
any block that dominates every return; Glippy matches the forms above on the
syntax tree and documents the rest as limitations. Unlike Staticcheck, it
also knows the length of a slice of a package-level array and of a local
captured by a function literal, which Staticcheck treats as unknown; both
lengths are fixed, so these reports are still correct.

## False-Positive Boundary

A report means the callee panics, or calls a function that panics, on every
path for that length. The argument's length is computed only from
expressions whose length cannot change, so a report cannot come from a
length that differs at run time.

## Dependency Syntax And Cost

Learning facts from dependencies needs their syntax, so the rule declares
`RequiresDependencySyntax`. Each dependency's declarations are scanned once
per run and the facts are shared by every package of the run. On a
one-file package that imports `strings`, the focused benchmark
`BenchmarkOddPairArgumentPackageAnalysis` takes about 1.6 seconds against
0.6 seconds for a rule without dependency syntax, nearly all of it loading
the standard library's syntax. No curated profile rule loads dependency
syntax, so enabling this one loads every dependency's syntax for the whole
run: those files count against the 20,000-file and 256 MiB load limits,
and incremental session reload is turned off. That cost is why the rule
stays out of every profile.

A native rule that needs dependency syntax made the in-process run of
dependency-fact analyzers reject the run: reloading the analyzer's roots
found fewer sources than the first load, which had kept every dependency's.
This is DEVELOP-6557, where `missing-sum-type-case` beside
`unused-interface-or-generic` failed every `glippy lint` run; the command
line runs `printf-arguments` out of process, so it escaped there. The fact
roots are now compared with the retained sources at the reloaded paths,
the reload must also contain every first-load root file, and
`TestOddPairArgumentRunsBesideDependencyFactAnalyzers` pins
`printf-arguments` and `missing-sum-type-case` beside two dependency-syntax
rules.

## Preset

The rule joins the opt-in `restriction` preset with the correctness and
suspicious categories, like `unused-interface-or-generic` and
`unreachable-from-main`, which also load dependency syntax. The call
panics, but no profile enables it, because the dependency syntax it needs
would raise every run's load cost and disable incremental reload; teams
enable it by ID.

## Tier, Generated Files, Versions, And Suppressions

The rule is a package rule on types. It reports only in target files, skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Message

The message differs from Staticcheck's. Staticcheck says `argument "x" is
expected to have even number of elements, but has 3 elements`; Glippy
names the callee, as in `argument "oldnew" of strings.NewReplacer needs an
even number of elements, but has 3`, so a finding reads on its own without
the call.

## Fix

No fix is offered: which element is missing or extra is not knowable.

## Frequency And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing, and Staticcheck v0.8.1 with `-checks SA5012 -tests=true`
reported nothing on the same modules. The rule is preventive here; the
defect it catches panics on first use, so it rarely survives into
committed code that has run.

## Compatibility

This is a new opt-in rule in the `restriction` preset. No preset or profile
that is enabled by default changes, so it is a minor change.
