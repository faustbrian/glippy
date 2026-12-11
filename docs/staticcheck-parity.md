# Staticcheck Parity

This table maps every check of Staticcheck v0.8.2 (2026.2.2) to the Glippy
rule that reports it, or says why none does. It is generated from
`tools/staticcheckparity`; run `go run . table > ../../docs/staticcheck-parity.md` there
after changing the mapping.

- **covered**: the rules are designed to report what the check reports. The
  parity harness compares these checks and lists the remaining differences.
- **partial**: the rules' documented scope is narrower than the check's; the
  note says how.
- **gap**: no Glippy rule reports it yet; DEVELOP-6525 tracks the gaps.
- **out of scope**: Glippy deliberately does not report it, for the reason
  given.

The parity harness runs the pinned Staticcheck and Glippy with the covered
checks' rules, and the same rule options the migration sets, on module
directories for one target, normalizes both reports
to path, line and check, and lists the covered-check findings only one tool
reports. A Staticcheck finding matches any Glippy finding of one of its
rules on the same line. The harness analyses one target, linux/amd64
with cgo disabled by default, the platform the compared modules deploy to. It
does not run Staticcheck's matrix mode, which merges several build
configurations; that is an intended divergence, because code that only
builds for another target is not part of the published result:

```sh
cd tools/staticcheckparity
go build -o /tmp/glippy ../../cmd/glippy
go run . compare -glippy /tmp/glippy testdata/corpus
```

A finding that the two tools report on different lines shows up on both
sides. The harness only lists differences; the notes in the table above
say which differences are intended, and DEVELOP-6525 records the results.

To compare every module of the private application monorepo and every
golib module, one module at a time, run the make target with the two
checkouts. It builds both tools, keeps going when a module fails to load,
and writes one report per module and a totals line to summary.txt in the
output directory:

```sh
make staticcheck-parity APP_ROOT=/path/to/app-monorepo GOLIB_ROOT=$HOME/Developer/golib PARITY_OUT=/tmp/parity
```

CI runs only the harness's unit tests, with fake tools. The full
comparison needs private checkouts that CI does not have, and it takes
about half an hour, so it is a manual run whose result is recorded on
DEVELOP-6525.

## Migrating staticcheck.conf

The config command prints the Glippy configuration that selects the same
checks as the `staticcheck.conf` files at or below a directory, merged
from that directory down as Staticcheck merges them, including `inherit`:

```sh
cd tools/staticcheckparity
go run . config /path/to/module > /tmp/staticcheck.toml
```

Merge its tables into the module's `.glippy.toml`, combining them with any
`[lint.rules]` table already there.

Each setting maps as follows:

- `checks` becomes `[lint.rules]`: each rule of a covered or partial
  check is `warn` when one of its checks is enabled and `off` otherwise.
  Every such rule is listed, so Staticcheck's defaults also turn off rules a
  Glippy profile would enable, such as the ones for ST1016. A subdirectory's
  file becomes a `[[lint.overrides]]` entry for that directory, listing
  what differs from its nearest configured parent; put these entries after
  any existing overrides so they win for those directories.
- One Glippy rule that covers several checks cannot follow a selection that
  enables some of them and disables others. The command reports each such
  rule as not migrated, naming the disabled checks it still reports, and
  exits 1. A directory name that cannot be written as a path pattern is
  reported the same way.
- Staticcheck enables SA1019 and SA5012 by default, so the output turns on
  `deprecated-identifier-use` and `odd-pair-argument`, which load
  dependency syntax: analysis is slower, every dependency file counts against
  the package load limits, and editor reloads are not incremental. Disable
  them in `[lint.rules]` if that cost is too high.
- When `exported-api-documentation` is enabled for ST1020, ST1021, or
  ST1022, its options are set so it reports only what those checks report.
  When `nil-context` is enabled for SA1012, its `include-tests` option is
  set, because SA1012 also checks test files.
- `http_status_code_whitelist` becomes the `allowed-codes` option of
  `http-status-literal`. Rule options apply to the whole module, so a
  subdirectory where the rule is on with a list different from the module
  root's is reported as not migrated. Entries that are not decimal codes never match, in
  Staticcheck too, and are dropped with a note.
- `initialisms` becomes the `initialisms` option of `identifier-naming`
  (ST1003), and `dot_import_whitelist` becomes the `allowed-imports`
  option of `dot-import` (ST1001). Both default to Staticcheck's lists, so
  the output sets them only when the module root changes them, and a
  subdirectory with a different list where the rule is on is reported as
  not migrated, as for status codes.
- Keys Staticcheck ignores are noted and ignored.

The walk skips `testdata`, `vendor`, directories whose name starts with a
dot or an underscore, and nested modules, as Staticcheck does not lint them
as part of the module. Files above the directory are not read. Staticcheck's
`//lint:ignore` and `//lint:file-ignore` directives keep working; see the
[suppression documentation](suppressions.md#staticcheck-directives).

## Correctness (SA)

| Check | Staticcheck | Glippy | Status | Note |
| --- | --- | --- | --- | --- |
| SA1000 | Invalid regular expression | `invalid-regexp` | covered |  |
| SA1001 | Invalid template | `invalid-template` | covered |  |
| SA1002 | Invalid format in time.Parse | `invalid-time-parse-layout` | covered |  |
| SA1003 | Unsupported argument to functions in encoding/binary | `invalid-binary-write` | covered |  |
| SA1004 | Suspiciously small untyped constant in time.Sleep | `time-duration-unit` | covered |  |
| SA1005 | Invalid first argument to exec.Command | `exec-command-shell-string` | covered |  |
| SA1006 | Printf with dynamic first argument and no further arguments | `printf-arguments` | covered |  |
| SA1007 | Invalid URL in net/url.Parse | `invalid-url` | covered |  |
| SA1008 | Non-canonical key in http.Header map | `http-canonical-header-key` | covered |  |
| SA1010 | (*regexp.Regexp).FindAll called with n == 0, which will always return zero results | `zero-regexp-match-limit` | covered |  |
| SA1011 | Various methods in the 'strings' package expect valid UTF-8, but invalid input is provided | `invalid-utf8-cutset` | covered |  |
| SA1012 | A nil context.Context is being passed to a function, consider using context.TODO instead | `nil-context` | covered | Also reports nil passed to a context parameter of a function value, such as a struct field or a parameter, and to a context parameter other than the first, which Staticcheck skips. Intended: it skips a private same-package callee whose source proves the parameter accepts nil without using it as a context, which Staticcheck reports. Such a call cannot panic, and reporting it would force a suppression on every test of the helper's own nil guard, or removal of the guard. |
| SA1013 | io.Seeker.Seek is being called with the whence constant as the first argument, but it should be the second | `swapped-seek-arguments` | covered |  |
| SA1014 | Non-pointer value passed to Unmarshal or Decode | `invalid-unmarshal-target` | covered |  |
| SA1015 | Using time.Tick in a way that will leak. Consider using time.NewTicker, and only use time.Tick in tests, commands and endless functions |  | out of scope | Since Go 1.23 an unstopped ticker is collected, and Staticcheck skips go1.23 and later; Glippy supports only newer toolchains. `time-after-in-loop` reports a `time.Tick` that a loop consumes on every iteration as an allocation. |
| SA1016 | Trapping a signal that cannot be trapped | `uncatchable-signal` | covered |  |
| SA1017 | Channels used with os/signal.Notify should be buffered | `unbuffered-signal-channel` | covered |  |
| SA1018 | strings.Replace called with n == 0, which does nothing | `zero-replace-count` | covered |  |
| SA1019 | Using a deprecated function, variable, constant or field | `deprecated-identifier-use` | covered | Also reports a deprecated standard-library field reached through an embedded struct, and a deprecated identifier used after a deprecated function in the same file, which Staticcheck v0.8.2 misses: it looks up embedded fields under the outer type's name and keeps the earlier function as the enclosing one. |
| SA1020 | Using an invalid host:port pair with a net.Listen-related function | `invalid-listen-address` | covered |  |
| SA1021 | Using bytes.Equal to compare two net.IP | `net-ip-bytes-equal` | covered |  |
| SA1023 | Modifying the buffer in an io.Writer implementation | `writer-modifies-buffer` | covered |  |
| SA1024 | A string cutset contains duplicate characters | `duplicate-cutset-character` | partial | Reports all of Staticcheck's test cases. Intended: only a cutset written in the call is proven constant; one held in a variable or passed through a function value may change, and invalid UTF-8 is reported by invalid-utf8-cutset instead. |
| SA1025 | It is not possible to use (*time.Timer).Reset's return value correctly | `timer-reset-result` | covered |  |
| SA1026 | Cannot marshal channels or functions | `unsupported-marshal` | covered |  |
| SA1027 | Atomic access to 64-bit variable must be 64-bit aligned | `misaligned-atomic-field` | covered | Reported only when the analysis target has 32-bit pointers, as in Staticcheck; a linux/amd64 comparison has no findings from either tool. The offset is summed along the whole field path from an aligned start, where Staticcheck measures it only within the declaring struct, so the two differ where Staticcheck's offset is wrong. |
| SA1028 | sort.Slice can only be used on slices | `non-slice-sort` | covered |  |
| SA1029 | Inappropriate key in call to context.WithValue | `context-key` | covered |  |
| SA1030 | Invalid argument in call to a strconv function | `invalid-strconv-argument` | covered |  |
| SA1031 | Overlapping byte slices passed to an encoder | `overlapping-encoder-slices` | covered |  |
| SA1032 | Wrong order of arguments to errors.Is | `errors-is-arguments` | covered |  |
| SA2000 | (*sync.WaitGroup).Add called inside the goroutine, leading to a race condition | `waitgroup-misuse` | partial | Intended: reported only when the launching function later waits on the group and no earlier positive Add on it can still hold that Wait, so the early return is proven. Staticcheck's one test case has such an earlier Add. |
| SA2001 | Empty critical section, did you mean to defer the unlock? | `empty-critical-section` | partial | Reports all of Staticcheck's test cases. Intended: the Lock and Unlock receivers must be the same expression, so two different expressions are never treated as one mutex. |
| SA2002 | Called testing.T.FailNow or SkipNow in a goroutine, which isn't allowed | `goroutine-test-termination` | covered |  |
| SA2003 | Deferred Lock right after locking, likely meant to defer Unlock instead | `deferred-lock` | covered |  |
| SA3000 | TestMain doesn't call os.Exit, hiding test failures |  | out of scope | Since Go 1.15 TestMain need not call os.Exit; Glippy supports only newer toolchains. `time-after-in-loop` reports a `time.Tick` that a loop consumes on every iteration as an allocation. |
| SA3001 | Assigning to b.N in benchmarks distorts the results | `benchmark-n-assignment` | covered |  |
| SA4000 | Binary operator has identical expressions on both sides | `identical-operands` | partial | Reports all of Staticcheck's test cases. Intended: operands containing a call other than a conversion or a pure builtin, or a channel receive, can differ between evaluations, and complex operands and type parameters that admit a float can be NaN, so they are left out to stay sound. |
| SA4001 | &*x gets simplified to x, it does not copy x | `ineffective-copy` | covered |  |
| SA4003 | Comparing unsigned values against negative values is pointless | `impossible-comparison` | partial | Reports 33 of Staticcheck's 37 test cases. Intended: x >= max and x <= min can be true, so they are not reported as constant results. |
| SA4004 | The loop exits unconditionally after one iteration | `single-iteration-loop` | partial | Reports all of Staticcheck's test cases. Intended: a type parameter is read as every term its constraint names, which can only widen its type set, so a loop over some intersecting constraints is left out rather than reported unsoundly. |
| SA4005 | Field assignment that will never be observed. Did you mean to use a pointer receiver? | `ineffective-value-receiver-assignment` | covered |  |
| SA4006 | A value assigned to a variable is never read before being overwritten. Forgotten error check or dead code? | `ineffective-assignment`, `overwritten-error` | covered | Also reports an initial pointer value, such as current := &state{}, that a loop replaces before any read; Staticcheck v0.8.2 does not report it, as a minimal module reproduces. |
| SA4008 | The variable in the loop condition never changes, are you incrementing the wrong variable? | `loop-condition-unchanged` | covered |  |
| SA4009 | A function argument is overwritten before its first use | `overwritten-parameter` | covered |  |
| SA4010 | The result of append will never be observed anywhere | `ignored-append-result`, `ineffective-assignment` | partial | Intended: ineffective-assignment reports the last append result that is never read, also where Staticcheck treats it as observable through a shared backing array, because the stored value itself is dead. An append whose result only feeds another unread append, as in s = append(s, 1); s = append(s, 1), is reported once, on the last one. |
| SA4011 | Break statement with no effect. Did you mean to break out of an outer loop? | `ineffective-break` | covered |  |
| SA4012 | Comparing a value against NaN even though no value is equal to NaN | `nan-comparison` | covered |  |
| SA4013 | Negating a boolean twice (!!b) is the same as writing b. This is either redundant, or a typo. | `double-negation` | covered |  |
| SA4014 | An if/else if chain has repeated conditions and no side-effects; if the condition didn't match the first time, it won't match the second time, either | `duplicate-condition` | covered |  |
| SA4015 | Calling functions like math.Ceil on floats converted from integers doesn't do anything useful | `pointless-integer-rounding` | covered |  |
| SA4016 | Certain bitwise operations, such as x ^ 0, do not do anything useful | `ineffective-bitwise-operation` | partial | Reports all of Staticcheck's test cases. Intended: an equality comparison of x & 0 with a constant is reported by bad-bit-mask, identical operands by identical-operands (SA4000), and a type parameter whose constraint allows a non-integer term is left out. |
| SA4017 | Discarding the return values of a function without side effects, making the call pointless | `discarded-pure-result` | partial | Reports all of Staticcheck's test cases. Intended: purity comes from facts for the selected modules and a standard-library table, so a call is reported only when it is proven to have no effect. |
| SA4018 | Self-assignment of variables | `self-assignment` | partial | Intended: a map index self-assignment m[k] = m[k] inserts k when it is missing, so it is not a no-op, and an operand containing a call is evaluated twice and may differ, so both are left out. |
| SA4019 | Multiple, identical build constraints in the same file | `duplicate-build-constraint` | covered |  |
| SA4020 | Unreachable case clause in a type switch | `unreachable-type-case` | covered |  |
| SA4021 | 'x = append(y)' is equivalent to 'x = y' | `append-no-values` | covered |  |
| SA4022 | Comparing the address of a variable against nil | `nilness` | partial | Intended: nilness reports only comparisons that decide a branch. An unused comparison such as _ = &x == nil decides no branch, so nilness does not report it. |
| SA4023 | Impossible comparison of interface value with untyped nil | `impossible-interface-nil-comparison` | covered | Reports all 24 of Staticcheck's test cases. Glippy also reports nil written on the left of the comparison, and treats a function whose deferred call may recover as able to return a nil interface. |
| SA4024 | Checking for impossible return value from a builtin function | `tautological-comparison` | covered |  |
| SA4025 | Integer division of literals that results in zero | `literal-division-truncates-to-zero`, `integer-division-before-conversion` | covered | integer-division-before-conversion also reports a non-constant integer division converted to a floating-point type, such as float64(index/2); Staticcheck reports only constant divisions that truncate. |
| SA4026 | Go constants cannot express negative zero | `constant-negative-zero` | partial | Reports all of Staticcheck's test cases. Intended: a conversion to a local type that shadows float64 is not followed, because the conversion is not to the builtin type. |
| SA4027 | (*net/url.URL).Query returns a copy, modifying it doesn't change the URL | `ineffective-url-query-mutation` | covered |  |
| SA4028 | x % 1 is always zero | `modulo-by-one` | covered | Also reports x %= 1, which Staticcheck does not. |
| SA4029 | Ineffective attempt at sorting slice | `ineffective-sort-conversion` | covered |  |
| SA4030 | Ineffective attempt at generating random number | `invalid-random-bound` | covered |  |
| SA4031 | Checking never-nil value against nil | `nilness`, `nil-function-comparison` | partial | Intended: nilness reports a never-nil value compared with nil wherever the comparison decides a branch. A comparison guarding an empty block, as in most of Staticcheck's test cases, is dropped from SSA and changes nothing, and a value merged from allocations on several paths is not tracked by nilness. |
| SA4032 | Comparing runtime.GOOS or runtime.GOARCH against impossible value | `impossible-platform-comparison` | covered |  |
| SA5000 | Assignment to nil map | `nil-map-write` | covered | Intended: a write that a branch on a comparison of definitely nil values skips, as after if m == nil { return }, is not reported, because it never runs and so cannot panic. Staticcheck reports it. |
| SA5001 | Deferring Close before checking for a possible error | `defer-before-error-check`, `http-response-before-error` | covered |  |
| SA5002 | The empty for loop ('for {}') spins and can block the scheduler | `empty-spin-loop` | partial | Reports all of Staticcheck's test cases. Intended: a call inside a type expression in the condition, such as the array length in for [len(arr)]int{} == x {}, counts as a possible change, so that loop is left out. |
| SA5003 | Defers in infinite loops will never execute | `defer-in-infinite-loop` | covered |  |
| SA5004 | 'for { select { ...' with an empty default branch spins | `busy-select-loop` | covered |  |
| SA5005 | The finalizer references the finalized object, preventing garbage collection | `finalizer-captures-object` | covered |  |
| SA5007 | Infinite recursive call | `infinite-recursion` | covered | Also reports a self-call in a function that contains a defer statement, including a deferred self-call when the function can return normally. Staticcheck v0.8.2 reports no self-call in such a function, because the recover block it adds for a defer counts as an exit. |
| SA5008 | Invalid struct tag | `invalid-struct-tag`, `encoding-tag-option` | covered | invalid-struct-tag reports tag syntax and json or xml tags on unexported fields, and encoding-tag-option reports json and xml tag options and repeated tag keys. |
| SA5009 | Invalid Printf call | `printf-arguments` | covered |  |
| SA5010 | Impossible type assertion | `impossible-type-assertion` | covered |  |
| SA5012 | Passing odd-sized slice to function expecting even size | `odd-pair-argument` | partial | Reports all of Staticcheck's test cases. Intended: length checks are matched on the syntax tree, so a check Staticcheck learns from a dominating block elsewhere is not seen and the call is left out rather than reported unsoundly. |
| SA6000 | Using regexp.Match or related in a loop, should use regexp.Compile | `regexp-compile-in-loop` | covered |  |
| SA6001 | Missing an optimization opportunity when indexing maps by byte slices | `map-key-conversion-not-inlined` | partial | Reports all of Staticcheck's test cases. Intended: a type parameter constrained by both comparable and ~string \| []byte has no byte slice in its type set, so there is no conversion to report. |
| SA6002 | Storing non-pointer values in sync.Pool allocates memory | `sync-pool-non-pointer` | covered |  |
| SA6003 | Converting a string to a slice of runes before ranging over it | `string-range-rune-conversion` | covered | Also reports a range with neither key nor value over a rune slice, which iterates once per rune just like the string. |
| SA6005 | Inefficient string comparison with strings.ToLower or strings.ToUpper | `inefficient-string-comparison` | covered |  |
| SA6006 | Using io.WriteString to write []byte | `inefficient-io-string-write` | covered |  |
| SA9001 | Defers in range loops may not run when you expect them to | `defer-in-loop` | covered | Reports a defer in any finite loop, where it accumulates until the function returns; Staticcheck reports only a range over a channel the loop never leaves. |
| SA9002 | Using a non-octal os.FileMode that looks like it was meant to be in octal. | `non-octal-file-mode` | covered |  |
| SA9003 | Empty body in an if or else branch | `empty-branch` | partial | Intended: a block holding only a comment counts as deliberate, as with a TODO, and only direct if and else blocks are checked. empty-branch also reports an empty if body before a non-empty else, which Staticcheck leaves out. |
| SA9004 | Only the first constant has an explicit type | `partially-typed-const-group` | covered |  |
| SA9005 | Trying to marshal a struct with no public fields nor custom marshaling | `marshal-without-exported-fields` | partial | Reports all of Staticcheck's test cases. Intended: the static type is checked, so a struct reached through a local interface variable is left out, since the dynamic type is not proven. |
| SA9006 | Dubious bit shifting of a fixed size integer value | `oversized-shift` | covered |  |
| SA9007 | Deleting a directory that shouldn't be deleted | `dangerous-remove-all` | covered |  |
| SA9008 | else branch of a type assertion is probably not reading the right value | `failed-type-assertion-value` | covered |  |
| SA9009 | Ineffectual Go compiler directive | `invalid-directive` | partial | Reports all of Staticcheck's test cases. Intended: the directive name must be followed by whitespace or the end of the comment, so wrapped prose such as // go:generate. is not read as a directive. |
| SA9010 | Returned function should be called in defer | `deferred-function-not-called` | covered |  |

## Simplifications (S1)

| Check | Staticcheck | Glippy | Status | Note |
| --- | --- | --- | --- | --- |
| S1000 | Use plain channel send or receive instead of single-case select | `single-case-select`, `elaborate-sleep` | covered |  |
| S1001 | Replace for loop with call to copy | `manual-copy-loop` | covered |  |
| S1002 | Omit comparison with boolean constant | `redundant-bool-comparison` | covered | Also reports test files, which Staticcheck skips for this check. |
| S1003 | Replace call to strings.Index with strings.Contains | `index-for-contains` | covered |  |
| S1004 | Replace call to bytes.Compare with bytes.Equal | `compare-for-equal` | covered |  |
| S1005 | Drop unnecessary use of the blank identifier | `needless-blank-identifier` | covered |  |
| S1006 | Use 'for { ... }' for infinite loops | `for-true-loop` | covered |  |
| S1007 | Simplify regular expression by using raw string literal | `escaped-regexp-literal` | covered |  |
| S1008 | Simplify returning boolean expression | `if-return-condition` | covered |  |
| S1009 | Omit redundant nil check on slices, maps, and channels | `redundant-nil-check` | covered |  |
| S1010 | Omit default slice index | `redundant-slice-length` | covered |  |
| S1011 | Use a single append to concatenate two slices | `manual-append-loop` | covered |  |
| S1012 | Replace time.Now().Sub(x) with time.Since(x) | `time-since` | covered |  |
| S1016 | Use a type conversion instead of manually copying struct fields | `struct-literal-conversion` | covered |  |
| S1017 | Replace manual trimming with strings.TrimPrefix | `manual-trim` | covered |  |
| S1018 | Use 'copy' for sliding elements | `manual-slide-loop` | covered |  |
| S1019 | Simplify 'make' call by omitting redundant arguments | `redundant-make-argument` | covered |  |
| S1020 | Omit redundant nil check in type assertion | `redundant-assertion-nil-check` | covered |  |
| S1021 | Merge variable declaration and assignment | `split-declaration-assignment` | covered |  |
| S1023 | Omit redundant control flow | `redundant-jump` | covered |  |
| S1024 | Replace x.Sub(time.Now()) with time.Until(x) | `time-until` | covered |  |
| S1025 | Don't use fmt.Sprintf("%s", x) unnecessarily | `unnecessary-sprintf`, `sprintf-of-stringer` | partial | Reports all of Staticcheck's test cases. Intended: a spread argument list cannot be proven to hold one string, a rune slice formats differently from its string, and generated files are skipped, so those are left out rather than risk a wrong rewrite. |
| S1028 | Simplify error construction with fmt.Errorf | `errors-new-sprintf` | covered |  |
| S1029 | Range over the string directly | `string-range-rune-conversion` | covered | Also reports a range with neither key nor value over a rune slice, which iterates once per rune just like the string. |
| S1030 | Use bytes.Buffer.String or bytes.Buffer.Bytes | `buffer-string-conversion` | covered |  |
| S1031 | Omit redundant nil check around loop | `redundant-range-guard` | covered |  |
| S1032 | Use sort.Ints(x), sort.Float64s(x), and sort.Strings(x) | `sort-wrapper-call` | covered |  |
| S1033 | Unnecessary guard around call to 'delete' | `redundant-delete-guard` | covered |  |
| S1034 | Use result of type assertion to simplify cases | `type-switch-reassertion` | covered |  |
| S1035 | Redundant call to net/http.CanonicalHeaderKey in method call on net/http.Header | `redundant-canonical-header-key` | covered |  |
| S1036 | Unnecessary guard around map access | `redundant-map-access-guard` | covered |  |
| S1037 | Elaborate way of sleeping | `elaborate-sleep` | covered |  |
| S1038 | Unnecessarily complex way of printing formatted string | `print-of-sprintf` | covered |  |
| S1039 | Unnecessary use of fmt.Sprint | `unnecessary-format` | covered |  |
| S1040 | Type assertion to current type | `redundant-type-assertion` | covered |  |

## Style (ST)

| Check | Staticcheck | Glippy | Status | Note |
| --- | --- | --- | --- | --- |
| ST1000 | Incorrect or missing package comment | `package-comment` | partial | Intended: generated files are never reported, for a missing or a malformed comment, because the fix belongs in the generator, though a package comment in one still counts for the package. Staticcheck reports both in generated files. |
| ST1001 | Dot imports are discouraged | `dot-import` | covered |  |
| ST1003 | Poorly chosen identifier | `identifier-naming` | covered |  |
| ST1005 | Incorrectly formatted error string | `error-string-format` | covered | Glippy skips generated files, which Staticcheck checks, and reads only constant expressions, so a local variable holding a constant string, which Staticcheck follows, is not reported. |
| ST1006 | Poorly chosen receiver name | `generic-receiver-name` | covered | Glippy also reports methods of generic types, which Staticcheck skips. |
| ST1008 | A function's error value should be its last return value | `error-not-last-result` | covered |  |
| ST1011 | Poorly chosen name for variable of type time.Duration | `duration-unit-suffix` | covered |  |
| ST1012 | Poorly chosen name for error variable | `error-variable-prefix` | covered | Glippy skips generated files, which Staticcheck checks. |
| ST1013 | Should use constants for HTTP error codes, not magic numbers | `http-status-literal` | covered | Intended: also reports, as golangci-lint's usestdlibvars does, a literal passed to WriteHeader, set in a status field of http.Response or httptest.ResponseRecorder, compared with one, or used as a switch case on one. Staticcheck checks only http.Error, http.Redirect, http.StatusText and http.RedirectHandler. |
| ST1015 | A switch's default case should be the first or last case | `default-case-position` | covered |  |
| ST1016 | Use consistent method receiver names | `inconsistent-receiver-name` | covered | Reports each method whose receiver name differs from the type's most common one; Staticcheck reports one finding per type, often on another method, so the same type shows on both sides of a comparison. |
| ST1017 | Don't use Yoda conditions | `yoda-condition` | covered |  |
| ST1018 | Avoid zero-width and control characters in string literals | `invisible-character-literal` | covered |  |
| ST1019 | Importing the same package multiple times | `duplicate-import` | covered |  |
| ST1020 | The documentation of an exported function should start with the function's name | `exported-api-documentation` | partial | Intended: needs require-documentation disabled, accepts punctuation or a line break after the name where Staticcheck requires a space, and lets a grouped declaration comment count for the whole group, because gofmt and godoc treat those forms as documentation. |
| ST1021 | The documentation of an exported type should start with type's name | `exported-api-documentation` | partial | Intended: needs require-documentation disabled, accepts punctuation or a line break after the name where Staticcheck requires a space, and lets a grouped declaration comment count for the whole group, because gofmt and godoc treat those forms as documentation. |
| ST1022 | The documentation of an exported variable or constant should start with variable's name | `exported-api-documentation` | partial | Intended: needs require-documentation disabled, accepts punctuation or a line break after the name where Staticcheck requires a space, and lets a grouped declaration comment count for the whole group, because gofmt and godoc treat those forms as documentation. |
| ST1023 | Redundant type in variable declaration | `redundant-type-declaration` | partial | Reports all of Staticcheck's test cases. Intended: it also reports package-level and blank variables, and leaves out specs with several names and typed constant expressions other than a literal, a constant name or a conversion, where dropping the type could change it. |

## Quick fixes (QF)

| Check | Staticcheck | Glippy | Status | Note |
| --- | --- | --- | --- | --- |
| QF1001 | Apply De Morgan's law |  | out of scope | An editor quick fix; Staticcheck reports no finding for it. |
| QF1002 | Convert untagged switch to tagged switch |  | out of scope | An editor quick fix; Staticcheck reports no finding for it. |
| QF1003 | Convert if/else-if chain to tagged switch |  | out of scope | An editor quick fix; Staticcheck reports no finding for it. |
| QF1004 | Use 'strings.ReplaceAll' instead of 'strings.Replace' with 'n == -1' |  | out of scope | An editor quick fix; Staticcheck reports no finding for it. |
| QF1005 | Expand call to 'math.Pow' |  | out of scope | An editor quick fix; Staticcheck reports no finding for it. manual-hypot reports the math.Pow form of a hypotenuse. |
| QF1006 | Lift 'if'+'break' into loop condition |  | out of scope | An editor quick fix; Staticcheck reports no finding for it. |
| QF1007 | Merge conditional assignment into variable declaration |  | out of scope | An editor quick fix; Staticcheck reports no finding for it. |
| QF1008 | Omit embedded fields from selector expression |  | out of scope | An editor quick fix; Staticcheck reports no finding for it. |
| QF1009 | Use 'time.Time.Equal' instead of '==' operator |  | out of scope | An editor quick fix; Staticcheck reports no finding for it. |
| QF1010 | Convert slice of bytes to string when printing it |  | out of scope | An editor quick fix; Staticcheck reports no finding for it. |
| QF1011 | Omit redundant type from variable declaration |  | out of scope | An editor quick fix; Staticcheck reports no finding for it. redundant-type-declaration reports the redundant type as a finding. |
| QF1012 | Use 'fmt.Fprintf(x, ...)' instead of 'x.Write(fmt.Sprintf(...))' |  | out of scope | An editor quick fix; Staticcheck reports no finding for it. |

## Unused code (U1000)

| Check | Staticcheck | Glippy | Status | Note |
| --- | --- | --- | --- | --- |
| U1000 | Unused code | `unused-identifier` | covered | Type parameters count as used, as in Staticcheck; the opt-in report-type-parameters option also reports unused ones. |

## Summary

Of 161 checks, 122 are covered, 25 partially covered, 0 gaps and 14 out of scope.
