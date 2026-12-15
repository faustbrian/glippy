# Context Parameter Name Rule Admission, 2026-12-07

## Candidate

Row B34 of the DEVELOP-6707 audit: go-skills asks for the context
parameter to be named `ctx`. The [expert guidance
survey](go-expert-guidance-2026-12-04.md) found 29 production parameters
with other names, all derivation names such as `parent` that the standard
library itself uses, and none named `context`, the case that hides the
package. DEVELOP-6714 admits that narrow form as a restriction rule.

## Existing Coverage

`context-not-first-parameter` checks the position of the parameter, and
`shadowed-predeclared` checks predeclared names, not package names.
Nothing reports a parameter named `context`.

## Contract

The rule reports a parameter of a function declaration or function
literal with a body whose name is `context` and whose type is
`context.Context`. Interface methods and function types are not reported,
because they hide nothing. Other names, including `parent`, are left
alone.

Positives with fixtures: a function, a function literal, and a function
whose body already declares `ctx`. Near misses with fixtures: parameters
named `ctx` and `parent`, a parameter named `context` of another type, and
an interface method.

## Fix

`rename-to-ctx` renames the parameter and every use of it to `ctx`. It is
safe because it is offered only when no identifier `ctx` appears in the
function and no package-level declaration or file import is named `ctx`,
so the new name can neither capture nor be captured by another binding;
the fixture shows it withheld when a package-level `ctx` exists.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight
application modules of the external application codebase that the run
covers, one module at a time, reports no findings, and a textual
search for a parameter declared as `context context.Context` over the
same files finds none, matching the survey. One golib module did not load
because of a type error in its own tests.

## Presets

Restriction, as DEVELOP-6714 asks for these candidates, though every
finding hides the package.

## Tier, Generated Files, Versions, And Suppressions

Types tier on function declarations and literals. It skips generated
files and packages with type errors, supports Go 1.25 and later, and
honours ordinary suppressions.

## Compatibility

A new opt-in restriction rule, so a minor change.
