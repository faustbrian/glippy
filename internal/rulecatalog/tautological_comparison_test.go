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

func TestTautologicalComparisonReportsDecidedComparisons(t *testing.T) {
	t.Parallel()

	input := `package sample

type level int8

const one = 1

func check(items []int, text string, table map[string]int, value int, small uint32, tiny int8, raw byte) []bool {
	return []bool{
		len(items) < 0,
		len(text) >= 0,
		0 > cap(items),
		len(table) == -1,
		copy(items, items) < 0,
		value&0xF > 15,
		value%10 >= 10,
		value%10 > -10,
		int64(small) < 0,
		int(tiny) == 200,
		int(raw) <= 255,
		(len(items)) != -3,
		level(raw&0x7) > 7,
		value%one == 0,
	}
}
`
	result := runOnePedanticRule(t, "tautological-comparison", input)
	assertRuleRanges(
		t,
		input,
		result,
		"tautological-comparison",
		"tautological-comparison",
		[]string{
			"len(items) < 0",
			"len(text) >= 0",
			"0 > cap(items)",
			"len(table) == -1",
			"copy(items, items) < 0",
			"value&0xF > 15",
			"value%10 >= 10",
			"value%10 > -10",
			"int64(small) < 0",
			"int(tiny) == 200",
			"int(raw) <= 255",
			"(len(items)) != -3",
			"level(raw&0x7) > 7",
			"value%one == 0",
		},
	)
	want := []string{
		"comparison is always false because len never returns a negative number",
		"comparison is always true because len never returns a negative number",
		"comparison is always false because cap never returns a negative number",
		"comparison is always false because len never returns a negative number",
		"comparison is always false because copy never returns a negative number",
		"comparison is always false because a value masked with 15 stays between 0 and 15",
		"comparison is always false because a remainder by 10 stays between -9 and 9",
		"comparison is always true because a remainder by 10 stays between -9 and 9",
		"comparison is always false because converting uint32 to int64 keeps it between 0 and 4294967295",
		"comparison is always false because converting int8 to int keeps it between -128 and 127",
		"comparison is always true because converting byte to int keeps it between 0 and 255",
		"comparison is always true because len never returns a negative number",
		"comparison is always false because a value masked with 7 stays between 0 and 7",
		"comparison is always true because a remainder by 1 is always 0",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != want[index] || len(diagnostic.Fixes) != 0 {
			t.Fatalf("tautological-comparison diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestTautologicalComparisonIgnoresReachableAndOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"math"
	"math/bits"
	"strings"
)

const limit = 4

type level int8

func widen[T ~int8 | ~uint8](value T) bool { return int64(value) > 200 }

func overflow(value uint32, shift uint) []bool {
	return []bool{uint64(value) > math.MaxInt, int64(value) <= math.MaxInt, shift&63 < bits.UintSize}
}

func len2(values []int) int { return len(values) - 1 }

func check(items []int, value int, unsigned uint, small uint8, wide int64, text string) []bool {
	return []bool{
		len(items) == 0,
		len(items) > 0,
		len(items) < limit,
		len2(items) < 0,
		unsigned < 0,
		small > 255,
		value&0xF == 15,
		value&-1 > 15,
		value%10 == 9,
		value%limit < 3,
		int32(len(items)) < 0,
		int8(wide) > 100,
		uint8(value) > 200,
		strings.Index(text, "x") < -1,
		len(items) < value,
		1 < 2,
		uint32(small) < 0,
		uint(value)&0xF >= 0,
		small&0xFF > 255,
		value%1 == 0,
		(value % +1) != 0,
	}
}
`
	result := runOnePedanticRule(t, "tautological-comparison", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("tautological-comparison negative result = %#v", result.Files)
	}
}

func TestTautologicalComparisonLeavesTypeRangeCasesToImpossibleComparison(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/tautological\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nfunc check(s uint16, b byte, items []int) []bool {\n\treturn []bool{uint32(s) < 0, b&0xFF > 255, len(items) < 0}\n}\n",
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
				"tautological-comparison": rules.SeverityWarn,
				"impossible-comparison": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			got = append(got, diagnostic.RuleID)
		}
	}
	want := []string{
		"impossible-comparison",
		"impossible-comparison",
		"tautological-comparison",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("combined comparison rules = %q, want %q", got, want)
	}
}

func TestTautologicalComparisonHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/tautological\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		"package sample\n\nfunc suppressed(items []int) bool {\n\t//glippy:ignore tautological-comparison -- kept for a documented compatibility test\n\treturn len(items) < 0\n}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n\nfunc generated(items []int) bool { return len(items) < 0 }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n\nfunc invalid(items []int) bool {\n\tvar broken string = 1\n\t_ = broken\n\treturn len(items) < 0\n}\n",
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
				"tautological-comparison": rules.SeverityError,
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
		t.Fatalf("tautological-comparison policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "tautological-comparison" {
				t.Fatalf("suppressed tautological-comparison result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded tautological-comparison result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestTautologicalComparisonMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("tautological-comparison")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{rules.NodeBinaryExpr},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("tautological-comparison metadata = %#v, found = %v", metadata, found)
	}
}

func TestTautologicalComparisonRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewTautologicalComparisonRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkTautologicalComparisonPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"tautological-comparison",
		"package sample\nfunc run(items []int) bool { return len(items) < 0 }\n",
	)
}
