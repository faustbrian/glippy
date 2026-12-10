package nilability

import (
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// TestGuardSets covers values nil beside several guards: an error or a bool
// that marks the nil when it is true, as a try function's wait result, and a
// bool that is not the last result.
func TestGuardSets(t *testing.T) {
	body := `
type failure struct{}
func (failure) Error() string { return "" }
var errOpen error = failure{}
func try(mode int) (*T, error, bool) {
	switch mode {
	case 0:
		return nil, errOpen, false
	case 1:
		return nil, nil, true
	}
	return &T{}, nil, false
}
func acquire(mode int) (*T, error) {
	for {
		permit, err, wait := try(mode)
		if !wait {
			return permit, err
		}
	}
}
func silentAcquire(mode int) int {
	permit, err := acquire(mode)
	if err != nil {
		return 0
	}
	return permit.f
}
func reportedWaitUnchecked(mode int) int {
	permit, err, _ := try(mode)
	if err != nil {
		return 0
	}
	return permit.f
}
func entry(mode int) (*T, bool, int) {
	if mode == 0 {
		return nil, false, 1
	}
	return &T{}, true, 0
}
func silentEntry(mode int) int {
	value, existing, _ := entry(mode)
	if existing {
		return value.f
	}
	return 0
}
func reportedEntryUnchecked(mode int) int {
	value, existing, _ := entry(mode)
	println(existing)
	return value.f
}
func conflict(mode int) (*T, bool) {
	switch mode {
	case 0:
		return nil, true
	case 1:
		return nil, false
	}
	return &T{}, false
}
func check(err error) {
	if err != nil {
		panic(err)
	}
}
func reportedCheckedOnlyError(mode int) int {
	permit, err, wait := try(mode)
	check(err)
	println(wait)
	return permit.f
}
func reportedPartlyDiscarded(mode int) int {
	permit, _, wait := try(mode)
	if wait {
		return 0
	}
	return permit.f
}
func isTemporary(err error) bool { return err != nil }
func reportedTemporaryError(mode int) int {
	permit, err, wait := try(mode)
	if wait {
		return 0
	}
	if isTemporary(err) {
		return permit.f
	}
	return 0
}
func silentWaitLoop(mode int) int {
	permit, err, wait := try(mode)
	for wait {
		permit, err, wait = try(mode)
	}
	if err != nil {
		return 0
	}
	return permit.f
}
var cache *T
func store(mode int) {
	value, existing, _ := entry(mode)
	cache = value
	println(existing)
}
var merged *T
func storeMerged(mode int) {
	value, existing, _ := entry(mode)
	if c {
		value, existing, _ = entry(mode + 1)
	}
	merged = value
	println(existing)
}
func reportedMerged() int { return merged.f }
func fromCache() *T { return cache }
func reportedCached() int { return fromCache().f }
func mapped(m map[int]*T, k int, b bool) (*T, bool, int) {
	if k == 0 {
		return m[0], false, 0
	}
	return m[k], b, 1
}
func silentCheckedBoth(mode int) int {
	permit, err, wait := try(mode)
	check(err)
	if wait {
		return 0
	}
	return permit.f
}
`
	solved, pkg := solveTest(t, body, Config{})
	for name, want := range
		map[string]Result{
			"try": {State: ResultNilWithError, Guards: 0b110, Inverted: 0b100},
			"acquire": {State: ResultNilWithError, Guards: 0b10},
			"entry": {State: ResultNilWithError, Guards: 0b10},
			"conflict": {State: ResultMayNil},
		} {
		got := summaryOf(t, solved, pkg, name).Results[0]
		if got.State != want.State ||
			got.Guards != want.Guards ||
			got.Inverted != want.Inverted {
			t.Errorf("%s result = %+v, want %+v", name, got, want)
		}
	}
	for name, reported := range
		map[string]bool{
			"silentAcquire": false,
			"reportedWaitUnchecked": true,
			"silentEntry": false,
			"reportedEntryUnchecked": true,
			"reportedCheckedOnlyError": true,
			"silentCheckedBoth": false,
			"silentWaitLoop": false,
			"reportedCached": true,
			"reportedMerged": true,
			"reportedPartlyDiscarded": true,
			"reportedTemporaryError": true,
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
	if got := summaryOf(t, solved, pkg, "mapped").Results[0];
		got.State != ResultMayNil || got.Reason != ReturnsMapRead {
		t.Errorf("mapped result = %+v, want may-nil from a map read", got)
	}
	if got := summaryOf(t, solved, pkg, "fromCache").Results[0]; got.State != ResultMayNil {
		t.Errorf("fromCache result = %+v, want may-nil", got)
	}
	try := summaryOf(t, solved, pkg, "try")
	fact, err := NewFact(try)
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
	if round := decoded.Summary().Results[0]; round.Guards != 0b110 || round.Inverted != 0b100 {
		t.Errorf("fact round trip = %+v", round)
	}
}

func TestGuardSetsPastTheCap(t *testing.T) {
	value := Value{State: NilWithError, Guards: guardOf(testGuard(1))}
	for index := 2; index <= maxGuards + 1; index++ {
		value = Join(
			value,
			Value{State: NilWithError, Guards: guardOf(testGuard(int64(index)))},
		)
	}
	if value.State != MayNil || value.Guards != nil {
		t.Errorf("%d guards joined to %+v", maxGuards + 1, value)
	}
}

// TestPackageVariablesKeepBaseGuards covers stores whose guard the rules
// before guard sets give: the stored value is checked by the storing
// function, so the variable is unknown, as before.
func TestPackageVariablesKeepBaseGuards(t *testing.T) {
	body := `
var fromAs *T
func as(err error, target **T) bool { return false }
func storeAs(err error) {
	var target *T
	found := as(err, &target)
	fromAs = target
	println(found)
}
func silentFromAs() int { return fromAs.f }
var fromLoop *T
func storeLoop(m map[int]*T) {
	v, ok := m[0]
	for i := 0; i < 3 && c; i++ {
		v, ok = m[i]
	}
	fromLoop = v
	println(ok)
}
func silentFromLoop() int { return fromLoop.f }
`
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				if function.Name() != "as" {
					return Declared{}, false
				}
				return Declared{
					TrueOnlyIf: []Condition{
						{Param: 1, Holds: ConditionPointeeNonNil},
					},
				}, true
			},
		},
	)
	for _, name := range []string{"silentFromAs", "silentFromLoop"} {
		if sinks := solved.Function(pkg.Func(name)).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v", name, sinkLabels(sinks))
		}
	}
}

// TestDroppedGuardsStayDropped covers the absorbing top: a value whose
// guards were dropped is never given guards again, so assigning guards
// stays monotone and the comma-ok value stays nilable after its check.
func TestDroppedGuardsStayDropped(t *testing.T) {
	sinks, solved := analyzeTest(
		t,
		`func f(m map[int]*T) int {
	v, ok := m[0]
	if ok {
		return v.f
	}
	return 0
}`,
	)
	if len(sinks) != 0 {
		t.Fatalf("a checked comma-ok read reports %v", sinks)
	}
	var value ssa.Value
	for guarded := range solved.guards {
		value = guarded
	}
	if value == nil {
		t.Fatal("no value carries a guard")
	}
	solved.dropGuards(value)
	if changed := solved.assignGuards(); len(changed) != 0 || solved.guards[value] != nil {
		t.Errorf(
			"a dropped guard came back: changed %v, guards %v",
			changed,
			solved.guards[value],
		)
	}
}
