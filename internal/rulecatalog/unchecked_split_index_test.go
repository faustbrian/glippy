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

func TestUncheckedSplitIndexReportsUncheckedIndexes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"strings"
	"unicode"
)

func token(header string) string {
	return strings.Split(header, " ")[1]
}

func parts(line string, raw []byte) (string, string, []byte, string) {
	fields := strings.Fields(line)
	pair := strings.SplitN(line, "=", 2)
	var chunks = bytes.Split(raw, []byte(","))
	words := strings.FieldsFunc(line, unicode.IsSpace)
	return fields[0], pair[1], chunks[2], words[0]
}

func logged(line string, log func(...any)) (string, error) {
	parts := strings.Split(line, ",")
	id := parts[1]
	log(parts)
	var declared []string
	declared = strings.SplitAfterN(line, ";", 3)
	parts = strings.Split(id, ":")
	return declared[2] + parts[1], nil
}

func shadowed(line string, lines []string, raw []byte) string {
	if !strings.Contains(line, ",") {
		return ""
	}
	for _, line := range lines {
		return strings.Split(line, ",")[1] + strings.Split(line, "")[0] +
			strings.SplitN(line, ",", 0)[0] + string(bytes.Fields(raw)[0]) +
			string(bytes.FieldsFunc(raw, unicode.IsSpace)[0])
	}
	return ""
}

var inLiteral = func(line string) {
	pieces := strings.Split(line, "|")
	pieces[1] = "x"
}

const second = 1

func named(line string) string {
	return (strings.Split(line, "/"))[second]
}

func after(line string) string {
	segments := strings.SplitAfter(line, "/")
	first := segments[1]
	if len(segments) > 2 {
		return segments[2]
	}
	return first
}

func rejoined(line string) string {
	parts := strings.Split(line, ",")
	parts = strings.Split(strings.Join(parts, ";"), "=")
	return parts[1]
}

func remeasured(line string) string {
	cells := strings.Split(line, ",")
	cells = strings.Split(line[len(cells):], "=")
	return cells[1]
}

func distinctSlices(line string) string {
	if !strings.Contains(line[1:], ",") {
		return ""
	}
	return strings.Split(line[:1], ",")[1]
}

func distinctOperators(line string, n int) string {
	if !strings.Contains(line[n+1:], ";") {
		return ""
	}
	return strings.Split(line[n-1:], ";")[1]
}

func distinctCalls(line string, pick func(...string) string) string {
	if !strings.Contains(pick(pick(line), line), "|") {
		return ""
	}
	return strings.Split(pick(pick(line, line)), "|")[1]
}

func distinctSpread(values []any, pick func(...any) string) string {
	if !strings.Contains(pick(values...), "|") {
		return ""
	}
	return strings.Split(pick(values), "|")[1]
}
`
	result := runOnePedanticRule(t, "unchecked-split-index", input)
	want := []string{
		"strings.Split(header, \" \")[1]",
		"fields[0]",
		"pair[1]",
		"chunks[2]",
		"words[0]",
		"parts[1]",
		"declared[2]",
		"parts[1]",
		"strings.Split(line, \",\")[1]",
		"strings.Split(line, \"\")[0]",
		"strings.SplitN(line, \",\", 0)[0]",
		"bytes.Fields(raw)[0]",
		"bytes.FieldsFunc(raw, unicode.IsSpace)[0]",
		"pieces[1]",
		"(strings.Split(line, \"/\"))[second]",
		"segments[1]",
		"parts[1]",
		"cells[1]",
		"strings.Split(line[:1], \",\")[1]",
		"strings.Split(line[n-1:], \";\")[1]",
		"strings.Split(pick(pick(line, line)), \"|\")[1]",
		"strings.Split(pick(values), \"|\")[1]",
	}
	messages := []string{
		"index 1 of a strings.Split result panics when the input has fewer parts",
		"index 0 of a strings.Fields result panics when the input has fewer parts",
		"index 1 of a strings.SplitN result panics when the input has fewer parts",
		"index 2 of a bytes.Split result panics when the input has fewer parts",
		"index 0 of a strings.FieldsFunc result panics when the input has fewer parts",
		"index 1 of a strings.Split result panics when the input has fewer parts",
		"index 2 of a strings.SplitAfterN result panics when the input has fewer parts",
		"index 1 of a strings.Split result panics when the input has fewer parts",
		"index 1 of a strings.Split result panics when the input has fewer parts",
		"index 0 of a strings.Split result panics when the input has fewer parts",
		"index 0 of a strings.SplitN result panics when the input has fewer parts",
		"index 0 of a bytes.Fields result panics when the input has fewer parts",
		"index 0 of a bytes.FieldsFunc result panics when the input has fewer parts",
		"index 1 of a strings.Split result panics when the input has fewer parts",
		"index 1 of a strings.Split result panics when the input has fewer parts",
		"index 1 of a strings.SplitAfter result panics when the input has fewer parts",
		"index 1 of a strings.Split result panics when the input has fewer parts",
		"index 1 of a strings.Split result panics when the input has fewer parts",
		"index 1 of a strings.Split result panics when the input has fewer parts",
		"index 1 of a strings.Split result panics when the input has fewer parts",
		"index 1 of a strings.Split result panics when the input has fewer parts",
		"index 1 of a strings.Split result panics when the input has fewer parts",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("unchecked-split-index result = %#v", result)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		relative := strings.Index(input[searchFrom:], want[index])
		if relative < 0 {
			t.Fatalf("missing diagnostic text %q", want[index])
		}
		start := searchFrom + relative
		if diagnostic.RuleID != "unchecked-split-index" ||
			diagnostic.MessageKey != "unchecked-split-index" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) ||
			diagnostic.Message != messages[index] ||
			diagnostic.Help !=
				"check the length first, or use strings.Cut, which reports whether the separator was found" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("unchecked-split-index diagnostic[%d] = %#v", index, diagnostic)
		}
		searchFrom = start + len(want[index])
	}
}

func TestUncheckedSplitIndexIgnoresCheckedAndSafeShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"errors"
	"strings"
)

func checked(line string) (string, error) {
	parts := strings.Split(line, "=")
	if len(parts) != 2 {
		return "", errors.New("malformed")
	}
	return parts[1], nil
}

func guarded(line string) string {
	parts := strings.Split(line, ":")
	if len(parts) > 1 && parts[1] != "" {
		return parts[1]
	}
	return parts[0]
}

func first(line string) string {
	return strings.Split(line, ",")[0] + strings.SplitN(line, ",", 2)[0]
}

func constantInput() string {
	return strings.Split("a,b", ",")[1]
}

func validated(line string) string {
	parts := strings.Split(line, ",")
	validate(parts)
	return parts[1]
}

func validate([]string) {}

func reassigned(line string, other []string) string {
	parts := strings.Split(line, ",")
	parts = other
	return parts[1]
}

func dynamic(line string, index int) string {
	parts := strings.Split(line, ",")
	for i := range parts {
		_ = parts[i]
	}
	return parts[index] + parts[len(parts)-1]
}

func closure(line string) func() string {
	parts := strings.Split(line, ",")
	return func() string {
		if len(parts) < 2 {
			return ""
		}
		return parts[1]
	}
}

func searched(value *string, line string) (string, string) {
	if value == nil || !strings.Contains(*value, "-") {
		return "", ""
	}
	parts := strings.Split(*value, "-")
	if strings.Index(line, ":") < 0 {
		return parts[1], ""
	}
	return parts[1], strings.Split(line, ":")[1]
}

func searchedOther(other string, raw []byte) (string, string) {
	if strings.LastIndex(other, "=") < 0 || bytes.Index(raw, []byte("=")) < 0 {
		return "", ""
	}
	b := strings.Split(other, "=")
	c := bytes.Split(raw, []byte("="))
	return b[1], string(c[1])
}

func counted(line string) string {
	a := strings.Split(line, ";")
	if strings.Count(line, ";") < 1 {
		return ""
	}
	return a[1]
}

func capped(line string) string {
	a := strings.Split(line, ";")
	_ = cap(a)
	return a[1]
}

func resplit(line string) string {
	parts := strings.Split(line, "=")
	if len(parts) < 2 {
		return ""
	}
	parts = strings.Split(parts[1], ",")
	if len(parts) < 2 {
		return ""
	}
	return parts[1]
}

func redeclared(line string, next func() ([]string, error)) string {
	parts := strings.Split(line, ",")
	parts, err := next()
	_ = err
	first, rest := strings.Split(line, ","), strings.Split(line, ";")
	_ = rest
	if len(first) < 2 {
		return ""
	}
	return parts[1] + first[1]
}

func sliced(line string) []string {
	return strings.Split(line, ",")[1:]
}
`
	result := runOnePedanticRule(t, "unchecked-split-index", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("unchecked-split-index negative result = %#v", result)
	}
}

func TestUncheckedSplitIndexHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/splitindex\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import "strings"

func suppressed(date string) string {
	//glippy:ignore unchecked-split-index -- the date was validated by the parser
	return strings.Split(date, "-")[1]
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "strings"

func generated(date string) string { return strings.Split(date, "-")[1] }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "strings"

func invalid(date string) string {
	var broken string = 1
	_ = broken
	return strings.Split(date, "-")[1]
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
				"unchecked-split-index": rules.SeverityError,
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
		t.Fatalf("unchecked-split-index policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "unchecked-split-index" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed unchecked-split-index result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded unchecked-split-index result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestUncheckedSplitIndexMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"unchecked-split-index": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 unchecked-split-index selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("unchecked-split-index")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetNursery}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{rules.NodeFuncDecl, rules.NodeFuncLit},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("unchecked-split-index metadata = %#v, found = %v", metadata, found)
	}
}

func TestUncheckedSplitIndexRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewUncheckedSplitIndexRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkUncheckedSplitIndexPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"unchecked-split-index",
		"package sample\nimport \"strings\"\nfunc run(header string) string {\n\treturn strings.Split(header, \" \")[1]\n}\n",
	)
}
