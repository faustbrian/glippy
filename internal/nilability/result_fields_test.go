package nilability

import (
	"go/types"
	"slices"
	"strings"
	"testing"
)

// shapeProbes are functions whose results have shapes, or do not, for
// the reasons their names give.
const shapeProbes = `
type A struct {
	b *B
	n int
}

type B struct {
	c *C
	f int
}

type C struct{ f int }

type failure struct{}

func (failure) Error() string { return "" }

func giveEmpty() *A { return &A{} }

func giveSet() *A {
	a := &A{}
	a.b = &B{c: &C{}}
	return a
}

func giveShallow() *A { return &A{b: &B{}} }

func giveForwarded() *A { return giveEmpty() }

func giveOnSuccess() (*A, error) { return &A{}, nil }

func giveOnFailure() (*A, error) {
	if c {
		return &A{b: &B{}}, nil
	}
	return &A{}, failure{}
}

func giveAfterCall(fill func(*A)) *A {
	a := &A{}
	fill(a)
	return a
}

func set(a *A) { a.b = &B{} }

func giveStoredThenFilled() *A {
	a := &A{}
	a.b = nil
	set(a)
	return a
}

func noop() {}

func giveAfterNoop() *A {
	a := &A{}
	noop()
	return a
}

type D struct {
	b *B
	p *int
}

func giveD() *D { return &D{b: &B{}} }

func giveChecked() (*A, error) {
	a, err := giveOnFailure()
	if err != nil {
		return nil, err
	}
	return a, nil
}

func giveValidated() *A {
	a := giveEmpty()
	if a.b == nil {
		return nil
	}
	return a
}

func giveForArgument(broken bool) *A {
	if broken {
		return &A{}
	}
	return &A{b: &B{c: &C{}}}
}

func giveForCaptured(broken bool) (*A, func() bool) {
	if broken {
		return &A{}, func() bool { return broken }
	}
	return &A{b: &B{c: &C{}}}, nil
}

func giveGuarded(n int) *A {
	if n < 0 {
		return nil
	}
	return &A{}
}

func giveLooped(values []int) *A {
	for _, value := range values {
		if value < 0 {
			return nil
		}
	}
	return &A{}
}

func giveBrokenOrNoop(broken bool) *A {
	if broken {
		return &A{}
	}
	return &A{b: nil}
}

func giveForGlobal() *A {
	if c {
		return &A{}
	}
	return &A{b: &B{c: &C{}}}
}
`

func TestResultShapeSummaries(t *testing.T) {
	solved, pkg := solveTest(t, shapeProbes, Config{})
	mayNil, guarded := "may-nil", "nil-with-error"
	want := map[string]string{
		"giveEmpty": "0 " + mayNil,
		"giveSet": "",
		"giveShallow": "0.0 " + mayNil,
		"giveForwarded": "0 " + mayNil,
		"giveOnSuccess": "0 " + mayNil,
		"giveOnFailure": "0 " + guarded + "; 0.0 " + mayNil,
		"giveAfterCall": "",
		"giveAfterNoop": "0 " + mayNil,
		"giveStoredThenFilled": "",
		"giveD": "0.0 " + mayNil + "; 1 " + mayNil,
		"giveChecked": "0.0 " + mayNil,
		"giveValidated": "",
		"giveForArgument": "",
		"giveForCaptured": "",
		"giveForGlobal": "0 " + mayNil,
		"giveGuarded": "0 " + mayNil,
		"giveLooped": "0 " + mayNil,
		"giveBrokenOrNoop": "0 " + mayNil,
	}
	for name, expected := range want {
		summary := summaryOf(t, solved, pkg, name)
		var got []string
		if len(summary.Shapes) > 0 {
			for _, entry := range summary.Shapes[0] {
				got = append(
					got,
					pathString(entry.Path) + " " + entry.Result.State.String(),
				)
			}
		}
		if strings.Join(got, "; ") != expected {
			t.Errorf("%s shape %q, want %q", name, strings.Join(got, "; "), expected)
		}
		if _, err := NewFact(summary); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if reason := summaryOf(t, solved, pkg, "giveEmpty").Shapes[0][0].Result.Reason;
		reason != ReturnsZeroField {
		t.Errorf("giveEmpty shape reason %s, want %s", reason, ReturnsZeroField)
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

func pathString(path FieldPath) string {
	var steps []string
	for _, step := range path.Fields[:path.Len] {
		steps = append(steps, string(rune('0' + step)))
	}
	return strings.Join(steps, ".")
}
