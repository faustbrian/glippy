package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const singleInstantiationKit = `package kit

func Once[T any](value T) T { return value }

func Twice[T any](value T) T { return value }

type Box[T any] struct{ value T }

func (b Box[T]) Get() T { var _ Box[T]; return b.value }

func Nested[T any](value T) T { return Inner(value) }

func Inner[T any](value T) T { return value }

func Recursive[T any](value T) T { return Recursive(value) }

func Unused[T any](value T) T { return value }

type Pair[K comparable, V any] struct{ key K; value V }

func TestedToo[T any](value T) T { return value }

func unexported[T any](value T) T { return value }

func Plain(value int) int { return unexported(value) }

type Shape interface{ Area() int }

type Cell[T any] struct{ value T }

func Open[T any](value T) T { return value }

func Spread[U comparable](value U) {
	_ = Open(value)
	_ = Open(&value)
	_ = Open([]U{})
	_ = Open([2]U{})
	_ = Open(make(chan U))
	_ = Open(map[U]int{})
	_ = Open(map[int]U{})
	_ = Open(Cell[U]{})
	_ = Open(Cell[int]{})
	_ = Open(struct{ v U }{})
	_ = Open(struct{ v int }{})
	_ = Open(func(U) {})
	_ = Open(func() int { return 0 })
	_ = Open(0)
}
`

func TestSingleInstantiationGenericReportsOneTypeArgumentList(t *testing.T) {
	t.Parallel()

	result := runModuleRuleFixture(
		t,
		"single-instantiation-generic",
		map[string]string{
			"cmd/app/main.go": `package main

import (
	"example.com/app/internal/kit"
	"example.com/app/pkg/public"
)

func main() {
	_ = kit.Once(1)
	_ = kit.Once(2)
	_ = kit.Twice(1)
	_ = kit.Twice("two")
	_ = kit.Box[string]{}
	_ = kit.Nested(1)
	_ = kit.Recursive(1)
	_ = kit.Pair[string, int]{}
	var _ kit.Pair[string, int]
	_ = kit.TestedToo(1)
	_ = kit.Plain(1)
	_ = public.Once(1)
}
`,
			"internal/kit/kit.go": singleInstantiationKit,
			"internal/kit/kit_test.go": "package kit\n\nimport \"testing\"\n\nfunc TestTestedToo(t *testing.T) { _ = TestedToo(\"text\") }\n",
			"pkg/public/public.go": "package public\n\nfunc Once[T any](value T) T { return value }\n",
		},
	)
	got := moduleRuleDiagnostics(
		t,
		result,
		"single-instantiation-generic",
		singleInstantiationKit,
	)
	want := []string{
		"kit.go: Box: generic type Box is instantiated only as Box[string] in the load",
		"kit.go: Nested: generic function Nested is instantiated only as Nested[int] in the load",
		"kit.go: Once: generic function Once is instantiated only as Once[int] in the load",
		"kit.go: Pair: generic type Pair is instantiated only as Pair[string, int] in the load",
		"kit.go: Recursive: generic function Recursive is instantiated only as Recursive[int] in the load",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("single-instantiation-generic diagnostics = %q, want %q", got, want)
	}
}

func TestSingleInstantiationGenericQualifiesModuleTypes(t *testing.T) {
	t.Parallel()

	kit := "package kit\n\nfunc Keep[T any](value T) T { return value }\n"
	result := runModuleRuleFixture(
		t,
		"single-instantiation-generic",
		map[string]string{
			"internal/kit/kit.go": kit,
			"internal/model/model.go": "package model\n\nimport \"example.com/app/internal/kit\"\n\ntype Order struct{}\n\nvar Value = kit.Keep(&Order{})\n",
		},
	)
	got := moduleRuleDiagnostics(t, result, "single-instantiation-generic", kit)
	want := []string{
		"kit.go: Keep: generic function Keep is instantiated only as Keep[*model.Order] in the load",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("single-instantiation-generic diagnostics = %q, want %q", got, want)
	}
}

func TestModuleWideRulesStaySilentForPartialOrBrokenLoads(t *testing.T) {
	t.Parallel()

	for _, ruleID := range
		[]string{"single-instantiation-generic", "single-implementation-interface"} {
		root := t.TempDir()
		writeFixture(
			t,
			filepath.Join(root, "go.mod"),
			"module example.com/app\n\ngo 1.25.0\n",
		)
		writeFixture(
			t,
			filepath.Join(root, "internal", "kit", "kit.go"),
			"package kit\n\nfunc Once[T any](value T) T { return value }\n\ntype Store interface{ Load() }\n\ntype store struct{}\n\nfunc (store) Load() {}\n",
		)
		writeFixture(
			t,
			filepath.Join(root, "cmd", "app", "main.go"),
			"package main\n\nimport \"example.com/app/internal/kit\"\n\nvar _ kit.Store\n\nfunc main() { _ = kit.Once(1) }\n",
		)
		query := runModuleRuleIn(
			t,
			ruleID,
			root,
			[]string{"file=" + filepath.Join(root, "internal", "kit", "kit.go")},
			true,
		)
		for _, file := range query.Files {
			if len(file.Diagnostics) != 0 {
				t.Fatalf("%s file query = %#v", ruleID, file)
			}
		}
		writeFixture(
			t,
			filepath.Join(root, "cmd", "broken", "main.go"),
			"package main\n\nfunc main() { var broken string = 1; _ = broken }\n",
		)
		broken := runModuleRuleIn(t, ruleID, root, []string{"./..."}, false)
		for _, file := range broken.Files {
			if len(file.Diagnostics) != 0 {
				t.Fatalf("%s ill-typed load = %#v", ruleID, file)
			}
		}
		nested := t.TempDir()
		writeFixture(
			t,
			filepath.Join(nested, "go.mod"),
			"module example.com/internal/app\n\ngo 1.25.0\n",
		)
		writeFixture(
			t,
			filepath.Join(nested, "internal", "kit", "kit.go"),
			"package kit\n\nfunc Once[T any](value T) T { return value }\n\ntype Store interface{ Load() }\n\ntype store struct{}\n\nfunc (store) Load() {}\n\nvar _ = Once(1)\n",
		)
		internal := runModuleRuleIn(t, ruleID, nested, []string{"./..."}, true)
		for _, file := range internal.Files {
			if len(file.Diagnostics) != 0 {
				t.Fatalf("%s internal module = %#v", ruleID, file)
			}
		}
	}
}

func TestModuleRuleMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			dependencies bool
		}{
			{"single-instantiation-generic", true},
			{"single-implementation-interface", true},
			{"single-product-factory", false},
			{"exported-function-panics", false},
			{"hidden-sum-type", true},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetRestriction},
			) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != rules.RequireTypes ||
			metadata.RequiresDependencySyntax != test.dependencies ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			len(metadata.Fixes) != 0 {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
}

func TestModuleRulesRejectMissingContext(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{
			rules.NewSingleInstantiationGenericRule(),
			rules.NewSingleImplementationInterfaceRule(),
			rules.NewSingleProductFactoryRule(),
			rules.NewExportedFunctionPanicsRule(),
			rules.NewHiddenSumTypeRule(),
		} {
		packageRule := rule.(rules.PackageRule)
		if findings, err := packageRule.RunPackage(nil); err == nil || findings != nil {
			t.Fatalf("%s RunPackage(nil) = %#v, %v", rule.Metadata().ID, findings, err)
		}
	}
}

// moduleRuleDiagnostics renders each diagnostic as file, reported text, and
// message, sorted, after checking its rule, message key and fixes. Reported
// text is read from source, which must be the content of the reported file.
func moduleRuleDiagnostics(
	t *testing.T,
	result analysis.PackageResult,
	ruleID string,
	source string,
) []string {
	t.Helper()
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != ruleID ||
				diagnostic.MessageKey != ruleID ||
				len(diagnostic.Fixes) != 0 {
				t.Fatalf("%s diagnostic = %#v", ruleID, diagnostic)
			}
			got = append(
				got,
				filepath.Base(file.Path) +
					": " +
					source[diagnostic.Range.Start:diagnostic.Range.End] +
					": " +
					diagnostic.Message,
			)
		}
	}
	slices.Sort(got)
	return got
}

func runModuleRuleFixture(
	t *testing.T,
	ruleID string,
	files map[string]string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/app\n\ngo 1.25.0\n")
	for name, content := range files {
		writeFixture(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}
	return runModuleRuleIn(t, ruleID, root, []string{"./..."}, true)
}

func runModuleRuleIn(
	t *testing.T,
	ruleID string,
	root string,
	patterns []string,
	clean bool,
) analysis.PackageResult {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: patterns,
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if clean && (len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0) {
		t.Fatalf(
			"%s load = diagnostics %#v, source problems %#v",
			ruleID,
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}
