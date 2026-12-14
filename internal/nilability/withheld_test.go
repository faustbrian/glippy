package nilability

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"testing"

	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

// TestWithheldSummaries covers functions defined in build-variant files:
// another target may build a sibling with a different contract, so none
// exports a fact. A withheld one leaves callers only the convention its
// signature gives, which a sibling shares, and what is declared; a local
// one, referenced only from files of its own variant, keeps its summary.
func TestWithheldSummaries(t *testing.T) {
	body := `
func Variant() *T { return nil }
func Fetch() (*T, error) { return nil, nil }
func Declared() *T { return nil }
func Local() *T { return nil }
func Shared() *T { return nil }
func reportedShared() int { return Shared().f }
func reportedLocal() int { return Local().f }
func silentVariant() int { return Variant().f }
type getter interface{ get() *T }
type V struct{}
func (V) get() *T { return nil }
type W struct{}
func (W) get() *T { return nil }
func silentDevirtualized() int { var g getter = V{}; return g.get().f }
func reportedDevirtualized() int { var g getter = W{}; return g.get().f }
type G[X any] struct{}
func (G[X]) get() *T { return nil }
func silentGeneric() int { var g getter = G[int]{}; return g.get().f }
func reportedConvention() int { t, _ := Fetch(); return t.f }
func Open() (*T, error) { return &T{}, nil }
func reportedOpen() int { t, _ := Open(); return t.f }
`
	// A variant method is not devirtualized, even a local one.
	variant := func(function *types.Func) (bool, bool) {
		if receiver := function.Signature().Recv(); receiver != nil {
			name := types.TypeString(receiver.Type(), nil)
			return name == "example.com/p.V" || name == "example.com/p.G[X]", false
		}
		switch function.Name() {
		case "Variant", "Fetch", "Open", "Declared":
			return true, true
		case "Local":
			return true, false
		}
		return false, false
	}
	declared := func(function *types.Func) (Declared, bool) {
		if function.Name() != "Declared" {
			return Declared{}, false
		}
		return Declared{Results: map[int]Result{0: {State: ResultNonNil}}}, true
	}
	solved, pkg := solveTest(t, body, Config{BuildVariant: variant, Declared: declared})
	object := pkg.Pkg.Scope().Lookup("Variant").(*types.Func)
	if summary, found := solved.Summary(object); found {
		t.Errorf("Variant: withheld summary %+v", summary)
	}
	if summary := summaryOf(t, solved, pkg, "Fetch");
		summary.Results[0].Reason != FollowsConvention {
		t.Errorf("Fetch: %+v, want the error convention", summary.Results[0])
	}
	if summary := summaryOf(t, solved, pkg, "Declared");
		summary.Results[0].State != ResultNonNil {
		t.Errorf("Declared: %+v, want the declared non-nil result", summary.Results[0])
	}
	for _, name := range []string{"silentVariant", "silentDevirtualized", "silentGeneric"} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v", name, sinkLabels(sinks))
		}
	}
	// The error convention of a withheld Fetch or Open still reports a
	// pointer used after its error is discarded, even when Open's own body
	// never returns nil, so the report comes from the convention.
	for _, name := range
		[]string{
			"reportedShared",
			"reportedLocal",
			"reportedDevirtualized",
			"reportedConvention",
			"reportedOpen",
		} {
		if sinks := Analyze(pkg.Func(name), solved).Sinks(); len(sinks) != 1 {
			t.Errorf("%s: %v, want one dereference", name, sinkLabels(sinks))
		}
	}
	exports, err := solved.Export()
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(exports))
	for _, export := range exports {
		names = append(names, export.Object.Name())
	}
	if slices.Sort(names); !slices.Equal(names, []string{"M", "Shared"}) {
		t.Errorf("exports = %v, want M and Shared", names)
	}
}

func TestSyntheticMethodsAreVariants(t *testing.T) {
	solved, _ := solveTest(t, "", Config{})
	if !solved.variantMethod(&ssa.Function{}) {
		t.Error("a method without an object is not a variant")
	}
}

// TestWithheldGlobals covers package variables whose state comes from a
// build variant, read in shared code: one declared in variant.go, or
// stored into by a function, an init function, a closure, a generic
// function or a variable initializer's function literal written there,
// keeps only a non-nil state. The control solve marks no file, so each
// read and state is shown to depend on the guard.
func TestWithheldGlobals(t *testing.T) {
	shared := testPrelude +
		`
var Reset *T
var Conn *T
var Closed *T
var Kept *T
var table []*T
var Generic *T
var Literal *T
var Shared = &T{}
type failed struct{}
func (failed) Error() string { return "" }
func readReset() int { return Reset.f }
func readClosed() int { return Closed.f }
func readDeclared() int { return Declared.f }
func readTable() int { return table[0].f }
func readSlots() int { return slots[0].f }
func readGeneric() int { return Generic.f }
func readLiteral() int { return Literal.f }
func readKept() int { return Kept.f }
func fillSlots() { slots[0] = nil }
func callGeneric() { resetGeneric[int]() }
`
	variant := `package p
func resetVariant() { Reset = nil }
func init() { Conn = &T{} }
func closeVariant() { func() { Closed = nil }() }
var Declared *T
var Unused *T
var ErrDeclared error = failed{}
func fill() { table[0] = nil }
var slots []*T
func resetGeneric[X any]() { Generic = nil }
var _ = func() bool { Literal = nil; return true }()
`
	readers := []string{
		"readReset",
		"readClosed",
		"readDeclared",
		"readTable",
		"readSlots",
		"readGeneric",
		"readLiteral",
		"readKept",
	}
	config := Config{
		BuildVariantFile: func(file *token.File) bool {
			return file != nil && file.Name() == "variant.go"
		},
	}
	for _, test := range
		[]struct {
			name string
			config Config
			reported []string
			exported map[string]State
		}{
			{
				name: "control",
				reported: readers,
				exported: map[string]State{
					"Reset": MayNil,
					"Conn": NonNil,
					"Closed": MayNil,
					"Declared": MayNil,
					"Unused": MayNil,
					"ErrDeclared": NonNil,
					"Kept": MayNil,
					"Shared": NonNil,
					"Generic": MayNil,
					"Literal": MayNil,
				},
			},
			{
				name: "variant",
				config: config,
				reported: []string{"readKept"},
				exported: map[string]State{
					"Conn": NonNil,
					"ErrDeclared": NonNil,
					"Kept": MayNil,
					"Shared": NonNil,
				},
			},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
				pkg := buildTestFiles(t, shared, variant)
				solved := NewPackage(pkg, test.config)
				for _, name := range readers {
					sinks := Analyze(pkg.Func(name), solved).Sinks()
					want := slices.Contains(test.reported, name)
					if (len(sinks) != 0) != want {
						t.Errorf(
							"%s: %v, want reported %t",
							name,
							sinkLabels(sinks),
							want,
						)
					}
				}
				exported := make(map[string]State)
				for variable, state := range solved.ExportedGlobalStates() {
					exported[variable.Name()] = state
				}
				if !maps.Equal(exported, test.exported) {
					t.Errorf("exported = %v, want %v", exported, test.exported)
				}
			},
		)
	}
}

// buildTestFiles type-checks and builds one package from p.go and
// variant.go.
func buildTestFiles(t *testing.T, shared, variant string) *ssa.Package {
	t.Helper()
	fileSet := token.NewFileSet()
	files := make([]*ast.File, 0, 2)
	for _, source := range [][2]string{{"p.go", shared}, {"variant.go", variant}} {
		file, err := parser.ParseFile(
			fileSet,
			source[0],
			source[1],
			parser.SkipObjectResolution,
		)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	pkg, _, err := ssautil.BuildPackage(
		&types.Config{Importer: importer.Default()},
		fileSet,
		types.NewPackage("example.com/p", "p"),
		files,
		ssa.SanityCheckFunctions,
	)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}
