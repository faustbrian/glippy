package nilability

import (
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// TestContradictedConditions covers paths a refinement rules out: a value
// known nil refined as non-nil, or one made by an allocation refined as
// nil, ends the path, unless the condition is a discarded assertion's,
// which continues when it fails.
func TestContradictedConditions(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
func assertTrue(v bool) bool { return v }
func assertNil(v any) bool { return v == nil }
func requireTrue(v bool) {}
func requireNil(v any) {}
func requireNilError(err error) {}
func use(int) {}
type failure struct{}
func (failure) Error() string { return "" }

func unreachedAfterRequire() {
	var p *int
	requireTrue(p != nil)
	use(1)
}

func unreachedBranch() {
	var p *int
	if assertTrue(p != nil) {
		use(1)
	}
}

func reachedAfterDiscardedAssert() {
	var p *int
	assertTrue(p != nil)
	use(1)
}

func unreachedAfterNilOfAllocation() {
	requireNil(new(int))
	use(1)
}

func reachedAfterNilOfInterface(err error) {
	requireNil(err)
	use(1)
}

func unreachedAfterNilOfInterfaceMade() {
	requireNilError(failure{})
	use(1)
}

func unreachedAllocationComparedNil() {
	x := &T{}
	if x == nil {
		use(1)
	}
}

func reachedAfterDiscardedNil() {
	assertNil(new(int))
	use(1)
}

func unreachedAfterNilOfMakes() {
	requireNil(make(map[int]int))
	requireNil(make([]int, 0))
	requireNil(make(chan int))
	use(1)
}

func unreachedAfterNilOfClosure(x int) {
	requireNil(func() int { return x })
	use(1)
}

type named *int

func unreachedNamedNilRefinedNonNil() {
	var p named
	if assertTrue(p != nil) {
		use(1)
	}
}

func reachedAfterNilOfTypedNil() {
	var p *T
	requireNil(p)
	use(1)
}

func wrapsRequireNil(v any) { requireNil(v) }

func reachedAfterInferredNil() {
	var p *T
	wrapsRequireNil(p)
	use(1)
}

func reachedRecheckAfterSeeThrough(err error) {
	requireNil(err)
	if err != nil {
		use(1)
	}
}

func reachedRecheckAfterDiscarded(p *T) {
	assertNil(p)
	if p != nil {
		use(1)
	}
}

func assertNotNil(v any) bool { return v != nil }

func valid(p *T) bool {
	assertNotNil(p)
	return true
}

func reachedAfterInferredTrue() {
	if valid(nil) {
		use(1)
	}
}

func isLike(err, target error) bool { return err != nil }

func touch() {}

func reachedAfterRepeatedAssumption(p *T) {
	assertNil(p)
	assertNil(p)
	_ = *p
	use(1)
}

func checkPassthrough(p *T) (bool, *T) { return true, p }

func reachedAfterInferredSibling(p *T, c bool) {
	ok, s := checkPassthrough(p)
	if s != nil {
		return
	}
	if c {
		touch()
	}
	if ok {
		use(1)
	}
}

type receiverCheck struct{}

func (*receiverCheck) self() (bool, *receiverCheck) { return true, nil }

type selfChecker interface{ self() (bool, *receiverCheck) }

func reachedAfterInferredReceiverSibling(r *receiverCheck, c bool) {
	var checker selfChecker = r
	ok, s := checker.self()
	if s != nil {
		return
	}
	if c {
		touch()
	}
	if ok {
		use(1)
	}
}

func reachedAfterInferredBoundReceiverSibling(r *receiverCheck, c bool) {
	check := r.self
	ok, s := check()
	if s != nil {
		return
	}
	if c {
		touch()
	}
	if ok {
		use(1)
	}
}

func reachedAfterInferredPointerMerged(p *T, c bool) {
	if p != nil {
		return
	}
	if c {
		touch()
	}
	if valid(p) {
		use(1)
	}
}

func reachedRecheckAfterSeeThroughMerged(err error, c bool) {
	requireNil(err)
	if c {
		touch()
	}
	if err != nil {
		use(1)
	}
}

func reachedRecheckAfterDiscardedMerged(p *T, c bool) {
	assertNil(p)
	if c {
		touch()
	}
	if p != nil {
		use(1)
	}
}

func reachedAfterInferredTrueMerged(c bool) {
	if c {
		touch()
	}
	if valid(nil) {
		use(1)
	}
}

func reachedAfterConditionalMerged(target error, c bool) {
	var err error
	if c {
		touch()
	}
	if isLike(err, target) {
		use(1)
	}
}

func reachedAfterConditional(target error) {
	var err error
	if isLike(err, target) {
		use(1)
	}
}
`,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				switch function.Name() {
				case "assertTrue":
					return Declared{
						TrueOnlyIf: []Condition{
							{Param: 0, Holds: ConditionTrue},
						},
						AssumesOnlyIf: []Condition{
							{Param: 0, Holds: ConditionTrue},
						},
					}, true
				case "assertNil":
					return Declared{
						TrueOnlyIf: []Condition{
							{Param: 0, Holds: ConditionNil},
						},
						AssumesOnlyIf: []Condition{
							{Param: 0, Holds: ConditionNil},
						},
					}, true
				case "requireTrue":
					return Declared{
						ReturnsOnlyIf: []Condition{
							{Param: 0, Holds: ConditionTrue},
						},
					}, true
				case "assertNotNil":
					return Declared{
						TrueOnlyIf: []Condition{
							{Param: 0, Holds: ConditionNonNil},
						},
						AssumesOnlyIf: []Condition{
							{Param: 0, Holds: ConditionNonNil},
						},
					}, true
				case "isLike":
					return Declared{
						TrueOnlyIf: []Condition{
							{
								Param: 0,
								Holds: ConditionNonNil,
								Conditional: true,
								WhenNonNil: 1,
							},
						},
					}, true
				case "self":
					// An inferred condition on the receiver that does not
					// hold, with the second result passing the receiver.
					return Declared{
						TrueOnlyIf: []Condition{
							{
								Param: -1,
								Holds: ConditionNonNil,
								Inferred: true,
							},
						},
						Results: map[int]Result{
							1: {State: ResultFromParams, Params: 1},
						},
					}, true
				case "checkPassthrough":
					// An inferred condition that does not hold: the body
					// returns true for a nil p.
					return Declared{
						TrueOnlyIf: []Condition{
							{
								Param: 0,
								Holds: ConditionNonNil,
								Inferred: true,
							},
						},
					}, true
				case "requireNil", "requireNilError":
					return Declared{
						ReturnsOnlyIf: []Condition{
							{Param: 0, Holds: ConditionNil},
						},
					}, true
				}
				return Declared{}, false
			},
		},
	)
	for name, reached := range
		map[string]bool{
			"unreachedAfterRequire": false,
			"unreachedBranch": false,
			"reachedAfterDiscardedAssert": true,
			"unreachedAfterNilOfAllocation": false,
			"reachedAfterNilOfInterface": true,
			"unreachedAfterNilOfInterfaceMade": false,
			"unreachedAllocationComparedNil": false,
			"reachedAfterDiscardedNil": true,
			"unreachedAfterNilOfMakes": false,
			"unreachedAfterNilOfClosure": false,
			"unreachedNamedNilRefinedNonNil": false,
			"reachedAfterNilOfTypedNil": true,
			"reachedAfterInferredNil": true,
			"reachedRecheckAfterSeeThrough": true,
			"reachedRecheckAfterDiscarded": true,
			"reachedAfterInferredTrue": true,
			"reachedAfterConditional": true,
			"reachedRecheckAfterSeeThroughMerged": true,
			"reachedRecheckAfterDiscardedMerged": true,
			"reachedAfterInferredTrueMerged": true,
			"reachedAfterConditionalMerged": true,
			"reachedAfterInferredSibling": true,
			"reachedAfterRepeatedAssumption": true,
			"reachedAfterInferredPointerMerged": true,
			"reachedAfterInferredReceiverSibling": true,
			"reachedAfterInferredBoundReceiverSibling": true,
		} {
		function := pkg.Func(name)
		analyzed := Analyze(function, solved)
		found := false
		for _, block := range function.Blocks {
			for _, instruction := range block.Instrs {
				call, isCall := instruction.(*ssa.Call)
				if !isCall ||
					call.Call.StaticCallee() == nil ||
					call.Call.StaticCallee().Name() != "use" {
					continue
				}
				found = true
				if got := analyzed.Reaches(instruction); got != reached {
					t.Errorf(
						"%s: Reaches(use) = %v, want %v",
						name,
						got,
						reached,
					)
				}
			}
		}
		if !found {
			t.Errorf("%s has no call of use", name)
		}
	}
}
