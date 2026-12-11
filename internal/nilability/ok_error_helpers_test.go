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
