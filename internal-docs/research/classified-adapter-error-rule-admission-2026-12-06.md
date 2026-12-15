# Classified Adapter Error Rule Admission, 2026-12-06

## Defect

Whether a failed call to a carrier can be retried, must be failed, or has an
unknown outcome decides booking correctness. A booking whose outcome is
ambiguous must stay retryable and never be marked failed, and a permanent
rejection must not be retried forever. Go errors carry no such class, so each
adapter decides it with its own sentinels and status rules. A survey of the
codebase's adapters in applications A, B and C (DEVELOP-6367) found three
unrelated models and several misclassifications, filed as DEVELOP-6702 to
DEVELOP-6706. The `outcome` package of go-retry now gives errors a closed class;
this rule makes adapters use it.

## Existing Coverage

`api/backend-error-boundary` requires configured backend errors to be mapped
to a package-owned error at exported boundaries. It does not ask what the
mapped error means for a retry. wrapcheck and `unwrapped-error-format` check
that errors are wrapped, not that they are classified.

## Contract

`resilience/classified-adapter-error` is a policy rule, inactive until
`[lint.policy] classified-adapter-packages` lists exact packages or `/...`
trees. In those packages, outside test files, every non-nil error returned
from an exported function other than a `New` constructor, or from an
exported method of an exported type, must carry a class from
`github.com/faustbrian/go-retry/v3/outcome` (any major version). A returned
error is classified when it is:

- a call to a function of the outcome package that returns an error, such as
  `outcome.Classify` or `outcome.RateLimitedAfter`;
- a call to a function or method of the same package whose every error
  return is classified, decided by a fixed point over the package, so
  unexported helpers and recursion count;
- `fmt.Errorf` with a constant format whose every `%w` operand is classified;
- `errors.Join` with every operand classified;
- a local variable or named result of an interface type whose every
  assignment in the function is classified, or that is never assigned. A
  variable whose address is taken, as for an `errors.As` target, a type
  switch variable, and a variable of a concrete type, whose nil is a typed
  nil, are unclassified. A conversion to an interface, such as `error(x)`,
  keeps the operand's class; a conversion to a concrete type, such as
  `(*E)(nil)`, does not.

`nil` is always accepted. A reasoned `//analysis:classified` marker on its
own line directly above the return exempts it. A marker without a reason is
reported wherever it stands in a governed package, once, and a trailing
marker comment does not count. A bare return that leaves several error
results unclassified is reported once.

### Unknown is fail-safe

`outcome.ClassOf` reads every unclassified error as `Unknown`, the class
callers keep retryable or send to reconciliation. An unclassified error is
therefore never treated as permanent: a forgotten classification can delay
work, but it cannot turn an ambiguous outcome into a failed booking. The
rule does not guard against a wrong default; it asks each adapter to make
the decision explicit where it knows what happened, so the three apps stop
diverging.

### Constructors

`New` and `New<Upper>` functions that take no `context.Context` are not
boundaries. Their errors are configuration failures raised before any call to
the external party, which no outcome class describes. A constructor that takes a
context may call the party, so it is checked. The first hit run reported 88
constructor returns in application A alone, all of that kind.

### Other boundaries not checked

Only exported methods of exported types are boundaries, so a method of an
unexported type that callers reach through an exported interface is not
checked. An error stored in a struct field and returned later is reported
even when every assignment to the field is classified, because fields are
not followed; that is a known false positive, settled with `Classify` at
the return or the marker.

### Facts

Policy rules may not use analysis facts, so a call into another package,
even a governed one, is unclassified unless its callee belongs to the
outcome package. An adapter classifies where the error crosses into the
package that returns it.

## Near Misses

Each has an analysistest fixture: `nil`; `Classify` and `RateLimitedAfter`;
`fmt.Errorf` wrapping a classified error with other verbs and `%%`;
`errors.Join` of classified errors; a variable reassigned to a wrapped
classified error; a `var` with no value; an `if` initializer; a conversion;
an unexported helper and a mutually recursive pair; a multi-result return
of a classified helper; a bare return of a classified named result; a
closure that returns an unclassified error inside a classified function; a
method of a generic type called through an instantiation; a reasoned marker
with a space or a tab; exported methods of an unexported type and
unexported methods; `New` and `NewClient`; an ungoverned package; and test
files.

Positives: `errors.New`, a package sentinel, a parameter, an interface call,
an error struct literal, `fmt.Errorf` with `%v`, a non-constant format, an
explicit index, a spread argument, or a missing operand, `errors.Join` with
an unclassified, spread or empty operand list, a variable with one
unclassified assignment, a type assertion, a range variable, a call into
another governed package, an unclassified helper, a bare return of an
unclassified named result, a bare return with two unclassified error
results (reported once), the third result of a function with two errors, an
`errors.As` target and another address-taken variable, a type switch
variable, `(*E)(nil)`, an unassigned `var e *E`, an exported method of an
exported type, `Newsletter`, a `New` constructor that takes a context, a
marker without a reason at a boundary and in an unexported helper, a
trailing marker and a look-alike directive.

## Frequency And Classification

The rule reports nothing until configured, so a run over the golib modules
without configuration is empty by construction. A read-only run over the
external application codebase governed each app's carrier adapters with:

```toml
version = 1

[lint]
profile = "default"

[lint.rules]
"resilience/classified-adapter-error" = "warn"

[lint.policy]
classified-adapter-packages = ["<module>/<adapter tree>/..."]
```

and `glippy lint --config=<file> --only=resilience/classified-adapter-error
--reporter=short ./...` in each app directory:

| App | Governed tree | Reports | Files | Functions |
| --- | --- | --- | --- | --- |
| A | carrier adapter packages | 933 | 86 | 187 |
| B | carrier adapter packages | 247 | 71 | 22 |
| C | carrier adapter packages | 653 | 87 | 35 |

No adapter uses the outcome package yet, so every error return is reported; this
is the migration's size, not a false-positive rate. Spot checks of the
application A reports found only returns of `submission(...)`, which builds a
`provider.SubmissionError`, package sentinels, and wrapped transport errors:
each is an error the caller classifies today through application A's own
sentinels. Application A migrates first, in its own pull request.

## Preset

The rule joins the `policy` preset: it depends on our own library and does
nothing until a project names the packages it governs.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. Like every policy rule it analyzes generated files and
never analyzes test files; packages with type errors are excluded. It
supports Go 1.25 and later and honors the `//analysis:classified` marker and
ordinary suppressions.

## Fix

None. The class depends on what the adapter knows about the call.

## Compatibility

This is a new policy rule and a new `[lint.policy]` key. Configuring the key
never enables the rule; it is selected by its exact ID in `lint.rules`, so
existing configurations are unaffected. This is a minor change.
