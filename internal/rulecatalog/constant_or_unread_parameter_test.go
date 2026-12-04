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

func TestConstantOrUnreadParameterReportsDeadSignatureParts(t *testing.T) {
	t.Parallel()

	input := `package sample

import "errors"

func render(name string, pretty bool, unused int) string {
	if pretty {
		return name + "!"
	}
	return name
}

func load(key string) (string, error) {
	if key == "" {
		return "", errors.New("empty")
	}
	return key, nil
}

func pair() (first int, second int) { return 1, 2 }

func notify(message string) bool { return message != "" }

func Run() {
	first := render("a", true, 1)
	second := render("b", true, 2)
	_, _ = first, second
	value, _ := load("x")
	_ = value
	other, _ := load("y")
	_ = other
	a, _ := pair()
	_ = a
	notify("one")
	go notify("two")
}
`
	got := constantOrUnreadParameterMessages(t, map[string]string{"sample.go": input}, false)
	want := []string{
		"sample.go: parameter pretty of render always receives true",
		"sample.go: parameter unused of render is never read",
		"sample.go: result 0 of notify is never used by its callers",
		"sample.go: result 1 of load is never used by its callers",
		"sample.go: result 1 of pair is never used by its callers",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("constant-or-unread-parameter diagnostics = %q, want %q", got, want)
	}
}

func TestConstantOrUnreadParameterIgnoresConstrainedSignatures(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	_ "unsafe"
)

func Exported(unused int) {}

type worker struct{}

func (worker) method(unused int) {}

func callback(unused int) {}

func register(handler func(int)) { handler(1) }

func single(flag bool) bool { return flag }

func varied(flag bool) bool { return flag }

func spread(values ...int) int { return len(values) }

func blank(_ int, named int) int { return named }

func recurse(depth int) int {
	if depth == 0 {
		return 0
	}
	return recurse(depth - 1)
}

func returned() error { return nil }

func wrapped() error { return returned() }

func variadicConstant(prefix string, values ...string) string { return fmt.Sprint(prefix, values) }

//go:linkname linked runtime.nanotime
func linked(unused int) int64 { return 0 }

var sink any

func Run() {
	register(callback)
	worker{}.method(1)
	sink = single(true)
	sink = varied(true)
	sink = varied(false)
	sink = spread(1)
	sink = spread(1)
	sink = blank(1, 2)
	sink = blank(3, 4)
	sink = recurse(3)
	sink = wrapped()
	sink = variadicConstant("p", "a")
	sink = variadicConstant("p", "b")
	sink = linked(1)
	sink = linked(2)
}
`
	got := constantOrUnreadParameterMessages(t, map[string]string{"sample.go": input}, false)
	want := []string{"sample.go: parameter prefix of variadicConstant always receives \"p\""}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"constant-or-unread-parameter negative diagnostics = %q, want %q",
			got,
			want,
		)
	}
}

func TestConstantOrUnreadParameterCountsTestCalls(t *testing.T) {
	t.Parallel()

	got := constantOrUnreadParameterMessages(
		t,
		map[string]string{
			"sample.go": "package sample\n\nfunc scale(value int, factor int) int { return value * factor }\n\nfunc Run() int { return scale(1, 2) }\n",
			"sample_test.go": "package sample\n\nimport \"testing\"\n\nfunc TestScale(t *testing.T) { _ = scale(3, 4) }\n\nfunc helper(unused string) {}\n\nfunc TestHelper(t *testing.T) { helper(\"x\") }\n",
		},
		true,
	)
	want := []string{"sample_test.go: parameter unused of helper is never read"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"constant-or-unread-parameter test-call diagnostics = %q, want %q",
			got,
			want,
		)
	}
}

func TestConstantOrUnreadParameterMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("constant-or-unread-parameter")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		metadata.RequiresDependencySyntax ||
		len(metadata.NodeInterests) != 0 ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryMaintainability},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("constant-or-unread-parameter metadata = %#v, found = %v", metadata, found)
	}
}

func TestConstantOrUnreadParameterRejectsMissingContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewConstantOrUnreadParameterRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %#v, %v", findings, err)
	}
}

func BenchmarkConstantOrUnreadParameterPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"constant-or-unread-parameter",
		"package sample\nfunc render(name string, pretty bool) string { if pretty { return name }; return \"\" }\nfunc Run() { _ = render(\"a\", true); _ = render(\"b\", true) }\n",
	)
}

func constantOrUnreadParameterMessages(t *testing.T, files map[string]string, tests bool) []string {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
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
				"constant-or-unread-parameter": rules.SeverityWarn,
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
			"constant-or-unread-parameter load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != "constant-or-unread-parameter" ||
				diagnostic.MessageKey != "constant-or-unread-parameter" ||
				len(diagnostic.Fixes) != 0 {
				t.Fatalf(
					"constant-or-unread-parameter diagnostic = %#v",
					diagnostic,
				)
			}
			got = append(got, filepath.Base(file.Path) + ": " + diagnostic.Message)
		}
	}
	slices.Sort(got)
	return got
}
