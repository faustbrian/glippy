package rulecatalog_test

import (
	"reflect"
	"testing"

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

type holder struct{ fail func(...any) }

const fixed = "fixed"

func pick() int { return 0 }

type fakeT struct{}

func (fakeT) Fatal(...any) {}

func (result) list() []string { return nil }

func load() []string { return nil }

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
