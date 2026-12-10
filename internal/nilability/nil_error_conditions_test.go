package nilability

import (
	"go/types"
	"slices"
	"testing"

	"golang.org/x/tools/go/ssa"
)

const nilErrorProbes = `
type R struct{ f int }

type failure struct{}

func (failure) Error() string { return "" }

var errBad error = failure{}

func (r *R) runtimeError() error {
	if r == nil {
		return errBad
	}
	return nil
}

func (r *R) Get() (int, error) {
	if err := r.runtimeError(); err != nil {
		return 0, err
	}
	return r.f, nil
}

func (r *R) GetPhi() (int, error) {
	var err error
	if r == nil {
		err = errBad
	}
	if err != nil {
		return 0, err
	}
	return r.f, nil
}

func (r *R) Unchecked() (int, error) {
	_ = r.runtimeError()
	return r.f, nil
}

func (r *R) MaybeNilError() error {
	if c {
		return nil
	}
	if r == nil {
		return errBad
	}
	return nil
}

func (r *R) Named() (err error) {
	if r == nil {
		err = errBad
	}
	return
}

func (r *R) NamedEarly() (err error) {
	if c {
		return
	}
	if r == nil {
		err = errBad
	}
	return
}

func (r *R) Recovering() (err error) {
	defer func() { recover() }()
	_ = r.f
	return nil
}

func silentNilReceiver() error {
	var r *R
	_, err := r.Get()
	return err
}

func silentAfterNilError(r *R) int {
	value, err := r.Get()
	if err != nil {
		return 0
	}
	return value + r.f
}

func reportedNilReceiverUnchecked() error {
	var r *R
	_, err := r.Unchecked()
	return err
}
`

func TestNilErrorConditions(t *testing.T) {
	solved, pkg := solveTest(t, nilErrorProbes, Config{})
	receiver := []Condition{{Param: -1, Holds: ConditionNonNil, Inferred: true}}
	for name, want := range
		map[string][]Condition{
			"runtimeError": receiver,
			"Get": receiver,
			"GetPhi": receiver,
			"Unchecked": receiver,
			"MaybeNilError": nil,
			"Named": receiver,
			"NamedEarly": nil,
			"Recovering": nil,
		} {
		summary := methodSummary(t, solved, pkg, "R", name)
		if !slices.Equal(summary.NilErrorOnlyIf, want) {
			t.Errorf(
				"%s nil-error conditions %+v, want %+v",
				name,
				summary.NilErrorOnlyIf,
				want,
			)
		}
	}
	for name, reported := range
		map[string]bool{
			"silentNilReceiver": false,
			"silentAfterNilError": false,
			"reportedNilReceiverUnchecked": true,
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

func methodSummary(t *testing.T, solved *Package, pkg *ssa.Package, typeName, name string) Summary {
	t.Helper()
	named := pkg.Pkg.Scope().Lookup(typeName).Type().(*types.Named)
	for index := range named.NumMethods() {
		if method := named.Method(index); method.Name() == name {
			summary, found := solved.Summary(method)
			if !found {
				t.Fatalf("no summary for %s.%s", typeName, name)
			}
			return summary
		}
	}
	t.Fatalf("no method %s.%s", typeName, name)
	return Summary{}
}

func TestFactRoundTripsNilErrorConditions(t *testing.T) {
	summary := Summary{
		Results: []Result{{State: ResultNonNil}, {State: ResultUnknown}},
		Params: []Param{{}, {}},
		NilErrorOnlyIf: []Condition{
			{Param: -1, Holds: ConditionNonNil, Inferred: true},
			{Param: 1, Holds: ConditionNonNil, Inferred: true},
		},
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
	if restored := decoded.Summary();
		!slices.Equal(restored.NilErrorOnlyIf, summary.NilErrorOnlyIf) {
		t.Errorf(
			"nil-error conditions %+v, want %+v",
			restored.NilErrorOnlyIf,
			summary.NilErrorOnlyIf,
		)
	}
	noResults := FunctionNilability{
		Schema: FactSchema,
		Conditions: []ConditionSummary{{Kind: WhenNilError, Param: -1}},
	}
	if _, err := noResults.MarshalBinary(); err == nil {
		t.Error("a nil-error condition without results was accepted")
	}
}
