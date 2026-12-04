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

func TestTestContextNotTContextReportsRootContextsInTests(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"testing"
	"time"
)

func fetch(ctx context.Context) error { return ctx.Err() }

func TestFetch(t *testing.T) {
	_ = fetch(context.Background())
	ctx, cancel := context.WithTimeout(context.TODO(), time.Second)
	defer cancel()
	_ = fetch(ctx)
	t.Run("sub", func(sub *testing.T) {
		_ = fetch(context.Background())
	})
	helper := func() { _ = fetch(context.Background()) }
	helper()
}

func BenchmarkFetch(b *testing.B) {
	for b.Loop() {
		_ = fetch(context.Background())
	}
}

func FuzzFetch(f *testing.F) {
	f.Fuzz(func(t *testing.T, input string) { _ = fetch(context.Background()) })
}

func check(tb testing.TB) { _ = fetch(context.Background()) }

type T = *testing.T

func aliased(t T) { _ = fetch(context.Background()) }

type response struct{}

func get(ctx context.Context) response { return response{} }

func TestStoredValue(t *testing.T) {
	resp := get(context.Background())
	t.Cleanup(func() { _ = resp })
}
`
	result := runTestContextNotTContext(t, input)
	assertRuleRanges(
		t,
		input,
		result,
		"test-context-not-t-context",
		"test-context-not-t-context",
		[]string{
			"context.Background()",
			"context.TODO()",
			"context.Background()",
			"context.Background()",
			"context.Background()",
			"context.Background()",
			"context.Background()",
			"context.Background()",
			"context.Background()",
		},
	)
	wantRoots := []string{
		"Background",
		"TODO",
		"Background",
		"Background",
		"Background",
		"Background",
		"Background",
		"Background",
		"Background",
	}
	wantNames := []string{"t", "t", "sub", "t", "b", "t", "tb", "t", "t"}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"test uses context." +
				wantRoots[index] +
				"(); " +
				wantNames[index] +
				".Context() is canceled when the test ends" ||
			diagnostic.Help !=
				"use " +
					wantNames[index] +
					".Context() unless this code runs during cleanup" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"test-context-not-t-context diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestTestContextNotTContextIgnoresCleanupAndNonTestCode(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"os"
	"testing"
)

type store struct{}

func (store) Close(ctx context.Context) error { return nil }

func fetch(ctx context.Context) error { return ctx.Err() }

var shared = context.Background()

func TestMain(m *testing.M) {
	_ = fetch(context.Background())
	os.Exit(m.Run())
}

func helper() { _ = fetch(context.Background()) }

func TestCleanup(t *testing.T) {
	t.Cleanup(func() { _ = fetch(context.Background()) })
	ctx := context.Background()
	db := store{}
	t.Cleanup(func() { _ = db.Close(ctx) })
	_ = fetch(t.Context())
}

func TestBlank(_ *testing.T) { _ = fetch(context.Background()) }

func TestBoundCleanup(t *testing.T) {
	cleanup := func() { _ = fetch(context.Background()) }
	t.Cleanup(cleanup)
}

func TestDerivedContext(t *testing.T) {
	base := context.Background()
	derived, cancel := context.WithCancel(base)
	t.Cleanup(func() {
		cancel()
		_ = fetch(derived)
	})
}

func FuzzBlank(f *testing.F) {
	f.Fuzz(func(_ *testing.T, input string) { _ = fetch(context.Background()) })
}

func FuzzHelper(f *testing.F) {
	helper := func() { _ = fetch(context.Background()) }
	f.Fuzz(func(t *testing.T, input string) { helper() })
}

func pointerToInterface(tb *testing.TB) { _ = fetch(context.Background()) }

func TestParallel(t *testing.T) {
	var cleanupCtx = context.TODO()
	t.Cleanup(func() { _ = fetch(cleanupCtx) })
}

type fake struct{}

func (fake) Background() context.Context { return nil }

func TestLookalike(t *testing.T) {
	_ = fetch(fake{}.Background())
}
`
	result := runTestContextNotTContext(t, input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("test-context-not-t-context negative result = %#v", result)
	}
}

func TestTestContextNotTContextIgnoresNonTestFiles(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"testing"
)

func Check(t *testing.T) { _ = context.Background() }
`
	result := runOnePedanticRule(t, "test-context-not-t-context", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("non-test test-context-not-t-context result = %#v", result)
	}
}

func runTestContextNotTContext(t *testing.T, input string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/testcontext\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample_test.go"), input)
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
				"test-context-not-t-context": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"test-context-not-t-context package load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}

func TestTestContextNotTContextHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/testcontext\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed_test.go"),
		`package sample

import (
	"context"
	"testing"
)

func TestSuppressed(t *testing.T) {
	//glippy:ignore test-context-not-t-context -- the server must outlive this test
	_ = context.Background()
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated_test.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import (
	"context"
	"testing"
)

func TestGenerated(t *testing.T) { _ = context.Background() }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid_test.go"),
		`package invalid

import (
	"context"
	"testing"
)

func TestInvalid(t *testing.T) {
	var broken string = 1
	_ = broken
	_ = context.Background()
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
				"test-context-not-t-context": rules.SeverityError,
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
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("test-context-not-t-context policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed_test.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID !=
					"test-context-not-t-context" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed test-context-not-t-context result = %#v", file)
			}
		case "generated_test.go", "invalid_test.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded test-context-not-t-context result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestTestContextNotTContextMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"test-context-not-t-context": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 test-context-not-t-context selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("test-context-not-t-context")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetPedantic}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeFile}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryStyle, rules.CategoryMaintainability},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("test-context-not-t-context metadata = %#v, found = %v", metadata, found)
	}
}

func TestTestContextNotTContextRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewTestContextNotTContextRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkTestContextNotTContextPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/testcontextbenchmark\n\ngo 1.25.0\n",
	)
	writeFixture(
		b,
		filepath.Join(root, "sample_test.go"),
		"package sample\nimport (\n\t\"context\"\n\t\"testing\"\n)\nfunc TestRun(t *testing.T) { _ = context.Background() }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	benchmarkPackageRuns(
		b,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"test-context-not-t-context": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
		1,
	)
}
