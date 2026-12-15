# Shadowed Variable Rule Admission, 2026-12-07

## Candidate

Row B3 of the DEVELOP-6707 audit: general lexical shadowing, as GHC's
`-Wname-shadowing` reports it. The [strict rules
survey](strict-rules-survey-2026-12-03.md) left it out because go vet's
`shadow` analyzer is disabled on the application lint floor for noise,
and the roadmap recorded general shadowing as out of scope. Noise is not a
reason to reject under the rule policy, so DEVELOP-6714 admits it as an
opt-in restriction rule.

## Existing Coverage

- `shadowed-error` (suspicious) reports two stale-error flows only.
- `shadowed-predeclared` (pedantic) reports names such as `len` or
  `error`.
- go vet's `shadow` analyzer is not part of `go vet`'s default set and is
  turned off where vet runs with every analyzer, because it reports
  deliberate shadowing such as `err :=` in nested blocks.

Nothing reports a non-error local variable that hides another.

## Contract

The rule reports a variable declared by a short variable declaration, a
`var` declaration or a range clause with `:=` inside a function, when:

- the name resolves, at the declaration, to a variable declared in an
  enclosing scope of the same function or an enclosing function,
  including parameters and results; package-level variables do not count;
- both variables have identical types;
- the type does not implement `error`, which `shadowed-error` owns;
- the outer variable is used somewhere after the inner declaration in the
  source, as in `shadow` without its strict mode; and
- the declaration does not copy the outer variable, as in `v := v`.

The finding underlines the inner name and labels the outer declaration as
a related location. No fix is offered: the author chooses between a new
name and an assignment.

Positives with fixtures: a loop body, an `if` body declaring two values
with one shadowing, a function literal, a range key and a nested `var`.
Near misses with fixtures: the outer variable is not used after the inner
declaration, a different type, a copy, a package-level variable, an error,
a function literal parameter, a blank assignment and a redeclaration in
the same scope.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight
application modules of the external application codebase that the run
covers, one module at a time, reports 141 findings: 54 in applications
A–D and 87 in golib, 91 of them in test files. A sample of 21, every
seventh finding, is all deliberate shadowing that the contract describes:
an `ok` or `valid` result redeclared inside a loop or branch while the
outer one is read later, and test cases that rebuild a fixture under the
same name. None is a defect and none falls outside the contract. One
golib module did not load because of a type error in its own tests.

## Presets

Every finding is a real shadowing, but many are deliberate, so the rule is
in the opt-in restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits files. It skips generated files and
packages with type errors, supports Go 1.25 and later, and honours
ordinary suppressions.

## Compatibility

A new opt-in restriction rule changes no profile, so this is a minor
change.
