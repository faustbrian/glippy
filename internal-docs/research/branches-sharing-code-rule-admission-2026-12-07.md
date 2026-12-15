# Branches Sharing Code Rule Admission, 2026-12-07

## Candidate

DEVELOP-6713 reopens clippy's `branches_sharing_code`, which the
[clippy catch-up review](clippy-catch-up-2026-12-03.md) set aside as "not a
defect class Glippy targets". That is a scope reason, not one the rule
policy accepts, so this record admits it as `branches-sharing-code`.

## Existing Coverage

`identical-branches` reports an if/else whose two branches are entirely the
same; this rule leaves that case to it. Nothing reported branches that
share only their first or last statements.

## Contract

For an if with a plain else block, the rule compares the branches'
statements by printed form and reports the run they share at the start and
the run they share at the end, each as one finding on the if branch's
statements with the else branch's copy as a related location.

Moving statements after the if keeps their meaning when they declare
nothing and use nothing declared inside either branch, so the trailing run
stops at the first statement that does. Moving statements before the if
moves them before the condition, so the leading run is reported only when
that cannot change the condition's value: the if has no init statement;
the condition reads only constants and local variables of basic type that
no function literal captures and no statement takes the address of, with
operators, conversions, and pure builtins; and the shared statements do
not assign those variables, step them, or select through them, which
covers pointer-method calls. A declaration, return, jump, or label ends the
leading run. Branches that contain a comment are not reported. The
rule does not check whether the condition can panic: hoisting a shared
leading statement before a condition such as `n / d > 0` changes the order
of effects, because the statement then runs before the panic instead of not
at all; this is a known limitation.

Positives with fixtures: a shared first statement, a run of two, a shared
last statement, a shared `return`, a trailing run after a condition with a
call and after an init statement, both runs in one if, an else branch that
is entirely the trailing run, a negated condition, a condition with
constants, a conversion, and `len`, and a leading run with an assignment, a
`range` loop, and a field write. Near misses with fixtures: identical
branches, else-if chains, no else, a statement that writes the condition's
variable, a call, field, pointer, package variable, function value, or
address-taken variable in the condition, an init statement for the leading
run, a leading declaration, a trailing statement that uses a branch-local
variable, a trailing declaration, a comment, a leading `return`, and a
pointer-method call on the condition's variable.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports 4
findings, all trailing runs in golib production code: an error-checked call
that closes both branches in each. All are correct by the contract,
and none is a defect. A first run reported 5 more, in tests, whose shared
last statement used a variable each branch declared for itself; the check
for branch-local names stopped at the first such name and a later name
reset it, which the fixtures now pin. One golib module did not load because
of a type error in its tests.

## Presets

The findings are correct, but keeping a short shared statement in each
branch is often a deliberate choice for symmetry, and the advice to move it
changes the code's layout rather than its behavior. The rule goes to the
opt-in restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information to resolve identifiers and visits if
statements. It skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Moving code out of the branches is left to the author, who may
prefer to restructure the condition.

## Compatibility

The rule is a new opt-in rule. It changes no profile, so this is a minor
change.
