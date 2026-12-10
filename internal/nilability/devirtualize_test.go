package nilability

import (
	"go/types"
	"slices"
	"strings"
	"testing"
)

const devirtualizeProbes = `
type Getter interface {
	get() *T
	use(x *T) int
}

type empty struct{}

func (empty) get() *T { return nil }

func (empty) use(x *T) int { return x.f }

type full struct{}

func (full) get() *T { return &T{} }

func (full) use(x *T) int {
	if x == nil {
		return 0
	}
	return x.f
}

func reportedDevirtualizedResult() int {
	var getter Getter = empty{}
	return getter.get().f
}

func reportedDevirtualizedArgument() int {
	var getter Getter = &empty{}
	return getter.use(nil)
}

func silentGuardedArgument() int {
	var getter Getter = full{}
	return getter.use(nil) + getter.get().f
}

func silentOpaqueInterface(getter Getter) int {
	return getter.get().f
}

type Wider interface {
	Getter
	extra()
}

func (empty) extra() {}

func reportedThroughInterfaceConversion() int {
	var wider Wider = empty{}
	var getter Getter = wider
	return getter.get().f
}

type outer struct{ empty }

func reportedPromotedMethod() int {
	var getter Getter = outer{}
	return getter.get().f
}

type generic[V any] struct{ value V }

func (generic[V]) get() *T { return nil }

func (generic[V]) use(x *T) int { return x.f }

func reportedGenericMethod() int {
	var getter Getter = generic[int]{}
	return getter.get().f
}

type pointerGeneric[V any] struct{ value V }

func (*pointerGeneric[V]) get() *T { return nil }

func (*pointerGeneric[V]) use(x *T) int { return x.f }

func reportedPointerGenericMethod() int {
	var getter Getter = &pointerGeneric[int]{}
	return getter.get().f
}

type selfish struct{ f int }

func (s *selfish) self() *selfish { return s }

type Selfer interface{ self() *selfish }

// documentedReceiverDependentResult shows a result that depends on the
// receiver: dropping the receiver entries makes it Unknown rather than the
// interface value's non-nil state, which reports nothing either way.
func documentedReceiverDependentResult() int {
	var selfer Selfer = &selfish{}
	return selfer.self().f
}

func (s *selfish) onlyNil() {
	if s != nil {
		panic("set")
	}
}

type NilOnly interface{ onlyNil() }

func silentReceiverCondition() {
	var only NilOnly = (*selfish)(nil)
	only.onlyNil()
	only.onlyNil()
}

type Stopper interface{ stop() }

type stopper struct{}

func (stopper) stop() {}

func silentDeclaredNoReturn() int {
	var p *T
	var s Stopper = stopper{}
	if p == nil {
		s.stop()
	}
	return p.f
}
`

func TestDevirtualizedInterfaceCalls(t *testing.T) {
	solved, pkg := solveTest(
		t,
		devirtualizeProbes,
		Config{
			Declared: func(function *types.Func) (Declared, bool) {
				return Declared{
					NoReturn: true,
				}, function.Name() == "stop" &&
					types.IsInterface(
						function.Type().(*types.Signature).Recv().Type(),
					)
			},
		},
	)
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
			labels := sinkLabels(sinks)
			want := "used to access a field:may-nil"
			if name == "reportedDevirtualizedArgument" {
				want = "passed to a parameter that must not be nil:may-nil"
			}
			if !slices.ContainsFunc(
				labels,
				func(label string) bool {
					return strings.HasSuffix(label, want)
				},
			) {
				t.Errorf("%s reports %v, want a %s", name, labels, want)
			}
		}
	}
	const probes = 10
	if checked != probes {
		t.Errorf("checked %d probes, want %d", checked, probes)
	}
}
