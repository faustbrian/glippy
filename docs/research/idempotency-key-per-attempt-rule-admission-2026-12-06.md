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
`unbounded-retry` defines and reports an idempotency header that every
iteration sets to a generated value. An idempotency header is an
`http.Header` `Set` or `Add` call, an assignment to one of its keys, or an
`http.Header` literal entry, whose constant name contains both idempotency
and key in any case. Only headers set directly in the loop body or in plain
blocks count, not those under an `if`, `switch`, `select` or inner loop or
in a function literal.

A value is generated when it calls a UUID, ULID or nanoid constructor
(`uuid.New`, `NewString`, `NewRandom`, `NewUUID`, `NewV1`, `NewV4`,
`NewV6` or `NewV7`; `ulid.Make`, `New` or `MustNew`; nanoid `New`,
`Generate`, `Must` or `MustGenerate`), any package-level function of
`crypto/rand`, `math/rand` or `math/rand/v2`, `time.Now`, or a function or
method whose name starts with New or Generate and contains uuid, ulid,
nanoid or random. It must reach the header through transparent wrappers
only: a method on its result such as `.String()`, a conversion, `+`, a
composite literal, a formatting or encoding call from `fmt`, `strconv`,
`strings`, `encoding/hex` or `encoding/base64`, or a local declared in the
loop body and assigned unconditionally there.

## Decisions

- Every report is a defect: a key created in the iteration that sends it
  differs between attempts by construction, so it cannot deduplicate a
  retry. That is why the rule joins `suspicious`.
- A local declared before the loop and assigned inside it is not followed,
  and neither is an assignment under a condition, because a lazy
  `if key == "" { key = uuid.NewString() }` keeps the key stable.
- A set under a condition, such as `if attempt == 0`, may run once, so it
  is not judged.
- Methods of an existing identifier, such as `uuid.UUID.String` or
  `uuid.MustParse(stored).String()`, and accessors such as `GetUUID` do not
  generate a key.
- Calls inside function literals, such as a get-or-create callback that
  runs only for a missing key, do not generate a key.
- A generated value passed to any other call does not count, because the
  call may not use it: `cmp.Or(request.Header.Get("Idempotency-Key"),
  uuid.NewString())` and `keys.LoadOrStore(id, uuid.NewString())` are eager
  get-or-create forms that keep the first key.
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

Positives: `Set("Idempotency-Key", generator.NewUUID())`; `Add` with an
`X-Idempotency-Key` name and a local from `rand.Text()`; an index assignment
in a plain block with a local from `time.Now().UnixNano()`; an
`http.Header` literal entry from `uuid.NewString()` after a label; and
`ulid.Make().String()` from a `/v2` module path; and
`fmt.Sprintf("op-%s", hex.EncodeToString([]byte(uuid.NewString())))`.

Near misses: `key.String()` of a UUID created before the loop and
`uuid.MustParse("x").String()`; `cmp.Or` and `sync.Map.LoadOrStore`
get-or-create keys; a set under `if attempt == 0`; a lazy key
created under `if key == ""`; a `GetOrCreate` callback; `GetUUID`, a header
named only `Idempotency`, a generated `X-Request-Id`, a non-constant header
name, and `New` from packages named `valid` and `v`; a header set in a
goroutine literal; a local declared in the loop and assigned a constant; a
key from `strconv.Itoa(len(body))`; a constant `http.Header` literal; a loop
that is not a retry; and a generated key in a `_test.go` file.

## Fix

No fix is offered. Moving the key out of the loop is usually right, but a key
the caller stores per operation may be better, and the rule cannot tell.

## False-Positive Boundary

A report is wrong when a function named like a generator, such as
`NewUUID`, returns a stored value, or when a set that runs on every
iteration is skipped by the server for retries in some other way. Neither
occurs in either corpus.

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
