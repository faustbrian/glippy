# Error Variable Prefix Rule Admission, 2026-12-06

## Convention

A package-level error variable is a sentinel that callers compare with
`errors.Is`. Go names sentinels `errFoo`, or `ErrFoo` when exported, so the
call site reads as a comparison with a known error:

```go
var NotFound = errors.New("not found")
```

Staticcheck reports this as ST1012 and enables it by default. This record is
part of DEVELOP-6525: the earlier parity work left ST1012 out of scope as
noise, which the preset policy does not allow, and mono lost the check when
mono#701 removed Staticcheck; before that, mono had it on.

## Existing Coverage

No Glippy rule checks sentinel names. `duplicated-sentinel-error` reads the
same declarations but reports recreated sentinel text.

## Contract

The rule reports a name in a package-level `var` declaration whose names
and values pair up one to one, when the value is a direct, unparenthesized
call to `errors.New` or `fmt.Errorf` and the name does not start with
`err`, or `Err` for an exported name, with "error var NAME should have
name of the form errFoo" (or `ErrFoo`). This is Staticcheck v0.8.2's
`stylecheck/st1012` logic, including its exact prefix match.

## Near Misses

Staticcheck's `CheckErrorVarNames` fixture is reproduced, including the
grouped declaration with two reports on one line and a variable initialized
from another function. Added for this rule: `ErrGone`, `errorText` (which
starts with `err`), a parenthesized call, a two-name declaration from one
call, and a local variable.

## Parity With Staticcheck

On the fixture and on probes for the blank identifier, a typed
declaration, a mixed declaration and a parenthesized call, Staticcheck
v0.8.2 and the rule report the same names. Both report the blank
identifier, as Staticcheck does. Glippy skips generated files and
Staticcheck does not; the parity table records that difference.

## False-Positive Boundary

A package-level error that is not meant as a sentinel, such as a default
used only inside the package, is reported, which is why the rule is opt-in.

## Preset

`restriction`. The name is a convention; code using another name compiles
and behaves the same.

## Tier, Generated Files, Versions, And Suppressions

Types tier on files, to resolve the callee. It skips generated files and
packages with type errors, supports Go 1.25 and later, and honours
ordinary suppressions and `//lint:ignore ST1012`.

## Fix

None. Renaming an exported variable breaks callers in other packages.

## Frequency And Dogfood

A read-only run over the ten mono applications at origin/main d9e60463 and
the 138 golib modules found no reports, so the rule is preventive there.
Three golib modules did not load in their local checkouts:
`go-identity/oauth`, `go-identity/reference` and `go-passkey`. Staticcheck
v0.8.2 with only this check reports the same counts in every mono
application. Each file costs one walk of its top-level var declarations.

## Compatibility

A new rule in the opt-in `restriction` preset. It changes no profile, so it
ships in a minor release.
