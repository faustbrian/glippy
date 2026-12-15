package nilability

import (
	"fmt"
	"go/types"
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

func cleanup()

// A deferred call keeps named results in memory, so the error the
// sentinel check reads is a load of the stored call result.
func silentNamedResultPastSentinel() (n int, err error) {
	defer cleanup()
	next, err := mutate()
	if err != nil {
		if !errors.Is(err, ErrRejected) {
			return 0, err
		}
	}
	return next.f, nil
}

func silentNamedResultComparedWithSentinel() (n int, err error) {
	defer cleanup()
	next, err := mutate()
	if err != nil && err != ErrRejected {
		return 0, err
	}
	return next.f, nil
}

func fail() error

func poke(func())

// A sentinel check on an error reassigned after the call says nothing
// about the call's result.
func reportedNamedResultReassigned() (n int, err error) {
	defer cleanup()
	next, err := mutate()
	err = fail()
	if err != nil && !errors.Is(err, ErrRejected) {
		return 0, err
	}
	return next.f, nil
}

// A closure that captures err may reassign it in any call between the
// store and the check.
func reportedCapturedReassigned() int {
	next, err := mutate()
	poke(func() { err = fail() })
	if err != nil && !errors.Is(err, ErrRejected) {
		return 0
	}
	return next.f
}

func reportedNamedResultOtherSentinel() (n int, err error) {
	defer cleanup()
	next, err := mutate()
	if err != nil && !errors.Is(err, ErrOther) {
		return 0, err
	}
	return next.f, nil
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
	if checked != 17 {
		t.Errorf("checked %d probes, want 17", checked)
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

var ErrPointed = errors.New("pointed")
var target = &ErrPointed
var ErrRewritten = errors.New("rewritten")
var ErrReinit = errors.New("reinit")

func rewrite() { ErrRewritten = ErrCorrupt }

func init() { ErrReinit = ErrCorrupt }

func pointed(current *T) (*T, error) {
	if current == nil {
		return nil, ErrCorrupt
	}
	return current, ErrPointed
}

func rewritten(current *T) (*T, error) {
	if current == nil {
		return nil, ErrCorrupt
	}
	return current, ErrRewritten
}

func reinit(current *T) (*T, error) {
	if current == nil {
		return nil, ErrCorrupt
	}
	return current, ErrReinit
}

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
	for _, name := range
		[]string{
			"spoiled",
			"unknown",
			"wrapped",
			"aliased",
			"rejectedValue",
			"pointed",
			"rewritten",
			"reinit",
		} {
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

// TestInferredSentinelBesidesBound checks that a function with more
// sentinel relations than a fact holds keeps the first ones rather than
// failing its package (DEVELOP-7123).
func TestInferredSentinelBesidesBound(t *testing.T) {
	var body strings.Builder
	body.WriteString("var choice int\n")
	for index := range maxFactBesides + 1 {
		fmt.Fprintf(&body, "var Err%d = errors.New(\"%d\")\n", index, index)
	}
	body.WriteString(
		"func many(current *T) (*T, error) {\n\tif current == nil {\n\t\treturn nil, nil\n\t}\n\tswitch choice {\n",
	)
	for index := range maxFactBesides + 1 {
		fmt.Fprintf(&body, "\tcase %d:\n\t\treturn current, Err%d\n", index, index)
	}
	body.WriteString("\t}\n\treturn current, nil\n}\n")
	pkg := buildTestPackage(
		t,
		strings.Replace(testPrelude, "package p\n", "package p\n\nimport \"errors\"\n", 1) +
			body.String(),
	)
	solved := NewPackage(pkg, Config{})
	summary := summaryOf(t, solved, pkg, "many")
	if len(summary.Besides) != maxFactBesides {
		t.Fatalf("many has %d relations, want %d", len(summary.Besides), maxFactBesides)
	}
	if _, err := NewFact(summary); err != nil {
		t.Errorf("NewFact: %v", err)
	}
}

// TestDeclaredBesidesBound checks that a full list of declared relations
// beside an inferred one keeps every declared relation and still makes a
// fact (DEVELOP-7123).
func TestDeclaredBesidesBound(t *testing.T) {
	declared := make([]Beside, 0, maxFactBesides)
	for index := range maxFactBesides {
		declared = append(
			declared,
			Beside{
				Result: 0,
				Error: 1,
				Sentinel: fmt.Sprintf("example.com/p.Err%02d", index),
			},
		)
	}
	inferred := Beside{Result: 0, Error: 1, Sentinel: "example.com/p.ErrAAA"}
	base := Summary{
		Results: []Result{{State: ResultNilWithError, Guards: 1 << 1}, {}},
		Besides: []Beside{inferred},
	}
	summary := Declared{Besides: declared}.apply(base)
	if !slices.Equal(summary.Besides, declared) {
		t.Errorf("besides = %v, want the %d declared ones", summary.Besides, len(declared))
	}
	if _, err := NewFact(summary); err != nil {
		t.Errorf("NewFact: %v", err)
	}
}

// TestInferredSentinelBesidesFromDeclaredField checks that a field a
// project contract declares non-nil counts as not nil when a function
// returns it beside a sentinel, so the relation is inferred, while the
// same field undeclared supports none (DEVELOP-7123).
func TestInferredSentinelBesidesFromDeclaredField(t *testing.T) {
	body := `
var ErrRejected = errors.New("rejected")
var ErrCorrupt = errors.New("corrupt")

type node struct{ next *T }

func fromField(current *node) (*T, error) {
	if current == nil {
		return nil, ErrCorrupt
	}
	return current.next, ErrRejected
}
`
	source := strings.Replace(
		testPrelude,
		"package p\n",
		"package p\n\nimport \"errors\"\n",
		1,
	) +
		body
	want := []Beside{{Result: 0, Error: 1, Sentinel: "example.com/p.ErrRejected"}}
	declared := func(field *types.Var) (State, bool) {
		if field.Name() == "next" {
			return NonNil, true
		}
		return Unknown, false
	}
	pkg := buildTestPackage(t, source)
	solved := NewPackage(pkg, Config{DeclaredField: declared})
	if got := summaryOf(t, solved, pkg, "fromField").Besides; !slices.Equal(got, want) {
		t.Errorf("declared: fromField besides = %v, want %v", got, want)
	}
	pkg = buildTestPackage(t, source)
	solved = NewPackage(pkg, Config{})
	if got := summaryOf(t, solved, pkg, "fromField").Besides; len(got) != 0 {
		t.Errorf("undeclared: fromField besides = %v, want none", got)
	}
}
