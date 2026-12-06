# Error String Format Rule Admission, 2026-12-06

## Convention

Go Code Review Comments asks for error strings that are not capitalized,
unless they begin with a proper noun or an acronym, and that do not end
with punctuation, because callers print them after other context:

```go
return errors.New("Connection refused.")
```

`log.Printf("dial %s: %v", host, err)` then prints a capital letter and a
period in the middle of a line. Staticcheck reports this as ST1005 and
enables it by default. This record is part of DEVELOP-6525: the earlier
parity work left ST1005 out of scope as noise, which the preset policy
does not allow. In mono, ship's `.golangci.yml` already listed `-ST1005`
before mono#701 removed Staticcheck.

## Existing Coverage

No Glippy rule checks the text of error messages. `go vet` does not either.

## Contract

The rule reports a direct call to `errors.New` or `fmt.Errorf` whose first
argument is a constant string, outside test files, when:

- the message ends with `.`, `:`, `!` or a newline, reported as "error
  strings should not end with punctuation or newlines"; or
- the message has more than one word and its first word starts with an
  upper-case letter, reported as "error strings should not be capitalized".
  The word is accepted when it has another upper-case letter or a digit
  after the first character (an initialism such as `URL` or a name such as
  `P384`), when it contains `(` (a call such as `Foo() failed`), or when,
  with trailing punctuation removed, it names a type or function of the
  package, including an alias, or a method of a named type the package
  declares. Methods of imported types reached through a package variable,
  constant or alias, such as `Lock` for `var mu sync.Mutex`, do not count.
  The names are collected once per package.

A message with both problems gets both reports. Constant folding follows
the type checker, so a named constant or a concatenation of literals is
checked, but a local variable that holds a constant string is not. This is
Staticcheck v0.8.2's `stylecheck/st1005` logic, apart from that local
variable.

## Near Misses

Staticcheck's `CheckErrorStrings` fixture is reproduced: initialisms,
`SomeFunc is okay`, `T must not be nil` for a declared type, calls such as
`Foo(bar) failed`, `P384 is a nice curve`, and `Write: this is broken`,
`Read failed` for a declared function and method. Added for this rule: a
single capitalized word, an empty message, a message ending in a tab, a
message built at run time, a call through a function value, a
`fmt.Sprintf` call, a capitalized message in a test file, an alias name,
and a message held in a local variable. Positives added for this rule
start with `Lock`, `String` and `Unlock`, method names of `sync.Mutex` and
`time.Duration` reached through a package variable, constant and alias.

## Parity With Staticcheck

On the fixture and on extra probes (a package-level initializer, a named
constant, a concatenation, `fmt.Errorf` with `%w`, a function literal, a
parenthesized `(errors.New)(...)`, a non-ASCII capital such as `Éclair`, a
newline, `!` and `:` endings, methods of imported types), Staticcheck
v0.8.2 and the rule report the same calls, with two differences the parity
table records. Staticcheck's IR lifts a local variable that holds a
constant string, such as `msg := "Bad thing"; errors.New(msg)`, and
reports it; the rule reads only constant expressions and does not. Glippy
skips generated files, which Staticcheck checks.

## False-Positive Boundary

A message that starts with a proper noun, such as a product name, is
correct and is reported, as in Staticcheck. That is why the rule is opt-in.

## Preset

`restriction`. The convention is widely followed, but a proper noun at the
start of a message is legitimate and needs a suppression, so the rule
cannot meet the bar for `style` in curated profiles. Projects migrating
from Staticcheck, where ST1005 is on by default, enable it explicitly.

## Tier, Generated Files, Versions, And Suppressions

Types tier on call expressions, for constant values and the callee. It
skips generated files, test files and packages with type errors, supports
Go 1.25 and later, and honours ordinary suppressions and
`//lint:ignore ST1005`.

## Fix

None. Lower-casing a word can change a proper noun or an identifier, and
the right wording is the author's choice.

## Frequency And Dogfood

A read-only run over the ten mono applications at origin/main d9e60463 and
the 138 golib modules found 343 reports, all in mono: 206 in ship, 132 in
postal and 5 in track, and none in golib. Every one starts with a proper
noun, a carrier or provider name such as Doogal, Bring, Asendia, Posti,
Google or La Poste, or an application name such as Postal or Track, so all
are correct messages that the convention allows. They show why the rule is
opt-in: a project that enables it suppresses or rewords those messages.
Three golib modules did not load in their local checkouts:
`go-identity/oauth`, `go-identity/reference` and `go-passkey`. Staticcheck
v0.8.2 with only this check reports the same counts in every mono
application. Each call costs a callee lookup and a constant lookup; only a
capitalized first word triggers a scan of the package scope.

## Compatibility

A new rule in the opt-in `restriction` preset. It changes no profile, so it
ships in a minor release.
