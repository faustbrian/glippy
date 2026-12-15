# Package Name Stutter Rule Admission, 2026-12-07

## Convention

Other packages refer to an exported name through its package name, so a
name that starts with the package name repeats it at every use:

```go
package parser

type ParserCode string // callers write parser.ParserCode
```

Effective Go and Go Code Review Comments ask names not to stutter.
revive's `exported` rule reports it as "type name will be used as
parser.ParserCode by other packages, and that stutters; consider
calling this Code". The golangci-lint overlays of the external
application codebase enable revive's default rule set, and with no
`comments` exclusion preset the `exported` rule is active. This is part
of closing the revive gaps for DEVELOP-6747.

## Existing Coverage

`exported-api-documentation` covers the documentation checks of revive's
`exported` rule. `identifier-naming` covers MixedCaps and initialisms.
`api/interface-naming` checks configured interface prefixes and
suffixes. None of them compares a name with its package name, so a new
rule is needed rather than an extension.

## Contract

The rule follows revive v1.17.0's `checkRepetitiveNames`. A syntax rule
on files reports an exported package-level function without a receiver,
or an exported type declared at package level, whose name is longer than
the package name, starts with the package name in any letter case, and
continues with an upper-case letter or an underscore. The message is
revive's, and the help names the remainder.

As in revive, files of package main and `_test.go` files are skipped,
methods, constants, and variables are not checked, and a name equal to
the package name, such as `list.List`, is not reported.

## Near Misses

The catalog fixture does not report `list.List`, `Listing` and `Listen`,
whose next letter is lower case, a shorter name, unexported names,
constants, variables, methods, a type declared inside a function, an
internal and an external test file, or package main.

## Fix

None. Renaming an exported name breaks its callers.

## Preset

`restriction`. The ticket proposed pedantic or style, and the preset follows
the hit run: every report is a correct stutter, but the rule reports 91
names, and many are deliberate, such as adapter types named after their
backend and product names that contain the package name. A correct but noisy
rule with legitimate uses belongs in the opt-in `restriction` preset.

## Tier, Generated Files, Versions, And Suppressions

Syntax tier on files. It skips generated files, supports Go 1.25 and
later, and honours ordinary suppressions.

## Frequency, Cost, And Dogfood

A read-only run of all seven new and changed rules together, one module at a
time, over the Go modules of the external application codebase, apart from two
applications under rework, and all 256 golib modules reports 91
names, all in production code:

- 51 in golib, in 14 packages, led by 15 in `go-identity/session`, such as
  `session.SessionService`, 9 in `go-organization`, and 8 in
  `go-identity/reference`. Others include `money.MoneyBag`,
  `correlation.CorrelationID`, and `captcha.CaptchaFoxEvidence`, where
  CaptchaFox is a product name.
- 40 in a private application, all in one package of PostgreSQL adapters
  that names every exported store `PostgresX`.

Every report is a name that starts with its package name and continues
with a new word, so none is a false positive under the contract, and none
is a defect in program behaviour. Seven golib modules, six in go-identity and go-passkey, reported load errors
from in-progress work and were not fully analyzed.
Each file costs one pass over its top-level declarations.

## Compatibility

A new rule in the opt-in `restriction` preset. It adds findings
only for projects that enable it and ships in a minor release.

## Addendum: Constructors Option For DEVELOP-6714

Row B30 of the DEVELOP-6707 audit asked whether this rule covers the
[expert guidance survey](go-expert-guidance-2026-12-04.md)'s stutter row,
whose example is the Google style guide's `widget.NewWidget`. It does not:
`NewWidget` does not start with the package name. Reporting it by default
would break the rule's parity with revive, so a `constructors` option,
off by default, adds it: an exported package-level function whose name is
`New` followed by the package name, in any letter case, is reported with
the suggestion `New`. Longer names such as `NewWidgetFrom` are not.

A read-only textual scan of production files, outside package main and
generated files, finds no such constructor in applications A–D and three
in golib modules, each a package's main constructor, such as
`queue.NewQueue`. All three are correct by the contract and none is a
defect. No other part of the row needs a rule, so B30 is closed as
covered by `package-name-stutter` with this option.
