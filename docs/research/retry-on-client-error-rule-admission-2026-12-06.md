# Retry On Client Error Rule Admission, 2026-12-06

## Problem

A 4xx response other than 408, 425 or 429 says the request itself is wrong:
a validation error, a missing resource or a conflict. Sending the same
request again fails the same way, spends the remaining attempts and the
server's capacity, and delays the real error. This is the status-based half
of DEVELOP-6605's permanent-error candidate. The classification half waits
for DEVELOP-6367; see its record.

## Existing Coverage

`unbounded-retry` and `retry-without-backoff` look at the bound and the
delay of a retry loop, not at what it retries. Nothing reports a retried
4xx.

## Contract

The rule `retry-on-client-error` uses the retry loop that `unbounded-retry`
defines. It follows the loop body from the attempt as if the attempt
returned a nil error and a status of 400, 404 or 422, in that order,
and reports the retried call with the first status that reaches the next
attempt, through a `continue` of the loop or the end of the body, while
the loop condition can still hold.

A status is the `StatusCode` field of the attempt's `http.Response`, or of
a local declared in the loop body from it, an integer result of the
retried call whose name contains status, or a local declared in the loop
body and assigned once from one of them. A response read before the
attempt, for example when the matched attempt is a later `Decode`, is not
followed, and an integer named only `code`, such as an exit code, is not a
status.

- Conditions are evaluated over the status, the error, the response, `nil`
  and constants, with `&&`, `||`, `!`, comparisons and integer `+`, `-` and
  `/`. The response is not `nil`, since the error is. `errors.Is` and `errors.As` on the
  nil error are false.
- A condition the rule cannot evaluate that reads the response, the status,
  the error or a local derived from them, such as a classification helper,
  a lookup table or `retry := shouldRetry(response)`, stops the rule from
  reporting the loop.
- A condition independent of the attempt, such as an attempt counter, is
  followed both ways; if either way retries, the loop retries that status.
- So do inner loops, type switches, `goto`, labeled branches other than a
  `continue` of the retry loop, assigning the response, the status or the
  error again, and more than 256 statements of branching.
- `switch` statements with or without a tag and `select` statements are
  followed: a `select` may take any case.

## Decisions

- Only the sample statuses are tried. 408, 425 and 429 are transient by
  definition, a 401 may be retried after refreshing credentials, and a 409
  may be retried after refreshing a version for optimistic concurrency, so
  they are not samples.
- A loop that succeeds only on `status < 400` and retries everything else is
  reported, as is one that continues on `status >= 400`.
- A loop bounded by an attempt counter is still reported: it retries a
  permanent failure until the counter runs out.
- A retry decision made in a helper, such as a lookup that returns a retry
  flag, is not followed.
- Test files are excluded.

## Sources

- RFC 9110, section 15.5: 4xx status codes mean the client seems to have
  erred.
- RFC 9110, section 15.5.9, RFC 8470 and RFC 6585: 408, 425 and
  429 invite a later retry.
- AWS Builders' Library, "Timeouts, retries, and backoff with jitter":
  retry only errors that a retry can fix.

## Fixture

`internal/rulecatalog/retry_client_error_test.go`.

Positives: success only on `StatusCode < 400` with a sleep; `continue` on
`StatusCode >= 400` after an error check; success only on `status == 200`
from a helper result with a counter exit; a tag `switch` whose `default`
continues and whose 429 and 503 case continues a labeled loop; a local
`code` from `StatusCode` tested with division, negation and addition; an
unbounded loop with a `select` on `ctx.Done()`; a named `statusCode` result;
a loop that returns on 400 and 404 and so retries 422; and a loop whose
`errors.Is` cancellation checks are false for the nil error of a 4xx
response.

Near misses: success below 500 except 429; a carrier's shape that returns on any
status but 429; a classification helper; a tagless `switch` that continues only
on 5xx and 429; a tag `switch` whose `default` breaks out of it; a case computed
by a helper; a loop without a status; the response, the status in an `if` init,
and the status by `++` written again; an inner loop; a `goto`; a loop condition
`status < 400`; a nil-response `continue` followed by a return below 500 except
429; a lookup table of retryable statuses; `retry := shouldRetry(response)`; a
4xx check on a response read before a later `Decode` attempt; an integer named
`exitCode`; a remainder of the status; a `panic` on 4xx inside a labeled block;
a `break` on 4xx; cases on parameters followed by the sample statuses; an `else
if` that returns through a `default` case; a `switch` init that writes the
status; ten sequential counter branches; and a retried 4xx in a `_test.go` file.

## Fix

No fix is offered. Which statuses to retry is the caller's decision.

## False-Positive Boundary

A report is wrong when a 4xx is expected to change on a retry, such as a 404
for a resource another system is still creating. Such a loop deserves a
comment, and a project that relies on it does not enable this opt-in rule.

## Frequency, Cost, And Dogfood

A read-only run over the 10 application modules in the monorepo and all 253
golib modules found no reports. A search of every hand-written loop that
compares a status code found that the status-based retries stop on everything
but 5xx and 429: a carrier tracking client, the Confluent schema registry
provider and the go-service reference dependency.

Two adapters in an application decide retries in a helper, which the rule does
not follow: a platform reference resolver retries every non-2xx lookup, and a
payment gateway retries every non-2xx response, 4xx included. Both are bounded
by a delay schedule. Whether a 404 there means a resource that is not created
yet is not established, so they are recorded as open questions rather than
defects.

The module load errors are the same as in the `unbounded-retry` record, and
no module that failed to load has a retry loop.

The simulation visits at most 256 statements per sample status for each
retry loop, so its cost is bounded.

## Preset

The rule joins `restriction`. A retried 4xx can be deliberate, such as for
eventual consistency, so a project that wants permanent failures returned
at once opts in.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits files, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
