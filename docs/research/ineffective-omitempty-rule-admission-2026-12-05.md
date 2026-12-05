# Ineffective Omitempty Rule Admission, 2026-12-05

## Decision

Rejected. The `modernize` rule's `omitzero` analyzer already reports every
case the candidate targets.

## Candidate

`omitempty` on a field whose type is `time.Time` or another struct never
omits anything, because `encoding/json` treats only false, 0, a nil pointer or
interface, and an empty array, slice, map or string as empty. A zero time is
sent as `0001-01-01T00:00:00Z` while the tag says it will not be. The
candidate came from DEVELOP-6615.

## Existing Coverage

The `omitzero` analyzer that `modernize` adapts from golang.org/x/tools
v0.53.0 checks every struct field with a `json` tag containing `omitempty`
whose type's underlying type is a struct. That includes `time.Time`, other
named struct types and named types whose underlying type is a struct, which
the ticket listed as possible gaps. It runs in every file whose Go version is
1.24 or later, and Glippy supports Go 1.25 and later, so the version gate
never applies. It skips packages that mention `+kubebuilder:`, whose
generators give `omitzero` their own meaning, which is deliberate.

The only shape `omitzero` leaves out is `omitempty` on a fixed-length array
type, which is empty only when its length is zero.

## Evidence

A read-only run of `modernize` over the 12 application monorepo modules, the
139 golib modules and Glippy reported 15 `omitzero` findings, in
`go-idempotency`, `go-queue-control-plane`, `go-authorization`,
`go-analysis`, `go-http-client`, `go-feature-flags` and Glippy's own
`internal/report`. A search of the same code for `omitempty` on fields of fixed-length
array type found none.

## Recommendation

Projects that want this check enable `modernize`, which is in the
`migration` preset, or its findings for `omitzero`. A separate rule would
duplicate those findings, and the remaining array case has no occurrences.
