package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestUnusedIdentifierReportsUnusedDeclarations(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type Service struct {
	name string
	spare int
	Public int
}

func (s *Service) Run() string { return s.name }

func (s *Service) unusedMethod() {}

type orphan struct{ hidden int }

func (orphan) orphanMethod() {}

const lonelyConstant = 1

var writeOnly int

func Use() {
	writeOnly = 2
	const localConstant = 3
	type localType struct{}
	fmt.Println((&Service{name: "x"}).Run())
}

func helper() {}
`
	result := runUnusedIdentifier(t, map[string]string{"sample.go": input}, false)
	assertRuleRanges(
		t,
		input,
		result,
		"unused-identifier",
		"unused-identifier",
		[]string{
			"spare",
			"unusedMethod",
			"orphan",
			"orphanMethod",
			"lonelyConstant",
			"writeOnly",
			"localConstant",
			"localType",
			"helper",
		},
	)
	want := []string{
		"field spare is unused",
		"method (*Service).unusedMethod is unused",
		"type orphan is unused",
		"method orphan.orphanMethod is unused",
		"constant lonelyConstant is unused",
		"variable writeOnly is unused",
		"constant localConstant is unused",
		"type localType is unused",
		"function helper is unused",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != want[index] ||
			!strings.HasPrefix(diagnostic.Help, "remove the unused ") ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("unused-identifier diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestUnusedIdentifierIgnoresUsedShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"structs"
	"sync"
	"unsafe"
	_ "unsafe"
)

type shape interface{ area() int }

type square struct{ side int }

func (s square) area() int { return s.side * s.side }

func Measure(value shape) int { return value.area() }

func Square() shape { return square{side: 2} }

type sealed interface{ isSealed() }

func Seal(value sealed) {}

type exportedViaType struct{}

func (exportedViaType) Exported() {}

func NewExportedViaType() any { return exportedViaType{} }

const (
	first = iota
	second
	third
)

func First() int { return first }

type keyed struct{ written int }

func Keyed() any { return keyed{written: 1} }

type unkeyed struct{ a, b int }

func Unkeyed() any { return unkeyed{1, 2} }

type noCopy struct{}

func (*noCopy) Lock()   {}
func (*noCopy) Unlock() {}

type guarded struct {
	guard noCopy
	mu    sync.Mutex
}

func (g *guarded) locked() { g.mu.Lock() }

func Locked(value *guarded) { value.locked() }

func Guarded() any { return &guarded{} }

type left struct{ value int }
type right struct{ value int }

func Convert(input right) int { return left(input).value }

type raw struct{ word uint64 }

func Raw(pointer unsafe.Pointer) any { return (*raw)(pointer) }

type layout struct {
	_     structs.HostLayout
	field int32
}

func Layout() any { return layout{} }

type embeddedBase struct{ Name string }

type wrapper struct{ embeddedBase }

func Wrapper() any { return wrapper{} }

func init() {}

func _() {}

var _ = blankUse

func blankUse() {}

//go:linkname linked runtime.nanotime
func linked() int64

type generic[T any] struct{ value T }

func Generic() any { return generic[int]{value: 1} }

func Closure() func() int {
	value := 1
	return func() int { return value }
}

type keyer interface{ key() string }

type entry[K ~string] struct{ k K }

func (e entry[K]) key() K { return e.k }

func Key(value keyer) string { return value.key() }

func Entry() keyer { return entry[string]{k: "x"} }

type closer interface{ close() }

type base struct{}

func (base) close() {}

type derived struct{ base }

func Derived() closer { return derived{} }

type initializer struct{}

func (initializer) init() {}

func Initializer() any { return initializer{} }
`
	result := runUnusedIdentifier(t, map[string]string{"sample.go": input}, false)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("unused-identifier negative result = %#v", result)
	}
}

func TestUnusedIdentifierCountsTestUsesAndReportsTestDeclarations(t *testing.T) {
	t.Parallel()

	result := runUnusedIdentifier(
		t,
		map[string]string{
			"sample.go": `package sample

func usedOnlyByTests() int { return 1 }

var sink int

func neverUsed() {}
`,
			"sample_test.go": `package sample

import "testing"

func TestHelper(t *testing.T) {
	sink = usedOnlyByTests()
}

func unusedTestHelper() {}

var testSink int

func BenchmarkSink(b *testing.B) { testSink = 1 }
`,
			"external_test.go": `package sample_test

func unusedExternalHelper() {}
`,
		},
		true,
	)
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			got = append(got, filepath.Base(file.Path) + ": " + diagnostic.Message)
		}
	}
	slices.Sort(got)
	want := []string{
		"external_test.go: function unusedExternalHelper is unused",
		"sample.go: function neverUsed is unused",
		"sample.go: variable sink is unused",
		"sample_test.go: function unusedTestHelper is unused",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unused-identifier test-variant diagnostics = %q, want %q", got, want)
	}
}

func TestUnusedIdentifierSkipsPackagesWithIllTypedTests(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/unused\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), "package sample\n\nfunc unused() {}\n")
	writeFixture(
		t,
		filepath.Join(root, "sample_test.go"),
		"package sample\n\nfunc broken() { var value string = 1; _ = value }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"unused-identifier": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) == 0 {
		t.Fatalf("unused-identifier ill-typed test load = %#v", result)
	}
	sawSample := false
	for _, file := range result.Files {
		if filepath.Base(file.Path) == "sample.go" {
			sawSample = true
		}
		if len(file.Diagnostics) != 0 {
			t.Fatalf("unused-identifier ill-typed test result = %#v", file)
		}
	}
	if !sawSample {
		t.Fatalf(
			"unused-identifier ill-typed test did not analyze sample.go: %#v",
			result.Files,
		)
	}
}

func TestUnusedIdentifierTreatsGeneratedDeclarationsAsUsed(t *testing.T) {
	t.Parallel()

	result := runUnusedIdentifier(
		t,
		map[string]string{
			"generated.go": `// Code generated by fixture. DO NOT EDIT.
package sample

func generatedHelper() int { return reachedFromGenerated() }
`,
			"sample.go": `package sample

func reachedFromGenerated() int { return 1 }
`,
		},
		false,
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("unused-identifier generated result = %#v", file)
		}
	}
}

func TestUnusedIdentifierHonorsSuppressionsAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/unused\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

//glippy:ignore unused-identifier -- kept for a documented migration
func suppressed() {}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

func invalid() {
	var broken string = 1
	_ = broken
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"unused-identifier": rules.SeverityError,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 2 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("unused-identifier policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "unused-identifier" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed unused-identifier result = %#v", file)
			}
		case "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded unused-identifier result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestUnusedIdentifierMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"unused-identifier": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 unused-identifier selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("unused-identifier")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		len(metadata.NodeInterests) != 0 ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryMaintainability, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("unused-identifier metadata = %#v, found = %v", metadata, found)
	}
}

func TestUnusedIdentifierRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewUnusedIdentifierRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %#v, %v", findings, err)
	}
}

func BenchmarkUnusedIdentifierPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"unused-identifier",
		"package sample\ntype service struct{ name string }\nfunc (s service) run() string { return s.name }\nfunc Run() string { return service{}.run() }\nfunc unused() {}\n",
	)
}

func runUnusedIdentifier(t *testing.T, files map[string]string, tests bool) analysis.PackageResult {
	t.Helper()
	return runUnusedIdentifierWithTypeParameters(t, files, tests, false)
}

func runUnusedIdentifierWithTypeParameters(
	t *testing.T,
	files map[string]string,
	tests bool,
	reportTypeParameters bool,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/unused\n\ngo 1.25.0\n")
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"unused-identifier": rules.SeverityWarn,
			},
			RuleOptions: map[string]rules.OptionSet{
				"unused-identifier": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"report-type-parameters": rules.BooleanOption(
							reportTypeParameters,
						),
					},
				),
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: tests,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"unused-identifier package load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}

func TestUnusedIdentifierReadsFieldsThroughComparableConstraints(t *testing.T) {
	t.Parallel()

	input := `package sample

type pair struct{ first, second int }

type pairs []pair

func build[T interface {
	comparable
	pair | pairs
}]() T {
	return T{1, 2}
}

func Use() bool { return build[pair]() == pair{} }

type box[K comparable] struct{ value K }

type boxes[K comparable] []box[K]

func wrap[K comparable, B interface {
	comparable
	box[K] | boxes[K]
}](key K) B {
	return B{key}
}

func UseBox() bool { return wrap[int, box[int]](1) == box[int]{} }
`
	got, _, messages := runAnnotatedRule(
		t,
		"unused-identifier",
		map[string]string{"sample.go": input},
	)
	if len(got) != 0 {
		t.Fatalf(
			"unused-identifier reports fields set through a comparable constraint: %v (%v)",
			got,
			messages,
		)
	}
}

const unusedTypeParameterFixture = `package sample

func Unused[T any]() int { return 1 }

func Signature[T any](value T) T { return value }

func Constraint[T any, P interface{ *T }](pointer P) P { return pointer }

func Body[T any]() int {
	var zero T
	_ = zero
	return 0
}

func Blank[_ any]() {}

type Phantom[T any] struct{}

type Keyed[K comparable, V any] struct{ Values map[K]int }

func (keyed Keyed[K, V]) Get() V {
	var zero V
	return zero
}

type Pair[A, B any] struct{}

func (pair *Pair[X, _]) First() X {
	var first X
	return first
}

type Listed[T any] []T

type Box[T any] struct{}

func (Box[T]) Size() int { return 0 }

type Plain struct{}

func (Plain) Name() string { return "plain" }

var Shared = Plain{}

func Use() {
	_ = Unused[int]()
	_ = Body[int]()
}
`

func TestUnusedIdentifierReportsUnusedTypeParametersWhenEnabled(t *testing.T) {
	t.Parallel()

	result := runUnusedIdentifierWithTypeParameters(
		t,
		map[string]string{"sample.go": unusedTypeParameterFixture},
		false,
		true,
	)
	var got []string
	for _, diagnostic := range result.Files[0].Diagnostics {
		got = append(got, diagnostic.Message)
		if diagnostic.Help !=
			"remove the unused type parameter, or name it _ when callers must still supply it" {
			t.Fatalf("type parameter diagnostic = %#v", diagnostic)
		}
	}
	want := []string{
		"type parameter T of Unused is unused",
		"type parameter T of Phantom is unused",
		"type parameter B of Pair is unused",
		"type parameter T of Box is unused",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("type parameter diagnostics = %q, want %q", got, want)
	}
	start := result.Files[0].Diagnostics[0].Range.Start
	if unusedTypeParameterFixture[start:start + 1] != "T" {
		t.Fatalf("type parameter range starts at %q", unusedTypeParameterFixture[start:])
	}
}

func TestUnusedIdentifierIgnoresTypeParametersByDefault(t *testing.T) {
	t.Parallel()

	result := runUnusedIdentifier(
		t,
		map[string]string{"sample.go": unusedTypeParameterFixture},
		false,
	)
	if len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("default diagnostics = %#v", result.Files[0].Diagnostics)
	}
}

func TestUnusedIdentifierReportsTypeParametersInLoadedTestFiles(t *testing.T) {
	t.Parallel()

	result := runUnusedIdentifierWithTypeParameters(
		t,
		map[string]string{
			"sample.go": "package sample\n\nfunc Run() {}\n",
			"sample_test.go": "package sample\n\nfunc Helper[T any]() {}\n\nfunc useHelper() { Helper[int]() }\n",
		},
		true,
		true,
	)
	var got []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			got = append(
				got,
				filepath.Base(diagnostic.Path) + ": " + diagnostic.Message,
			)
		}
	}
	if !slices.Contains(got, "sample_test.go: type parameter T of Helper is unused") {
		t.Fatalf("loaded test-file diagnostics = %q", got)
	}
}

func TestUnusedIdentifierCountsTypeParameterUsesInTestFiles(t *testing.T) {
	t.Parallel()

	result := runUnusedIdentifierWithTypeParameters(
		t,
		map[string]string{
			"sample.go": "package sample\n\ntype Box[T any] struct{}\n\nfunc Use() { _ = Box[int]{} }\n",
			"box_test.go": "package sample\n\nimport \"testing\"\n\nfunc (Box[T]) zero() T {\n\tvar value T\n\treturn value\n}\n\nfunc TestZero(t *testing.T) { _ = Box[int]{}.zero() }\n",
		},
		true,
		true,
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("%s diagnostics = %#v", filepath.Base(file.Path), file.Diagnostics)
		}
	}
}

func TestUnusedIdentifierReportsAnUnusedGenericDeclarationOnce(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc helper[T any]() {}\n\ntype orphan[T any] struct{}\n"
	result := runUnusedIdentifierWithTypeParameters(
		t,
		map[string]string{"sample.go": input},
		false,
		true,
	)
	var got []string
	for _, diagnostic := range result.Files[0].Diagnostics {
		got = append(got, diagnostic.Message)
	}
	want := []string{"function helper is unused", "type orphan is unused"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostics = %q, want %q", got, want)
	}
}
