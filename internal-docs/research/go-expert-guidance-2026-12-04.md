# Go Expert Guidance Survey, 2026-12-04

## Goal

The [strict rules survey](strict-rules-survey-2026-12-03.md) mined other
tools for checks. This survey mines people: the guidance experienced Go
developers and the Go team have written down. It records which guidelines a
linter can enforce, what already enforces them, how often our code breaks
them, and where the sources disagree. It ends with a ranked shortlist. It
implements nothing; each shortlisted check still needs its own admission
record under the [roadmap's admission bar](../../docs/rule-roadmap.md#admission-evidence).

Basics that `go vet` or the compiler already reject are listed only when a
source states them, so the coverage column is complete. The catalog spends its
detail on guidance no tool enforces yet.

## Sources

Every guideline cites the page it came from. Pages were read in full, and the
anchors were checked against the page markup where the page has them.

- Go team: [Go Proverbs](https://go-proverbs.github.io/),
  [Effective Go](https://go.dev/doc/effective_go),
  [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments) (CRC),
  [Go Wiki: Common Mistakes](https://go.dev/wiki/CommonMistakes), and the blog
  posts [Working with Errors in Go 1.13](https://go.dev/blog/go1.13-errors),
  [Go Concurrency Patterns: Context](https://go.dev/blog/context),
  [Contexts and structs](https://go.dev/blog/context-and-structs),
  [When To Use Generics](https://go.dev/blog/when-generics),
  [Keeping Your Modules Compatible](https://go.dev/blog/module-compatibility),
  [Pipelines and cancellation](https://go.dev/blog/pipelines),
  [Errors are values](https://go.dev/blog/errors-are-values), and the
  [Go 1.25 release notes](https://go.dev/doc/go1.25#container-aware-gomaxprocs).
- Style guides: the
  [Uber Go Style Guide](https://github.com/uber-go/guide/blob/master/style.md)
  and the Google Go Style Guide
  ([guide](https://google.github.io/styleguide/go/guide),
  [decisions](https://google.github.io/styleguide/go/decisions),
  [best practices](https://google.github.io/styleguide/go/best-practices)).
- Practitioners: Dave Cheney's
  [Practical Go](https://dave.cheney.net/practical-go/presentations/qcon-china.html)
  and the posts
  [Don't just check errors, handle them gracefully](https://dave.cheney.net/2016/04/27/dont-just-check-errors-handle-them-gracefully),
  [Never start a goroutine without knowing how it will stop](https://dave.cheney.net/2016/12/22/never-start-a-goroutine-without-knowing-how-it-will-stop)
  and [Curious channels](https://dave.cheney.net/2013/04/30/curious-channels);
  Peter Bourgon's
  [Go best practices, six years in](https://peter.bourgon.org/go-best-practices-2016/)
  and [Go for industrial programming](https://peter.bourgon.org/go-for-industrial-programming/);
  Mat Ryer's
  [How I write HTTP services in Go after 13 years](https://grafana.com/blog/2024/02/09/how-i-write-http-services-in-go-after-13-years/);
  Steve Francia's (spf13)
  [7 common mistakes in Go](https://spf13.com/presentation/7-common-mistakes-in-go-2015),
  [7 biggest mistakes in Go](https://spf13.com/presentation/7-biggest-mistakes-in-go),
  and his playbook [spf13/go-skills](https://github.com/spf13/go-skills) at
  commit `383c2f8` (see [spf13 go-skills](#spf13-go-skills));
  Teiva Harsanyi's [100 Go Mistakes](https://100go.co/) summary site; and
  Ardan Labs, through the
  [gotraining guidelines](https://github.com/ardanlabs/gotraining/blob/master/topics/go/README.md)
  and blog posts on
  [interface pollution](https://www.ardanlabs.com/blog/2016/10/avoid-interface-pollution.html),
  [logging](https://www.ardanlabs.com/blog/2017/05/design-philosophy-on-logging.html),
  [data semantics](https://www.ardanlabs.com/blog/2017/06/design-philosophy-on-data-and-semantics.html)
  and [thread pooling](https://www.ardanlabs.com/blog/2013/05/thread-pooling-in-go-programming.html).

Not read: the 2018 Medium version of Mat Ryer's post (it returned HTTP 403;
the 2024 Grafana post replaces it) and Bryan Mills's GopherCon 2018 talk
"Rethinking Classical Concurrency Patterns", which has no readable transcript.
Neither is cited.

The ticket attributes "channels before mutexes, no static worker pools" to
spf13, and that attribution is correct. The first version of this survey
missed it: the source is his
[go-skills](https://github.com/spf13/go-skills) playbook, not his talks. The
[README](https://github.com/spf13/go-skills/blob/383c2f8/README.md)'s "A
course correction" says "Channels before mutexes. Pass data over a channel
where you can; keep the mutex for guarding state. No static worker pools."
[`go/SKILL.md`](https://github.com/spf13/go-skills/blob/383c2f8/go/SKILL.md)
("Concurrency Patterns") names "Heavy, static Worker Pools" as the
anti-pattern and bounds concurrency with `errgroup` and `SetLimit`: "Don't
hand-roll a semaphore channel or a rigid worker pool when this exists".
DEVELOP-6422 adopts
the rule as our concurrency policy. His 2015 talks are neutral ("Consumers
can use channels or mutexes"); the playbook is the later and more specific
position. The Go team's
[`x/sync/semaphore` worker pool example](https://pkg.go.dev/golang.org/x/sync/semaphore)
agrees: it "mimics a typical “worker pool” pattern, but without the need to
explicitly shut down idle workers".

## Coverage Baseline

Coverage uses the [strict rules survey baseline](strict-rules-survey-2026-12-03.md#coverage-baseline):
Glippy's catalog in [lint rules](../../docs/lint-rules.md) including the policy group,
`go vet` with every analyzer except `fieldalignment` and `shadow`,
Staticcheck's defaults, and the application monorepo's golangci-lint floor
(`tools/go/golangci.yml` on `origin/main`). Two facts matter more here than in
that survey:

- Staticcheck's default set leaves out ST1000, ST1003, ST1016, and
  ST1020 through ST1022, so package comments, initialism and `ALL_CAPS`
  naming, and comment forms are not enforced. ST1001 (dot imports), ST1005
  (error strings), ST1006 (`self` and `this` receivers), and ST1012 (error
  variable names) are.
- The `modernize` suite runs in applications A, B, C and D only. Its [`any`,
  `forvar`, `stringsbuilder`, and `testingcontext`
  analyzers](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize)
  cover several guidelines below in those four applications.

Glippy's formatter preserves numeric literal spelling
([formatter rules](../../docs/formatter-rules.md#preserved-source-choices)) and
replaces gofumpt, so gofumpt's `0o` octal rewrite no longer runs anywhere a
repository has migrated.

Planned work counts as coverage: DEVELOP-6422 (the strict rule shortlist plus
`static-worker-pool`, `mutex-as-queue`, and the
`lifecycle/unbounded-goroutine-fanout` change), DEVELOP-6386 (the
[clippy catch-up](clippy-catch-up-2026-12-03.md)), DEVELOP-6365 through
6367, and, for the [spf13 go-skills](#spf13-go-skills) section, DEVELOP-6489
(this survey's own ranked shortlist).

## Method

Hits were estimated read-only with a throwaway `go/parser` walker and `rg`,
without type information:

- the application monorepo's `apps` tree at `origin/main` `34d19cd7f0`
  (4,817 Go files), extracted with `git archive`; and
- the local checkouts under `~/Developer/golib` (13,288 Go files, including
  Glippy and go-analysis).

Vendor, `testdata`, and generated files were excluded. "Prod" means non-test
files; counts read "monorepo prod / golib prod", with test counts named when
they matter. A syntactic matcher broader than the rule gives an upper bound, and
one narrower gives a lower bound; rows say which. Hits were sampled and read by
hand where the row says so.

Tiers use Glippy's names: syntax, types, CFG, SSA, and facts
(interprocedural). "Judgment" means no static shape separates the defect from
correct code.

## Catalog

### Concurrency and goroutines

| Guideline | Sources | Tier | Coverage | Hits and false positives |
| --- | --- | --- | --- | --- |
| Size parallelism from `runtime.GOMAXPROCS(0)`, not `runtime.NumCPU()` | [Effective Go](https://go.dev/doc/effective_go#parallel) ("if we want to honor the user's resource request"); since Go 1.25, GOMAXPROCS follows the cgroup CPU limit and NumCPU does not ([Go 1.25](https://go.dev/doc/go1.25#container-aware-gomaxprocs)) | types | None | 0 / 5 calls. Two size work: `go-queue`'s default worker count and `go-transactional-outbox`'s relay worker default, which under a Kubernetes CPU limit start one worker per node CPU. The other three are false positives for a sizing rule: two verkle-tree checks compare a configured `MaxWorkers` limit against `NumCPU`, and a benchmark command records the CPU count as a metric. The rule must limit itself to values that reach worker counts, buffer sizes, or loop bounds |
| Every goroutine needs a known exit and a way to wait for it | [CRC](https://go.dev/wiki/CodeReviewComments#goroutine-lifetimes); [Uber](https://github.com/uber-go/guide/blob/master/style.md#dont-fire-and-forget-goroutines); [Google](https://google.github.io/styleguide/go/decisions#goroutine-lifetimes); [Cheney](https://dave.cheney.net/2016/12/22/never-start-a-goroutine-without-knowing-how-it-will-stop); [Bourgon](https://peter.bourgon.org/go-for-industrial-programming/) | facts, judgment | Policy `lifecycle/no-constructor-goroutine`, `lifecycle/no-global-goroutine`; strict survey `abandoned-unbuffered-send` | Judgment beyond those shapes |
| No goroutines in `init` | [Uber](https://github.com/uber-go/guide/blob/master/style.md#no-goroutines-in-init) | syntax | Policy `lifecycle/no-init`, which reports every `init`; `lifecycle/no-global-goroutine` follows only package-level variable initializers | Covered, except in packages exempted through `init-packages` |
| Bound goroutine creation | [Effective Go](https://go.dev/doc/effective_go#channels); [pipelines](https://go.dev/blog/pipelines#bounded-parallelism) | types | Policy `lifecycle/unbounded-goroutine-fanout` | Covered |
| Prefer synchronous APIs; leave concurrency to the caller | [CRC](https://go.dev/wiki/CodeReviewComments#synchronous-functions); [Google](https://google.github.io/styleguide/go/decisions#synchronous-functions); [Cheney](https://dave.cheney.net/practical-go/presentations/qcon-china.html) | judgment | None | Not enforceable: returning a channel is sometimes the API |
| Channel buffers are zero or one; larger sizes need a reason | [Uber](https://github.com/uber-go/guide/blob/master/style.md#channel-size-is-one-or-none); [gotraining](https://github.com/ardanlabs/gotraining/blob/master/topics/go/README.md); [100 Go Mistakes #67](https://100go.co/#being-puzzled-about-channel-size-67) | syntax | None | 0 / 16 literal sizes above one and 12 / 65 computed sizes in prod; 113 / 493 literal in tests. Google is silent; the pipelines post and Cheney size result channels to the work (see Conflicts). Not shortlisted |
| Channel parameters declare a direction | [Google](https://google.github.io/styleguide/go/best-practices#channel-direction) | SSA | None | 0 / 4 bidirectional prod parameters, upper bound until SSA shows one-way use |
| Close the outbound channel after the last send; one coordinator closes a shared channel | [pipelines](https://go.dev/blog/pipelines#fan-out-fan-in) | SSA, facts | Glippy `channel-used-after-close` for sends after close | Partly covered; ownership of `close` is judgment |
| `wg.Add` before `go` | [pipelines](https://go.dev/blog/pipelines#fan-out-fan-in); [100 Go Mistakes #71](https://100go.co/) | CFG | `go vet` `waitgroup`; Glippy `waitgroup-misuse` | Covered |
| No `t.Fatal` from a test's goroutine | [Google](https://google.github.io/styleguide/go/best-practices#dont-call-tfatal-from-separate-goroutines) | types | `go vet` `testinggoroutine`; Glippy `testing-goroutine-call` | Covered |
| Do not embed a mutex or hold it by pointer | [Uber](https://github.com/uber-go/guide/blob/master/style.md#zero-value-mutexes-are-valid); [100 Go Mistakes #10](https://100go.co/#not-being-aware-of-the-possible-problems-with-type-embedding-10) | syntax | None | Embedded: 1 / 5 prod. Pointer fields: 2 / 0. Real instances; harm comes when an exported type's method set gains `Lock`, which none sampled did. Medium false positives |
| Do not copy values whose methods use pointer receivers, such as `sync.Mutex` and `bytes.Buffer` | [CRC](https://go.dev/wiki/CodeReviewComments#copying); [Google](https://google.github.io/styleguide/go/decisions#copying) | types | `go vet` `copylocks` and Glippy `copied-lock` for locks; `strings.Builder` panics on copy at run time | `bytes.Buffer` copies not prototyped; needs types |
| Raw `sync/atomic` on plain integers is easy to misuse | [Uber](https://github.com/uber-go/guide/blob/master/style.md#use-gouberorgatomic) | types | Strict survey `mixed-atomic-access`; `modernize` `atomictypes` in four applications | Planned |
| Use `chan struct{}` and `close` for signals; set a closed channel to nil in a `select` so the loop does not spin | [Cheney](https://dave.cheney.net/2013/04/30/curious-channels); [100 Go Mistakes #65, #66](https://100go.co/#not-using-nil-channels-66) | SSA | None. Glippy `busy-select-loop` reports a nearby shape, a conditionless `for` around a `select` with `default` | Not prototyped |
| Data shared by handler closures is read-only or locked | [Ryer](https://grafana.com/blog/2024/02/09/how-i-write-http-services-in-go-after-13-years/) | SSA, facts | None | Judgment; the race detector is the better tool, as the strict survey found for captured writes |
| Avoid static worker pools; pass data over channels before reaching for a mutex | spf13 go-skills [README](https://github.com/spf13/go-skills/blob/383c2f8/README.md) and [`go/SKILL.md`](https://github.com/spf13/go-skills/blob/383c2f8/go/SKILL.md) ("Concurrency Patterns"), adopted as team policy in DEVELOP-6422; see Conflicts | syntax, SSA | DEVELOP-6422 `static-worker-pool`, `mutex-as-queue` | Planned |

### Context

| Guideline | Sources | Tier | Coverage | Hits and false positives |
| --- | --- | --- | --- | --- |
| `context.Context` is the first parameter | [CRC](https://go.dev/wiki/CodeReviewComments#contexts); [context post](https://go.dev/blog/context#conclusion); [Google](https://google.github.io/styleguide/go/decisions#contexts); [Bourgon](https://peter.bourgon.org/go-for-industrial-programming/) | syntax | None. Policy `context/blocking-api-context` checks only that configured symbols take a context | 3 / 74 prod, excluding functions whose first parameter is `*testing.T`, `testing.TB`, or `*testing.B`. Sampled: instrumentation or client receivers placed first, and two functions taking two contexts. Low false positives; the two-context case needs an exemption |
| No `Context` struct fields | [CRC](https://go.dev/wiki/CodeReviewComments#contexts); [Contexts and structs](https://go.dev/blog/context-and-structs#prefer-contexts-passed-as-arguments); [Google](https://google.github.io/styleguide/go/best-practices#option-structure) | types | Policy `context/no-stored-context` | Covered |
| Root contexts only in `main`, `init`, and tests | [context post](https://go.dev/blog/context#derived-contexts); [CRC](https://go.dev/wiki/CodeReviewComments#contexts) | types | Glippy `context-background`, `context-todo` (restriction); policy `context/no-background` | Covered |
| Tests use `t.Context()` instead of `context.Background()` | [Google](https://google.github.io/styleguide/go/decisions#contexts) | types | `modernize` `testingcontext` rewrites only `context.WithCancel(context.Background())` with an otherwise unused cancel, in four applications. `context-background` skips tests unless `include-tests` is set | 17,173 / 27,795 calls in test files by `rg`; 6,983 already use `t.Context()`. Real instances. A fix is unsafe where the context is used inside `t.Cleanup`, because `t.Context()` is canceled before cleanup runs |
| Unexported key types for context values | [context post](https://go.dev/blog/context#package-userip) | types | Glippy `context-key`; Staticcheck SA1029 | Covered |
| Call the cancel function | [context post](https://go.dev/blog/context#derived-contexts) | CFG | `go vet` `lostcancel`; Glippy `context-cancel-leak` | Covered |
| No dependencies such as loggers or database handles in `context.Value` | [Bourgon](https://peter.bourgon.org/go-for-industrial-programming/) | types | None | Judgment: the value types are application-defined |

### Errors

| Guideline | Sources | Tier | Coverage | Hits and false positives |
| --- | --- | --- | --- | --- |
| Handle an error once: do not log it and also return it | [Uber](https://github.com/uber-go/guide/blob/master/style.md#handle-errors-once); [Google](https://google.github.io/styleguide/go/best-practices#logging-errors); [Cheney](https://dave.cheney.net/practical-go/presentations/qcon-china.html#_only_handle_an_error_once); [Ardan](https://www.ardanlabs.com/blog/2017/05/design-philosophy-on-logging.html); [100 Go Mistakes #52](https://100go.co/#handling-an-error-twice-52) | types, CFG | None | 0 / 0 for a log call taking `err` followed by a return of `err` or a wrap of it in the same `if err != nil` block; an `rg` multiline search agreed. Preventive. Low false positives with that shape |
| Do not identify errors by their message | [Google decisions](https://google.github.io/styleguide/go/decisions#test-error-semantics) and [best practices](https://google.github.io/styleguide/go/best-practices#error-structure); [Cheney](https://dave.cheney.net/2016/04/27/dont-just-check-errors-handle-them-gracefully) | types | None; `errorlint` checks `==` on errors, not `Error()` strings | Prod: 0 / 9. Every sampled prod hit matches a third-party error that has no exported type or sentinel (a Valkey oversized reply, codec "unsupported" text, Go's "inconsistent vendoring"), so prod false positives are high. Tests: 716 / 1,561, real instances where a sentinel exists |
| Use `errors.Is` and `errors.As`, not `==` or type assertions | [Go 1.13 errors](https://go.dev/blog/go1.13-errors#examining-errors-with-is-and-as); [100 Go Mistakes #50, #51](https://100go.co/#comparing-an-error-value-inaccurately-51) | types | `errorlint`; Glippy `errors-is-arguments`, `errors-as-target` | Covered |
| No "failed to", "unable to", or "couldn't" in wrap text | [Uber](https://github.com/uber-go/guide/blob/master/style.md#error-wrapping); [Google](https://google.github.io/styleguide/go/best-practices#adding-information-to-errors) | syntax | None | 0 / 0 `fmt.Errorf` calls with `%w` and those openings. Nothing to enforce today |
| Put `%w` at the end, or first for a sentinel | [Google](https://google.github.io/styleguide/go/best-practices#placement-of-w-in-errors) | syntax | None | 0 / 58 prod. Google only; Uber and the Go blog are silent. Style |
| Error strings are lowercase without trailing punctuation; error variables use `Err` | [CRC](https://go.dev/wiki/CodeReviewComments#error-strings); [Uber](https://github.com/uber-go/guide/blob/master/style.md#error-naming); [Effective Go](https://go.dev/doc/effective_go#errors) | syntax | Staticcheck ST1005, ST1012 | Covered |
| Never discard an error with `_` | [Effective Go](https://go.dev/doc/effective_go#blank_assign); [CRC](https://go.dev/wiki/CodeReviewComments#handle-errors); [Google](https://google.github.io/styleguide/go/decisions#handle-errors) | types | Glippy `blank-error-discard`, `discarded-error`. The floor's `errcheck` leaves `check-blank` off, so it does not report `_ =` | Covered |
| Exported functions return `error`, not a concrete error type | [Google](https://google.github.io/styleguide/go/decisions#returning-errors); [100 Go Mistakes #45](https://100go.co/#returning-a-nil-receiver-45) | types | Glippy `typed-nil-error-return` for the nil-pointer trap | Covered for the defect; the signature style itself is not checked |
| Do not wrap errors from internal dependencies with `%w` | [Go 1.13 errors](https://go.dev/blog/go1.13-errors#whether-to-wrap) | facts, judgment | Policy `api/backend-error-boundary`; `wrapcheck` pushes the other way | Judgment; see Conflicts |
| Avoid sentinel errors and exported error types; assert behavior | [Cheney](https://dave.cheney.net/2016/04/27/dont-just-check-errors-handle-them-gracefully) | judgment | None | Contradicted by the Go 1.13 post and the style guides. Not enforced |
| Check `Scanner.Err` and the `Flush` error of sticky writers | [Errors are values](https://go.dev/blog/errors-are-values) | CFG | Glippy `unchecked-scanner-error`, `unchecked-writer-error`, `writer-not-finalized` | Covered |
| No `panic` for ordinary errors; library panics never cross the package boundary | [CRC](https://go.dev/wiki/CodeReviewComments#dont-panic); [Effective Go](https://go.dev/doc/effective_go#recover); [Uber](https://github.com/uber-go/guide/blob/master/style.md#dont-panic); [Google](https://google.github.io/styleguide/go/best-practices#program-checks-and-panics); [Proverbs](https://go-proverbs.github.io/) | facts | Glippy `direct-panic` (restriction) | Partly covered; whether a panic can escape an exported function needs facts. See Conflicts |
| `recover` works only when called directly by the deferred function | [Effective Go](https://go.dev/doc/effective_go#recover) ("recover is only useful inside deferred functions") | syntax, types | None on the floor | 0 / 0 `recover()` calls inside a function literal that is not itself deferred; named helpers were not traced, so a lower bound. Preventive. Near zero false positives |
| `os.Exit` and `log.Fatal` only in `main` | [Uber](https://github.com/uber-go/guide/blob/master/style.md#exit-in-main); [Cheney](https://dave.cheney.net/practical-go/presentations/qcon-china.html#_never_start_a_goroutine_without_knowning_when_it_will_stop) | types | Glippy `process-exit`; policy `lifecycle/no-process-control` | Covered |
| Must helpers only at startup | [Google](https://google.github.io/styleguide/go/decisions#must-functions) | facts | Clippy catch-up `undocumented-must-call` | Planned |

### Interfaces, types, and generics

| Guideline | Sources | Tier | Coverage | Hits and false positives |
| --- | --- | --- | --- | --- |
| Interfaces belong to the consumer; return concrete types | [CRC](https://go.dev/wiki/CodeReviewComments#interfaces); [Google](https://google.github.io/styleguide/go/decisions#interfaces); [module compatibility](https://go.dev/blog/module-compatibility#working-with-interfaces); [Bourgon](https://peter.bourgon.org/go-for-industrial-programming/); [Ardan](https://www.ardanlabs.com/blog/2016/10/avoid-interface-pollution.html); [100 Go Mistakes #6, #7](https://100go.co/) | types | Policy `api/interface-placement` checks where exported interfaces are declared, for configured packages. Nothing checks return types: `ireturn` is not on the floor | Partly covered; see Conflicts |
| No pointer to an interface, map, channel, or function | [Uber](https://github.com/uber-go/guide/blob/master/style.md#pointers-to-interfaces); [CRC](https://go.dev/wiki/CodeReviewComments#pass-values); [Ardan](https://www.ardanlabs.com/blog/2017/06/design-philosophy-on-data-and-semantics.html) | types | None | 4 / 7 prod parameters for a fixed list of well-known interfaces and literal map, channel, and function types; named interfaces need types, so a lower bound. Low false positives outside decode targets |
| No `*string` parameters | [CRC](https://go.dev/wiki/CodeReviewComments#pass-values); [Google](https://google.github.io/styleguide/go/decisions#pass-values) | syntax | None | 353 / 21 prod. Our code uses `*string` for optional values, so false positives dominate. Not shortlisted |
| No pointer receivers on map, function, or channel types | [CRC](https://go.dev/wiki/CodeReviewComments#receiver-type); [Google](https://google.github.io/styleguide/go/decisions#receiver-type) | types | None | 0 / 0. Preventive |
| One receiver kind per type | [CRC](https://go.dev/wiki/CodeReviewComments#receiver-type); [Ardan](https://www.ardanlabs.com/blog/2017/06/design-philosophy-on-data-and-semantics.html) | types | Glippy `mixed-receiver-type` | Covered |
| One short receiver name per type, never `self` or `this` | [Google](https://google.github.io/styleguide/go/decisions#receiver-names); [Cheney](https://dave.cheney.net/practical-go/presentations/qcon-china.html) | syntax | Glippy `inconsistent-receiver-name`; Staticcheck ST1006 | Covered |
| Comma-ok type assertions | [Effective Go](https://go.dev/doc/effective_go#interface_conversions); [Uber](https://github.com/uber-go/guide/blob/master/style.md#handle-type-assertion-failures) | types | Strict survey `unchecked-type-assertion`; `forcetypeassert` in four applications | Planned |
| Take the interface instead of a type parameter used only to call its methods | [When To Use Generics](https://go.dev/blog/when-generics#dont-replace-interface-types-with-type-parameters) | types | None | 1 / 6 prod candidates. Sampled: a union constraint, and generic wrappers that accept a concrete result to avoid a typed-nil interface. High false positives. Not shortlisted |
| No type parameter with a single instantiation | [When To Use Generics](https://go.dev/blog/when-generics#one-simple-guideline); [Google](https://google.github.io/styleguide/go/decisions#generics) | facts | None | Needs whole-program instantiation facts; not prototyped |
| Avoid embedding in exported structs | [Uber](https://github.com/uber-go/guide/blob/master/style.md#avoid-embedding-types-in-public-structs); [100 Go Mistakes #10](https://100go.co/#not-being-aware-of-the-possible-problems-with-type-embedding-10) | syntax | None | Not prototyped; an API design choice with high expected false positives |
| `interface{}` and `any` say nothing; prefer small interfaces | [Proverbs](https://go-proverbs.github.io/); [100 Go Mistakes #8](https://100go.co/#any-says-nothing-8); [gotraining](https://github.com/ardanlabs/gotraining/blob/master/topics/go/README.md) | judgment | None | Judgment |
| Write `any`, not `interface{}` | [Google](https://google.github.io/styleguide/go/decisions#use-any) | syntax | `modernize` `any` in four applications | 0 / 12 prod empty interface literals. Formatter-sized fix |
| Exported struct fields encoded as JSON carry tags | [Uber](https://github.com/uber-go/guide/blob/master/style.md#use-field-tags-in-marshaled-structs) | types | None | 5 / 101 prod structs mixing tagged and untagged exported fields; `json:"-"` counted as a tag, which made the one sampled monorepo hit a false positive. Upper bound; needs types to limit to marshaled values |
| A `String` method must not format its own receiver with `%s` or `%v` | [Effective Go](https://go.dev/doc/effective_go#printing) | types | `go vet` `printf` | Covered |
| Methods named `Read`, `Write`, `Close`, or `String` keep the standard signatures | [Effective Go](https://go.dev/doc/effective_go#interface-names) | types | `go vet` `stdmethods`; Glippy `standard-method-signature` | Covered |
| Adding a method to an exported interface, or changing an exported signature, breaks callers | [module compatibility](https://go.dev/blog/module-compatibility#adding-to-a-function) | facts across versions | `apidiff` and `gorelease` compare releases | Out of scope for a single-revision linter |

### Packages, initialization, and global state

| Guideline | Sources | Tier | Coverage | Hits and false positives |
| --- | --- | --- | --- | --- |
| No mutable package state | [Uber](https://github.com/uber-go/guide/blob/master/style.md#avoid-mutable-globals); [Google](https://google.github.io/styleguide/go/best-practices#global-state); [Cheney](https://dave.cheney.net/practical-go/presentations/qcon-china.html#_avoid_package_level_state); [Bourgon](https://peter.bourgon.org/go-for-industrial-programming/) | types | Policy `safety/no-mutable-global` | Covered |
| Avoid `init` | [Uber](https://github.com/uber-go/guide/blob/master/style.md#avoid-init); [Bourgon](https://peter.bourgon.org/go-for-industrial-programming/); [100 Go Mistakes #3](https://100go.co/#misusing-init-functions-3) | syntax | Policy `lifecycle/no-init` | Covered; see Conflicts |
| Flags only in `main` | [Google](https://google.github.io/styleguide/go/decisions#flags); [Bourgon](https://peter.bourgon.org/go-best-practices-2016/) | types | None | 0 / 0 package-level `flag` definitions outside `main`. Nothing to enforce |
| Read the environment in `main` and inject it | [Ryer](https://grafana.com/blog/2024/02/09/how-i-write-http-services-in-go-after-13-years/); [Bourgon](https://peter.bourgon.org/go-best-practices-2016/) | types | Configurable through policy `api/forbidden-call` | 3 / 6 prod `os.Getenv` or `LookupEnv` calls outside `main`. Configuration, not a new rule |
| Library packages do not call the global logger | [Bourgon](https://peter.bourgon.org/go-best-practices-2016/) | types | Configurable through policy `api/forbidden-call` | 0 / 0 `log.Print*` or package-level `slog` calls outside `main` |
| Blank imports only in `main` and tests | [CRC](https://go.dev/wiki/CodeReviewComments#import-blank); [Google](https://google.github.io/styleguide/go/decisions#import-blank-import-_) | syntax | None | 13 / 3 prod, excluding `embed`. Sampled: image decoders, database and migration drivers, and template font registration in internal packages. Real instances; moving them to `main` is a design change. Restriction at most |
| No dot imports | [CRC](https://go.dev/wiki/CodeReviewComments#import-dot); [Google](https://google.github.io/styleguide/go/decisions#import-dot-import-) | syntax | Staticcheck ST1001 | Covered |
| Cgo files carry a build constraint | [Proverbs](https://go-proverbs.github.io/) | syntax | None | 0 / 0. Nothing to enforce |
| No generic package names such as `util`, `common`, `base`, or `model` | [Uber](https://github.com/uber-go/guide/blob/master/style.md#package-names); [Google](https://google.github.io/styleguide/go/decisions#package-names); [Cheney](https://dave.cheney.net/practical-go/presentations/qcon-china.html) | syntax | None | 0 / 1 prod package. Low value |
| No package-name stutter, such as `widget.NewWidget` | [Google](https://google.github.io/styleguide/go/decisions#package-vs-exported-symbol-name) | syntax | None | 45 / 81 prod exported names starting with their package name; a prefix match also catches unrelated words, so an upper bound. High false positives |

### Declarations, naming, and style

| Guideline | Sources | Tier | Coverage | Hits and false positives |
| --- | --- | --- | --- | --- |
| Write octal literals with `0o` | [100 Go Mistakes #17](https://100go.co/#creating-confusion-with-octal-literals-17) | syntax | None since Glippy replaced gofumpt; Glippy `non-octal-file-mode` covers the reverse mistake | Prod 0 / 21, tests 40 / 17. Every hit is a real legacy octal literal. Zero false positives; a mechanical fix |
| Naked returns only in short functions; do not name results just to allow them | [CRC](https://go.dev/wiki/CodeReviewComments#named-result-parameters); [Google](https://google.github.io/styleguide/go/decisions#named-result-parameters) | syntax | None | 0 / 49 prod naked returns in functions longer than 30 lines. Low false positives; the threshold is the judgment |
| Do not shadow predeclared identifiers | [Uber](https://github.com/uber-go/guide/blob/master/style.md#avoid-using-built-in-names) | syntax | None; `go vet` `shadow` is off and does not cover builtins | 10 / 211 prod declarations. Sampled: `copy`, `max`, `min`, `cap`, and `close` as local names. Real instances; harmful only when the builtin is needed later in scope. Medium false positives |
| No redundant `x := x` loop copies since Go 1.22 | [Common Mistakes](https://go.dev/wiki/CommonMistakes#using-goroutines-on-loop-iterator-variables) applies to Go before 1.22 | syntax | `modernize` `forvar` in four applications, range loops only | 3 / 3 prod, 1,101 / 964 test. Zero false positives at Go 1.27 |
| No `else` after a terminating `if` | [Effective Go](https://go.dev/doc/effective_go#else); [CRC](https://go.dev/wiki/CodeReviewComments#indent-error-flow); [Google](https://google.github.io/styleguide/go/decisions#indent-error-flow) | syntax | Glippy `redundant-else` | Covered |
| No unlabeled `break` at the end of a `switch` case | [Google](https://google.github.io/styleguide/go/decisions#switch-and-break) | syntax | Staticcheck S1023 | Covered |
| Keyed fields for other packages' struct literals | [Google](https://google.github.io/styleguide/go/decisions#field-names) | types | `go vet` `composites` | Covered |
| Use `%q` instead of a hand-quoted `%s` | [Google](https://google.github.io/styleguide/go/decisions#use-q) | syntax | None | 1 / 4 prod. Low value |
| No Yoda conditions | [Google](https://google.github.io/styleguide/go/decisions#conditionals-and-loops) | syntax | None | 0 / 0 |
| No `Get` prefix on getters | [Google](https://google.github.io/styleguide/go/decisions#getters) | syntax | None | 0 / 0 prod zero-argument `Get*` methods |
| No `ALL_CAPS` constants and no mixed-case initialisms | [Google](https://google.github.io/styleguide/go/decisions#constant-names) | syntax | Staticcheck ST1003, off by default | Not shortlisted: ST1003 is the cheaper route |
| `strconv` over `fmt` for primitives on hot paths | [Uber](https://github.com/uber-go/guide/blob/master/style.md#prefer-strconv-over-fmt) | types | None | 0 / 14 prod `Sprintf("%d" or "%v", x)`. "Hot path" is judgment |
| Hoist `[]byte("literal")` out of loops | [Uber](https://github.com/uber-go/guide/blob/master/style.md#avoid-repeated-string-to-byte-conversions) | syntax | None | 43 / 40 prod. The compiler often avoids the allocation when the slice does not escape, so most hits cost nothing. Not shortlisted |
| `strings.Builder` instead of `+=` in loops | [Google](https://google.github.io/styleguide/go/best-practices#prefer-stringsbuilder-for-constructing-a-string-piecemeal) | types | `modernize` `stringsbuilder` in four applications | The untyped prototype matched numeric `+=` too; not estimated |
| Capacity hints for slices built by `append` | [Uber](https://github.com/uber-go/guide/blob/master/style.md#prefer-specifying-container-capacity) | judgment | None | Contradicted by Google. Not enforced |

### Tests

| Guideline | Sources | Tier | Coverage | Hits and false positives |
| --- | --- | --- | --- | --- |
| Failures read "got, want" and name the input | [CRC](https://go.dev/wiki/CodeReviewComments#useful-test-failures); [Google](https://google.github.io/styleguide/go/decisions#got-before-want) | judgment | Clippy catch-up `test-failure-omits-value` for one shape | Partly planned |
| No `time.Sleep` in tests | [100 Go Mistakes #86](https://100go.co/#sleeping-in-unit-tests-86) | types | Strict survey `sleep-in-test` | Planned |
| No assertion libraries; no `reflect.DeepEqual` | [Google](https://google.github.io/styleguide/go/decisions#equality-comparison-and-diffs) | judgment | None | Contradicted by Uber's own examples. Not enforced |
| Do not identify table rows by index | [Google](https://google.github.io/styleguide/go/decisions#identifying-the-row) | judgment | None | Judgment |

Judgment-only guidance with no detectable shape, not listed row by row:
"channels orchestrate; mutexes serialize" and the other design proverbs,
in-band error values, functional options versus option structs, accepting
`io.Reader` instead of filenames, keeping `main` small, test-only
parameters, and package layout.

## Conflicts

Each conflict names the position this survey recommends Glippy take.

- **Static worker pools against bounded spawn-per-item.** spf13's
  [go-skills](https://github.com/spf13/go-skills/blob/383c2f8/go/SKILL.md)
  and DEVELOP-6422 ban static pools in favor of a bounded spawn per item,
  which the
  [`x/sync/semaphore` example](https://pkg.go.dev/golang.org/x/sync/semaphore)
  supports. go-skills names `errgroup` with `SetLimit` as the bound, so
  `static-worker-pool`'s message should suggest it first. Go team sources also endorse fixed pools: the
  [pipelines post](https://go.dev/blog/pipelines#bounded-parallelism) starts
  `const numDigesters = 20` goroutines, which is exactly the shape
  `static-worker-pool` would report, and
  [Effective Go](https://go.dev/doc/effective_go#parallel) starts one
  goroutine per CPU. Ardan Labs'
  [thread pooling post](https://www.ardanlabs.com/blog/2013/05/thread-pooling-in-go-programming.html)
  recommends a pool sized by testing. Recommendation: keep
  `static-worker-pool` a restriction that a repository opts into, and keep the
  policy message change, because our own policy prefers spawn-per-item. Do not
  put it in a curated preset, where it would contradict the Go team's own
  examples.
- **Channels against mutexes.** spf13's go-skills and the team rule say
  channels first, keeping the mutex for guarding state.
  [Go Wiki: Use a sync.Mutex or a channel?](https://go.dev/wiki/MutexOrChannel)
  says "Use whichever is most expressive and/or most simple", gotraining
  questions channels used to guard shared state, and spf13's own 2015 talks
  left the choice to the consumer. Recommendation: enforce only the queue-built-from-a-lock
  shape (`mutex-as-queue`, nursery), never a general preference.
- **Channel buffer size.** Uber allows zero or one. Google sets no limit, and
  the pipelines post and Cheney size result channels so senders never block.
  Recommendation: do not enforce a size; `abandoned-unbuffered-send` already
  covers the leak that buffering prevents.
- **Panics and recovery.** CRC, Uber, and the proverbs forbid panics for
  errors. Effective Go and Google allow panic and recover inside a package,
  provided panics never cross its boundary, and Google says to resist
  recovering panics in servers. That cuts against the strict survey's
  `goroutine-without-recover`. Recommendation: keep `direct-panic` and
  `goroutine-without-recover` as restrictions, not presets.
- **`init`.** Uber and Bourgon say avoid it. Google uses `init` for
  registration and root contexts. Recommendation: keep `lifecycle/no-init` in
  the opt-in policy group.
- **Constructors returning interfaces.** Effective Go's
  [generality section](https://go.dev/doc/effective_go#generality) returns an
  interface; CRC, Google, the module compatibility post, Bourgon, and Ardan
  return concrete types. Recommendation: follow the majority. `api/interface-placement` already
  enforces the consumer-side half; returning concrete types stays a review
  matter until a rule like `ireturn` is admitted.
- **Sentinel errors.** Cheney says avoid sentinels and exported error types;
  the Go 1.13 post, both style guides, and 100 Go Mistakes build on sentinels
  with `errors.Is`. Recommendation: keep sentinels and `errors.Is`.
- **Wrapping.** Uber calls `%w` a good default and the floor's `wrapcheck`
  demands wrapping of foreign errors; the Go 1.13 post says not to wrap when
  that exposes implementation details, and Ardan says reusable packages
  return root errors. Recommendation: no new rule; `api/backend-error-boundary`
  and `wrapcheck` already encode our boundary choice.
- **Logging and returning.** Ardan treats logging as handling, after which the
  error must not propagate; Uber, Google, and Cheney say do not log and
  return. Both forbid doing both, which is the only shape
  `log-and-return-error` reports.
- **Smaller disagreements** that keep a guideline out of the shortlist:
  capacity hints (Uber for, Google against), assertion libraries (Google
  against, Uber uses testify), `new(T)` against `&T{}`, two or four import
  groups, and unexported globals prefixed with `_` (Uber) against no
  underscores (Google).

## Ranked Shortlist

The order follows the strict survey: defects prevented in our code per unit
of false-positive cost, then low-noise preventive checks, then style checks
with real hits. The last column names a cheaper route where one exists. Every
item still needs its own admission record.

| Rank | Candidate | Source | Tier | Group | Estimated hits (monorepo / golib prod) | Cheaper route |
| ---: | --- | --- | --- | --- | --- | --- |
| 1 | `numcpu-parallelism` | Effective Go; Go 1.25 container-aware GOMAXPROCS | types | suspicious | 0 / 2 that size worker pools, of 5 calls | None |
| 2 | `log-and-return-error` | Uber, Google, Cheney, Ardan, 100 Go Mistakes #52 | types, CFG | suspicious | 0 / 0 | None |
| 3 | `ineffective-recover` | Effective Go | syntax, types | correctness | 0 / 0, lower bound | None |
| 4 | `legacy-octal-literal` | 100 Go Mistakes #17; gofumpt's lost rewrite | syntax | style, with a fix | 0 / 21, plus 57 test | None after the gofumpt migration |
| 5 | `context-not-first-parameter` | CRC, context post, Google, Bourgon | syntax | style | 3 / 74 | None |
| 6 | `pointer-to-reference-type` | Uber, CRC, Ardan | types | pedantic | 4 / 7, lower bound | None |
| 7 | `naked-return-in-long-function` | CRC, Google | syntax | style | 0 / 49 | None |
| 8 | `redundant-loop-variable-copy` | Common Mistakes, Go 1.22 semantics | syntax | style, with a fix | 3 / 3, plus 2,065 test | `modernize` `forvar` on the floor |
| 9 | `test-context-not-t-context` | Google | types | pedantic | 17,173 / 27,795 test calls | `context-background` with `include-tests` detects the calls but does not suggest `t.Context()` |
| 10 | `error-message-match` in tests | Google, Cheney | types | pedantic | 716 / 1,561 test | None |
| 11 | `shadowed-predeclared` | Uber | syntax | pedantic | 10 / 211 | None |
| 12 | `embedded-mutex` | Uber, 100 Go Mistakes #10 | syntax | pedantic | 1 / 5 embedded, 2 / 0 pointer fields | None |
| 13 | `blank-import-in-library` | CRC, Google | syntax | restriction | 13 / 3 | None |

Not shortlisted, because hits were not instances of a defect or because the
sources conflict: channel buffer sizes, `*string` parameters, type parameters
used only for their methods, package-name stutter, `[]byte` conversions in
loops, partially tagged JSON structs (until typed), `%w` placement, capacity
hints, and assertion-library bans. Guidelines with zero hits and no defect
class behind them (flags outside `main`, global logger calls, cgo build tags,
Yoda conditions, `Get` prefixes, stop words in wraps) are not worth a rule.

The shortlist does not overlap DEVELOP-6422, 6386, 6365, 6366, or 6367: none
repeats a strict survey or clippy catch-up candidate, and `static-worker-pool`
and `mutex-as-queue` stay with DEVELOP-6422.

## Findings in Our Code

No confirmed defect. One likely performance problem, not yet confirmed in
production, belongs with the `numcpu-parallelism` admission:
`go-queue` (`options.go`, `defaultWorkerCount = int64(runtime.NumCPU())`) and
`go-transactional-outbox` (`relay/relay.go`, `config.Workers = runtime.NumCPU()`)
size their default worker counts from the node's CPU count. Since Go 1.25 the
runtime caps GOMAXPROCS at the container's CPU limit and NumCPU ignores it, so
a pod limited to two CPUs on a 32-core node starts 32 workers on two
processors. Whether any application uses these defaults rather than an
explicit count was not checked.

## spf13 go-skills

[spf13/go-skills](https://github.com/spf13/go-skills) at commit `383c2f8` is
Steve Francia's written Go playbook, published as agent skills. These files
were read in full: `README.md`, `go/SKILL.md`, every `go/references/*.md`
(concurrency, experimental, generics, http, language, logging, stdlib,
testing, version-index), `cobra-viper/SKILL.md` and its two references,
`go-release/SKILL.md`, `go-spec-reviewer/SKILL.md`, `afero/SKILL.md`, and
`fileflow-pathologize/SKILL.md`. Paths below are relative to the repository
root at that commit. The `wails` skill was skipped; we do not use Wails.

The README's "A course correction" states four positions:

- **Domains over layers.** "Delete the `internal/` junk drawer and the
  `pkg/` anti-pattern", detailed in `go/SKILL.md` ("Package Organization:
  Flat by Default").
- **Standard library over frameworks.** `testing`, table-driven tests, and
  stubs, detailed in `go/references/testing.md`.
- **Channels before mutexes**, with the mutex kept for guarding state and no
  static worker pools, detailed in `go/SKILL.md` ("Concurrency Patterns").
- **Command-first architecture.** "The binary routes commands; logic stays
  out", detailed in `cobra-viper/SKILL.md` ("The Command-First
  Architecture").

### Guidance Already Covered

Most go-skills guidance repeats rows above or existing rules:

- Context first, named and threaded, never stored, never carrying a logger
  or handle (`go/references/concurrency.md`): the context rows.
- Never log and return an error (`go/references/logging.md`):
  `log-and-return-error`.
- Sentinels with `errors.Is` and `errors.As`, wrapping for context
  (`go/SKILL.md`, "Error Handling"): the errors rows.
- Consumer-side interfaces; accept interfaces, return structs
  (`go/SKILL.md`, "Interface Design"): the interfaces rows and
  `api/interface-placement`.
- No `utils`, `helpers`, or `common` packages, no stutter, no `Get` prefix
  (`go/SKILL.md`, `go-spec-reviewer/SKILL.md`): the package and naming rows.
- Every goroutine has a known exit (`go/SKILL.md`): the goroutine rows.
- No `url := url` copies on Go 1.22 and later (`go/SKILL.md`):
  `redundant-loop-variable-copy`.
- `t.Context()` and no `time.Sleep` in tests (`go/references/testing.md`):
  `test-context-not-t-context` and `sleep-in-test`.
- `any`, typed atomics, and `omitzero` (`go/references/language.md`,
  `concurrency.md`, `stdlib.md`): the `any` row, `mixed-atomic-access`, and
  the strict survey's `ineffective-omitempty`.
- No package-level state in libraries or Cobra command trees
  (`go/SKILL.md`, "Library API Design"; `cobra-viper/SKILL.md`, "Commands
  Are Built, Not Declared"): `safety/no-mutable-global`.
- `os.Exit` only in `main`, and no Viper binding in `init`
  (`cobra-viper/SKILL.md`): `process-exit`, `lifecycle/no-process-control`,
  and `lifecycle/no-init`.
- Outbound clients need timeouts (`go/references/http.md`):
  `http/client-timeout` and `http/no-default-client`.
- Version gating (`go/SKILL.md`, "Version Gating"):
  `standard-library-version` and `go vet` `stdversion`.
- Adding a method to an exported interface breaks callers
  (`go-release/SKILL.md`): the `apidiff` row.
- Match decode errors by type, never text (`go/references/stdlib.md`,
  `cobra-viper/references/viper-config.md`): `error-message-match`.
- No static worker pools: DEVELOP-6422's `static-worker-pool`.

### New Guidelines

Hits use the [method](#method) above on the same corpora: the private
application monorepo's `origin/main` `34d19cd7f0` and the local golib checkouts,
production code unless noted, read "monorepo / golib".

| Guideline | go-skills source | Tier | Coverage | Hits and false positives |
| --- | --- | --- | --- | --- |
| The `if !t.Stop() { <-t.C }` drain is obsolete on Go 1.23 and later | `go/references/concurrency.md` ("`time` Channels Are Always Unbuffered": "The buffered-channel dance around `Reset` is obsolete") | types, with the file's Go version | None | 2 / 2, plus 0 / 2 in tests: bare receives in the `testpostgres` helpers of applications E and F, select-with-`default` drains in golib. All are dead code, not hangs: when the program has not received from `t.C` and the timer is pending, `Stop` returns true (`time.Timer.Stop`), so the drain never runs. Zero false positives at Go 1.23 and later; the fix deletes the drain. Below Go 1.23 the drain is still required |
| Never poll `len` or `cap` of a timer or ticker channel | `go/references/concurrency.md` | types | None | 0 / 0 `len(x.C)` or `cap(x.C)`. Preventive; the value is always zero since Go 1.23 |
| `Shutdown` needs a fresh context, because the signal context is already canceled | `go/references/http.md` ("Graceful Shutdown") | types, CFG | None | 0 / 0 `Shutdown(ctx)` inside `case <-ctx.Done()` or after a `<-ctx.Done()` statement on the same variable, of 89 / 64 `Shutdown` calls. A lower bound: copies of the context and helper functions were not traced. Preventive: a canceled context makes `Shutdown` return before draining |
| No `os.Exit` or `log.Fatal` after a `defer` in the same function | `cobra-viper/SKILL.md` ("CLI Package Organization": `os.Exit` is never called from "any function that holds a live `defer`") | CFG | `process-exit` (restriction) reports every exit; `gocritic` `exitAfterDefer` in four applications, which excludes application G, the one monorepo hit | 1 / 31, plus 0 / 38 in tests; every production hit is in a `main`. The skipped calls are a signal `stop` or `cancel` in 25, `Close` in 6, and `Release` in 1; none drops a flush. Real instances with low harm today |
| Return the declared sentinel, never a fresh `errors.New` with the same text | `go/SKILL.md` ("Sentinel Errors": "Returning `errors.New("not found")` at the call site destroys identity") | types | None | 0 / 3, all in go-authentication `oidc/remote.go` beside the unexported sentinel with that text. Nothing matches that sentinel, so no defect today. Low false positives |
| Modern forms the module floor allows: `sync.WaitGroup.Go`, `errors.AsType`, range over int, `slices.Sort`, `b.Loop`, `new(expr)`, `//go:build` | `go/SKILL.md`, `go/references/language.md`, `stdlib.md`, `testing.md`, `version-index.md` | syntax, types | `modernize` `waitgroupgo`, `errorsastype`, `rangeint`, `slicessort`, `bloop`, `newexpr`, and `plusbuild`, in four applications; Glippy `invalid-build-constraint` for malformed lines | Every module floor is Go 1.26.6 or later. `Add(1)` before `go func` with `defer Done()`: 3 / 12, plus 45 / 300 in tests. `errors.As`: 126 / 574. Counting loops: 23 / 141, an upper bound. `sort.Slice`, `SliceStable`, `Strings`, and `Ints`: 105 / 384, an upper bound: go-skills and `slicessort` cover only the plain `s[i] < s[j]` comparator, and `sort.Strings` and `Ints` are outside both. `b.N` loops: 22 / 310 in tests. `// +build`: 0 / 0. Real instances; `modernize` fixes the forms it recognizes |
| Bound fan-out with `errgroup` and `SetLimit`, not a hand-rolled semaphore channel | `go/SKILL.md` ("Bounded Concurrency") | SSA | None | 8 / 36 `make(chan struct{}, n)` with `n` other than 0 or 1. Nearly all are admission limiters in struct fields with try-acquire or waiter caps that `errgroup` cannot express. The one loop fan-out, application A's quote `ready_generator.go`, acquires under a `select` on its context, which `SetLimit` cannot. High false positives. Not shortlisted |
| Name the context parameter `ctx` | `go/references/concurrency.md` | syntax | None | 29 / 61 other names, all derivation names such as `parent`, `parentContext`, `callContext`, and `runCtx`; the standard library itself writes `WithCancel(parent Context)`. None is named `context`, the shadowing case. Not shortlisted |
| Test helpers call `t.Helper()` | `go/references/testing.md` ("Meaningful Helpers") | types | `thelper` is not on the floor | 7 / 151 test functions that take a `testing.T`, `TB`, or `B`, report failures, and never call `Helper`. Sampled: delegated test bodies and benchmark bodies, where `Helper` would hide the failing line. Limited to `assert`, `require`, `must`, `check`, `expect`, and `verify` names: 1 / 0. Not shortlisted |
| `errors.Join`, not `fmt.Errorf("%w; %w")` | `go/references/stdlib.md` | syntax | None | 0 / 0 separator-only formats. The 511 / 173 calls with two or more `%w` classify with a sentinel first, such as `"%w: %w"`, which Google's `%w` placement guidance endorses; `errors.Join` would change their text. Nothing to enforce |
| No generic repositories or services | `go/references/generics.md` | judgment | None | 7 / 26 generic interfaces with methods, including go-event-sourcing's `Repository[T]`; codec-style interfaces among them are legitimate. Judgment |
| `go-cmp` over `reflect.DeepEqual` | `go/references/testing.md` | types | None | 1,088 / 2,438 test calls and no `cmp.Diff`. Agrees with Google; Uber uses testify. Switching adds a dependency. Judgment, as in the assertion row above |
| `math/rand/v2` over `math/rand` | `go/references/stdlib.md` | syntax | `gosec` G404 concerns cryptographic strength, not v2 | 0 / 1, plus 0 / 10 in tests. Low value |
| `t.Setenv`, `t.Chdir`, and `t.TempDir` or `t.ArtifactDir` over `os.Setenv`, `os.Chdir`, and `os.MkdirTemp` in tests | `cobra-viper/SKILL.md` ("Testing CLI Commands"); `go/references/testing.md` | types | `usetesting` is not on the floor | 1 / 27 test calls; the sampled sites restore state by hand in `t.Cleanup` or `TestMain`. Low value |
| Production HTTP servers set timeouts | `go/references/http.md` ("Production Servers: Always Set Timeouts") | types | `gosec` G112 and G114 on the floor | 0 / 0 `http.Server` literals without `ReadHeaderTimeout` or `ReadTimeout`, and 0 / 0 package-level `ListenAndServe`. Covered |
| `slog.Default()` only in `main`; libraries take a `*slog.Logger` | `go/references/logging.md` | types | Configurable through `api/forbidden-call` | 4 / 1 outside package `main`: the bootstrap runtimes of applications E and G and go-postgres. Configuration, not a new rule |
| No BDD or mock-generation frameworks, no router frameworks, and the standard `uuid` package at Go 1.27 | `go/references/testing.md`, `http.md`, `stdlib.md` | syntax | Configurable through `architecture/import-boundary` `deny-imports` | Mock frameworks: 0 / 9 test files, testify `mock` or gomock in Valkey adapter tests. Routers: 0 / 8, all in go-service's framework benchmark. Ginkgo: 0 / 0. Third-party UUID: 0 / 3 test files. Configuration |
| Cobra and Viper: factory-built commands, `RunE`, `Args` validators, `cmd.OutOrStdout()`, no Viper singleton, no Cobra or Viper import in domain packages | `cobra-viper/SKILL.md` | syntax, types | `safety/no-mutable-global` and `architecture/import-boundary` where configured | 0 / 0 production imports of Cobra or Viper; two golib test files. Our CLIs use go-cli. Nothing to enforce |
| No interface with one implementation, factory for one product, or config field that never changes | `go/SKILL.md` ("The Necessity Ladder", rung 7) | facts, judgment | None | Not prototyped; needs whole-program facts and exported API exemptions |
| No `internal/` in applications, at most one level in libraries, no `pkg/`, no layer-named packages, and `cmd/<name>/` only for several binaries, holding only `main.go` | README; `go/SKILL.md` ("Package Organization") | syntax | `architecture/import-boundary` `layers` encodes the opposite position | See the next section |

Rule-like guidance with nothing to enforce, or outside a Go source linter:

- `b.Loop()` must not be mixed with a `b.N` counter
  (`go/references/testing.md`). 0 / 9 test functions read `b.N` beside
  `b.Loop()`; the sampled ones read it after the loop for `ReportMetric`,
  which the `testing` package allows. Preventive; not shortlisted.
- No `tools.go` blank imports on a Go 1.24 floor; use the `tool` directive
  (`go/references/language.md`). 0 / 0.
- No `GOEXPERIMENT` packages (`simd`, `simd/archsimd`, `runtime/secret`) in
  production or library code (`go/references/experimental.md`). 0 / 0;
  configurable through `architecture/import-boundary` `deny-imports`.
- No `multierr` package (`go/references/stdlib.md`). 0 / 0.
- No `afero.NewOsFs()` in unit tests (`afero/SKILL.md`). 0 / 0.
- Untrusted path parts go through a sanitizing join or `os.Root`
  (`fileflow-pathologize/SKILL.md`, `afero/SKILL.md`). `gosec` G304 and
  G305 on the floor cover file inclusion and archive traversal.
- No `replace` in a released `go.mod`, and deprecation paragraphs begin
  exactly `Deprecated:` (`go-release/SKILL.md`). `go.mod` is outside Glippy's
  input; the clippy catch-up's `empty-deprecation-notice` and Staticcheck
  SA1019 cover deprecation comments.
- "Do not use `any` as a constraint" (`go/references/generics.md`) is
  judgment: the same file's own `Map[S, T any]` example uses it.

### Conflicts With Our Layout

Our code is organized the way go-skills argues against, and repository
instructions require it: golib's per-repository `AGENTS.md` files, such as
go-authentication's, put commands under `cmd/` and private shared code under
`internal/`.

- **`internal/` in applications.** `go/SKILL.md`: "Applications: no
  `internal/`". In the private application monorepo, 481 of the 526 Go package
  directories under `apps` sit below `internal/`, and 455 of them two to six
  levels deep. Every Go application uses it. go-skills' premise, "Nobody can
  import an executable's code anyway", does not hold: an application's
  non-`main` packages are importable, and in a repository of sibling modules
  `internal/` is what keeps one application from importing another's. No
  application does so today. Moving 481 packages fixes no defect.
  Recommendation: nothing.
- **`internal/` depth in libraries.** "At most one level." In golib, 115 of
  1,010 package directories are under `internal/`, and 13 are deeper: tool
  generators under `internal/cmd/<tool>` and fixtures under
  `internal/testutil/<name>`. Recommendation: nothing.
- **Layer packages.** go-skills rejects `service`, `repository`, `controller`,
  and `domain` layers. In the monorepo, 296 of 526 packages sit under `adapter`
  (120), `application` (102), `infrastructure` (51), or `domain` (23):
  per-context hexagonal layering, which the policy rule
  `architecture/import-boundary` can enforce as acyclic layers once the monorepo
  configures it; it does not yet. golib has 147 packages under
  `adapters/<backend>`, plus `service`, `services`, `repository`, and `model`
  packages. A Glippy restriction would contradict the layout we chose and the
  policy rule built for it. Recommendation: nothing; the disagreement belongs in
  an architecture decision, not a linter.
- **`cmd/` layout.** "One binary means `main.go` at the module root", and
  `cmd/<name>/` holds nothing but `main.go`. Five monorepo modules and 15 golib
  modules ship one binary from `cmd/<name>/`, and 12 of 31 monorepo and 9 of 46
  golib `cmd/<name>/` packages hold other files. go-skills is not consistent
  here: `go-release/SKILL.md` accepts `main` "at the repo root or under
  `cmd/app`". Recommendation: nothing.
- **`pkg/`.** 0 / 0. Recommendation: nothing.
- **Static worker pools.** go-validation `async.go:59` starts `workerCount`
  goroutines that drain a shared jobs channel, the production shape
  DEVELOP-6422's `static-worker-pool` reports. It is a real production
  occurrence for that rule's admission, and an application's RPC benchmark
  command has the same shape. Recommendation: the existing opt-in restriction,
  with the message change in [Conflicts](#conflicts).
- **In-house libraries over the standard library.** golib ships go-router,
  go-cli, go-config, go-filesystem, go-semaphore, and go-concurrency-limit
  where go-skills names `net/http` `ServeMux`, Cobra and Viper, afero, and
  `errgroup` with `SetLimit`. Recommendation: nothing; that is a library
  choice outside a linter.

### Ranked Additions

These rank after the 13 shortlisted above, with the same ordering rule. None
overlaps DEVELOP-6422, 6386, or 6489.

| Rank | Candidate | go-skills source | Tier | Group | Estimated hits (monorepo / golib prod) | Cheaper route |
| ---: | --- | --- | --- | --- | --- | --- |
| 14 | `shutdown-with-done-context` | `go/references/http.md` | types, CFG | correctness | 0 / 0, lower bound | None |
| 15 | `timer-channel-len` | `go/references/concurrency.md` | types | correctness | 0 / 0 | None |
| 16 | `exit-after-defer` | `cobra-viper/SKILL.md` | CFG | suspicious | 1 / 31, all in `main` | `gocritic` `exitAfterDefer` in four applications |
| 17 | `obsolete-timer-drain` | `go/references/concurrency.md` | types | style, with a fix | 2 / 2, plus 0 / 2 test | None |
| 18 | `duplicated-sentinel-error` | `go/SKILL.md` | types | pedantic | 0 / 3 | None |
| 19 | `modernize` adapter | `go/SKILL.md`, `go/references/language.md`, `stdlib.md`, `testing.md` | syntax, types | migration | 257 / 1,111, upper bound | `modernize` on the floor |

The `modernize` adapter would wrap the upstream analyzers the way Glippy
already wraps `buildtag` and `stdversion`, instead of porting each
modernization as its own rule. It belongs in the migration group with an
explicit target version.
