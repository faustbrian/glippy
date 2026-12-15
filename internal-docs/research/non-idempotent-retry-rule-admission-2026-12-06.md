# Non-Idempotent Retry Rule Admission, 2026-12-06

## Problem

POST and PATCH are not idempotent. When an attempt times out after the server
applied it, retrying the same request applies it again: a second booking, a
second charge or a second label. An idempotency key sent with every attempt
lets the server recognize the retry. This is the non-idempotent-retry
candidate of DEVELOP-6605 under DEVELOP-6600; we have had duplicate carrier
bookings and billing effects from this class.

## Existing Coverage

`resilience/idempotent-mutation` reports mutating HTTP handlers that do not
check an idempotency key through go-idempotency: the server side. golib's
go-http-client adds an `Idempotency-Key` header in middleware before its own
retries, so code that retries through it is covered. Nothing looks at retry
loops written by hand on the calling side.

## Contract

The rule `non-idempotent-retry` uses the retry loop that `unbounded-retry`
defines and reports the retried call when it sends a POST or PATCH request
and the function never sets an idempotency header. The method is POST for
`http.Post`, `http.PostForm` and the `http.Client` methods of the same
names, or the constant method of an `http.NewRequest` or
`http.NewRequestWithContext` call assigned in the same function to a local
that the retried call takes as an argument. An idempotency header is an
`http.Header` `Set` or `Add` call, an assignment to one of its keys, or an
`http.Header` literal entry, whose constant name contains both idempotency
and key in any case, such as `Idempotency-Key` or `X-Idempotency-Key`. A
name built at run time, such as `http.CanonicalHeaderKey(name)`, is not
read.

## Decisions

- PUT and DELETE are idempotent by HTTP semantics (RFC 9110, section 9.2.2)
  and are not reported.
- Only requests built in the same function are followed; a request built in
  a helper, by a client library or with a variable method is not.
- A header set anywhere in the function counts, before or inside the loop.
  Whether the key stays the same across attempts is
  `idempotency-key-per-attempt`'s concern.
- A key set in a helper is not seen, and a server that deduplicates by a
  business identifier in the body makes a keyless retry safe. Both are why
  the rule is opt-in rather than suspicious.
- The ticket's configured mutation-client methods are not covered: no
  corpus client exposes a hand-written mutation retry, so there is nothing to
  configure yet. An option can be added when one appears.
- Test files are excluded.

## Sources

- RFC 9110, section 9.2.2: PUT and DELETE are idempotent, POST and PATCH
  are not.
- IETF draft "The Idempotency-Key HTTP Header Field": the client sends the
  same key with every retry of one operation.
- AWS Builders' Library, "Making retries safe with idempotent APIs".

## Fixture

`internal/rulecatalog/retry_idempotency_test.go`.

Positives: a request built in the loop with `http.MethodPost` and a
`Content-Type` header; a `"PATCH"` request built before the loop, retried
with `continue`; `http.Client.Post`; and `http.PostForm`; plus `http.Post` in the near-miss
fixture, which no key covers.

Near misses: an `Idempotency-Key` set by `Set`; an `X-Idempotency-Key` named
by a constant and assigned by index; PUT; a variable method; a request from
a helper; a POST request that is not the retried call's argument; `GET`;
a request literal; a request derived by `WithContext`, as a local and
inline; and a keyless loop in a `_test.go` file.

## Fix

No fix is offered. Where the key comes from depends on the operation: a new
one per operation, or one the caller already stores.

## False-Positive Boundary

A report is a hand-written retry of a POST or PATCH with no idempotency header
in sight. It is not a defect when the server deduplicates by another field or
when a helper sets the header.

## Frequency, Cost, And Dogfood

A read-only run over the 10 application modules in the monorepo and all 253
golib modules found no reports. Our carrier clients that send keys, such as
the Porterbuddy order client, set the header from a key the caller stores,
and they do not retry by hand; go-http-client sets the header before its own
retries. The rule is preventive.

The module load errors are the same as in the `unbounded-retry` record, and
no module that failed to load has a retry loop.

## Preset

The rule joins `restriction`: a keyless retry can be safe when the server
deduplicates by another field.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits files, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
