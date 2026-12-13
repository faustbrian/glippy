package nilability

import (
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
func fallback() *T
func maybe() *T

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

func reportedNilledOnError() int {
	next, err := mutate()
	if err != nil {
		next = nil
	}
	if err != nil && !errors.Is(err, ErrRejected) {
		return 0
	}
	return next.f
}

func reportedNilledBeforeCall() int {
	var next *T
	var err error
	if ready {
		next, err = mutate()
	}
	if err != nil && !errors.Is(err, ErrRejected) {
		return 0
	}
	return next.f
}

func silentFallbackOnError() int {
	next, err := mutate()
	if err != nil {
		next = &T{}
	}
	if err != nil && !errors.Is(err, ErrRejected) {
		return 0
	}
	return next.f
}

func silentNestedFallback() int {
	next, err := mutate()
	if err != nil {
		if ready {
			next = fallback()
		} else {
			next = &T{}
		}
	}
	if err != nil && !errors.Is(err, ErrRejected) {
		return 0
	}
	return next.f
}

func reportedNestedNil() int {
	next, err := mutate()
	if err != nil {
		if ready {
			next = fallback()
		} else {
			next = maybe()
		}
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
		"fallback": {Results: []Result{{State: ResultNonNil}}},
		"maybe": {Results: []Result{{State: ResultMayNil}}},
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
	if checked != 14 {
		t.Errorf("checked %d probes, want 14", checked)
	}
}
