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

func silentCopyAfterCheck(b []byte) {
	var c config
	if decode(b, &c.fields) != nil || c.fields == nil {
		return
	}
	out := c
	out.fields["k"] = 1
}

func silentCopyOnErrorPath(b []byte) {
	c := config{fields: map[string]int{}}
	if decode(b, &c.fields) != nil {
		out := c
		out.fields["e"] = 1
	}
}

func loadOrDefault(b []byte) *config {
	c := &config{fields: map[string]int{}}
	if err := decode(b, &c.fields); err != nil {
		return c
	}
	if c.fields == nil {
		c.fields = map[string]int{}
	}
	return c
}

func loadRejectingNull(b []byte) (*config, error) {
	c := &config{}
	if err := decode(b, &c.fields); err != nil {
		return nil, err
	}
	if c.fields == nil {
		return nil, &failure{}
	}
	return c, nil
}

func silentDefaultResult(b []byte) {
	loadOrDefault(b).fields["k"] = 1
}

func silentRejectedNullResult(b []byte) {
	c, err := loadRejectingNull(b)
	if err != nil {
		return
	}
	c.fields["k"] = 1
}

func check(v any) error { return nil }

func decodeChecked(data []byte, v any) error {
	if err := decode(data, v); err != nil {
		return err
	}
	return check(v)
}

func reportedFieldOnWrapperErrorPath(b []byte) {
	c := config{fields: map[string]int{}}
	if decodeChecked(b, &c.fields) != nil {
		c.fields["e"] = 1
	}
}

func reportedCopyOnWrapperErrorPath(b []byte) {
	c := config{fields: map[string]int{}}
	if decodeChecked(b, &c.fields) != nil {
		out := c
		out.fields["e"] = 1
	}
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
			"silentCopyAfterCheck": 0,
			"silentCopyOnErrorPath": 0,
			"silentDefaultResult": 0,
			"silentRejectedNullResult": 0,
			"reportedFieldOnWrapperErrorPath": 1,
			"reportedCopyOnWrapperErrorPath": 1,
		} {
		sinks := solved.Function(pkg.Func(name)).Sinks()
		if len(sinks) != want {
			t.Errorf("%s sinks = %+v, want %d", name, sinks, want)
			continue
		}
		// A copy reads the call itself; a caller reads the callee's result
		// shape.
		kind := LeftNil
		if name == "reportedResult" {
			kind = ResultField
		}
		for _, sink := range sinks {
			if sink.Value.State != MayNil ||
				!slices.ContainsFunc(
					sink.Value.Origins,
					func(origin Origin) bool {
						return origin.Kind == kind && origin.Callee != nil
					},
				) {
				t.Errorf("%s sink = %+v, want a %d origin", name, sink.Value, kind)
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
