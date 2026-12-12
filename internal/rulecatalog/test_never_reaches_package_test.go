package rulecatalog_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestTestNeverReachesPackageReportsTestsThatUseNothingOfThePackage(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"go.mod": "module example.com/reach\n\ngo 1.25.0\n",
		"lib.go": `package reach

type Config struct{ N int }

func Double(n int) int { return 2 * n }

type Shape interface{ Area() int }

type square struct{}

func (square) Area() int { return 1 }

func New() Shape { return square{} }

var Default = 3

const MaxSize = 9

func Map[T any](values []T, f func(T) T) []T {
	for index := range values {
		values[index] = f(values[index])
	}
	return values
}
`,
		"helper/helper.go": `package helper

import "example.com/reach"

func Run() int { return reach.Double(1) }
`,
		"maker/maker.go": `package maker

import "example.com/reach"

type Box[T any] struct{ Value T }

type Holder struct{ Config reach.Config }

func Slice() []reach.Config { return nil }

func Map() map[string]int { return nil }

func Keys() map[reach.Config]bool { return nil }

func Channel() chan *reach.Config { return nil }

func Array() [1]reach.Config { return [1]reach.Config{} }

func Struct() struct{ C reach.Config } { return struct{ C reach.Config }{} }

func Func() func() reach.Config { return nil }

func Pair() (reach.Config, error) { return reach.Config{}, nil }

func Boxed() Box[reach.Config] { return Box[reach.Config]{} }
`,
		"export_test.go": `package reach

func ExportedDouble(n int) int { return Double(n) }
`,
		"driver/driver.go": `package driver

func init() {}

func Used() {}
`,
		"driver/driver_test.go": `package driver

import "testing"

func TestRegisteredByInit(t *testing.T) {}
`,
		"blank/blank.go": `package blank

func Used() {}
`,
		"blank/blank_test.go": `package blank_test

import (
	"testing"

	_ "example.com/reach/blank"
)

func TestRegisteredByImport(t *testing.T) {}
`,
		"x/x.go": `package x

func X() int { return 1 }
`,
		"x_test/helper.go": `package x_test

import "example.com/reach/x"

func Help() int { return x.X() }
`,
		"x_test/helper_test.go": `package x_test

import (
	"testing"

	"example.com/reach/x"
)

func TestRegularPackageNamedLikeATest(t *testing.T) { _ = Help() }

func TestUsesOtherPackage(t *testing.T) { _ = x.X() }
`,
		"other/other.go": `package other

func Twice(n int) int { return n + n }
`,
		"lib_test.go": `package reach

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"example.com/reach/other"
)

var table = []int{1, 2}

var direct = Double(1)

var literal = []func() int{func() int { return 1 }}

var viaHelper = makeTable()

const local = 2

func makeTable() []int { return []int{Double(2)} }

func helperCalls(t *testing.T) { _ = Double(1) }

func apply[T any](f func(T) T, v T) T { return f(v) }

type fakeShape struct{}

func (fakeShape) Area() int { return 2 }

type fakeReader struct{}

func (fakeReader) Read([]byte) (int, error) { return 0, io.EOF }

var first, second = pair()

func pair() (int, int) { return Double(1), 2 }

type fakeDoubler struct{}

func (fakeDoubler) Read(p []byte) (int, error) { return Double(len(p)), nil }

func TestPairGlobal(t *testing.T) { _ = second }

func TestMockThatCallsThePackage(t *testing.T) {
	var reader io.Reader = fakeDoubler{}
	_, _ = reader.Read(nil)
}

type base struct{}

func (base) Read([]byte) (int, error) { return Double(1), io.EOF }

type wrapper struct{ base }

type row struct{ C Config }

type mockShape struct{ Shape }

const want = MaxSize * 2

func viaGeneric[T any](value T) T {
	_ = Double(1)
	return value
}

func TestEmbeddedFake(t *testing.T) { _, _ = io.ReadAll(wrapper{}) }

func TestMarshalledField(t *testing.T) { _, _ = json.Marshal(row{}) }

func TestEmbeddedInterfaceMock(t *testing.T) { _ = mockShape{} }

func TestTestConstant(t *testing.T) { _ = want }

func TestGenericHelper(t *testing.T) { _ = viaGeneric(1) }

func TestDirect(t *testing.T) { _ = Double(1) }

func TestHelper(t *testing.T) { helperCalls(t) }

func TestSubtest(t *testing.T) { t.Run("x", func(t *testing.T) { _ = Double(2) }) }

func TestMethodValue(t *testing.T) { f := square{}.Area; _ = f() }

func TestInterfaceCall(t *testing.T) { _ = New().Area() }

func TestMock(t *testing.T) {
	var shape Shape = fakeShape{}
	_ = shape.Area()
}

func TestType(t *testing.T) { var c Config; _ = c }

func TestGlobal(t *testing.T) { _ = Default }

func TestConst(t *testing.T) { _ = MaxSize }

func TestGenericFunctionValue(t *testing.T) { _ = apply(Double, 1) }

func TestGenericInstantiation(t *testing.T) { _ = Map([]int{1}, func(n int) int { return n }) }

func TestGlobalCall(t *testing.T) { _ = direct }

func TestGlobalHelper(t *testing.T) { _ = viaHelper }

func TestSkipped(t *testing.T) { t.Skip("later") }

func TestStdlib(t *testing.T) {
	if strings.TrimSpace(" a ") != "a" {
		t.Fatal("trim")
	}
}

func TestTable(t *testing.T) { _ = len(table) }

func TestOnlyLiteral(t *testing.T) { x := 1; _ = x }

func TestGlobalLiteral(t *testing.T) { _ = literal }

func TestLocalConst(t *testing.T) { _ = local }

func TestOtherPackage(t *testing.T) { _ = other.Twice(1) }

type speaker interface{ speak() }

func TestTestInterface(t *testing.T) {
	var s speaker
	if s != nil {
		s.speak()
	}
}

func TestForeignMock(t *testing.T) {
	var reader io.Reader = fakeReader{}
	_, _ = reader.Read(nil)
}

func helperWithoutTest() {}
`,
		"ext_test.go": `package reach_test

import (
	"testing"

	"example.com/reach"
	"example.com/reach/helper"
	"example.com/reach/maker"
)

func TestExternal(t *testing.T) { _ = reach.New() }

func TestExternalConst(t *testing.T) { _ = reach.MaxSize }

func TestViaHelperPackage(t *testing.T) { _ = helper.Run() }

func TestExternalNothing(t *testing.T) { _ = 1 + 1 }

func TestExportedHelper(t *testing.T) { _ = reach.ExportedDouble(1) }

func TestSliceValue(t *testing.T) { _ = maker.Slice() }

func TestMapKeyValue(t *testing.T) { _ = maker.Keys() }

func TestChannelValue(t *testing.T) { _ = maker.Channel() }

func TestArrayValue(t *testing.T) { _ = maker.Array() }

func TestStructValue(t *testing.T) { _ = maker.Struct() }

func TestFuncValue(t *testing.T) { _ = maker.Func() }

func TestPairValue(t *testing.T) { _, _ = maker.Pair() }

func TestBoxedValue(t *testing.T) { _ = maker.Boxed() }

func TestPlainMapValue(t *testing.T) { _ = maker.Map() }
`,
		"tools/tools_test.go": `package tools

import "testing"

func TestOnlyTestFiles(t *testing.T) { _ = 1 }
`,
		"unimported/lib.go": `package unimported

func Used() {}
`,
		"unimported/lib_test.go": `package unimported_test

import "testing"

func TestDoesNotImport(t *testing.T) { _ = 1 }
`,
	}
	got := runTestNeverReachesPackage(t, files)
	want := []string{
		"ext_test.go:TestExternalNothing",
		"helper_test.go:TestUsesOtherPackage",
		"lib_test.go:TestForeignMock",
		"lib_test.go:TestGlobalLiteral",
		"lib_test.go:TestLocalConst",
		"lib_test.go:TestOnlyLiteral",
		"lib_test.go:TestOtherPackage",
		"lib_test.go:TestStdlib",
		"lib_test.go:TestTable",
		"lib_test.go:TestTestInterface",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("reported tests = %q, want %q", got, want)
	}
}

func TestTestNeverReachesPackageMessage(t *testing.T) {
	t.Parallel()

	result := runTestNeverReachesPackageResult(
		t,
		map[string]string{
			"go.mod": "module example.com/reach\n\ngo 1.25.0\n",
			"lib.go": "package reach\n\nfunc Used() {}\n",
			"lib_test.go": "package reach\n\nimport \"testing\"\n\nfunc TestNothing(t *testing.T) {}\n",
		},
	)
	var diagnostics []rules.Diagnostic
	for _, file := range result.Files {
		diagnostics = append(diagnostics, file.Diagnostics...)
	}
	if len(diagnostics) != 1 ||
		diagnostics[0].Message !=
			"TestNothing uses nothing of package reach: no function, method, variable or type it reaches is declared outside the test files" ||
		diagnostics[0].Help !=
			"exercise the package's own code, move the test to the package it checks, or suppress the finding with the reason" ||
		len(diagnostics[0].Fixes) != 0 {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
}

func TestTestNeverReachesPackageRequiresTypes(t *testing.T) {
	t.Parallel()

	rule := rules.NewTestNeverReachesPackageRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("RunTypes(nil, nil) error = nil")
	}
}

func runTestNeverReachesPackage(t *testing.T, files map[string]string) []string {
	t.Helper()
	result := runTestNeverReachesPackageResult(t, files)
	reported := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			name, _, _ := strings.Cut(diagnostic.Message, " ")
			reported = append(reported, filepath.Base(file.Path) + ":" + name)
		}
	}
	slices.Sort(reported)
	return reported
}

func runTestNeverReachesPackageResult(
	t *testing.T,
	files map[string]string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"test-never-reaches-package": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 {
		t.Fatalf("fixture = %#v, %v", result, err)
	}
	return result
}
