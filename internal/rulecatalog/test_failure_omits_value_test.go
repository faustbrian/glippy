package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestTestFailureOmitsValueReportsHiddenNonEmptyValues(t *testing.T) {
	t.Parallel()

	input := `package sample

import "testing"

type result struct {
	items []string
	nested *result
	byKey map[string]int
}

type testCase struct {
	name string
	got []string
}

type suite struct{ *testing.T }

func genericSlice[S ~[]E, E any](t *testing.T, items S) {
	if len(items) != 0 { t.Fatal("unexpected generic slice items") }
}

func genericUnion[C ~[]byte | ~string](t *testing.T, items C) {
	if len(items) != 0 { t.Fatal("unexpected generic union items") }
}

func exact[S interface{ []string }](t *testing.T, items S) {
	if len(items) != 0 { t.Fatal("unexpected exact items") }
}

func generic[T testing.TB](tb T, items []string) {
	if len(items) != 0 { tb.Fatal("unexpected generic items") }
}

func fuzz(f *testing.F, s suite, tc testCase, items []string) {
	if len(items) != 0 { f.Fatal("unexpected fuzz items") }
	if len(items) != 0 { s.Fatal("unexpected suite items") }
	if len(tc.got) != 0 { s.Errorf("%s: unexpected", tc.name) }
	if len(items) != 0 {
		s.Error("first failure")
		s.Fatal("second failure")
	}
}

func check(t *testing.T, tb testing.TB, b *testing.B, items []string, got result, text string, rows [][]int, index int, pointer *[]string) {
	if len(items) != 0 { t.Fatal("unexpected items") }
	if len(got.items) > 0 { t.Error("unexpected result items") }
	if 0 != len(text) { t.Fatalf("unexpected text") }
	if 0 < len(got.byKey) { tb.Errorf("unexpected keys") }
	if len(got.nested.items) >= 1 { b.Fatal("unexpected nested items") }
	if 1 <= len(rows[index]) { t.Fatal("unexpected row") }
	if len(*pointer) != 0 { t.Fatal("unexpected pointed items") }
	if len(items) != 0 {
		t.Log("cleaning up")
		t.Fatal("unexpected items after cleanup")
	}
}
`
	result := runOnePedanticRule(t, "test-failure-omits-value", input)
	assertRuleRanges(
		t,
		input,
		result,
		"test-failure-omits-value",
		"test-failure-omits-value",
		[]string{
			`t.Fatal("unexpected generic slice items")`,
			`t.Fatal("unexpected generic union items")`,
			`t.Fatal("unexpected exact items")`,
			`tb.Fatal("unexpected generic items")`,
			`f.Fatal("unexpected fuzz items")`,
			`s.Fatal("unexpected suite items")`,
			`s.Errorf("%s: unexpected", tc.name)`,
			`s.Error("first failure")`,
			`t.Fatal("unexpected items")`,
			`t.Error("unexpected result items")`,
			`t.Fatalf("unexpected text")`,
			`tb.Errorf("unexpected keys")`,
			`b.Fatal("unexpected nested items")`,
			`t.Fatal("unexpected row")`,
			`t.Fatal("unexpected pointed items")`,
			`t.Fatal("unexpected items after cleanup")`,
		},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"test failure for an unexpected non-empty value does not show the value" ||
			diagnostic.Help !=
				"include the value in the failure message, for example with %v" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("test-failure-omits-value diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestTestFailureOmitsValueIgnoresShownValuesAndOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"os"
	"testing"
)

type result struct{ items []string }

type testCase struct {
	name string
	got []string
}

func (testCase) describe() string { return "" }

type inner struct{ items []string }

type outer struct{ inner }

type pointerOuter struct{ *inner }

func embedded(t *testing.T, got outer, other pointerOuter) {
	if len(got.items) != 0 { t.Fatalf("%+v", got.inner) }
	if len(got.inner.items) != 0 { t.Fatalf("%v", got.items) }
	if len(other.items) != 0 { t.Fatalf("%+v", other.inner) }
}

func genericAny[C interface{ ~[]int | ~chan int }, K interface{ comparable; ~string }](t *testing.T, mixed C, key K) {
	if len(mixed) != 0 { t.Fatal("unexpected mixed items") }
	if len(key) != 0 { t.Fatal("unexpected comparable key") }
}

type holder struct{ fail func(...any) }

const fixed = "fixed"

func pick() int { return 0 }

type fakeT struct{}

func (fakeT) Fatal(...any) {}

func (result) list() []string { return nil }

func load() []string { return nil }

func loadResult() result { return result{} }

func loadRows() [][]string { return nil }

var shared []string

func check(t *testing.T, fake fakeT, items []string, got result, limit int, ready bool, rows [][]int, h holder) {
	if ready { t.Fatal("ready") }
	if cap(items) != 0 { t.Fatal("unexpected capacity") }
	if len(items) != -1 { t.Fatal("impossible bound") }
	if 0 > len(items) { t.Fatal("impossible") }
	if 1 >= len(items) { t.Fatal("too few items") }
	if len(fixed) != 0 { t.Fatal("constant text") }
	if len(os.Args) != 0 { t.Fatal("unexpected arguments") }
	if len(rows[pick()]) != 0 { t.Fatal("unexpected picked row") }
	if len(items) != 0 { h.fail("unexpected items") }
	if len(loadResult().items) != 0 { t.Fatal("unexpected loaded result items") }
	if len(loadRows()[0]) != 0 { t.Fatal("unexpected loaded row") }
	events := make(chan int, 1)
	if len(events) != 0 { t.Fatal("unexpected event") }
	var fixedRow [3]int
	if len(fixedRow) != 0 { t.Fatal("fixed row") }
	if len(&fixedRow) != 0 { t.Fatal("fixed row pointer") }
	var tc testCase
	if len(tc.got) != 0 { t.Fatalf("unexpected case: %+v", tc) }
	if len(tc.got) != 0 { t.Fatalf("first leftover: %v", tc.got[0]) }
	if len(tc.got) != 0 { t.Fatalf("%s: unexpected", tc.describe()) }
	if len(items) != 0 { t.Fatalf("unexpected items: %v", items) }
	if len(got.items) != 0 { t.Fatalf("unexpected result: %+v", got) }
	if len(items) != 0 {
		t.Log(items)
		t.Fatal("unexpected items")
	}
	if len(items) == 0 { t.Fatal("missing items") }
	if len(items) > 1 { t.Fatal("too many items") }
	if len(items) >= 2 { t.Fatal("too many items") }
	if len(items) != limit { t.Fatal("wrong count") }
	if len(items) < 0 { t.Fatal("impossible") }
	if 0 == len(items) { t.Fatal("missing items") }
	if len(load()) != 0 { t.Fatal("unexpected loaded items") }
	if len(got.list()) != 0 { t.Fatal("unexpected listed items") }
	if len(items[:1]) != 0 { t.Fatal("unexpected prefix") }
	if len(items) != 0 { fake.Fatal("unexpected items") }
	if len(items) != 0 { t.Skip("not supported") }
	if len(items) != 0 { defer t.Fatal("unexpected items") }
	if len(items) != 0 && limit > 0 { t.Fatal("unexpected items") }
	if len(shared) != 0 { t.Fatalf("unexpected shared items: %v", shared) }
	if len(items) != 0 {
		func() { t.Fatal("unexpected items in closure") }()
	}
}
`
	result := runOnePedanticRule(t, "test-failure-omits-value", input)
	assertRuleRanges(
		t,
		input,
		result,
		"test-failure-omits-value",
		"test-failure-omits-value",
		[]string{},
	)
}

func TestTestFailureOmitsValueHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/testfailure\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import "testing"

func suppressed(t *testing.T, token []byte) {
	if len(token) != 0 {
		//glippy:ignore test-failure-omits-value -- the token must stay out of test output
		t.Fatal("unexpected token")
	}
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "testing"

func generated(t *testing.T, items []string) {
	if len(items) != 0 { t.Fatal("unexpected items") }
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "testing"

func invalid(t *testing.T, items []string) {
	var broken string = 1
	_ = broken
	if len(items) != 0 { t.Fatal("unexpected items") }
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
				"test-failure-omits-value": rules.SeverityError,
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
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("test-failure-omits-value policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID !=
					"test-failure-omits-value" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed test-failure-omits-value result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded test-failure-omits-value result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestTestFailureOmitsValueMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("test-failure-omits-value")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetPedantic}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeIfStmt}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryMaintainability},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("test-failure-omits-value metadata = %#v, found = %v", metadata, found)
	}
}

func TestTestFailureOmitsValueRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	findings, err := rules.NewTestFailureOmitsValueRule().(rules.TypesRule).RunTypes(nil, nil)
	if err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkTestFailureOmitsValuePackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"test-failure-omits-value",
		"package sample\nimport \"testing\"\nfunc check(t *testing.T, items []string) { if len(items) != 0 { t.Fatal(\"unexpected items\") } }\n",
	)
}
