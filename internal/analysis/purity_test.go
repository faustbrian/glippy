package analysis_test

import (
	"context"
	"go/ast"
	"go/types"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/ssa"
)

const purityDependencySource = `package dep

import (
	"fmt"
	"strings"
	"unicode"
)

type Celsius float64

type Point struct{ X, Y int }

type Shape interface{ Area() float64 }

var counter int

func Add(left, right int) int { return left + right }

func Factorial(value int) int {
	if value <= 1 {
		return 1
	}
	return value * Factorial(value-1)
}

func Even(value int) bool {
	if value == 0 {
		return true
	}
	return Odd(value - 1)
}

func Odd(value int) bool {
	if value == 0 {
		return false
	}
	return Even(value - 1)
}

func Length(value string) int { return len(value) }

func Wrap(value int) int { return Add(value, 1) }

func Trimmed(value string) string { return fmt.Sprintf("%s!", value) }

func (c Celsius) Fahrenheit() float64 { return float64(c)*9/5 + 32 }

func (p Point) Sum() int { return p.X + p.Y }

func (p *Point) Move(delta int) int { p.X += delta; return p.X }

func Constant() int { return 42 }

func Increment(value int) int { counter += value; return counter }

func Print(value int) int { fmt.Println(value); return value }

func Area(shape Shape) float64 { return shape.Area() }

func Apply(function func(int) int, value int) int { return function(value) }

func Spawn(value int) int { go func() {}(); return value }

func Fail(value int) int {
	if value < 0 {
		panic("negative")
	}
	return value
}

func Slice(value int) []int { return []int{value} }

func Send(value int) int {
	channel := make(chan int, 1)
	channel <- value
	return value
}

func Nothing(value int) {}

func Closure(value int) int {
	return func() int { return 1 }() + value
}

func (c Celsius) Area() float64 { return 0 }

func Dispatch(value float64) float64 {
	var shape Shape = Celsius(value)
	return shape.Area()
}

func Deferred(value int) (result int) {
	defer func() { result++ }()
	return value
}

func Choose(value int) int {
	channel := make(chan int)
	select {
	case channel <- value:
	default:
	}
	return value
}

func Copy(value int) int {
	values := make([]int, 1)
	copy(values, []int{value})
	return value
}

func Local(value int) int {
	point := Point{X: value}
	point.Y = value
	return point.X + point.Y
}

func Generic[T any](value T) T { return value }

type Alias = Point

type Holder struct{ values []int }

func (h Holder) Count() int { return 7 + len(h.values) }

var origin Point

func Shift(value int) int { origin.X = value; return value }

func Read(value int) int { return counter + value }

func Versions(value int) [3]int { return [3]int{value, 2, 3} }

func Assign(value int) [3]int {
	var values [3]int
	values[0] = value
	return values
}

func Index(value int) [3]int {
	values := [3]int{1, 2, 3}
	values[value%3] = value
	return values
}

func DeferPure(value int) int {
	defer Add(1, 2)
	return value
}

func DeferImpure(value int) int {
	defer Print(1)
	return value
}

func Receive(value int) int {
	channel := make(chan int, 1)
	return <-channel + value
}

func MapRunes(value string) string { return strings.Map(unicode.ToUpper, value) }
`

const purityTaggedSource = `//go:build !plan9

package dep

func Tagged(value int) int { return value + 1 }

func Instantiate(value int) int { return Generic(value) }
`

const purityRootSource = `package project

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"example.com/project/dep"
)

func local(value int) int { return value * 2 }

func usesLocal(value int) int { return local(value) + dep.Add(value, value) }

func inspect(
	shape dep.Shape,
	point dep.Point,
	celsius dep.Celsius,
	moment time.Time,
	apply func() int,
) {
	dep.Add(1, 2)
	dep.Factorial(3)
	dep.Even(4)
	dep.Length("value")
	dep.Wrap(5)
	dep.Trimmed("value")
	celsius.Fahrenheit()
	point.Sum()
	point.Move(1)
	dep.Constant()
	dep.Increment(1)
	dep.Print(1)
	dep.Area(shape)
	dep.Apply(local, 1)
	dep.Spawn(1)
	dep.Fail(1)
	dep.Slice(1)
	dep.Send(1)
	dep.Nothing(1)
	dep.Closure(1)
	dep.Deferred(1)
	dep.Choose(1)
	dep.Copy(1)
	dep.Local(1)
	dep.Instantiate(1)
	dep.Holder{}.Count()
	dep.Dispatch(1)
	dep.Shift(1)
	dep.Read(1)
	dep.Versions(1)
	dep.Assign(1)
	dep.Index(1)
	dep.DeferPure(1)
	dep.DeferImpure(1)
	dep.Receive(1)
	dep.MapRunes("value")
	dep.Tagged(1)
	local(1)
	usesLocal(1)
	strings.TrimSpace(" value ")
	strings.HasPrefix("value", "v")
	strings.Contains("value", "v")
	fmt.Sprintf("%d", 1)
	fmt.Println(1)
	time.Now()
	moment.Add(time.Second)
	shape.Area()
	func() int { return 1 }()
	strings.Map(unicode.ToUpper, "value")
	apply()
}
`

func writePurityFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "dep", "dep.go"), purityDependencySource)
	writeTypesFixture(t, filepath.Join(root, "dep", "tagged.go"), purityTaggedSource)
	writeTypesFixture(t, filepath.Join(root, "project.go"), purityRootSource)
	return root
}

// expectedPurity matches staticcheck v0.8.1 on the same fixture except for
// three deliberate divergences: dep.Receive receives from a channel,
// dep.MapRunes and strings.Map pass a function value, and dep.Tagged is
// declared in a file with a build constraint. Staticcheck calls all four pure.
var expectedPurity = map[string]bool{
	"dep.Add": true,
	"dep.Factorial": true,
	"dep.Even": false,
	"dep.Length": true,
	"dep.Wrap": true,
	"dep.Trimmed": false,
	"Fahrenheit": true,
	"Sum": true,
	"Move": false,
	"dep.Constant": false,
	"dep.Increment": false,
	"dep.Print": false,
	"dep.Area": false,
	"dep.Apply": false,
	"dep.Spawn": false,
	"dep.Fail": false,
	"dep.Slice": false,
	"dep.Send": false,
	"dep.Nothing": false,
	"dep.Closure": false,
	"dep.Deferred": false,
	"dep.Choose": false,
	"dep.Copy": false,
	"dep.Local": true,
	"dep.Instantiate": false,
	"Count": false,
	"dep.Dispatch": false,
	"dep.Shift": false,
	"dep.Read": false,
	"dep.Versions": true,
	"dep.Assign": false,
	"dep.Index": false,
	"dep.DeferPure": true,
	"dep.DeferImpure": false,
	"dep.Receive": false,
	"dep.MapRunes": false,
	"dep.Tagged": false,
	"strings.Map": false,
	"apply": false,
	"local": true,
	"usesLocal": true,
	"strings.TrimSpace": true,
	"strings.HasPrefix": true,
	"strings.Contains": false,
	"fmt.Sprintf": true,
	"fmt.Println": false,
	"time.Now": true,
	"Add": true,
	"Area": false,
	"literal": false,
}

func purityCallName(call *ast.CallExpr) string {
	switch function := call.Fun.(type) {
	case *ast.Ident:
		return function.Name
	case *ast.SelectorExpr:
		if receiver, ok := function.X.(*ast.Ident); ok {
			switch receiver.Name {
			case "dep", "strings", "fmt", "time":
				return receiver.Name + "." + function.Sel.Name
			}
		}
		return function.Sel.Name
	case *ast.FuncLit:
		return "literal"
	}
	return ""
}

func observeControlFlowPurity(t *testing.T, loadPurity bool, rulePurity bool) map[string]bool {
	t.Helper()
	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: writePurityFixture(t),
			Patterns: []string{"."},
			Requirement: rules.RequireControlFlow,
			LoadEffectFacts: true,
			LoadPurityFacts: loadPurity,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	observed := make(map[string]bool)
	metadata := controlFlowMetadata("package-purity")
	metadata.RequiresEffectFacts = true
	metadata.RequiresPurityFacts = rulePurity
	rule := controlFlowRule{
		metadata: metadata,
		run: func(ctx *rules.ControlFlowContext) ([]rules.Finding, error) {
			declaration, ok := ctx.Function().(*ast.FuncDecl)
			if !ok || declaration.Name.Name != "inspect" {
				return nil, nil
			}
			for _, statement := range declaration.Body.List {
				expression, _ := statement.(*ast.ExprStmt)
				call, _ := expression.X.(*ast.CallExpr)
				observed[purityCallName(call)] = ctx.Pure(call)
			}
			observed["nil"] = ctx.Pure(nil)
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunControlFlow(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	return observed
}

func TestRunControlFlowExposesCrossPackagePurityFacts(t *testing.T) {
	t.Parallel()

	observed := observeControlFlowPurity(t, true, true)
	for name, want := range expectedPurity {
		got, found := observed[name]
		if !found {
			t.Fatalf("call %s was not observed: %#v", name, observed)
		}
		if got != want {
			t.Errorf("Pure(%s) = %t, want %t", name, got, want)
		}
	}
	if got, found := observed["nil"]; !found || got {
		t.Fatal("a nil call was not reported impure")
	}
}

func TestPurityFactsAreBuiltOnlyWhenRequested(t *testing.T) {
	t.Parallel()

	rootsSkipped := observeControlFlowPurity(t, true, false)
	if !rootsSkipped["dep.Add"] || rootsSkipped["local"] {
		t.Fatalf("root purity without a purity rule: %#v", rootsSkipped)
	}
	dependenciesSkipped := observeControlFlowPurity(t, false, true)
	if dependenciesSkipped["dep.Add"] || !dependenciesSkipped["local"] {
		t.Fatalf("dependency purity without a purity load: %#v", dependenciesSkipped)
	}
	_, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: t.TempDir(),
			Patterns: []string{"."},
			Requirement: rules.RequireControlFlow,
			LoadPurityFacts: true,
		},
	)
	if err == nil || err.Error() != "purity facts require effect facts" {
		t.Fatalf("LoadPackages() purity without effects error = %v", err)
	}
}

func TestRunSSAExposesCrossPackagePurityFacts(t *testing.T) {
	t.Parallel()

	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: writePurityFixture(t),
			Patterns: []string{"."},
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadPurityFacts: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	observed := make(map[string]bool)
	metadata := ssaMetadata("package-purity")
	metadata.RequiresEffectFacts = true
	metadata.RequiresPurityFacts = true
	rule := ssaRule{
		metadata: metadata,
		run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
			if ctx.Function().Name() != "inspect" {
				return nil, nil
			}
			for _, block := range ctx.Function().Blocks {
				for _, instruction := range block.Instrs {
					call, ok := instruction.(*ssa.Call)
					if !ok {
						continue
					}
					name := "dynamic"
					switch {
					case call.Common().IsInvoke():
						name = "invoke"
					case call.Common().StaticCallee() == nil:
					case call.Common().StaticCallee().Object() == nil:
						name = "closure"
					default:
						name = call.Common().StaticCallee().Object().(*types.Func).FullName()
					}
					observed[name] = ctx.PureCall(call.Common())
				}
			}
			observed["nil"] = ctx.PureCall(nil)
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunSSA(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	for name, want := range
		map[string]bool{
			"example.com/project/dep.Factorial": true,
			"example.com/project/dep.Even": false,
			"example.com/project/dep.Tagged": false,
			"example.com/project.local": true,
			"example.com/project.usesLocal": true,
			"strings.TrimSpace": true,
			"strings.Map": false,
			"fmt.Println": false,
			"(time.Time).Add": true,
			"invoke": false,
			"closure": false,
			"dynamic": false,
			"nil": false,
		} {
		got, found := observed[name]
		if !found {
			t.Fatalf("call %s was not observed: %#v", name, observed)
		}
		if got != want {
			t.Errorf("PureCall(%s) = %t, want %t", name, got, want)
		}
	}
}

func TestRuleContextsReportImpureWithoutEffectFacts(t *testing.T) {
	t.Parallel()

	var controlFlow *rules.ControlFlowContext
	if controlFlow.Pure(&ast.CallExpr{}) {
		t.Fatal("a nil control-flow context reported a pure call")
	}
	var ssaContext *rules.SSAContext
	if ssaContext.PureCall(&ssa.CallCommon{}) {
		t.Fatal("a nil SSA context reported a pure call")
	}
}
