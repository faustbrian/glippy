package nilability

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// cycleBodies generates call-graph cycles of two to four functions whose
// members mix the shapes that once made summaries depend on visit order:
// guarded results, parameter results, nil results and dereferences.
func cycleBodies() []string {
	shapes := []string{
		"if n == 0 { return p, nil }",
		"if n == 0 { return nil, errFailed }",
		"if n == 0 { return nil, nil }",
		"if n == 0 { return &T{}, nil }",
		"if p != nil && p.f > 0 { return p, nil }",
	}
	calls := []string{
		"return %s(p, n-1)",
		"x, err := %s(nil, n-1); if err != nil { return nil, err }; return x, nil",
		"x, err := %s(p, n-1); return x, err",
		"x, _ := %s(p, n-1); return x, errFailed",
		"x := p; if n > 1 { x, _ = %s(nil, n-1) }; return x, errFailed",
	}
	bodies := make([]string, 0)
	for size := 2; size <= 4; size++ {
		for variant := range len(shapes) {
			var body strings.Builder
			body.WriteString("var errFailed error\n")
			for member := range size {
				next := fmt.Sprintf("m%d", (member + 1) % size)
				shape := shapes[(variant + member) % len(shapes)]
				call := fmt.Sprintf(
					calls[(variant + 2 * member) % len(calls)],
					next,
				)
				fmt.Fprintf(
					&body,
					"func m%d(p *T, n int) (*T, error) { %s; %s }\n",
					member,
					shape,
					call,
				)
			}
			body.WriteString(
				"func use() int { x, err := m0(nil, 3); if err != nil { return 0 }; return x.f }\n",
			)
			bodies = append(bodies, body.String())
		}
	}
	return bodies
}

// permutations returns every ordering of functions.
func permutations(functions []*ssa.Function) [][]*ssa.Function {
	if len(functions) <= 1 {
		return [][]*ssa.Function{slices.Clone(functions)}
	}
	orders := make([][]*ssa.Function, 0)
	for index, first := range functions {
		rest := slices.Concat(functions[:index], functions[index + 1:])
		for _, tail := range permutations(rest) {
			orders = append(orders, append([]*ssa.Function{first}, tail...))
		}
	}
	return orders
}

// solveInOrder solves pkg with one component visited in the given order.
func solveInOrder(pkg *ssa.Package, target int, order []*ssa.Function) *Package {
	solved := &Package{
		config: Config{
			MaxInstructions: DefaultMaxInstructions,
			MaxPasses: DefaultMaxPasses,
		},
		pkg: pkg,
		functions: packageFunctions(pkg),
		summaries: make(map[*ssa.Function]Summary),
		analyses: make(map[*ssa.Function]*analyzed),
		skipped: make(map[*ssa.Function]bool),
	}
	for index, component := range solved.components() {
		if index == target {
			component = order
		}
		solved.solve(component)
	}
	solved.solveGlobals()
	return solved
}

// TestSolvingIsOrderIndependent solves every component of every fixture
// under every permutation of its members and checks that each permutation
// gives the same summaries and sinks for every function.
func TestSolvingIsOrderIndependent(t *testing.T) {
	bodies := append(slices.Clone(orderBodies), cycleBodies()...)
	for number, body := range bodies {
		pkg := buildTestPackage(t, testPrelude + body)
		reference := NewPackage(pkg, Config{})
		checkFixedPoint(t, number, reference)
		cycles := 0
		for target, component := range reference.components() {
			if len(component) < 2 {
				continue
			}
			cycles++
			for _, order := range permutations(component) {
				solved := solveInOrder(pkg, target, order)
				for _, function := range reference.functions {
					if !summariesEqual(
						reference.summaries[function],
						solved.summaries[function],
					) {
						t.Errorf(
							"body %d, order %v: %s is %+v, want %+v",
							number,
							names(order),
							function.Name(),
							solved.summaries[function].Results,
							reference.summaries[function].Results,
						)
					}
					want := sinkLabels(reference.Function(function).Sinks())
					if got := sinkLabels(solved.Function(function).Sinks());
						!slices.Equal(got, want) {
						t.Errorf(
							"body %d, order %v: %s sinks %v, want %v",
							number,
							names(order),
							function.Name(),
							got,
							want,
						)
					}
				}
			}
		}
		if cycles == 0 {
			t.Errorf("body %d has no call-graph cycle to permute", number)
		}
	}
}

// checkFixedPoint reanalyzes every function under the final summaries and
// checks that no summary would rise and that the cached analyses carry the
// same sinks, origins included, as fresh ones.
func checkFixedPoint(t *testing.T, number int, solved *Package) {
	t.Helper()
	for _, function := range solved.functions {
		if solved.skipped[function] {
			continue
		}
		// Summaries are solved with package variables Unknown, so the
		// fixed point is checked under the resolver without their states.
		solving := analyze(function, summariesOnly{solved})
		fresh := analyze(function, solved)
		final := solved.summaries[function]
		if !summariesEqual(pickReasons(joinSummaries(final, summarize(solving))), final) {
			t.Errorf(
				"body %d: %s is not a fixed point: %+v",
				number,
				function.Name(),
				final.Results,
			)
		}
		cached := solved.Function(function).Sinks()
		if len(cached) != len(fresh.Sinks()) {
			t.Errorf("body %d: %s cached sinks differ", number, function.Name())
			continue
		}
		for index, sink := range fresh.Sinks() {
			if !slices.Equal(sink.Value.Origins, cached[index].Value.Origins) {
				t.Errorf(
					"body %d: %s sink origins %v, cached %v",
					number,
					function.Name(),
					sink.Value.Origins,
					cached[index].Value.Origins,
				)
			}
		}
	}
}

func names(functions []*ssa.Function) []string {
	result := make([]string, len(functions))
	for index, function := range functions {
		result[index] = function.Name()
	}
	return result
}

func TestOrderFixturesHoldTheirFindings(t *testing.T) {
	solved, pkg := solveTest(t, orderBodies[1], Config{})
	if sinks := solved.Function(pkg.Func("use")).Sinks(); len(sinks) != 0 {
		t.Errorf("a checked error through a recursive callee reports %v", sinkLabels(sinks))
	}
	solved, pkg = solveTest(t, orderBodies[4], Config{})
	if got := summaryOf(t, solved, pkg, "b").Params[0]; !got.Demands.Has(SinkFieldAddr) {
		t.Errorf("a parameter merged with a nil result still reaches the sink: %+v", got)
	}
}

// summariesOnly resolves calls as a package does while solving, without
// the states of package variables.
type summariesOnly struct {
	solved *Package
}

func (s summariesOnly) Resolve(call *ssa.CallCommon) (Callee, bool) {
	return s.solved.Resolve(call)
}
