# Example Without Output Rule Admission, 2026-12-12

## Defect

go test runs an `Example` function only when it ends with an
`// Output:` or `// Unordered output:` comment, and fails it when the
printed output differs. Without one the example is compiled and shown in
documentation but never run:

```go
func ExampleParse() {
	fmt.Println(Parse("1")) // never checked
}
```

It can stop working, or print something else, without any test failing.
This is candidate 5 of the
[test-quality survey](test-quality-rules-survey-2026-12-07.md).

## Existing Coverage

`go vet`'s tests analyzer checks example names and signatures, not their
output comments. golangci-lint reports the same as `testableexamples`.
No Glippy rule does.

## Contract

In a `_test.go` file the rule reports every function that go/doc
recognizes as an example, as `doc.Examples` finds it, and that has no
output comment: a top-level function without receiver, parameters or
results whose name is `Example` or starts with `Example` followed by
anything but a lower-case letter. An empty `// Output:` counts as
output, since go test then runs the example and checks that it prints
nothing, and the output comment is matched as go/doc matches it, so
`// output:` in any case counts. The finding is at the function name.

## Near Misses

Each has a fixture: an example with output, with unordered output, with
an empty output comment, with a lower-case `output:` comment, a function
named `Examplelowercase`, an example-like function with a parameter or a
result, a method named `Example`, a test function, and an example in a
non-test file.

Positive fixtures cover `Example`, an example for a function, for a
method, with a suffix, and one with a trailing comment that is not an
output comment.

## False-Positive Boundary

A reported example is never run by go test, which is exact. Keeping an
example compile-only is a documented Go choice for code that needs a live
service, so a finding is a decision to confirm, not a defect.

## Preset

The rule joins `restriction`: every survey sample and most hits below are
deliberate compile-only examples, so it suits projects that want every
example run.

## Tier, Generated Files, Versions, And Suppressions

The rule is syntax-only and reads only the file it reports on; it relies
on go/doc's example selection and output matching, so it follows go
test exactly. It skips generated files, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

No fix is offered. The expected output, and whether the example should
run at all, are author decisions.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the external
application codebase, apart from two applications under rework, reports
38 examples in seven Golib modules: go-kafka (12), go-identity (11),
go-event-sourcing (4), go-prompts (4), go-rabbitmq-streams (4), go-queue
(2) and go-identifier (1). The sampled ones connect to a broker or a
server, as the survey found. The external application codebase has no
examples.

## Compatibility

This is a new rule in the `restriction` preset, which only exact rule
selection enables; it does not change any profile or existing rule, so it
is a minor change.
