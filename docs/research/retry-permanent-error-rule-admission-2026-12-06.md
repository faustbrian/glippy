# Retry Permanent Error Rule Deferral, 2026-12-06

## Candidate

DEVELOP-6605 proposed a rule for retries of errors that cannot succeed on a
retry: validation errors, 4xx responses other than 408, 425 and 429, and
errors that the carrier-call classification of DEVELOP-6367 marks permanent.
Retrying them wastes capacity and delays the real error.

## Decision

Deferred until DEVELOP-6367 lands. The ticket allows this: the candidate
depends on a classification that does not exist yet.

- Without DEVELOP-6367 there is no shared way to tell a permanent error from
  a transient one. Each adapter uses its own sentinels and status mapping,
  so a rule would have to guess from names, and guessing reports code that
  is not wrong.
- DEVELOP-6367 is Deferred. Its closed classification, retryable, permanent
  or outcome unknown, read back through wrapping, is exactly what this rule
  needs: a retry loop whose failure path continues on an error classified as
  permanent.
- The one shape that does not need the classification, a retry on any status
  of 400 or more, did not occur in the corpus. The status-based retry loops
  there, such as the UPS tracking client, retry only 429 and transport
  errors.

## Evidence

The production retry loops that the `retry-without-backoff` corpus run
reported over the 10 application modules in the monorepo and all 253 golib
modules already stop on permanent errors: they return when
`postgres.IsRetryable`, a deadlock or serialization check, a dataset race
check, a storage conflict check, a status other than 429, or a reconnect
check says the error is not transient. No retry of a 4xx or a validation error was found.

## Revisit

When DEVELOP-6367 ships its classification package, add a rule that reports
a retry loop whose failure path continues without consulting it, or after it
returned permanent, in the packages configured for it. Until then, this
candidate keeps DEVELOP-6605 open, blocked by DEVELOP-6367.
