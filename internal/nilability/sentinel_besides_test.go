package nilability

import (
	"slices"
	"strings"
	"testing"
)

// TestSentinelBesides checks a result declared non-nil beside a named
// sentinel error (DEVELOP-7123): past `errors.Is(err, ErrRejected)` or
// `err == ErrRejected`, alone or joined with err being nil, the result is
// not nil, while any other non-nil error still leaves it nil.
func TestSentinelBesides(t *testing.T) {
	body := `
type rejected struct{}
func (rejected) Error() string { return "" }
var ErrRejected error = rejected{}
var ErrOther error = rejected{}

var ready bool

func mutate() (*T, error)
func other() (*T, error)

func silentPhiShared() int {
	next, err := mutate()
	if ready {
		next = &T{}
	}
	if err != nil {
		return 0
	}
	return next.f
}

func silentPhiMixed() int {
	var next *T
	var err error
	if ready {
		next, err = mutate()
	} else {
		next, err = other()
	}
	if err != nil {
		return 0
	}
	return next.f
}

func silentPhiRetry() int {
	next, err := mutate()
	if err != nil && !errors.Is(err, ErrRejected) {
		next, err = mutate()
	}
	if err != nil && !errors.Is(err, ErrRejected) {
		return 0
	}
	return next.f
}

func reportedPhiMixedSentinel() int {
	var next *T
	var err error
	if ready {
		next, err = mutate()
	} else {
		next, err = other()
	}
	if err != nil && !errors.Is(err, ErrRejected) {
		return 0
	}
	return next.f
}

func silentContinuesPastSentinel() int {
	next, err := mutate()
	if err != nil {
		if !errors.Is(err, ErrRejected) {
			return 0
		}
	}
	return next.f
}

func silentComparedWithSentinel() int {
	next, err := mutate()
	if err != nil && err != ErrRejected {
		return 0
	}
	return next.f
}

func silentInsideSentinel() int {
	next, err := mutate()
	if errors.Is(err, ErrRejected) {
		return next.f
	}
	return 0
}

func reportedOtherSentinel() int {
	next, err := mutate()
	if err != nil {
		if !errors.Is(err, ErrOther) {
			return 0
		}
	}
	return next.f
}

func reportedUnchecked() int {
	next, err := mutate()
	if err != nil {
		println(err)
	}
	return next.f
}
`
	pkg := buildTestPackage(
		t,
		strings.Replace(testPrelude, "package p\n", "package p\n\nimport \"errors\"\n", 1) +
			body,
	)
	resolver := testResolver{
		"mutate": {
			Results: []Result{
				{State: ResultNilWithError, Guards: 1 << 1},
				{State: ResultUnknown},
			},
			Besides: []Beside{
				{Result: 0, Error: 1, Sentinel: "example.com/p.ErrRejected"},
			},
		},
		"other": {
			Results: []Result{
				{State: ResultNilWithError, Guards: 1 << 1},
				{State: ResultUnknown},
			},
		},
	}
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := Analyze(function, resolver).Sinks()
		switch {
		case strings.HasPrefix(name, "silent"):
			checked++
			if len(sinks) != 0 {
				t.Errorf("%s: %v", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "reported"):
			checked++
			if len(sinks) != 1 {
				t.Errorf("%s: %v, want one finding", name, sinkLabels(sinks))
			}
		}
	}
	if checked != 9 {
		t.Errorf("checked %d probes, want 9", checked)
	}
}

// TestInferredSentinelBesides checks the inferred case (DEVELOP-7123): a
// function every one of whose returns of a sentinel, loaded directly,
// returns a result that is not nil, and whose returns of a result that may
// be nil return nil or another such sentinel, is not nil beside it, and a
// caller that continues past that sentinel reads the result without a
// finding. The relation survives a fact's round trip.
func TestInferredSentinelBesides(t *testing.T) {
	body := `
type rejected struct{}
func (rejected) Error() string { return "" }
var ErrRejected = errors.New("rejected")
var ErrCorrupt = errors.New("corrupt")
var ErrLimited = errors.New("limited")
var ErrClosed = fmt.Errorf("%w: closed", ErrLimited)
var ErrAlias = ErrCorrupt
var ready bool
func unknownErr() error

func wrapped(current *T) (*T, error) {
	if current == nil {
		return nil, ErrClosed
	}
	return current, ErrLimited
}

func aliased(current *T) (*T, error) {
	if current == nil {
		return nil, ErrAlias
	}
	return current, ErrCorrupt
}

func rejectedValue(current *T) (*T, error) {
	if current == nil {
		return nil, ErrCorrupt
	}
	return current, ErrOpaque
}

var ErrOpaque error = rejected{}

func mutate(current *T) (*T, error) {
	if current == nil {
		return nil, ErrCorrupt
	}
	if ready {
		return current, ErrRejected
	}
	return current, nil
}

func spoiled(current *T) (*T, error) {
	if current == nil {
		return nil, ErrRejected
	}
	return current, ErrRejected
}

func unknown(current *T) (*T, error) {
	if current == nil {
		return nil, unknownErr()
	}
	return current, ErrRejected
}

func silentCaller(current *T) int {
	next, err := mutate(current)
	if err != nil && !errors.Is(err, ErrRejected) {
		return 0
	}
	return next.f
}
`
	pkg := buildTestPackage(
		t,
		strings.Replace(
			testPrelude,
			"package p\n",
			"package p\n\nimport (\n\t\"errors\"\n\t\"fmt\"\n)\n",
			1,
		) +
			body,
	)
	solved := NewPackage(pkg, Config{})
	want := []Beside{{Result: 0, Error: 1, Sentinel: "example.com/p.ErrRejected"}}
	if got := summaryOf(t, solved, pkg, "mutate").Besides; !slices.Equal(got, want) {
		t.Errorf("mutate besides = %v, want %v", got, want)
	}
	for _, name := range []string{"spoiled", "unknown", "wrapped", "aliased", "rejectedValue"} {
		if got := summaryOf(t, solved, pkg, name).Besides; len(got) != 0 {
			t.Errorf("%s besides = %v, want none", name, got)
		}
	}
	if sinks := Analyze(pkg.Func("silentCaller"), solved).Sinks(); len(sinks) != 0 {
		t.Errorf("silentCaller: %v", sinkLabels(sinks))
	}
	fact, err := NewFact(summaryOf(t, solved, pkg, "mutate"))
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
	if got := decoded.Summary().Besides; !slices.Equal(got, want) {
		t.Errorf("decoded besides = %v, want %v", got, want)
	}
	invalid := fact
	invalid.Besides = []BesideSummary{
		{Result: 1, Error: 1, Sentinel: "example.com/p.ErrRejected"},
	}
	if _, err := invalid.MarshalBinary(); err == nil {
		t.Error("a relation naming one index twice was accepted")
	}
	invalid.Besides = []BesideSummary{
		{Result: 0, Error: 1, Sentinel: "example.com/p.A,example.com/p.B"},
	}
	if _, err := invalid.MarshalBinary(); err == nil {
		t.Error("a sentinel holding the list separator was accepted")
	}
}
