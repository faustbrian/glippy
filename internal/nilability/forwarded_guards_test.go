package nilability

import "testing"

// TestForwardedGuards covers a call's guarded results passed straight into
// a function that returns its error parameter when non-nil and its value
// parameter otherwise, as `checkError(f())` does: the outer error's check
// also refines the inner error, so the forwarded value is checked too.
func TestForwardedGuards(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type failure struct{}

func (*failure) Error() string { return "" }

func inner() (*T, error) {
	if c {
		return nil, &failure{}
	}
	return &T{}, nil
}

func checkError(ptr *T, err error) (*T, error) {
	if err != nil {
		return nil, err
	}
	return ptr, nil
}

func ignoreError(ptr *T, err error) (*T, error) {
	return ptr, nil
}

func ignoreNotFound(ptr *T, err error) (*T, error) {
	if err == nil || c {
		return ptr, nil
	}
	return nil, err
}

func silentForwarded() int {
	ptr, err := checkError(inner())
	if err != nil {
		return 0
	}
	return ptr.f
}

func reportedIgnored() int {
	ptr, err := ignoreError(inner())
	if err != nil {
		return 0
	}
	return ptr.f
}
`,
		Config{},
	)
	conditions := summaryOf(t, solved, pkg, "checkError").NilErrorOnlyIf
	if len(conditions) != 1 || conditions[0].Param != 1 || conditions[0].Holds != ConditionNil {
		t.Errorf("checkError: nil error only if %+v", conditions)
	}
	if conditions := summaryOf(t, solved, pkg, "ignoreError").NilErrorOnlyIf;
		len(conditions) != 0 {
		t.Errorf("ignoreError: nil error only if %+v", conditions)
	}
	if sinks := Analyze(pkg.Func("silentForwarded"), solved).Sinks(); len(sinks) != 0 {
		t.Errorf("silentForwarded: %v", sinkLabels(sinks))
	}
	if sinks := Analyze(pkg.Func("reportedIgnored"), solved).Sinks(); len(sinks) != 1 {
		t.Errorf("reportedIgnored: %v, want one field access", sinkLabels(sinks))
	}
}

// TestForwardedGuardFacts covers the fact of an exported function whose
// error parameter is nil whenever its error result is.
func TestForwardedGuardFacts(t *testing.T) {
	solved, _ := solveTest(
		t,
		`
type failure struct{}

func (*failure) Error() string { return "" }

func CheckError(ptr *T, err error) (*T, error) {
	if err != nil {
		return nil, err
	}
	if ptr == nil {
		return nil, &failure{}
	}
	return ptr, nil
}
`,
		Config{},
	)
	exports, err := solved.Export()
	if err != nil {
		t.Fatal(err)
	}
	for _, export := range exports {
		if export.Object.Name() != "CheckError" {
			continue
		}
		encoded, err := export.Fact.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		var decoded FunctionNilability
		if err := decoded.UnmarshalBinary(encoded); err != nil {
			t.Fatal(err)
		}
		got := decoded.Summary().NilErrorOnlyIf
		want := []Condition{
			{Param: 0, Holds: ConditionNonNil, Inferred: true},
			{Param: 1, Holds: ConditionNil, Inferred: true},
		}
		if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
			t.Errorf("CheckError: decoded %+v, want %+v", got, want)
		}
		return
	}
	t.Error("CheckError was not exported")
}
