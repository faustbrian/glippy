# Duplicated Sentinel Error Rule Admission, 2026-12-04

## Defect

A sentinel error is matched by identity:

```go
var ErrNotFound = errors.New("not found")

func find(key string) error {
	return errors.New("not found")
}
```

`errors.New` returns a distinct value on every call, so the second error has
the sentinel's text but not its identity, and `errors.Is(err, ErrNotFound)`
silently misses it. spf13's go-skills playbook (`go/SKILL.md`, "Sentinel
Errors") says returning `errors.New("not found")` at the call site destroys
identity, and the [expert guidance survey](go-expert-guidance-2026-12-04.md)
ranks the check 18th.

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept the call. No Glippy rule
covers it.

## Contract

A sentinel is a package-level variable initialized directly with
`errors.New` and a constant string, including through a named constant or a
dot import. The rule reports every other `errors.New` call in the same
package whose constant text equals a sentinel's text, naming the first
sentinel with that text. Sentinels declared in `_test.go` files apply only
to test files.

## Near Misses

These do not report, and each has a fixture: the sentinel declarations,
including two sentinels with the same text and a blank variable, other
texts, differently cased text, dynamic text, `fmt.Errorf`, a user type's
`New` method, a sentinel wrapped with `%w`, a test-file sentinel's text in a
production file, and an external `_test` package, which is another package.

## False-Positive Boundary

Every report is a second error value with a sentinel's exact text in the
same package. If no caller compares against the sentinel, the duplicate is
harmless today but breaks as soon as one does, so the rule stays in the
opt-in `pedantic` preset. A message deliberately kept distinct needs a
reasoned suppression.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `errors.New` and constant text. It collects
the package's sentinels once per package and visits call expressions, skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

No fix is offered. Returning the sentinel changes the error's identity for
every caller.

## Frequency, Cost, And Dogfood

A read-only run over every module under the application monorepo's `apps`
and the local `go-*` checkouts reported 0 production calls in the monorepo
and 3 in golib, matching the survey's 0 / 3, plus 10 in golib tests. The
production calls are in go-authentication's `oidc/remote.go`, beside the
unexported sentinel `errOIDCKeysUnavailable`; nothing compares against that
sentinel, so they are real instances without a defect today. The test hits
recreate go-feature-flags' test sentinel `errProviderUnavailable`.

Sentinel collection is one pass over the package's top-level declarations;
each call then costs one map lookup. The focused benchmark is
`BenchmarkDuplicatedSentinelErrorPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the pedantic preset and does not change the
default preset or any existing rule, so it is a minor change.
