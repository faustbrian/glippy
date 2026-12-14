package analysis

import (
	"context"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/packages"
)

func TestReturnStateAnalysisSummarizesOnlyProvenExplicitRelationships(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

import (
	"errors"
	"fmt"
)

type Value struct{}
type typedError struct{}
func (*typedError) Error() string { return "typed" }

func Known(found bool) (*Value, error) {
	if !found { return nil, errors.New("missing") }
	return &Value{}, nil
}

func Formatted(found bool) (*Value, error) {
	if !found { return nil, fmt.Errorf("missing") }
	return new(Value), nil
}

func DelegatedKnown(found bool) (*Value, error) { return Known(found) }
func DelegatedFormatted(found bool) (*Value, error) { return Formatted(found) }
func MutualKnownA(found bool) (*Value, error) { return MutualKnownB(found) }
func MutualKnownB(found bool) (*Value, error) { return MutualKnownA(found) }
func DynamicKnown(operation func(bool) (*Value, error), found bool) (*Value, error) {
	return operation(found)
}
func DeferredKnown(found bool) (*Value, error) {
	defer func() { panic("deferred") }()
	return Known(found)
}
func DeferredHelperKnown(found bool) (*Value, error) {
	defer stopDeferredReturn()
	return Known(found)
}
func UnreachableKnown(found bool) (*Value, error) {
	stopDeferredReturn()
	return Known(found)
}

func Nested() (*Value, error) {
	_ = func() (*Value, error) { return nil, errors.New("nested") }
	return &Value{}, nil
}

func Bare() (value *Value, err error) { return }
func Unknown(value *Value, err error) (*Value, error) { return value, err }
func Recursive() (*Value, error) { return Recursive() }
func Indirect(value *Value) (*Value, error) { return &*value, nil }

func NilError() error { return nil }
func NonNilError() error { return errors.New("failed") }
func NilTuple() (*Value, error) { return &Value{}, nil }
func DelegatedNilError() error { return NilError() }
func DelegatedNonNilError() error { return NonNilError() }
func DelegatedTuple() (*Value, error) { return NilTuple() }
func UnknownError(err error) error { return err }
func RecursiveError() error { return RecursiveError() }
func MutualErrorA() error { return MutualErrorB() }
func MutualErrorB() error { return MutualErrorA() }
func TypedNilError() error {
	var err *typedError
	return err
}

func DeferredNilError() (err error) {
	defer func() { err = errors.New("deferred") }()
	return nil
}

func DeferredPanicNilError() error {
	defer func() { panic("deferred") }()
	return nil
}

func DeferredHelperPanicNilError() error {
	defer stopDeferredReturn()
	return nil
}

func stopDeferredReturn() { panic("deferred") }

func UnreachableNilError() error {
	stopDeferredReturn()
	return nil
}

func AddressEscapedNilError() (err error) {
	captureError(&err)
	return nil
}

func HarmlessDeferredNilError() (err error) {
	defer func() {}()
	return nil
}

func captureError(*error) {}

func ConflictingError(found bool) error {
	if found { return nil }
	return errors.New("failed")
}

func Conflicting(found bool) (*Value, error) {
	if found { return nil, nil }
	return &Value{}, nil
}
`,
	)
	ctx := context.Background()
	noReturns := newNoReturnAnalysis(ctx, []*packages.Package{package_}, nil)
	analysis := newReturnStateAnalysis(ctx, []*packages.Package{package_}, nil, noReturns)
	analysis.buildAll()

	wantKnown := rules.ReturnStateSummary{
		WhenErrorNil: rules.NilStateNonNil,
		WhenErrorNonNil: rules.NilStateNil,
	}
	for _, name := range
		[]string{"Known", "Formatted", "DelegatedKnown", "DelegatedFormatted"} {
		if got := returnStateForTest(analysis, package_, name); got != wantKnown {
			t.Fatalf("%s summary = %#v, want %#v", name, got, wantKnown)
		}
	}
	if got := returnStateForTest(analysis, package_, "Nested");
		got.WhenErrorNil != rules.NilStateNonNil ||
			got.WhenErrorNonNil != rules.NilStateUnknown {
		t.Fatalf("Nested summary = %#v", got)
	}
	for _, name := range
		[]string{
			"Bare",
			"Unknown",
			"Recursive",
			"MutualKnownA",
			"MutualKnownB",
			"DynamicKnown",
			"DeferredKnown",
			"DeferredHelperKnown",
			"UnreachableKnown",
			"Indirect",
			"Conflicting",
		} {
		if got := returnStateForTest(analysis, package_, name);
			got != (rules.ReturnStateSummary{}) {
			t.Fatalf("%s summary = %#v, want unknown", name, got)
		}
	}
	if got := resultStateForTest(analysis, package_, "NilError", 0); got != rules.NilStateNil {
		t.Fatalf("NilError result state = %v, want nil", got)
	}
	if got := resultStateForTest(analysis, package_, "NonNilError", 0);
		got != rules.NilStateNonNil {
		t.Fatalf("NonNilError result state = %v, want non-nil", got)
	}
	if got := resultStateForTest(analysis, package_, "DelegatedNilError", 0);
		got != rules.NilStateNil {
		t.Fatalf("DelegatedNilError result state = %v, want nil", got)
	}
	if got := resultStateForTest(analysis, package_, "DelegatedNonNilError", 0);
		got != rules.NilStateNonNil {
		t.Fatalf("DelegatedNonNilError result state = %v, want non-nil", got)
	}
	if got := resultStateForTest(analysis, package_, "DelegatedTuple", 1);
		got != rules.NilStateNil {
		t.Fatalf("DelegatedTuple error result state = %v, want nil", got)
	}
	if got := resultStateForTest(analysis, package_, "Known", 1); got != rules.NilStateUnknown {
		t.Fatalf("Known error result state = %v, want unknown", got)
	}
	for _, name := range
		[]string{
			"UnknownError",
			"RecursiveError",
			"MutualErrorA",
			"MutualErrorB",
			"TypedNilError",
			"DeferredNilError",
			"DeferredPanicNilError",
			"DeferredHelperPanicNilError",
			"UnreachableNilError",
			"AddressEscapedNilError",
			"ConflictingError",
		} {
		if got := resultStateForTest(analysis, package_, name, 0);
			got != rules.NilStateUnknown {
			t.Fatalf("%s result state = %v, want unknown", name, got)
		}
	}
	if got := resultStateForTest(analysis, package_, "HarmlessDeferredNilError", 0);
		got != rules.NilStateNil {
		t.Fatalf("HarmlessDeferredNilError result state = %v, want nil", got)
	}
}

func TestReturnStateAnalysisStopsAfterCancellation(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

type Value struct{}
func Lookup() (*Value, error) { return &Value{}, nil }
`,
	)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	noReturns := newNoReturnAnalysis(ctx, []*packages.Package{package_}, nil)
	analysis := newReturnStateAnalysis(ctx, []*packages.Package{package_}, nil, noReturns)
	analysis.buildAll()
	if len(analysis.summaries) != 0 || len(analysis.resultStates) != 0 {
		t.Fatalf(
			"canceled return-state analysis = summaries %#v, results %#v",
			analysis.summaries,
			analysis.resultStates,
		)
	}
}

func TestReturnStateAnalysisRejectsBuildVariantSources(t *testing.T) {
	t.Parallel()

	for _, fixture := range
		[]struct {
			name string
			file string
			source string
			wantDefinitions int
		}{
			{
				name: "unconstrained",
				file: "fixture.go",
				source: "package fixture\nfunc Result() error { return nil }\n",
				wantDefinitions: 1,
			},
			{
				name: "go build constraint",
				file: "fixture.go",
				source: "//go:build !windows\n\npackage fixture\nfunc Result() error { return nil }\n",
				wantDefinitions: 0,
			},
			{
				name: "legacy build constraint",
				file: "fixture.go",
				source: "// +build !windows\n\npackage fixture\nfunc Result() error { return nil }\n",
				wantDefinitions: 0,
			},
			{
				name: "GOOS suffix",
				file: "fixture_linux.go",
				source: "package fixture\nfunc Result() error { return nil }\n",
				wantDefinitions: 0,
			},
			{
				name: "GOARCH test suffix",
				file: "fixture_arm64_test.go",
				source: "package fixture\nfunc Result() error { return nil }\n",
				wantDefinitions: 0,
			},
			{
				name: "dotted GOOS suffix",
				file: "fixture_linux.generated.go",
				source: "package fixture\nfunc Result() error { return nil }\n",
				wantDefinitions: 0,
			},
		} {
		fixture := fixture
		t.Run(
			fixture.name,
			func(t *testing.T) {
				t.Parallel()
				package_ := returnStateTestPackageFile(
					t,
					fixture.file,
					fixture.source,
				)
				analysis := newReturnStateAnalysis(
					context.Background(),
					[]*packages.Package{package_},
					nil,
					nil,
				)
				if len(analysis.definitions) != fixture.wantDefinitions {
					t.Fatalf(
						"definitions = %d, want %d",
						len(analysis.definitions),
						fixture.wantDefinitions,
					)
				}
			},
		)
	}
}

func TestReturnStateSourceRejectsCgoFiles(t *testing.T) {
	t.Parallel()

	for _, fixture := range
		[]struct {
			name string
			source string
			want bool
		}{
			{
				name: "other import",
				source: "package fixture\nimport \"errors\"\nvar _ = errors.New\n",
				want: true,
			},
			{
				name: "cgo import",
				source: "package fixture\nimport \"C\"\n",
				want: false,
			},
			{
				name: "cgo output",
				source: "// Code generated by cmd/cgo; DO NOT EDIT.\n\npackage fixture\n",
				want: false,
			},
			{
				name: "cgo godefs output",
				source: "// Code generated by cmd/cgo -godefs; DO NOT EDIT.\n\npackage fixture\n",
				want: true,
			},
			{
				name: "other generated output",
				source: "// Code generated by stringer; DO NOT EDIT.\n\npackage fixture\n",
				want: true,
			},
			{
				name: "grouped cgo import",
				source: "package fixture\nimport (\n\t\"errors\"\n\t\"C\"\n)\n",
				want: false,
			},
		} {
		fixture := fixture
		t.Run(
			fixture.name,
			func(t *testing.T) {
				t.Parallel()
				fileSet := token.NewFileSet()
				file, err := parser.ParseFile(
					fileSet,
					"fixture.go",
					fixture.source,
					parser.ParseComments,
				)
				if err != nil {
					t.Fatal(err)
				}
				package_ := &packages.Package{Fset: fileSet}
				if got := sourceIsBuildInvariant(package_, file);
					got != fixture.want {
					t.Fatalf("build invariant = %t, want %t", got, fixture.want)
				}
			},
		)
	}
}

func returnStateTestPackage(t *testing.T, source string) *packages.Package {
	t.Helper()
	return returnStateTestPackageFile(t, "fixture.go", source)
}

func returnStateTestPackageFile(t *testing.T, filename string, source string) *packages.Package {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(
		fileSet,
		filename,
		source,
		parser.AllErrors | parser.ParseComments,
	)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
	checked, err := (&types.Config{
		Importer: importer.Default(),
	}).Check("example.com/fixture", fileSet, []*ast.File{file}, info)
	if err != nil {
		t.Fatal(err)
	}
	return &packages.Package{
		ID: "example.com/fixture",
		PkgPath: "example.com/fixture",
		Fset: fileSet,
		Types: checked,
		TypesInfo: info,
		Syntax: []*ast.File{file},
	}
}

func returnStateForTest(
	analysis *returnStateAnalysis,
	package_ *packages.Package,
	name string,
) rules.ReturnStateSummary {
	function, _ := package_.Types.Scope().Lookup(name).(*types.Func)
	return analysis.summaries[function][returnStateKey{value: 0, error: 1}]
}

func resultStateForTest(
	analysis *returnStateAnalysis,
	package_ *packages.Package,
	name string,
	index int,
) rules.NilState {
	function, _ := package_.Types.Scope().Lookup(name).(*types.Func)
	return analysis.resultStates[function][index]
}

func TestReturnStateAnalysisFollowsDominatingErrorGuards(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

import "errors"

type Value struct{}
type typedError struct{}
func (*typedError) Error() string { return "typed" }

var open func() (*Value, error)
var wrap func(error) error
var errs []error
var events chan error
var globalErr error
var verbose bool

func resetError(*error) {}

func Guarded() (*Value, error) { value, err := open(); if err != nil { resetError(nil); return nil, err }; return value, nil }
func Reversed() (*Value, error) { value, err := open(); if (nil != err) { return nil, err }; return value, nil }
func Initialized() (*Value, error) { if value, err := open(); err != nil { return nil, err } else { return value, nil } }
func EqualElse() (*Value, error) { value, err := open(); if err == nil { return value, nil } else { return nil, err } }
func EqualFallthrough() (*Value, error) { value, err := open(); if err == nil { return value, nil }; return nil, err }
func Negated() (*Value, error) { value, err := open(); if !(err == nil) { return nil, err }; return value, nil }
func Conjunction() (*Value, error) { value, err := open(); if verbose && err != nil { return nil, err }; if err != nil { return nil, err }; return value, nil }
func NegatedDisjunction() (*Value, error) { value, err := open(); if err == nil || verbose { return value, nil }; return nil, err }
func LoopCondition() (*Value, error) { value, err := open(); for err != nil { if verbose { return nil, err }; _, err = open() }; return value, nil }
func Tagless() (*Value, error) { value, err := open(); switch { case err != nil: return nil, err }; return value, nil }
func Declared() (*Value, error) { var err error; value, _ := open(); if verbose { err = errors.New("verbose") }; if err != nil { return nil, err }; return value, nil }
func ValueWithError() (*Value, error) { value, err := open(); if err != nil { return value, err }; return value, nil }
func OtherGuard() (*Value, error) { value, err := open(); _, other := open(); if other != nil { return nil, err }; return value, nil }
func Shadowed() (*Value, error) { value, err := open(); if err != nil { err := wrap(err); return nil, err }; return value, nil }
func Reassigned() (*Value, error) { value, err := open(); if err != nil { err = wrap(err); return nil, err }; return value, nil }
func ReassignedAfterFallthrough() (*Value, error) { value, err := open(); if err == nil { return value, nil }; value, err = open(); return nil, err }
func LoopReassigned() (*Value, error) { value, err := open(); if err == nil { return value, nil }; for { if verbose { return nil, err }; _, err = open() } }
func RangeParen() (*Value, error) { value, err := open(); if err != nil { for _, (err) = range errs { return nil, err } }; return value, nil }
func RangeReassigned() (*Value, error) { value, err := open(); if err != nil { for _, err = range errs { return nil, err } }; return value, nil }
func SelectReassigned() (*Value, error) { value, err := open(); if err != nil { select { case err = <-events: return nil, err } }; return value, nil }
func Captured() (*Value, error) { value, err := open(); reset := func() { err = nil }; if err != nil { reset(); return nil, err }; return value, nil }
func AddressTaken() (*Value, error) { value, err := open(); if err != nil { resetError(&err); return nil, err }; return value, nil }
func NotEqualElse() (*Value, error) { value, err := open(); if err != nil { return value, nil }; return nil, err }
func EqualThen() (*Value, error) { value, err := open(); if err == nil { return nil, err }; return value, nil }
func Disjunction() (*Value, error) { value, err := open(); if err != nil || verbose { return nil, err }; return value, nil }
func NegatedConjunction() (*Value, error) { value, err := open(); if err == nil && verbose { return value, nil }; return nil, err }
func TaggedSwitch() (*Value, error) { value, err := open(); switch false { case err != nil: return nil, err }; return value, nil }
func Global() (*Value, error) { value, err := open(); if err != nil { if verbose { return nil, err }; return nil, globalErr }; return value, nil }
func EarlyGlobal() (*Value, error) { value, _ := open(); if globalErr != nil { return nil, globalErr }; return value, nil }
func LateGlobal() (*Value, error) { value, _ := open(); if lateErr != nil { return nil, lateErr }; return value, nil }
func TagOnly() (*Value, error) { value, err := open(); switch err != nil { default: if verbose { return nil, err } }; return value, nil }
func NonNilComparison() (*Value, error) { value, err := open(); _, other := open(); if err != other { return nil, err }; return value, nil }
func ElseGuard() (*Value, error) { value, err := open(); if verbose {} else if err == nil { return value, nil }; return nil, err }
func Typed() (*Value, error) { value, _ := open(); var failure *typedError; if failure != nil { return nil, failure }; return value, nil }
func Unreachable() (*Value, error) { value, err := open(); if err != nil { return nil, err }; return value, nil; return nil, err }
func Unrelated() (*Value, error) { value, err := open(); if verbose { return nil, err }; return value, nil }
func Nested() (*Value, error) {
	value, err := open()
	if err != nil {
		if verbose { return nil, err }
		for range 3 { if verbose { return nil, err } }
		return nil, err
	}
	return value, nil
}
func Named() (value *Value, err error) { value, err = open(); if err != nil { return nil, err }; return value, nil }
func NamedDeferred() (value *Value, err error) {
	defer func() { if verbose { err = nil } }()
	value, err = open(); if err != nil { return nil, err }; return value, nil
}
var lateErr error
`,
	)
	ctx := context.Background()
	noReturns := newNoReturnAnalysis(ctx, []*packages.Package{package_}, nil)
	analysis := newReturnStateAnalysis(ctx, []*packages.Package{package_}, nil, noReturns)
	analysis.buildAll()

	wantGuarded := rules.ReturnStateSummary{WhenErrorNonNil: rules.NilStateNil}
	for _, name := range
		[]string{
			"Guarded",
			"Reversed",
			"Initialized",
			"EqualElse",
			"EqualFallthrough",
			"Negated",
			"Conjunction",
			"NegatedDisjunction",
			"Nested",
			"LoopCondition",
			"Tagless",
			"Named",
			"Declared",
		} {
		if got := returnStateForTest(analysis, package_, name); got != wantGuarded {
			t.Errorf("%s summary = %#v, want %#v", name, got, wantGuarded)
		}
	}
	for _, name := range
		[]string{
			"ValueWithError",
			"OtherGuard",
			"Shadowed",
			"Reassigned",
			"ReassignedAfterFallthrough",
			"LoopReassigned",
			"RangeReassigned",
			"RangeParen",
			"SelectReassigned",
			"Captured",
			"AddressTaken",
			"NamedDeferred",
			"EqualThen",
			"NotEqualElse",
			"Disjunction",
			"NegatedConjunction",
			"TaggedSwitch",
			"Global",
			"EarlyGlobal",
			"LateGlobal",
			"TagOnly",
			"NonNilComparison",
			"ElseGuard",
			"Typed",
			"Unreachable",
			"Unrelated",
		} {
		if got := returnStateForTest(analysis, package_, name);
			got != (rules.ReturnStateSummary{}) {
			t.Errorf("%s summary = %#v, want unknown", name, got)
		}
	}
}

func TestReturnStateAnalysisTracksAtMostOneWordOfErrorGuards(t *testing.T) {
	t.Parallel()

	var source strings.Builder
	source.WriteString(
		"package fixture\n\ntype Value struct{}\n\nvar open func() (*Value, error)\n\n",
	)
	for _, count := range []int{64, 65} {
		fmt.Fprintf(
			&source,
			"func Guards%d() (*Value, error) {\n\tvalue, _ := open()\n",
			count,
		)
		for index := range count {
			fmt.Fprintf(
				&source,
				"\t_, err%d := open()\n\tif err%d != nil { return nil, err%d }\n",
				index,
				index,
				index,
			)
		}
		// A variable returned twice takes one bit.
		source.WriteString(
			"\tif err0 != nil { return nil, err0 }\n\treturn value, nil\n}\n\n",
		)
	}
	package_ := returnStateTestPackage(t, source.String())
	ctx := context.Background()
	analysis := newReturnStateAnalysis(ctx, []*packages.Package{package_}, nil, nil)
	analysis.buildAll()

	want := rules.ReturnStateSummary{WhenErrorNonNil: rules.NilStateNil}
	if got := returnStateForTest(analysis, package_, "Guards64"); got != want {
		t.Fatalf("Guards64 summary = %#v, want %#v", got, want)
	}
	if got := returnStateForTest(analysis, package_, "Guards65");
		got != (rules.ReturnStateSummary{}) {
		t.Fatalf("Guards65 summary = %#v, want unknown", got)
	}
}

func TestErrorGuardsProveOnlyTheConditionOfTheTrueBranch(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

type Value struct{}

var open func() (*Value, error)

func Guarded() (*Value, error) {
	value, err := open()
	if err != nil { return nil, err }
	for err != nil { return nil, err }
	switch { case err != nil: return nil, err }
	if err == nil { return value, nil }
	return nil, err
}
`,
	)
	function := package_.Syntax[0].Decls[len(package_.Syntax[0].Decls) - 1].(*ast.FuncDecl)
	guards := newErrorGuards(
		function,
		explicitFunctionReturns(function.Body),
		2,
		[]int{1},
		package_.TypesInfo,
	)
	if_ := function.Body.List[1].(*ast.IfStmt)
	for_ := function.Body.List[2].(*ast.ForStmt)
	clause := function.Body.List[3].(*ast.SwitchStmt).Body.List[0].(*ast.CaseClause)
	equal := function.Body.List[4].(*ast.IfStmt)
	// A copy proves the same variable but is no statement's condition.
	copied := *if_.Cond.(*ast.BinaryExpr)
	other := &copied
	for _, test := range
		[]struct {
			name string
			kind cfg.BlockKind
			statement ast.Stmt
			condition ast.Expr
			want uint64
			// falseWant is what the false edge proves; only err == nil
			// proves anything there.
			falseWant uint64
		}{
			{"if", cfg.KindIfThen, if_, if_.Cond, 1, 0},
			{"if else", cfg.KindIfElse, if_, if_.Cond, 0, 0},
			{"if other condition", cfg.KindIfThen, if_, other, 0, 0},
			{"for", cfg.KindForBody, for_, for_.Cond, 1, 0},
			{"for done", cfg.KindForDone, for_, for_.Cond, 0, 0},
			{"for other condition", cfg.KindForBody, for_, other, 0, 0},
			{"case", cfg.KindSwitchCaseBody, clause, clause.List[0], 1, 0},
			{"next case", cfg.KindSwitchNextCase, clause, clause.List[0], 0, 0},
			{"case other condition", cfg.KindSwitchCaseBody, clause, other, 0, 0},
			{"range", cfg.KindRangeBody, &ast.RangeStmt{}, if_.Cond, 0, 0},
			{"equal if", cfg.KindIfThen, equal, equal.Cond, 0, 1},
			{"equal if else", cfg.KindIfElse, equal, equal.Cond, 0, 0},
		} {
		block := &cfg.Block{
			Nodes: []ast.Node{test.condition},
			Succs: []*cfg.Block{{Kind: test.kind, Stmt: test.statement}, {}},
		}
		if got := guards.exit(block, 0, 0, nil); got != test.want {
			t.Errorf("%s true edge = %b, want %b", test.name, got, test.want)
		}
		if got := guards.exit(block, 0, 1, nil); got != test.falseWant {
			t.Errorf("%s false edge = %b, want %b", test.name, got, test.falseWant)
		}
	}
}

func TestReturnStateAnalysisSkipsResultsDeferredCodeCanChange(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

import "errors"

type Value struct{}
type Values []int

func (values *Values) reset() { *values = nil }
func (values Values) peek() int { return len(values) }

type valuesPointer = *Values

func (values valuesPointer) clear() { *values = nil }

func recoverer() { _ = recover() }

func Recovered(fail bool) (*Value, error) {
	defer func() { _ = recover() }()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func RecoveredNamed(fail bool) (value *Value, err error) {
	defer func() { _ = recover() }()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func RecoveredHandler(fail bool) (*Value, error) {
	handler := func() { _ = recover() }
	defer handler()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func RecoveredReverse(found bool) (*Value, error) {
	defer func() { _ = recover() }()
	if found { return nil, nil }
	return &Value{}, errors.New("unexpected")
}

func RecoveredAssigned(fail bool) (value *Value, err error) {
	defer func() { _ = recover() }()
	err = errors.New("pending")
	if fail { return nil, err }
	return &Value{}, nil
}

func RecoveredNilError() error {
	defer func() { _ = recover() }()
	return nil
}

func PointerMethod(fail bool) (values Values, err error) {
	defer values.reset()
	if fail { return nil, errors.New("failed") }
	return Values{1}, nil
}

func PointerMethodValue(fail bool) (values Values, err error) {
	reset := values.reset
	defer reset()
	if fail { return nil, errors.New("failed") }
	return Values{1}, nil
}

func AliasedPointerMethod(fail bool) (values Values, err error) {
	defer values.clear()
	if fail { return nil, errors.New("failed") }
	return Values{1}, nil
}

func Harmless(fail bool) (value *Value, err error) {
	defer func() { println("done") }()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func (*Value) touch() {}

func PointerOperand(fail bool) (value *Value, err error) {
	defer value.touch()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func Received(fail bool) (events chan int, err error) {
	select { case <-events: default: }
	if fail { return nil, errors.New("failed") }
	return make(chan int), nil
}

func OtherPointerMethod(fail bool) (values Values, err error) {
	var other Values
	defer other.reset()
	if fail { return nil, errors.New("failed") }
	return Values{1}, nil
}

func ValueMethod(fail bool) (values Values, err error) {
	defer values.peek()
	if fail { return nil, errors.New("failed") }
	return Values{1}, nil
}

func GoroutineRecover(fail bool) (*Value, error) {
	go func() {
		defer func() { _ = recover() }()
	}()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func CalledRecoverer(fail bool) (*Value, error) {
	recoverer()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func ShadowedRecover(fail bool) (*Value, error) {
	recover := func() any { return nil }
	defer func() { _ = recover() }()
	if fail { return nil, errors.New("failed") }
	return &Value{}, nil
}

func RecoveredResult() *Value {
	defer func() { _ = recover() }()
	return &Value{}
}

func PointerMethodResult() (values Values) {
	defer values.reset()
	return Values{1}
}
`,
	)
	ctx := context.Background()
	noReturns := newNoReturnAnalysis(ctx, []*packages.Package{package_}, nil)
	analysis := newReturnStateAnalysis(ctx, []*packages.Package{package_}, nil, noReturns)
	analysis.buildAll()

	for _, name := range
		[]string{
			"RecoveredAssigned",
			"PointerMethod",
			"PointerMethodValue",
			"AliasedPointerMethod",
		} {
		if got := returnStateForTest(analysis, package_, name);
			got != (rules.ReturnStateSummary{}) {
			t.Fatalf("%s summary = %#v, want unknown", name, got)
		}
	}
	// A recovered panic returns zero unnamed results or what a return
	// set, so it falsifies only non-nil states.
	wantRecovered := rules.ReturnStateSummary{WhenErrorNonNil: rules.NilStateNil}
	for _, name := range []string{"Recovered", "RecoveredNamed", "RecoveredHandler"} {
		if got := returnStateForTest(analysis, package_, name); got != wantRecovered {
			t.Fatalf("%s summary = %#v, want %#v", name, got, wantRecovered)
		}
	}
	wantReverse := rules.ReturnStateSummary{
		WhenErrorNil: rules.NilStateNil,
		WhenErrorNonNil: rules.NilStateNonNil,
	}
	if got := returnStateForTest(analysis, package_, "RecoveredReverse"); got != wantReverse {
		t.Fatalf("RecoveredReverse summary = %#v, want %#v", got, wantReverse)
	}
	if got := resultStateForTest(analysis, package_, "RecoveredNilError", 0);
		got != rules.NilStateNil {
		t.Fatalf("RecoveredNilError result state = %v, want nil", got)
	}
	wantKnown := rules.ReturnStateSummary{
		WhenErrorNil: rules.NilStateNonNil,
		WhenErrorNonNil: rules.NilStateNil,
	}
	for _, name := range
		[]string{
			"Harmless",
			"OtherPointerMethod",
			"PointerOperand",
			"Received",
			"ValueMethod",
			"GoroutineRecover",
			"CalledRecoverer",
			"ShadowedRecover",
		} {
		if got := returnStateForTest(analysis, package_, name); got != wantKnown {
			t.Fatalf("%s summary = %#v, want %#v", name, got, wantKnown)
		}
	}
	for _, name := range []string{"RecoveredResult", "PointerMethodResult"} {
		if got := resultStateForTest(analysis, package_, name, 0);
			got != rules.NilStateUnknown {
			t.Fatalf("%s result state = %v, want unknown", name, got)
		}
	}
}

func TestReturnStateAnalysisPutsRecordedRelationsFirstInItsOwnPass(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

import "errors"

type Value struct{}

var open func() (*Value, error)

func Opaque() (*Value, error) { return open() }
func Known(found bool) (*Value, error) {
	if found { return &Value{}, nil }
	return nil, errors.New("missing")
}
func DelegatedOpaque() (*Value, error) { return Opaque() }
func DelegatedKnown(found bool) (*Value, error) { return Known(found) }
func Pair(found bool) (*Value, *Value, error) {
	if found { return &Value{}, &Value{}, nil }
	return nil, nil, errors.New("missing")
}
`,
	)
	// A configured nil_error contract seeds the facts before the pass; it
	// fills Opaque's unknown relation and overrides Known's own one, as it
	// does for a caller in a later pass.
	key := returnStateKey{value: 0, error: 1}
	configured := rules.ReturnStateSummary{WhenErrorNonNil: rules.NilStateNonNil}
	effects := newNativeEffectFacts()
	for _, name := range []string{"Opaque", "Known"} {
		function, _ := package_.Types.Scope().Lookup(name).(*types.Func)
		effects.returns[stableFunctionIdentity(function)] = map[returnStateKey]rules.ReturnStateSummary{
			key: configured,
		}
	}
	pairFunction, _ := package_.Types.Scope().Lookup("Pair").(*types.Func)
	effects.returns[stableFunctionIdentity(pairFunction)] = map[returnStateKey]rules.ReturnStateSummary{
		{value: 0, error: 2}: configured,
	}
	ctx := context.Background()
	noReturns := newNoReturnAnalysis(ctx, []*packages.Package{package_}, nil)
	analysis := newReturnStateAnalysis(ctx, []*packages.Package{package_}, effects, noReturns)
	analysis.buildAll()
	for _, name := range []string{"DelegatedOpaque", "DelegatedKnown"} {
		if got := returnStateForTest(analysis, package_, name); got != configured {
			t.Errorf("%s summary = %#v, want %#v", name, got, configured)
		}
	}
	// Pair's contract names only its first value; the second keeps its
	// own summary.
	if got := analysis.returnState(pairFunction, 0, 2); got != configured {
		t.Errorf("Pair named pair = %#v, want %#v", got, configured)
	}
	local := rules.ReturnStateSummary{
		WhenErrorNil: rules.NilStateNonNil,
		WhenErrorNonNil: rules.NilStateNil,
	}
	if got := analysis.returnState(pairFunction, 1, 2); got != local {
		t.Errorf("Pair unnamed pair = %#v, want %#v", got, local)
	}
	known, _ := package_.Types.Scope().Lookup("Known").(*types.Func)
	// A function neither recorded nor defined in the pass has no relation.
	foreign := types.NewFunc(token.NoPos, nil, "Foreign", known.Signature())
	if got := analysis.returnState(foreign, 0, 1); got != (rules.ReturnStateSummary{}) {
		t.Errorf("foreign summary = %#v, want unknown", got)
	}
}
