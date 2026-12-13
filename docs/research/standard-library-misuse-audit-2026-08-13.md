# Standard-Library Misuse Audit, 2026-08-13

## Scope And Authorities

This audit closes the Glippy v0.2 expansion request for `context`, `errors`,
`time`, HTTP, and atomic APIs. It inspected Go 1.26.5 source and documentation,
the standard vet analyzer catalog, Staticcheck at
`d69e7ee19e2d79b721aa696626cea310c807dd3e`, and Clippy at
`9a73ad846274efca140b1d2ea316b830fa1fb8de`. The supported Glippy source
versions are Go 1.25 and 1.26; supported runtime targets are macOS and Linux on
amd64 and arm64.

## Decisions

| Area | Capability | Decision | Reason |
| --- | --- | --- | --- |
| context | inappropriate `WithValue` keys | Retain `context-key` | Typed identity proves the standard API and the existing opt-in rule covers collision and panic hazards beyond default vet. |
| context | lost cancellation | Retain `context-cancel-leak` | The adapted lost-cancel semantics are already integrated through shared CFG scheduling and deterministic Glippy policy. |
| context | nil context arguments | Retain `nil-context` | Direct nil values violate the package contract; the rule checks every exact `context.Context` parameter and excludes tests by default from measured noise. |
| errors | reversed `errors.Is` arguments | Retain `errors-is-arguments` | Typed argument roles expose a common silent false result that default vet does not report. |
| errors | invalid `errors.As` targets | Retain adapted `errors-as-target` | The standard `errorsas` analyzer is authoritative and Glippy adds cohesive configuration, suppressions, baselines, and reporting without reimplementation. |
| time | bare duration literals | Retain `time-duration-unit` | Selected waiting APIs interpret literals as nanoseconds; the suspicious group avoids guessing that every literal is accidental. |
| time | transposed reference layout | Retain adapted `time-layout` | The standard `timeformat` analyzer provides the authoritative diagnostic and suggestion. |
| time | `time.Tick` leaks | Reject for v0.2 | Since Go 1.23 the garbage collector can recover unreferenced tickers. Both supported source versions are newer, so the historic SA1015 defect no longer applies. |
| time | pre-Go-1.23 timer reset/drain patterns | Reject for v0.2 | The supported source versions use the newer timer-channel contract. A rule would be a targeted migration for unsupported source versions, not current correctness. |
| HTTP | response used before error check | Retain adapted `http-response-before-error` | The standard `httpresponse` analyzer catches the proven nil-response dereference pattern. |
| HTTP | local values with `Close() error` | Retain `resource-not-closed` | The conservative general ownership rule covers direct call results whose own static type has `Close() error`; `*http.Response` itself does not satisfy that contract. |
| HTTP | direct response-body ownership | Admit `http-response-body-not-closed` | The CFG rule recognizes exact package and Client acquisitions after a successful error guard, distinguishes body consumption from closer-typed ownership transfer, and reports partial cleanup and reassignment. |
| HTTP | noncanonical direct header keys | Admit `http-canonical-header-key` | Constant direct map access bypasses method canonicalization; public fixes and Staticcheck SA1008 establish the defect and exception boundary. |
| HTTP | interprocedural response-body ownership | Partly admitted 2026-12-13 | Returned responses, body and response helpers, and `*http.Transport` RoundTrip are followed through effect facts; interface RoundTrip, dynamic calls and body replacement stay boundaries, see the dated section below. |
| atomic | update result assigned back through the same pointer | Retain adapted `atomic-update-assignment` | The standard atomic analyzer proves the second non-atomic write and resulting race hazard. |
| atomic | 64-bit alignment on 32-bit targets | Defer outside v0.2 support | Staticcheck SA1027 is target-sensitive and applies to 32-bit architectures, while Glippy v0.2 supports amd64 and arm64 runtimes only. Revisit if 32-bit analysis targets are admitted. |
| atomic | typed wrapper analogues | Reject as currently redundant | `atomic.Int64`, `atomic.Uint64`, and related wrapper methods return scalar values, so the legacy pointer double-write shape does not type-check as an assignment back to the wrapper. Other ignored-return patterns can be intentional. |

## Cohesive Boundary

The admitted surface uses object or named-type identity rather than import
spelling, excludes generated files by default, and does not add layout rules.
Standard analyzers remain adapted where they already own the semantics. Native
rules exist only for broader argument positions, narrower false-positive
contracts, or capabilities absent from the standard analyzer set.

No additional automatic fix was admitted. Context selection, duration units,
resource ownership, raw header-map semantics, and atomic synchronization intent
cannot be chosen safely from syntax alone.

## Revisit Triggers

Revisit when a supported Go release changes one of these API contracts, when
Glippy adds 32-bit runtime or analysis support, or when dogfood supplies a
repeatable HTTP ownership defect that package facts can prove without guessing
transfer semantics.

## 2026-12-13 Interprocedural Response-Body Ownership

The deferred row is now partly admitted to
`http-response-body-not-closed`. Two of its four shapes were already
closed before this change. A function that returns a response it
acquired is followed through the owned-response fact since 2026-12-07,
and a helper that receives `Body` as an `io.ReadCloser` and closes it on
every path completes the obligation through the parameter-effect fact.

Helpers that receive the `*http.Response` itself are now followed too.
The parameter-effect fact of a `*http.Response` parameter records what
the helper does to the body: `Body.Close`, including a deferred one, or
a helper that closes or takes over the body on every path ends it, while
reads of `Body`, other fields, and the `Cookies`, `Location` and
`ProtoAtLeast` methods borrow it. Any other use makes the fact unknown,
so the caller treats the call as a hand-off. That covers replacing or
aliasing `Body`, copying the response, taking its address, other methods
such as `Write`, which closes the body on some paths only, and passing
the response to a parameter of another type.

The caller completes its obligation only when the helper closes or hands
on the body on every normally returning path. A helper that only borrows
on every path leaves the obligation open, so the caller is reported. A
helper that closes on some paths only is not trusted either way: a
status check that closes the body before returning an error is common,
and treating it as a borrow would report the caller's correct error
return.

The RoundTrip method declared on `*http.Transport` is now an
acquisition, with the same contract as `Client.Do`. A middleware or
custom transport is followed only through the owned-response fact, so a
RoundTrip that returns its `*http.Transport` base's result is followed
and one that builds a fresh response is not. RoundTrip through an
`http.RoundTripper` interface stays untracked. The contract asks the
caller to close the body, but a test double or a fresh response may
stand behind the interface, and nothing at the call site tells them
apart.

While adding fixtures, a body passed to a variadic helper that closes
its arguments in a range loop was reported. The parameter-effect fact
does not follow the elements of a slice, so it records such a helper as
a borrow. A body passed into a variadic parameter is now judged by its
element type alone, as an unknown helper is. The no-op variadic helper
that the original fixture reported is now a hand-off.

Two shapes stay boundaries. Responses from function values and other
dynamic calls are not tracked, and a body replaced in place is not
followed, because nothing proves that the replacement closes the
original body.
