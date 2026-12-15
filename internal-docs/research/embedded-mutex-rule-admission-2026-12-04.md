# Embedded Mutex Rule Admission, 2026-12-04

## Defect

Embedding a mutex makes the locking protocol part of the type's API:

```go
type Queue struct {
	sync.Mutex
	jobs []Job
}
```

`Lock`, `Unlock`, and `TryLock` are promoted into `Queue`'s method set, so
any caller can take the queue's lock and block its workers. A pointer field
such as `mu *sync.Mutex` is rarely needed, because the zero-value mutex is
ready to use; it lets copies share one lock and leaves a nil mutex that
panics on first use. The Uber Go Style Guide's
[Zero-value Mutexes are Valid](https://github.com/uber-go/guide/blob/master/style.md#zero-value-mutexes-are-valid)
and [100 Go Mistakes #10](https://100go.co/#not-being-aware-of-the-possible-problems-with-type-embedding-10)
state both halves. The [expert guidance survey](go-expert-guidance-2026-12-04.md)
ranks it 12th.

## Existing Coverage

The compiler accepts both shapes, and `go vet` `copylocks` reports only
copies of a lock. Staticcheck has no check for them. No Glippy rule covers
them.

## Contract

The rule visits each struct type and reports, at the field's type:

- an embedded `sync.Mutex` or `sync.RWMutex`, by value or pointer, directly
  or through an alias, with message key `embedded-mutex`; and
- a named field of type `*sync.Mutex` or `*sync.RWMutex`, directly or through
  an alias, with message key `pointer-to-mutex`.

A field line that declares several names reports once.

## Near Misses

These do not report, and each has a fixture: named value mutex fields,
`sync.Once`, an embedded `sync.WaitGroup`, `sync.Locker`, a local type named
`Mutex` embedded by value or pointer, a defined type `type ownMutex
sync.Mutex`, a struct that embeds another struct containing a mutex,
mutexes in slices, maps, parameters, and type arguments.

## False-Positive Boundary

An embedded mutex in an unexported type exposes nothing outside its package,
and a pointer field may deliberately share one lock between several values.
Both are reported, because the guidance applies to them too, and need a
reasoned suppression when intended. The rule stays in the opt-in `pedantic`
preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `sync` through renamed imports and aliases.
It visits struct types only, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Renaming an embedded field changes every promoted `Lock`
and `Unlock` call, including callers in other packages.

## Frequency, Cost, And Dogfood

A read-only run over every module under the application monorepo's `apps`
and the local `go-*` checkouts reported 2 production fields in the monorepo
and 3 in golib, plus 2 in golib tests. The survey's estimate was 1 / 5
embedded and 2 / 0 pointer fields.

- go-queue's exported `Queue` and `Ring` embed `sync.Mutex`, so callers can
  lock a queue. That is the defect the guidance describes, filed as
  DEVELOP-6507.
- go-telemetry embeds `sync.Mutex` in an unexported package variable. A real
  instance with no exposure.
- application A's legacy migration planner holds `plannedMu` and `existingMu`
  as `*sync.Mutex`, allocated in its constructor and reset together with the
  maps they guard. A real instance; no defect was traced.

Each struct type costs one type lookup per field. The focused benchmark is
`BenchmarkEmbeddedMutexPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the pedantic preset and does not change the
default preset or any existing rule, so it is a minor change.
