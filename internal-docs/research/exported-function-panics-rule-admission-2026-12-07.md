# Exported Function Panics Rule Admission, 2026-12-07

## Candidate

Code Review Comments, Effective Go, the Uber and Google style guides and
the Go Proverbs agree that a library reports failures as errors and that a
panic used inside a package must not escape it. The expert guidance survey
marked the guideline partly covered by `direct-panic` and said whether a
panic escapes an exported function needs facts. The
[survey candidate decisions](survey-candidate-decisions-2026-12-07.md)
(row B26) admit it to restriction. This record admits
`exported-function-panics`.

## Existing Coverage

The restriction rule `direct-panic` reports every call of the predeclared
`panic`, wherever it is, including in unexported helpers and in code that
recovers. This rule reports a different, narrower thing: the exported
functions and methods through which a panic can leave the package. A
codebase can enable either or both.

## Contract

The rule builds a call graph of the package's functions and methods from
the calls that the type checker resolves statically to the same package,
outside function literals and `go` statements. A function panics when it
calls `panic` directly or calls a function that panics, unless it defers a
function literal that calls `recover`, or defers a call of a package
function or method whose own body calls `recover`, such as
`defer s.catch(&err)`. Function literals are not followed. A recover
deferred after the panic, or only on some paths, still counts as
recovering. The rule reports each exported
function, and each exported method of an exported type, in a package other
than `main` that panics, naming the first callee on the path, with a
related span on the `panic` call when it is in the same file.

Functions whose name starts with `Must` panic by convention and are not
reported, but a call to one still counts for its caller. Test files are
not checked.

Positives with fixtures: a direct panic, a panic through an unexported
helper, through a `Must` function, through a value method and through a
pointer method calling another method, and a method whose deferred method
does not recover. Near misses with fixtures: a function that defers a
recovering literal, a method that defers a recovering method of its type,
a helper that recovers, a `Must` function, a panic in a returned function
literal and in a goroutine, an exported method of an unexported type, a
call cycle without a panic, a call through an interface, a shadowed
`panic`, a test file and a `main` package.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
120 findings, 11 in the applications and 109 in golib, all in production
code. 21 call `panic` directly and 99 reach it through same-package
helpers, 20 of them through a `Must` function. The 11 application findings
are exported accessors of one application that build a static schema and
panic if it is invalid; the golib findings guard internal invariants, such
as validated dates in a calendar module and invariant checks in encoding
code. Every sampled finding reaches a real `panic` call, so all are
correct by the contract; none was a defect, because each panic guards an
invariant callers cannot break through the API. One golib module did not
load because of a type error in its tests.

## Presets

Many reported panics guard invariants that callers cannot break, such as
an unreachable default case, so the findings are correct but not defects.
The rule goes to the opt-in restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information for one package. It skips generated files
and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

None. The right way to report the failure is an API decision.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
