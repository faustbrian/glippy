package nilability

import "testing"

// TestOkErrorHelpers covers a helper whose bool first result is tied to a
// parameter's nilness beside other results, as `func accepted(err error)
// (bool, error) { return err == nil, err }`: a branch on the bool refines
// the argument, so a constructor returning nil after it returns a non-nil
// error beside it.
func TestOkErrorHelpers(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type failure struct{}

func (*failure) Error() string { return "" }

var errBad error = &failure{}

func validate() error {
	if c {
		return errBad
	}
	return nil
}

func accepted(err error) (bool, error) { return err == nil, err }

func checkOnly(err error) (bool, *T) { return err == nil, nil }

func reportedNilBesideBool() int {
	ok, v := checkOnly(validate())
	if !ok {
		return 0
	}
	return v.f
}

func reportedUncheckedError() int {
	v, _ := build()
	return v.f
}

func build() (*T, error) {
	ok, err := accepted(validate())
	if !ok {
		return nil, err
	}
	return &T{}, nil
}

func reversed(err error) (bool, error) { return err != nil, err }

func buildReversed() (*T, error) {
	failed, err := reversed(validate())
	if failed {
		return nil, err
	}
	return &T{}, nil
}

func loose(err error) (bool, error) { return c, err }

func silentUse() int {
	v, err := build()
	if err != nil {
		panic(err)
	}
	return v.f
}

func silentUseReversed() int {
	v, err := buildReversed()
	if err != nil {
		panic(err)
	}
	return v.f
}

`,
		Config{},
	)
	if conditions := summaryOf(t, solved, pkg, "accepted").FalseOnlyIf;
		len(conditions) != 1 ||
			conditions[0].Param != 0 ||
			conditions[0].Holds != ConditionNonNil {
		t.Errorf("accepted: false only if %+v", conditions)
	}
	for _, name := range []string{"build", "buildReversed"} {
		if state := summaryOf(t, solved, pkg, name).Results[0].State;
			state != ResultNilWithError {
			t.Errorf("%s: result 0 is %v, want nil with an error", name, state)
		}
	}
	for _, name := range []string{"reportedNilBesideBool", "reportedUncheckedError"} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 1 {
			t.Errorf("%s: %v, want one field access", name, sinkLabels(sinks))
		}
	}
	for _, name := range []string{"silentUse", "silentUseReversed"} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v", name, sinkLabels(sinks))
		}
	}
	if loose := summaryOf(t, solved, pkg, "loose");
		loose.TrueOnlyIf != nil || loose.FalseOnlyIf != nil {
		t.Errorf("loose: conditions %+v / %+v", loose.TrueOnlyIf, loose.FalseOnlyIf)
	}
}

// TestOkErrorHelperFacts covers an exported function and a method whose
// bool first result has conditions beside another result: their facts
// encode and decode with the conditions kept.
func TestOkErrorHelperFacts(t *testing.T) {
	solved, _ := solveTest(
		t,
		`
func Accepted(err error) (bool, error) { return err == nil, err }

type Store struct{ m map[string]int }

func (s *Store) Exists(key string) (bool, error) {
	_, ok := s.m[key]
	return ok, nil
}
`,
		Config{},
	)
	exports, err := solved.Export()
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, export := range exports {
		encoded, err := export.Fact.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		var decoded FunctionNilability
		if err := decoded.UnmarshalBinary(encoded); err != nil {
			t.Fatalf("%s: %v", export.Object.Name(), err)
		}
		summary := decoded.Summary()
		switch export.Object.Name() {
		case "Accepted":
			found++
			if len(summary.FalseOnlyIf) != 1 || summary.FalseOnlyIf[0].Param != 0 {
				t.Errorf("Accepted: false only if %+v", summary.FalseOnlyIf)
			}
		case "Exists":
			found++
			if len(summary.TrueOnlyIf) == 0 {
				t.Errorf("Exists: no true-only-if condition")
			}
		}
	}
	if found != 2 {
		t.Errorf("found %d exports, want 2", found)
	}
}
