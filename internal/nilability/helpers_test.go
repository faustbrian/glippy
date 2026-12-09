package nilability

import "testing"

// TestNilCheckHelpers covers conditions inferred for functions that return
// one bool: a parameter non-nil at every return that can give true, or
// false, is non-nil after a call that gave it, in the same package and
// through the fact another package reads.
func TestNilCheckHelpers(t *testing.T) {
	body := `
type Context interface{ Done() <-chan struct{} }
func provided(ctx Context) bool { return ctx != nil }
func missing(ctx Context) bool {
	if ctx == nil {
		return true
	}
	return false
}
func isNil(value any) bool {
	if value == nil {
		return true
	}
	return false
}
func sometimes(ctx Context, c bool) bool {
	if c {
		return true
	}
	return ctx != nil
}
func use(ctx Context) { ctx.Done() }
func check(err error) {
	if err != nil {
		panic(err)
	}
}
func recovered(err error) {
	defer func() { _ = recover() }()
	if err != nil {
		panic(err)
	}
}
func sometimesCheck(err error) {
	if err != nil && c {
		panic(err)
	}
}
type failure struct{}
func (failure) Error() string { return "" }
func load(fail bool) (*T, error) {
	if fail {
		return nil, failure{}
	}
	return &T{}, nil
}
func silentChecked(fail bool) int {
	value, err := load(fail)
	check(err)
	return value.f
}
func reportedSometimesChecked(fail bool) int {
	value, err := load(fail)
	sometimesCheck(err)
	return value.f
}
func silentProvided(ctx Context) {
	if !provided(ctx) {
		return
	}
	use(ctx)
}
func silentMissing(ctx Context) {
	if missing(ctx) {
		return
	}
	use(ctx)
}
func silentLocalInterfaceHelper() {
	var ctx Context
	if c {
		ctx = impl{}
	}
	if isNil(ctx) {
		return
	}
	use(ctx)
}
func silentInterfaceHelper(ctx Context) {
	if isNil(ctx) {
		return
	}
	use(ctx)
}
type impl struct{}
func (impl) Done() <-chan struct{} { return nil }
func reportedPointerThroughInterface() int {
	var value *T
	if c {
		value = &T{}
	}
	if isNil(value) {
		return 0
	}
	return value.f
}
func reportedSometimes() {
	var ctx Context
	if c {
		ctx = impl{}
	}
	if !sometimes(ctx, c) {
		return
	}
	use(ctx)
}
`
	solved, pkg := solveTest(t, body, Config{})
	for name, want := range map[string]int{"check": 1, "sometimesCheck": 0, "recovered": 0} {
		summary := summaryOf(t, solved, pkg, name)
		if len(summary.ReturnsOnlyIf) != want {
			t.Errorf(
				"%s returns-only-if = %v, want %d",
				name,
				summary.ReturnsOnlyIf,
				want,
			)
		}
		fact, err := NewFact(summary)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := fact.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		var decoded FunctionNilability
		if err := decoded.UnmarshalBinary(encoded); err != nil {
			t.Fatal(err)
		}
		if got := len(decoded.Summary().ReturnsOnlyIf); got != want {
			t.Errorf("%s fact returns-only-if = %d, want %d", name, got, want)
		}
	}
	for name, want := range
		map[string]struct {
			trueOnlyIf, falseOnlyIf int
		}{"provided": {1, 0}, "missing": {0, 1}, "isNil": {0, 1}, "sometimes": {0, 0}} {
		summary := summaryOf(t, solved, pkg, name)
		if len(summary.TrueOnlyIf) != want.trueOnlyIf ||
			len(summary.FalseOnlyIf) != want.falseOnlyIf {
			t.Errorf(
				"%s conditions = %v / %v, want %d / %d",
				name,
				summary.TrueOnlyIf,
				summary.FalseOnlyIf,
				want.trueOnlyIf,
				want.falseOnlyIf,
			)
		}
		fact, err := NewFact(summary)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := fact.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		var decoded FunctionNilability
		if err := decoded.UnmarshalBinary(encoded); err != nil {
			t.Fatal(err)
		}
		round := decoded.Summary()
		if len(round.TrueOnlyIf) != want.trueOnlyIf ||
			len(round.FalseOnlyIf) != want.falseOnlyIf {
			t.Errorf(
				"%s fact conditions = %v / %v",
				name,
				round.TrueOnlyIf,
				round.FalseOnlyIf,
			)
		}
	}
	for name, reported := range
		map[string]bool{
			"silentProvided": false,
			"silentMissing": false,
			"silentInterfaceHelper": false,
			"silentLocalInterfaceHelper": false,
			"reportedPointerThroughInterface": true,
			"reportedSometimes": true,
			"silentChecked": false,
			"reportedSometimesChecked": true,
		} {
		sinks := solved.Function(pkg.Func(name)).Sinks()
		if got := len(sinks) != 0; got != reported {
			t.Errorf(
				"%s reports %v, want %v: %v",
				name,
				got,
				reported,
				sinkLabels(sinks),
			)
		}
	}
}
