package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestRedundantFullSliceReportsSlicesAndStringsWithSafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

type bytesAlias = []byte

type names []string

type label string

func values() []int { return nil }

func run(data []byte, aliased bytesAlias, list names, text string, tag label, nested [][]int, pointer *[]int) {
	use(data[:])
	use(aliased[:])
	_ = list[:]
	_ = text[:]
	_ = tag[:]
	_ = nested[0][:]
	_ = (*pointer)[:]
	_ = values()[:]
	_ = data[:][:]
	_ = (data /* keep */)[:]
}

func use(value []byte) {}

func generic[E any](s []E) []E { return s[:] }

type List[E any] []E

func instantiated(list List[int]) List[int] { return list[:] }
`
	result := runOnePedanticRule(t, "redundant-full-slice", input)
	want := []struct {
		expression string
		replacement string
		kind string
	}{
		{expression: "data[:]", replacement: "data", kind: "slice"},
		{expression: "aliased[:]", replacement: "aliased", kind: "slice"},
		{expression: "list[:]", replacement: "list", kind: "slice"},
		{expression: "text[:]", replacement: "text", kind: "string"},
		{expression: "tag[:]", replacement: "tag", kind: "string"},
		{expression: "nested[0][:]", replacement: "nested[0]", kind: "slice"},
		{expression: "(*pointer)[:]", replacement: "(*pointer)", kind: "slice"},
		{expression: "values()[:]", replacement: "values()", kind: "slice"},
		{expression: "data[:]", replacement: "data", kind: "slice"},
		{
			expression: "(data /* keep */)[:]",
			replacement: "(data /* keep */)",
			kind: "slice",
		},
		{expression: "s[:]", replacement: "s", kind: "slice"},
		{expression: "list[:]", replacement: "list", kind: "slice"},
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("redundant-full-slice result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range result.Files[0].Diagnostics {
		expected := want[index]
		start := strings.Index(input[searchFrom:], expected.expression)
		if start < 0 {
			t.Fatalf("missing expression %q", expected.expression)
		}
		start += searchFrom
		searchFrom = start + len(expected.expression)
		end := start + len(expected.expression)
		if diagnostic.RuleID != "redundant-full-slice" ||
			diagnostic.MessageKey != "redundant-full-slice" ||
			diagnostic.Message !=
				"slicing a " + expected.kind + " with [:] has no effect" ||
			diagnostic.Help != "use the operand directly" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != end ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != "remove-full-slice" ||
			diagnostic.Fixes[0].Safety != rules.FixSafe ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].NewText != expected.replacement ||
			diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range {
			t.Fatalf("redundant-full-slice diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestRedundantFullSliceIgnoresArraysPartialSlicesAndTypeParameters(t *testing.T) {
	t.Parallel()

	input := `package sample

import "crypto/sha256"

const constant = "text"

type digest [32]byte

func generic[S ~[]E, E any](value S) S { return value[:] }

func generic2[T ~string | ~[]byte](value T) T { return value[:] }

func run(data []byte, array [4]int, pointer *[4]int, named digest, text string) {
	sum := sha256.Sum256(data)
	_ = sum[:]
	_ = array[:]
	_ = pointer[:]
	_ = named[:]
	_ = data[1:]
	_ = data[:2]
	_ = data[0:]
	_ = data[:len(data)]
	_ = data[:len(data):len(data)]
	_ = text[1:]
	_ = constant[:]
	_ = "literal"[:]
}
`
	result := runOnePedanticRule(t, "redundant-full-slice", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("redundant-full-slice negative result = %#v", result)
	}
}

func TestRedundantFullSliceWithholdsFixThatWouldDropComments(t *testing.T) {
	t.Parallel()

	input := `package sample

func run(data []byte) []byte {
	return data[ /* everything */ :]
}

func between(data []byte) []byte {
	return data /* c */ [:]
}
`
	result := runOnePedanticRule(t, "redundant-full-slice", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 2 {
		t.Fatalf("redundant-full-slice comment result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 0 ||
			len(diagnostic.WithheldFixes) != 1 ||
			diagnostic.WithheldFixes[0].Name != "remove-full-slice" ||
			diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments {
			t.Fatalf(
				"redundant-full-slice comment diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestRedundantFullSliceHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/redundantfullslice\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

func suppressed(data []byte) []byte {
	//glippy:ignore redundant-full-slice -- mirrors the array form in a generated twin
	return data[:]
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

func generated(data []byte) []byte { return data[:] }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

func invalid(data []byte) []byte {
	var broken string = 1
	_ = broken
	return data[:]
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
				"redundant-full-slice": rules.SeverityError,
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
		t.Fatalf("redundant-full-slice policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "redundant-full-slice" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed redundant-full-slice result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded redundant-full-slice result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestRedundantFullSliceMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"redundant-full-slice": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 redundant-full-slice selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("redundant-full-slice")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeSliceExpr}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryStyle, rules.CategoryComplexity},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "remove-full-slice" ||
		metadata.Fixes[0].Safety != rules.FixSafe {
		t.Fatalf("redundant-full-slice metadata = %#v, found = %v", metadata, found)
	}
}

func TestRedundantFullSliceRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewRedundantFullSliceRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkRedundantFullSlicePackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"redundant-full-slice",
		"package sample\nfunc run(data []byte) []byte { return data[:] }\n",
	)
}
