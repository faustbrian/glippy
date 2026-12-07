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

func lookup(key string) (string, bool) { return key, key != "" }

func pair() (first int, second int) { return 1, 2 }

func notify(message string) bool { return message != "" }

func generic[T any](value T, flag bool) T {
	if flag {
		return value
	}
	return value
}

var sink []any

func Run() {
	sink = append(sink, render("a", true, 1), render("b", true, 2), render("c", true, 3), (render)("d", true, 4))
	value, _ := load("x")
	other, _ := load("y")
	found, _ := lookup("x")
	var missing, _ = lookup("y")
	a, _ := pair()
	b, _ := pair()
	notify("one")
	defer notify("two")
	sink = append(sink, value, other, found, missing, a, b)
	sink = append(sink, generic[int](1, false), generic(2, false), generic[string]("x", false), generic(3, false))
}
`
	got := constantOrUnreadParameterMessages(t, map[string]string{"sample.go": input}, false)
	want := []string{
		"sample.go: parameter flag of generic always receives false",
		"sample.go: parameter pretty of render always receives true",
		"sample.go: parameter unused of render is never read",
		"sample.go: result 0 of notify is never used by its callers",
		"sample.go: result 1 of lookup is never used by its callers",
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

type runner interface{ method(int) }

func (worker) method(unused int) {}

func callback(unused int) {}

func register(handler func(int)) { handler(1) }

func few(flag bool) bool { return flag }

func varied(flag bool) bool { return flag }

func describe(value any) string { return fmt.Sprintf("%T", value) }

func spread(values ...int) int { return len(values) }

func blank(_ int, _skip int, named int) int { return named }

func marker(token struct{}, value int) int { return value }

func stub(value int) int { panic("not implemented") }

func recurse(depth int) int {
	if depth == 0 {
		return 0
	}
	return recurse(depth - 1)
}

func onlyRecursive(flag bool) int { return onlyRecursive(flag) }

func returned() error { return nil }

func wrapped() error { return returned() }

func once() (int, bool) { return 1, true }

//go:linkname linked runtime.nanotime
func linked(unused int) int64 { return 0 }

var sink []any

func Run() {
	register(callback)
	register(Exported)
	worker{}.method(1)
	sink = append(sink, few(true), few(true), few(true))
	sink = append(sink, varied(true), varied(true), varied(true), varied(false))
	sink = append(sink, describe(1), describe(1), describe(1), describe(int8(1)))
	sink = append(sink, spread(1), spread(1), spread(1), spread(1))
	sink = append(sink, blank(1, 1, 2), blank(3, 3, 4))
	sink = append(sink, marker(struct{}{}, 1), stub(1), stub(2), recurse(3))
	_ = wrapped()
	_ = wrapped()
	value, _ := once()
	sink = append(sink, value, linked(1), linked(2))
}
`
	got := constantOrUnreadParameterMessages(
		t,
		map[string]string{
			"sample.go": input,
			"platform_linux.go": "package sample\n\nfunc setup(fd int, flag bool) int { return fd }\n\nfunc Setup() int { return setup(1, true) + setup(2, true) }\n",
			"tagged.go": "//go:build !windows\n\npackage sample\n\nfunc tagged(unused int) {}\n\nfunc Tagged() { tagged(1); tagged(2) }\n",
		},
		false,
	)
	if len(got) != 0 {
		t.Fatalf("constant-or-unread-parameter negative diagnostics = %q", got)
	}
}

func TestConstantOrUnreadParameterReportsExactRanges(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc greet(name string, unused int) string { return name }\n\nfunc Run() string { return greet(\"a\", 1) }\n"
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	result := runConstantOrUnreadParameter(t, root, false)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("constant-or-unread-parameter range result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	if input[diagnostic.Range.Start:diagnostic.Range.End] != "unused" {
		t.Fatalf("constant-or-unread-parameter range = %#v", diagnostic.Range)
	}
}

func TestConstantOrUnreadParameterCountsTestCalls(t *testing.T) {
	t.Parallel()

	got := constantOrUnreadParameterMessages(
		t,
		map[string]string{
			"sample.go": "package sample\n\nfunc scale(value int, factor int) int { return value * factor }\n\nfunc parse(raw string) (int, bool) { return len(raw), raw != \"\" }\n\nfunc Run() int {\n\tparse(\"a\")\n\tparse(\"b\")\n\treturn scale(1, 2) + scale(2, 2) + scale(3, 2) + scale(4, 2)\n}\n",
			"sample_test.go": "package sample\n\nimport \"testing\"\n\nfunc TestScale(t *testing.T) {\n\t_ = scale(3, 4)\n\tif n, ok := parse(\"x\"); !ok || n == 0 {\n\t\tt.Fatal(\"parse\")\n\t}\n}\n\nfunc helper(unused string) {}\n\nfunc TestHelper(t *testing.T) { helper(\"x\") }\n",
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

func TestConstantOrUnreadParameterHonorsPolicyAndSpecialFiles(t *testing.T) {
	t.Parallel()

	got := constantOrUnreadParameterMessages(
		t,
		map[string]string{
			"sample.go": "package sample\n\nimport _ \"unsafe\"\n\nfunc suppressed(\n\t//glippy:ignore constant-or-unread-parameter -- kept for a documented migration\n\tunused int,\n) {\n}\n\nfunc pass[T any](value T) T { return value }\n\nfunc mode(level int) int { return level }\n\nfunc linked(unused int) {}\n\n// The runtime calls linked.\n//\n//go:linkname linked\n\nfunc Run() int {\n\tsuppressed(1)\n\tlinked(1)\n\treturn pass(1) + pass(1) + pass(1) + pass(1) + mode(2) + mode(2) + mode(2) + mode(2)\n}\n",
			"generated.go": "// Code generated by fixture. DO NOT EDIT.\npackage sample\n\nvar generatedMode = mode(3)\n",
			"notes_linux_extra.go": "package sample\n\nfunc extra(unused int) {}\n\nfunc Extra() { extra(1) }\n",
		},
		false,
	)
	want := []string{"notes_linux_extra.go: parameter unused of extra is never read"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("constant-or-unread-parameter policy diagnostics = %q, want %q", got, want)
	}
}

func TestConstantOrUnreadParameterSkipsIllTypedTestVariants(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/sample\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nfunc greet(unused int) {}\n\nfunc Run() { greet(1) }\n",
	)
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
				"constant-or-unread-parameter": rules.SeverityWarn,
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
		t.Fatalf("constant-or-unread-parameter ill-typed load = %#v", result)
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("constant-or-unread-parameter ill-typed result = %#v", file)
		}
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
	result := runConstantOrUnreadParameter(t, root, tests)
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

func runConstantOrUnreadParameter(t *testing.T, root string, tests bool) analysis.PackageResult {
	t.Helper()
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
			GOOS: "linux",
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
	return result
}
