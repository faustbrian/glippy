# Idempotency Key Per Attempt Rule Admission, 2026-12-06

## Problem

An idempotency key only works when every retry of one operation sends the
same key. A retry loop that creates the key inside the loop body, for
example with `uuid.NewString()` or from `time.Now()` next to the request,
sends a new key on every attempt. The server then sees each retry as a new
operation, so a timeout followed by a retry still books or charges twice,
and the code looks safe. This is the candidate added to DEVELOP-6605 in its
comment on 2026-12-05.

## Existing Coverage

`non-idempotent-retry` reports a retried POST or PATCH with no idempotency
header at all; it accepts any header. `resilience/idempotent-mutation` checks
the server side. Nothing checks where the key is created.

## Contract

The rule `idempotency-key-per-attempt` uses the retry loop that
`unbounded-retry` defines and reports an idempotency header set inside the
loop body, outside function literals, to a generated value. An idempotency
header is an `http.Header` `Set` or `Add` call, or an assignment to one of
its keys, whose constant name contains idempotency in any case. A value is
generated when it calls a function or method whose name contains uuid,
ulid, nanoid or random, anything in a package whose path contains uuid or
ulid, `crypto/rand`, `math/rand` or `math/rand/v2`, or `time.Now`, directly
or through a local declared in the loop body.

## Decisions

- Every report is a defect: a key created in the iteration that sends it
  differs between attempts by construction, so it cannot deduplicate a
  retry. That is why the rule joins `suspicious`.
- A local declared before the loop and assigned inside it is not followed,
  because a lazy `if key == "" { key = uuid.NewString() }` keeps the key
  stable.
- Keys passed to client libraries as arguments are not checked; the rule
  cannot tell which parameter is a key.
- A header set inside a function literal is not attributed to the loop.
- Test files are excluded.

## Sources

- IETF draft "The Idempotency-Key HTTP Header Field": the key identifies one
  operation, and the client reuses it for every retry of that operation.
- Stripe API documentation, "Idempotent requests": a new key means a new
  request.

## Fixture

`internal/rulecatalog/retry_idempotency_test.go`.

Positives: `Set("Idempotency-Key", generator.NewUUID())`; `Add` with a
constant `X-Idempotency-Key` name and a local from `rand.Text()`; and an
index assignment with a local from `time.Now().UnixNano()`.

Near misses: a key created before the loop; a generated `X-Request-Id` and a
non-constant header name; a header set in a goroutine literal and a
`url.Values` key; a local declared in the loop and assigned a constant; a
key from `strconv.Itoa(len(body))`; a loop that is not a retry; and a
generated key in a `_test.go` file.

## Fix

No fix is offered. Moving the key out of the loop is usually right, but a key
the caller stores per operation may be better, and the rule cannot tell.

## False-Positive Boundary

None is known. A value from a helper whose name contains uuid or random but
returns a stable value would be reported; no such helper exists in either
corpus.

## Frequency, Cost, And Dogfood

A read-only run over the 10 application modules in the monorepo and all 253
golib modules found no reports. No hand-written retry loop there sets an
idempotency header. The rule is preventive.

The module load errors are the same as in the `unbounded-retry` record, and
no module that failed to load has a retry loop.

## Preset

The rule joins `suspicious`, which the `strict` and `pedantic` profiles
enable: every report is a real defect.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits files, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change.
