package nilability

import (
	"go/types"
	"slices"
	"testing"
)

// TestMayLeaveNilFieldCopiesAndResults covers a struct field a
// may-leave-nil call may leave nil reaching a copy of the struct and a
// caller through the function's result, as a nil store does
// (DEVELOP-7808).
func TestMayLeaveNilFieldCopiesAndResults(t *testing.T) {
	body := `
type failure struct{}

func (*failure) Error() string { return "" }

func decode(data []byte, v any) error { return nil }

type config struct{ fields map[string]int }

func reportedCopy(b []byte) {
	var c config
	if decode(b, &c.fields) != nil {
		return
	}
	out := c
	out.fields["k"] = 1
}

func silentCopyAfterStore(b []byte) {
	var c config
	if decode(b, &c.fields) != nil {
		return
	}
	c.fields = map[string]int{}
	out := c
	out.fields["k"] = 1
}

func load(b []byte) (*config, error) {
	c := &config{}
	if err := decode(b, &c.fields); err != nil {
		return nil, err
	}
	return c, nil
}

func loadChecked(b []byte) (*config, error) {
	c := &config{}
	if err := decode(b, &c.fields); err != nil {
		return nil, err
	}
	if c.fields == nil {
		c.fields = map[string]int{}
	}
	return c, nil
}

func reportedResult(b []byte) {
	c, err := load(b)
	if err != nil {
		return
	}
	c.fields["k"] = 1
}

func silentCheckedResult(b []byte) {
	c, err := loadChecked(b)
	if err != nil {
		return
	}
	c.fields["k"] = 1
}
`
	solved, pkg := solveTest(
		t,
		body,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				if function.Name() == "decode" {
					return Declared{MayLeaveNil: []int{1}}, true
				}
				return Declared{}, false
			},
		},
	)
	for name, want := range
		map[string]int{
			"reportedCopy": 1,
			"silentCopyAfterStore": 0,
			"reportedResult": 1,
			"silentCheckedResult": 0,
		} {
		sinks := solved.Function(pkg.Func(name)).Sinks()
		if len(sinks) != want {
			t.Errorf("%s sinks = %+v, want %d", name, sinks, want)
			continue
		}
		for _, sink := range sinks {
			if sink.Value.State != MayNil {
				t.Errorf("%s sink = %+v, want may-nil", name, sink.Value)
			}
		}
	}
	shape := summaryOf(t, solved, pkg, "load").Shapes
	if len(shape) == 0 ||
		!slices.ContainsFunc(
			shape[0],
			func(entry ShapeEntry) bool {
				return entry.Result.State == ResultMayNil
			},
		) {
		t.Errorf("load shapes = %+v, want its decoded field may-nil", shape)
	}
}
