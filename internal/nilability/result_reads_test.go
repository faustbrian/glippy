package nilability

import (
	"go/types"
	"slices"
	"strings"
	"testing"
)

// shapeReaders read fields of the results shapeProbes gives: a reported
// function must report a result field, a silent one must not report.
const shapeReaders = `
func silentStoreThenCall() int { return giveStoredThenFilled().b.f }

func reportedCallBeforeReturn() int { return giveAfterNoop().b.f }

func reportedLevelOrder() int { return *giveD().p + giveD().b.c.f }

func silentForwardChecked() int {
	a, err := giveChecked()
	if err != nil {
		return 0
	}
	return a.b.f
}

func silentValidated() int {
	a := giveValidated()
	if a == nil {
		return 0
	}
	return a.b.f
}

func silentPhiBeforeCheck() int {
	a, err := giveOnFailure()
	p := &B{}
	if c {
		p = a.b
	}
	if err != nil {
		return 0
	}
	return p.f
}

func silentBranchStoreBetween() int {
	a := giveEmpty()
	p := a
	if c {
		p.b = &B{}
	}
	return a.b.f
}

func reportedGuardClause() int {
	a := giveGuarded(1)
	if a == nil {
		return 0
	}
	return a.b.f
}

func reportedLoop(values []int) int {
	a := giveLooped(values)
	if a == nil {
		return 0
	}
	return a.b.f
}

func silentArgumentBranch() int { return giveForArgument(false).b.f }

func silentCapturedArgumentBranch() int {
	a, _ := giveForCaptured(false)
	return a.b.f
}

func reportedGlobalBranch() int { return giveForGlobal().b.f }

func reportedUnsetField() int { return giveEmpty().b.f }

func reportedDeep() int {
	a := giveShallow()
	return a.b.c.f
}

func reportedForwarded() int { return giveForwarded().b.f }

func reportedSuccessPath() int {
	a, err := giveOnSuccess()
	if err != nil {
		return 0
	}
	return a.b.f
}

func reportedUnchecked() int {
	a, _ := giveOnFailure()
	return a.b.f
}

func silentSetField() int { return giveSet().b.c.f }

func silentErrorPath() int {
	a, err := giveOnFailure()
	if err != nil {
		return 0
	}
	return a.b.f
}

func silentCallBetween() int {
	a := giveEmpty()
	set(a)
	return a.b.f
}

func silentStoreBetween() int {
	a := giveEmpty()
	a.b = &B{}
	return a.b.f
}

func silentEscapedBeforeReturn(fill func(*A)) int {
	return giveAfterCall(fill).b.f
}
`

func TestResultShapes(t *testing.T) {
	solved, pkg := solveTest(t, shapeProbes + shapeReaders, Config{})
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := solved.Function(function).Sinks()
		switch {
		case strings.HasPrefix(name, "silent"):
			checked++
			if len(sinks) != 0 {
				t.Errorf("%s: %v", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "reported"):
			checked++
			if len(sinks) == 0 || !sinkHasOrigin(sinks[0], ResultField) {
				t.Errorf("%s reports no result field: %v", name, sinkLabels(sinks))
			}
		}
	}
	const probes = 22
	if checked != probes {
		t.Errorf("checked %d probes, want %d", checked, probes)
	}
}

func TestShapePathsAreBoundedLevelByLevel(t *testing.T) {
	leaf := types.NewStruct(
		[]*types.Var{structField("p", types.NewPointer(types.Typ[types.Int]))},
		nil,
	)
	mid := types.NewStruct(
		[]*types.Var{
			structField("n", types.Typ[types.Int]),
			structField("leaf", types.NewPointer(leaf)),
			structField("p", types.NewPointer(types.Typ[types.Int])),
		},
		nil,
	)
	root := types.NewPointer(
		types.NewStruct(
			[]*types.Var{
				structField("mid", types.NewPointer(mid)),
				structField("q", types.NewPointer(types.Typ[types.Int])),
			},
			nil,
		),
	)
	var got []string
	for _, path := range shapePaths(root) {
		got = append(got, pathString(path))
	}
	want := []string{"0", "1", "0.1", "0.2", "0.1.0"}
	if !slices.Equal(got, want) {
		t.Errorf("paths %v, want %v", got, want)
	}

	var wide []*types.Var
	for index := range maxShapePaths + 4 {
		wide = append(
			wide,
			structField(
				"p" + string(rune('a' + index)),
				types.NewPointer(types.Typ[types.Int]),
			),
		)
	}
	if paths := shapePaths(types.NewPointer(types.NewStruct(wide, nil)));
		len(paths) != maxShapePaths {
		t.Errorf("%d paths, want %d", len(paths), maxShapePaths)
	}
}

func structField(name string, type_ types.Type) *types.Var {
	return types.NewField(0, nil, name, type_, false)
}
