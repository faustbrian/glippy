package nilability

import (
	"go/types"
	"testing"
)

// TestPassthroughKeepsCalleeResults covers returning a callee's results
// directly: a result the callee may return nil beside a passing guard stays
// may-nil, while one the callee guards by its own result stays guarded.
func TestPassthroughKeepsCalleeResults(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
var dummy bool
func nilWithTrue() (*int, bool) {
	if dummy {
		return nil, true
	}
	return nil, false
}
func guarded() (*int, bool) {
	if dummy {
		return new(int), true
	}
	return nil, false
}
func passNilWithTrue() (*int, bool) { return nilWithTrue() }
func passGuarded() (*int, bool) { return guarded() }
func recursive(n int) (*int, bool) {
	if n == 0 {
		return nil, false
	}
	return recursive(n - 1)
}
func withError() (*int, error) {
	if dummy {
		return nil, errFailed
	}
	return new(int), nil
}
type failed struct{}
func (failed) Error() string { return "" }
var errFailed error = failed{}
func wrapOnError() (*int, error) {
	v, err := withError()
	if err != nil {
		return v, err
	}
	return v, nil
}
func wrapOnOk() (*int, bool) {
	v, ok := guarded()
	if !ok {
		return v, ok
	}
	return v, true
}
func silentWrappedError() int {
	v, err := wrapOnError()
	if err != nil {
		return 0
	}
	return *v
}
func failWith(err error) (*int, error) { return nil, err }
func wrapFailure(c bool) (*int, error) {
	if c {
		return failWith(errFailed)
	}
	return new(int), nil
}
func silentWrappedFailure(c bool) int {
	v, err := wrapFailure(c)
	if err != nil {
		return 0
	}
	return *v
}
func wrapNilOnFalse() (*int, bool) {
	v, ok := nilWithTrue()
	if !ok {
		return v, ok
	}
	return new(int), true
}
func unknownErr() error
func wrapUnknownError() (*int, error) { return failWith(unknownErr()) }
func mutualA(n int) (*int, bool) {
	if n == 0 {
		return nil, true
	}
	return mutualB(n - 1)
}
func mutualB(n int) (*int, bool) { return mutualA(n) }
func twoFlags() (*int, bool, bool) {
	if dummy {
		return nil, false, true
	}
	return new(int), true, false
}
func passKnownFalse() (*int, bool) {
	v, a, b := twoFlags()
	if !a {
		return v, a
	}
	println(b)
	return new(int), true
}
func reportedMutualChecked() int {
	if v, ok := mutualB(1); ok {
		return *v
	}
	return 0
}
func reportedThroughPassthrough() int {
	if v, ok := passNilWithTrue(); ok {
		return *v
	}
	return 0
}
func nilOnTrue() (*int, bool) {
	if dummy {
		return nil, true
	}
	return new(int), false
}
func passInverted() (*int, bool) { return nilOnTrue() }
func reportedInvertedPassthrough() int {
	if v, ok := passInverted(); ok {
		return *v
	}
	return 0
}
func silentInvertedPassthroughChecked() int {
	if v, ok := passInverted(); !ok {
		return *v
	}
	return 0
}
type box struct{ ok bool }
func knownFalseByLoad(c bool) (*int, bool) {
	v, ok := nilOnTrue()
	bx := &box{ok: ok}
	b := bx.ok
	if c {
		if b {
			return new(int), true
		}
		if !ok {
			return new(int), false
		}
	} else if b {
		return new(int), true
	}
	return v, b
}
func silentGuardedPassthrough() int {
	if v, ok := passGuarded(); ok {
		return *v
	}
	return 0
}
`,
		Config{},
	)
	if state := summaryOf(t, solved, pkg, "passNilWithTrue").Results[0].State;
		state != ResultMayNil {
		t.Errorf("passNilWithTrue result 0 = %v, want may-nil", state)
	}
	// An error the function cannot see keeps the convention that a nil
	// beside it is guarded by it.
	for _, name := range
		[]string{
			"passGuarded",
			"recursive",
			"wrapOnError",
			"wrapOnOk",
			"wrapUnknownError",
			"wrapNilOnFalse",
		} {
		if state := summaryOf(t, solved, pkg, name).Results[0].State;
			state != ResultNilWithError {
			t.Errorf("%s result 0 = %v, want nil-with-error", name, state)
		}
	}
	for _, name := range []string{"reportedThroughPassthrough", "reportedInvertedPassthrough"} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 1 {
			t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
		}
	}
	// A value guarded only by a bool it is not returned beside, b, maps
	// the returned bool a, known false at the return, as a plain guard.
	if result := summaryOf(t, solved, pkg, "passKnownFalse").Results[0];
		result.State != ResultNilWithError ||
			result.Guards != 1 << 1 ||
			result.Inverted != 0 {
		t.Errorf(
			"passKnownFalse result 0 = %+v, want nil-with-error on plain guard g2",
			result,
		)
	}
	// A passthrough keeps the callee's inverted guard (DEVELOP-7318).
	if result := summaryOf(t, solved, pkg, "passInverted").Results[0];
		result.State != ResultNilWithError ||
			result.Inverted != result.Guards ||
			result.Guards == 0 {
		t.Errorf(
			"passInverted result 0 = %+v, want nil-with-error on an inverted guard",
			result,
		)
	}
	for _, name := range
		[]string{
			"silentGuardedPassthrough",
			"silentWrappedError",
			"silentWrappedFailure",
			"silentInvertedPassthroughChecked",
		} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v", name, sinkLabels(sinks))
		}
	}
	// A load that forwards to ok, known false only on a merge whose other
	// edge is dead, keeps v's guard on ok inverted: the mapping stays
	// sound where the returned bool is known false.
	if result := summaryOf(t, solved, pkg, "knownFalseByLoad").Results[0];
		result.State != ResultNilWithError ||
			result.Guards != 1 << 1 ||
			result.Inverted != 1 << 1 {
		t.Errorf(
			"knownFalseByLoad result 0 = %+v, want nil-with-error on g2 inverted",
			result,
		)
	}
	// A cycle whose function returns nil beside true is nil exactly where
	// ok is true, which the passthrough now keeps as an inverted guard
	// (DEVELOP-7318), so a caller checking ok is still reported.
	for _, name := range []string{"mutualA", "mutualB"} {
		result := summaryOf(t, solved, pkg, name).Results[0]
		if result.State != ResultNilWithError ||
			result.Inverted != result.Guards ||
			result.Guards == 0 {
			t.Errorf(
				"%s result 0 = %+v, want nil-with-error on an inverted guard",
				name,
				result,
			)
		}
	}
	if sinks := Analyze(pkg.Func("reportedMutualChecked"), solved).Sinks(); len(sinks) != 1 {
		t.Errorf("reportedMutualChecked: %v, want one finding", sinkLabels(sinks))
	}
}

// TestPassthroughKeepsShapeEntryPolarity covers the fields of a callee's
// result returned directly: an entry nil only where ok is true keeps that
// inverted guard, and one nil only where ok is false keeps its plain guard
// (DEVELOP-7416).
func TestPassthroughKeepsShapeEntryPolarity(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
var dummy bool
type S struct{ F *int }
func fieldNilOnTrue() (*S, bool) {
	if dummy {
		return &S{}, true
	}
	return &S{F: new(int)}, false
}
func fieldNilOnFalse() (*S, bool) {
	if dummy {
		return &S{F: new(int)}, true
	}
	return &S{}, false
}
func passFieldNilOnTrue() (*S, bool) { return fieldNilOnTrue() }
func passFieldNilOnFalse() (*S, bool) { return fieldNilOnFalse() }
func reportedDirect() int {
	if s, ok := fieldNilOnTrue(); ok {
		return *s.F
	}
	return 0
}
func reportedThroughPassthrough() int {
	if s, ok := passFieldNilOnTrue(); ok {
		return *s.F
	}
	return 0
}
func silentThroughPassthroughChecked() int {
	if s, ok := passFieldNilOnTrue(); !ok {
		return *s.F
	}
	return 0
}
func silentPlainThroughPassthrough() int {
	if s, ok := passFieldNilOnFalse(); ok {
		return *s.F
	}
	return 0
}
func reportedPlainThroughPassthroughUnchecked() int {
	s, _ := passFieldNilOnFalse()
	return *s.F
}
func fieldBesideOk() (*int, bool) {
	s, ok := fieldNilOnTrue()
	return s.F, ok
}
type failed struct{}
func (failed) Error() string { return "" }
var errFailed error = failed{}
func fieldNilOnTrueOrError() (*S, bool, error) {
	if dummy {
		return &S{}, true, nil
	}
	if !dummy {
		return &S{}, true, errFailed
	}
	return &S{F: new(int)}, false, nil
}
var lastErr error
func errorNotReturned() (*int, bool) {
	s, ok, err := fieldNilOnTrueOrError()
	f := s.F
	lastErr = err
	return f, ok
}
func fieldMutualA(n int) (*S, bool) {
	if n == 0 {
		return &S{}, true
	}
	return fieldMutualB(n - 1)
}
func fieldMutualB(n int) (*S, bool) { return fieldMutualA(n) }
func reportedFieldMutualChecked() int {
	if s, ok := fieldMutualB(1); ok {
		return *s.F
	}
	return 0
}
`,
		Config{},
	)
	field := FieldPath{Len: 1}
	for _, check := range
		[]struct {
			name string
			inverted uint64
		}{
			{name: "passFieldNilOnTrue", inverted: 1 << 1},
			{name: "passFieldNilOnFalse", inverted: 0},
		} {
		summary := summaryOf(t, solved, pkg, check.name)
		if len(summary.Shapes) == 0 {
			t.Errorf("%s: no shape, want an entry for F", check.name)
			continue
		}
		entry, found := summary.Shapes[0].entry(field)
		if !found ||
			entry.State != ResultNilWithError ||
			entry.Guards != 1 << 1 ||
			entry.Inverted != check.inverted {
			t.Errorf(
				"%s field F = %+v (found %v), want nil-with-error on g2 inverted %b",
				check.name,
				entry,
				found,
				check.inverted,
			)
		}
	}
	// A shape entry returned beside the ok it is inverted on becomes a
	// top-level result inverted on it.
	if result := summaryOf(t, solved, pkg, "fieldBesideOk").Results[0];
		result.State != ResultNilWithError ||
			result.Guards != 1 << 1 ||
			result.Inverted != 1 << 1 {
		t.Errorf("fieldBesideOk result 0 = %+v, want nil-with-error on g2 inverted", result)
	}
	// A value also guarded by an error it is not returned beside cannot
	// keep its guards, so it is may-nil.
	if summary := summaryOf(t, solved, pkg, "fieldNilOnTrueOrError"); len(summary.Shapes) == 0 {
		t.Errorf("fieldNilOnTrueOrError: no shape, want an entry for F")
	} else if entry, found := summary.Shapes[0].entry(field);
		!found ||
			entry.State != ResultNilWithError ||
			entry.Guards != 1 << 1 | 1 << 2 ||
			entry.Inverted != 1 << 1 {
		t.Errorf(
			"fieldNilOnTrueOrError field F = %+v (found %v), want nil-with-error on g2 inverted and g3",
			entry,
			found,
		)
	}
	if state := summaryOf(t, solved, pkg, "errorNotReturned").Results[0].State;
		state != ResultMayNil {
		t.Errorf(
			"errorNotReturned result 0 = %+v, want may-nil",
			summaryOf(t, solved, pkg, "errorNotReturned").Results[0],
		)
	}
	// A cycle that returns a struct with a nil field beside true settles
	// with the field nil exactly where ok is true.
	for _, name := range []string{"fieldMutualA", "fieldMutualB"} {
		summary := summaryOf(t, solved, pkg, name)
		var entry Result
		found := len(summary.Shapes) != 0
		if found {
			entry, found = summary.Shapes[0].entry(field)
		}
		if !found ||
			entry.State != ResultNilWithError ||
			entry.Guards != 1 << 1 ||
			entry.Inverted != 1 << 1 {
			t.Errorf(
				"%s field F = %+v (found %v), want nil-with-error on g2 inverted",
				name,
				entry,
				found,
			)
		}
	}
	for _, name := range
		[]string{
			"reportedDirect",
			"reportedThroughPassthrough",
			"reportedPlainThroughPassthroughUnchecked",
			"reportedFieldMutualChecked",
		} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 1 {
			t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
		}
	}
	for _, name := range
		[]string{"silentThroughPassthroughChecked", "silentPlainThroughPassthrough"} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v, want none", name, sinkLabels(sinks))
		}
	}
}

func TestPassthroughKeepsShapeEntryMayNil(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
var dummy, other bool
type S struct{ F *int }
func fieldNilOnBoth() (*S, bool) {
	if dummy {
		return &S{}, true
	}
	if other {
		return &S{}, false
	}
	return &S{F: new(int)}, true
}
func fieldNilOnTrue() (*S, bool) {
	if dummy {
		return &S{}, true
	}
	return &S{F: new(int)}, false
}
func fieldNilOnFalse() (*S, bool) {
	if dummy {
		return &S{F: new(int)}, true
	}
	return &S{}, false
}
func passFieldNilOnBoth() (*S, bool) { return fieldNilOnBoth() }
func passFieldNilOnTrue() (*S, bool) { return fieldNilOnTrue() }
func passFieldNilOnFalse() (*S, bool) { return fieldNilOnFalse() }
func reportedDirect() int {
	if s, ok := fieldNilOnBoth(); ok {
		return *s.F
	}
	return 0
}
func reportedThroughPassthrough() int {
	if s, ok := passFieldNilOnBoth(); ok {
		return *s.F
	}
	return 0
}
func reportedThroughPassthroughChecked() int {
	if s, ok := passFieldNilOnBoth(); !ok {
		return *s.F
	}
	return 0
}
func fieldMutualA(n int) (*S, bool) {
	if n == 0 {
		return fieldNilOnBoth()
	}
	return fieldMutualB(n - 1)
}
func fieldMutualB(n int) (*S, bool) { return fieldMutualA(n) }
func nilOrParam(y *int, i int) (*int, bool) {
	switch i {
	case 1:
		return nil, false
	case 2:
		return y, true
	}
	return nilOrParam(y, i - 1)
}
func silentParamPassthrough(i int) int {
	if v, ok := nilOrParam(&i, i); ok {
		return *v
	}
	return 0
}
func h() (*int, bool) { return nilOrParam(nil, 1) }
func reportedH() int {
	if v, ok := h(); ok {
		return *v
	}
	return 0
}
func innerGuarded() (*int, bool) {
	if dummy {
		return nil, false
	}
	return new(int), true
}
func refinedPassthrough() (*int, bool) {
	v, ok := innerGuarded()
	if v == nil {
		return v, ok
	}
	return v, ok
}
func silentRefined() int {
	if v, ok := refinedPassthrough(); ok {
		return *v
	}
	return 0
}
func id2(a, b *int) (*int, bool) {
	if dummy {
		return a, true
	}
	return b, true
}
func w(p *int) (*int, bool) { return id2(p, nil) }
func reportedW(i int) int {
	if v, ok := w(&i); ok {
		return *v
	}
	return 0
}
func inner2(a, b *int, i int) (*int, bool) {
	switch i {
	case 1:
		return nil, false
	case 2:
		return a, true
	}
	return b, true
}
var m map[string]*int
func wrap(p *int, k string) (*int, bool) {
	x := m[k]
	if x == nil {
		return nil, false
	}
	return inner2(x, p, 0)
}
func silentWrap(i int, k string) int {
	if v, ok := wrap(&i, k); ok {
		return *v
	}
	return 0
}
func reportedFieldMutual() int {
	if s, ok := fieldMutualB(1); ok {
		return *s.F
	}
	return 0
}
`,
		Config{},
	)
	field := FieldPath{Len: 1}
	entryOf := func(name string) (Result, bool) {
		summary := summaryOf(t, solved, pkg, name)
		if len(summary.Shapes) == 0 {
			return Result{}, false
		}
		return summary.Shapes[0].entry(field)
	}
	// A field nil whether ok is true or false stays may-nil through a
	// passthrough and a cycle of them.
	for _, name := range
		[]string{"fieldNilOnBoth", "passFieldNilOnBoth", "fieldMutualA", "fieldMutualB"} {
		if entry, found := entryOf(name); !found || entry.State != ResultMayNil {
			t.Errorf("%s field F = %+v (found %v), want may-nil", name, entry, found)
		}
	}
	// The guarded polarities stay as they are.
	for _, check := range
		[]struct {
			name string
			inverted uint64
		}{
			{name: "passFieldNilOnTrue", inverted: 1 << 1},
			{name: "passFieldNilOnFalse", inverted: 0},
		} {
		if entry, found := entryOf(check.name);
			!found ||
				entry.State != ResultNilWithError ||
				entry.Guards != 1 << 1 ||
				entry.Inverted != check.inverted {
			t.Errorf(
				"%s field F = %+v (found %v), want nil-with-error on g2 inverted %b",
				check.name,
				entry,
				found,
				check.inverted,
			)
		}
	}
	// A guarded result that a parameter may also make nil is may-nil at
	// its own recursive passthrough only through that parameter, so it
	// keeps its guard and the parameter rather than becoming may-nil.
	if result := summaryOf(t, solved, pkg, "nilOrParam").Results[0];
		result.State != ResultNilWithError ||
			result.Guards != 1 << 1 ||
			result.Inverted != 0 ||
			result.Params != 1 << 1 {
		t.Errorf("nilOrParam result 0 = %+v, want nil-with-error on g2 from y", result)
	}
	// A check of the passed-through value refines it at the return without
	// changing what the callee returns, so the guard stays.
	if result := summaryOf(t, solved, pkg, "refinedPassthrough").Results[0];
		result.State != ResultNilWithError ||
			result.Guards != 1 << 1 ||
			result.Inverted != 0 {
		t.Errorf("refinedPassthrough result 0 = %+v, want nil-with-error on g2", result)
	}
	// An argument checked non-nil before the call is no nil source, so the
	// passthrough keeps its guard and the parameter beside it.
	if result := summaryOf(t, solved, pkg, "wrap").Results[0];
		result.State != ResultNilWithError ||
			result.Guards != 1 << 1 ||
			result.Inverted != 0 ||
			result.Params != 1 << 1 {
		t.Errorf("wrap result 0 = %+v, want nil-with-error on g2 from p", result)
	}
	for _, name := range []string{"silentParamPassthrough", "silentRefined", "silentWrap"} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v, want none", name, sinkLabels(sinks))
		}
	}
	// A nil argument is a nil source of its own beside a parameter, and
	// one passed for a guarded result's parameter makes it nil beside
	// true, so both passthroughs are may-nil.
	for _, name := range []string{"w", "h"} {
		if result := summaryOf(t, solved, pkg, name).Results[0];
			result.State != ResultMayNil {
			t.Errorf("%s result 0 = %+v, want may-nil", name, result)
		}
	}
	for _, name := range
		[]string{
			"reportedDirect",
			"reportedThroughPassthrough",
			"reportedThroughPassthroughChecked",
			"reportedFieldMutual",
			"reportedH",
			"reportedW",
		} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 1 {
			t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
		}
	}
}

// TestPassthroughKeepsRefinedInvertedGuard covers a check of a passed-through
// value before the return: the callee's inverted guard stays, read from
// the value's definition rather than its refined state (DEVELOP-7444).
func TestPassthroughKeepsRefinedInvertedGuard(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
var dummy bool
type S struct{ F *int }
func inner() (*int, bool) {
	if dummy {
		return nil, true
	}
	return new(int), false
}
func p() (*int, bool) {
	v, ok := inner()
	if v == nil {
		return v, ok
	}
	return v, ok
}
func silentP() int {
	if v, ok := p(); !ok {
		return *v
	}
	return 0
}
func reportedP() int {
	if v, ok := p(); ok {
		return *v
	}
	return 0
}
func fieldNilOnTrue() (*S, bool) {
	if dummy {
		return &S{}, true
	}
	return &S{F: new(int)}, false
}
func q() (*S, bool) {
	s, ok := fieldNilOnTrue()
	if s.F == nil {
		return s, ok
	}
	return s, ok
}
func silentQ() int {
	if s, ok := q(); !ok {
		return *s.F
	}
	return 0
}
func reportedQ() int {
	if s, ok := q(); ok {
		return *s.F
	}
	return 0
}
`,
		Config{},
	)
	if result := summaryOf(t, solved, pkg, "p").Results[0];
		result.State != ResultNilWithError ||
			result.Guards != 1 << 1 ||
			result.Inverted != 1 << 1 {
		t.Errorf("p result 0 = %+v, want nil-with-error on g2 inverted", result)
	}
	summary := summaryOf(t, solved, pkg, "q")
	var entry Result
	found := len(summary.Shapes) != 0
	if found {
		entry, found = summary.Shapes[0].entry(FieldPath{Len: 1})
	}
	if !found ||
		entry.State != ResultNilWithError ||
		entry.Guards != 1 << 1 ||
		entry.Inverted != 1 << 1 {
		t.Errorf(
			"q field F = %+v (found %v), want nil-with-error on g2 inverted",
			entry,
			found,
		)
	}
	for _, name := range []string{"silentP", "silentQ"} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v, want none", name, sinkLabels(sinks))
		}
	}
	for _, name := range []string{"reportedP", "reportedQ"} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 1 {
			t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
		}
	}
}

// TestPassthroughDefinitionBounds covers where a passthrough's definition
// does not decide alone: an element written after the call holds what was
// written, and a guard the return's facts passed no longer applies
// (DEVELOP-7444).
func TestPassthroughDefinitionBounds(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
var dummy, other bool
type failed struct{}
func (failed) Error() string { return "" }
var errFailed error = failed{}
func elementNilOnTrue() ([]*int, bool) {
	s := make([]*int, 1)
	if dummy {
		s[0] = nil
		return s, true
	}
	s[0] = new(int)
	return s, false
}
func passElementNilOnTrue() ([]*int, bool) { return elementNilOnTrue() }
func elementWritten() ([]*int, bool) {
	s, ok := elementNilOnTrue()
	s[0] = nil
	return s, ok
}
func reportedElementWritten() int {
	if s, ok := elementWritten(); !ok {
		return *s[0]
	}
	return 0
}
func elementNilOnBoth() ([]*int, bool) {
	s := make([]*int, 1)
	s[0] = nil
	if dummy {
		return s, true
	}
	return s, false
}
var calls int
func unrelated() { calls++ }
func elementNilOnBothAcrossCall() ([]*int, bool) {
	s, ok := elementNilOnBoth()
	unrelated()
	return s, ok
}
func reportedElementAcrossCall() int {
	if s, ok := elementNilOnBothAcrossCall(); ok {
		return *s[0]
	}
	return 0
}
func nilOnTrueOrError() (*int, error, bool) {
	if dummy {
		return nil, nil, true
	}
	if other {
		return nil, errFailed, false
	}
	return new(int), nil, false
}
func errorPassed() (*int, bool) {
	v, err, ok := nilOnTrueOrError()
	if err != nil {
		return new(int), false
	}
	return v, ok
}
func silentErrorPassed() int {
	if v, ok := errorPassed(); !ok {
		return *v
	}
	return 0
}
func reportedErrorPassed() int {
	if v, ok := errorPassed(); ok {
		return *v
	}
	return 0
}
`,
		Config{},
	)
	elementOf := func(name string) (Result, bool) {
		summary := summaryOf(t, solved, pkg, name)
		if len(summary.Shapes) == 0 {
			return Result{}, false
		}
		return summary.Shapes[0].entry(elementPath)
	}
	// The callee's elements are nil only where ok is true, and a plain
	// passthrough keeps that.
	for _, name := range []string{"elementNilOnTrue", "passElementNilOnTrue"} {
		if entry, found := elementOf(name);
			!found ||
				entry.State != ResultNilWithError ||
				entry.Guards != 1 << 1 ||
				entry.Inverted != 1 << 1 {
			t.Errorf(
				"%s elements = %+v (found %v), want nil-with-error on g2 inverted",
				name,
				entry,
				found,
			)
		}
	}
	// A nil written over an element after the call is nil whatever ok is.
	if entry, found := elementOf("elementWritten"); found && entry.Inverted != 0 {
		t.Errorf("elementWritten elements = %+v, want no inverted guard", entry)
	}
	// An unrelated call after the call does not hide that the callee's
	// elements may be nil whatever ok is.
	for _, name := range []string{"elementNilOnBoth", "elementNilOnBothAcrossCall"} {
		if entry, found := elementOf(name); !found || entry.State != ResultMayNil {
			t.Errorf("%s elements = %+v (found %v), want may-nil", name, entry, found)
		}
	}
	// The error guard has passed at the return, so only ok's remains.
	for _, name := range []string{"errorPassed"} {
		if result := summaryOf(t, solved, pkg, name).Results[0];
			result.State != ResultNilWithError ||
				result.Guards != 1 << 1 ||
				result.Inverted != 1 << 1 {
			t.Errorf(
				"%s result 0 = %+v, want nil-with-error on g2 inverted",
				name,
				result,
			)
		}
	}
	for _, name := range []string{"silentErrorPassed"} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v, want none", name, sinkLabels(sinks))
		}
	}
	for _, name := range
		[]string{
			"reportedElementWritten",
			"reportedElementAcrossCall",
			"reportedErrorPassed",
		} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 1 {
			t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
		}
	}
}

// TestPassthroughWrittenElement covers an element written between a
// passthrough's call and its return: a nil written there may be nil
// whatever the returned ok is, while a non-nil write or an unrelated call
// keeps the callee's guard (DEVELOP-7447).
func TestPassthroughWrittenElement(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
var dummy bool
func inner() ([]*int, bool) { return []*int{new(int)}, dummy }
func p() ([]*int, bool) {
	s, ok := inner()
	s[0] = nil
	return s, ok
}
func reportedP() {
	if s, ok := p(); ok {
		_ = *s[0]
	}
}
func elementNilOnFalse() ([]*int, bool) {
	s := make([]*int, 1)
	if dummy {
		s[0] = new(int)
		return s, true
	}
	s[0] = nil
	return s, false
}
func elementNilOnTrue() ([]*int, bool) {
	s := make([]*int, 1)
	if dummy {
		s[0] = nil
		return s, true
	}
	s[0] = new(int)
	return s, false
}
func nilOverGuarded() ([]*int, bool) {
	s, ok := elementNilOnFalse()
	s[0] = nil
	return s, ok
}
func reportedNilOverGuarded() {
	if s, ok := nilOverGuarded(); ok {
		_ = *s[0]
	}
}
func nonNilWrite() ([]*int, bool) {
	s, ok := elementNilOnFalse()
	s[0] = new(int)
	return s, ok
}
func silentNonNilWrite() {
	if s, ok := nonNilWrite(); ok {
		_ = *s[0]
	}
}
var calls int
func unrelated() { calls++ }
func failedBranch() ([]*int, bool) {
	s, ok := elementNilOnFalse()
	if !ok {
		unrelated()
		return s, ok
	}
	return s, ok
}
func silentFailedBranch() {
	if s, ok := failedBranch(); ok {
		_ = *s[0]
	}
}
func plainAcrossCall() ([]*int, bool) {
	s, ok := elementNilOnFalse()
	unrelated()
	return s, ok
}
func invertedAcrossCall() ([]*int, bool) {
	s, ok := elementNilOnTrue()
	unrelated()
	return s, ok
}
func silentPlainAcrossCall() {
	if s, ok := plainAcrossCall(); ok {
		_ = *s[0]
	}
}
func reportedPlainAcrossCall() {
	if s, ok := plainAcrossCall(); !ok {
		_ = *s[0]
	}
}
func silentInvertedAcrossCall() {
	if s, ok := invertedAcrossCall(); !ok {
		_ = *s[0]
	}
}
func reportedInvertedAcrossCall() {
	if s, ok := invertedAcrossCall(); ok {
		_ = *s[0]
	}
}
`,
		Config{},
	)
	elementOf := func(name string) (Result, bool) {
		summary := summaryOf(t, solved, pkg, name)
		if len(summary.Shapes) == 0 {
			return Result{}, false
		}
		return summary.Shapes[0].entry(elementPath)
	}
	// A nil written after the call may be nil whatever ok is.
	for _, name := range []string{"p", "nilOverGuarded"} {
		if entry, found := elementOf(name); !found || entry.State != ResultMayNil {
			t.Errorf("%s elements = %+v (found %v), want may-nil", name, entry, found)
		}
	}
	// A non-nil write or an unrelated call keeps the callee's guard, in
	// its polarity, also on a return where ok is known false.
	for _, test := range
		[]struct {
			name string
			inverted uint64
		}{
			{"nonNilWrite", 0},
			{"failedBranch", 0},
			{"plainAcrossCall", 0},
			{"invertedAcrossCall", 1 << 1},
		} {
		if entry, found := elementOf(test.name);
			!found ||
				entry.State != ResultNilWithError ||
				entry.Guards != 1 << 1 ||
				entry.Inverted != test.inverted {
			t.Errorf(
				"%s elements = %+v (found %v), want nil-with-error on g2, inverted %b",
				test.name,
				entry,
				found,
				test.inverted,
			)
		}
	}
	for _, name := range
		[]string{
			"silentNonNilWrite",
			"silentFailedBranch",
			"silentPlainAcrossCall",
			"silentInvertedAcrossCall",
		} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v, want none", name, sinkLabels(sinks))
		}
	}
	for _, name := range
		[]string{
			"reportedP",
			"reportedNilOverGuarded",
			"reportedPlainAcrossCall",
			"reportedInvertedAcrossCall",
		} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 1 {
			t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
		}
	}
}

// TestPassthroughKeepsInvertedGuardInRecursion covers a refined
// passthrough inside a recursive component: a check of v for nil before
// the return keeps the callee's inverted guard there too (DEVELOP-7446).
func TestPassthroughKeepsInvertedGuardInRecursion(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
var dummy bool
func refinedA(n int) (*int, bool) {
	if n == 0 {
		return nil, true
	}
	if dummy {
		return new(int), false
	}
	v, ok := refinedB(n - 1)
	if v == nil {
		return v, ok
	}
	return v, ok
}
func refinedB(n int) (*int, bool) { return refinedA(n) }
func reportedRefinedChecked() int {
	if v, ok := refinedA(1); ok {
		return *v
	}
	return 0
}
func silentRefinedChecked() int {
	if v, ok := refinedA(1); !ok {
		return *v
	}
	return 0
}
func spinA() (*int, bool) {
	v, ok := spinB()
	if v == nil {
		return v, ok
	}
	return v, ok
}
func spinB() (*int, bool) { return spinA() }
`,
		Config{},
	)
	for _, name := range []string{"refinedA", "refinedB"} {
		result := summaryOf(t, solved, pkg, name).Results[0]
		if result.State != ResultNilWithError ||
			result.Guards != 1 << 1 ||
			result.Inverted != 1 << 1 {
			t.Errorf(
				"%s result 0 = %+v, want nil-with-error on g2 inverted",
				name,
				result,
			)
		}
	}
	// A cycle that never returns normally stays at Bottom while it solves
	// and settles as never returning.
	for _, name := range []string{"spinA", "spinB"} {
		if state := summaryOf(t, solved, pkg, name).Results[0].State;
			state != ResultNonNil {
			t.Errorf("%s result 0 = %v, want non-nil", name, state)
		}
	}
	if sinks := Analyze(pkg.Func("reportedRefinedChecked"), solved).Sinks(); len(sinks) != 1 {
		t.Errorf("reportedRefinedChecked: %v, want one finding", sinkLabels(sinks))
	}
	if sinks := Analyze(pkg.Func("silentRefinedChecked"), solved).Sinks(); len(sinks) != 0 {
		t.Errorf("silentRefinedChecked: %v, want none", sinkLabels(sinks))
	}
}

// TestNeverReturningFieldEffectExports covers a field written from a
// cycle that never returns: its effect settles as never returning, as its
// results do, so the package's facts still export (DEVELOP-7446).
func TestNeverReturningFieldEffectExports(t *testing.T) {
	solved, _ := solveTest(
		t,
		`
type U struct{ f *int }
func Store(p *U) *int { p.f = loop(p); return nil }
func loop(p *U) *int { Store(p); return loop(p) }
`,
		Config{},
	)
	if _, err := solved.Export(); err != nil {
		t.Errorf("Export: %v", err)
	}
	checkFixedPoint(t, 0, solved)
}

// TestDeclaredNeverReturningKeepsFixedPoint covers a declared function in
// a cycle that never returns: the declaration keeps the results it does
// not name unreached, so the cycle stays a fixed point, and a result it
// names is the declaration's (DEVELOP-7446).
func TestDeclaredNeverReturningKeepsFixedPoint(t *testing.T) {
	declare := func(results map[int]Result) Config {
		return Config{
			Declared: func(function *types.Func) (Declared, bool) {
				if function.Name() != "spinD" {
					return Declared{}, false
				}
				return Declared{Results: results, WritesNothing: true}, true
			},
		}
	}
	body := `
func spinA() (*int, bool) {
	v, ok := spinD()
	if v == nil {
		return v, ok
	}
	return v, ok
}
func spinD() (*int, bool) { return spinA() }
`
	solved, pkg := solveTest(t, body, declare(nil))
	checkFixedPoint(t, 0, solved)
	summary, _ := solved.Summary(pkg.Func("spinD").Object().(*types.Func))
	// The bool result is never Bottom, so only v is unreached.
	if summary.unreached != 1 {
		t.Errorf("spinD unreached = %b, want 1", summary.unreached)
	}
	solved, pkg = solveTest(t, body, declare(map[int]Result{0: {State: ResultMayNil}}))
	checkFixedPoint(t, 1, solved)
	summary, _ = solved.Summary(pkg.Func("spinD").Object().(*types.Func))
	if summary.unreached != 0 {
		t.Errorf("spinD unreached = %b, want 0", summary.unreached)
	}
	if state := summaryOf(t, solved, pkg, "spinA").Results[0].State; state != ResultMayNil {
		t.Errorf("spinA result 0 = %v, want may-nil through the declared result", state)
	}
}
