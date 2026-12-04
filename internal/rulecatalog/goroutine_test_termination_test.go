package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const goroutineTestTerminationPositives = `package sample

import (
	"sync"
	"testing"
)

// fn1 is Staticcheck's SA2002 fixture.
func fn1() {
	var t *testing.T
	go func() {
		t.Fatal()
	}()
	go fn2(t)

	fn := func() {
		t.Fatal()
	}
	go fn()
}

func fn2(t *testing.T) {
	t.Fatal()
}

type suite struct{ t *testing.T }

func (s *suite) run() {
	go func() {
		s.t.Fatal("failed")
	}()
}

func many(f *testing.F, first, second bool) {
	go func() {
		if first {
			f.Fatalf("first %d", 1)
		}
		if second {
			f.Fatalf("second %d", 2)
		}
		f.Skip()
	}()
}

func helper(name string, s *suite, mu *sync.Mutex, f *testing.F) {
	_, _ = name, mu
	go func() { s.t.FailNow() }()
	go func() { f.SkipNow() }()
}

func TestSuite(t *testing.T) {
	s := suite{t: t}
	go func() { s.t.Skipf("skip %s", "it") }()
}

func TestBound(t *testing.T) {
	stop := t.SkipNow
	go stop()
}

var start = func(s *suite) {
	go func() { s.t.Fatal() }()
}
`

const goroutineTestTerminationFuzz = `package sample

import "testing"

func FuzzParse(f *testing.F) {
	f.Fuzz(func(t *testing.T, input string) {
		go func() {
			if input == "" {
				t.Fatal("empty")
			}
		}()
	})
}
`

func TestGoroutineTestTerminationReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	result := runAdoptionVetRule(
		t,
		"goroutine-test-termination",
		"go1.25",
		map[string]string{
			"sample.go": goroutineTestTerminationPositives,
			"fuzz_test.go": goroutineTestTerminationFuzz,
		},
	)
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("goroutine-test-termination load = %#v", result.LoadDiagnostics)
	}
	type expectation struct {
		file string
		statement string
		method string
	}
	want := []expectation{
		{"fuzz_test.go", "go func() {\n\t\t\tif input", "Fatal"},
		{"sample.go", "go func() {\n\t\tt.Fatal()", "Fatal"},
		{"sample.go", "go fn2(t)", "Fatal"},
		{"sample.go", "go fn()", "Fatal"},
		{"sample.go", "go func() {\n\t\ts.t.Fatal(\"failed\")", "Fatal"},
		{"sample.go", "go func() {\n\t\tif first", "Fatalf"},
		{"sample.go", "go func() {\n\t\tif first", "Skip"},
		{"sample.go", "go func() { s.t.FailNow() }()", "FailNow"},
		{"sample.go", "go func() { f.SkipNow() }()", "SkipNow"},
		{"sample.go", "go func() { s.t.Skipf", "Skipf"},
		{"sample.go", "go stop()", "SkipNow"},
		{"sample.go", "go func() { s.t.Fatal() }()", "Fatal"},
	}
	inputs := map[string]string{
		"sample.go": goroutineTestTerminationPositives,
		"fuzz_test.go": goroutineTestTerminationFuzz,
	}
	got := make([]rules.Diagnostic, 0)
	files := append([]analysis.Result(nil), result.Files...)
	sort.Slice(
		files,
		func(i, j int) bool {
			return files[i].Path < files[j].Path
		},
	)
	for _, file := range files {
		got = append(got, file.Diagnostics...)
	}
	if len(got) != len(want) {
		t.Fatalf("goroutine-test-termination diagnostics = %#v", got)
	}
	for index, diagnostic := range got {
		expected := want[index]
		input := inputs[expected.file]
		start := strings.Index(input, expected.statement)
		if start < 0 {
			t.Fatalf("missing statement %q", expected.statement)
		}
		if filepath.Base(diagnostic.Path) != expected.file ||
			diagnostic.RuleID != "goroutine-test-termination" ||
			diagnostic.MessageKey != "goroutine-test-termination" ||
			diagnostic.Message !=
				"the goroutine calls T." +
					expected.method +
					", which must be called in the same goroutine as the test" ||
			diagnostic.Help !=
				"send the failure back to the test goroutine and call " +
					expected.method +
					" there, or use t.Error, which is safe in any goroutine" ||
			diagnostic.Range.Start != start ||
			!strings.HasSuffix(input[:diagnostic.Range.End], ")") ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"goroutine-test-termination diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestGoroutineTestTerminationIgnoresStaticcheckNegativesAndVetCoverage(t *testing.T) {
	t.Parallel()

	result := runAdoptionVetRule(
		t,
		"goroutine-test-termination",
		"go1.25",
		map[string]string{
			"sample.go": `package sample

import (
	"fmt"
	"testing"
)

// fn3 and fn4 are Staticcheck's SA2002 negatives.
func fn3(t *testing.T) {
	fn := func() {
		t.Fatal()
	}
	fn()
}

func fn4(t *testing.T) {
	t.Fatal()
}

type logger struct{}

func (*logger) Fatal() {}

type value struct{}

func (value) Fatal() {}

func helpers(t *testing.T, tb testing.TB, start func()) {
	var l logger
	var v value
	go func() { l.Fatal() }()
	go func() { v.Fatal() }()
	go func() { tb.Fatal() }()
	go func() { t.Error("safe") }()
	go func() {
		func() { t.Fatal() }()
	}()
	go t.Fatal()
	go fmt.Println()
	go start()
}

func TestVetReports(t *testing.T) {
	go func() { t.Fatal() }()
	stop := func() { t.FailNow() }
	go stop()
	go fn4(t)
}

func BenchmarkVetReports(b *testing.B) {
	go func() { b.Skip() }()
}

var vetStart = func(t *testing.T) {
	go func() { t.Fatal() }()
}
`,
		},
	)
	if len(result.LoadDiagnostics) != 0 ||
		len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("goroutine-test-termination negative result = %#v", result)
	}
}

func TestGoroutineTestTerminationHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/termination\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import "testing"

func helper(t *testing.F) {
	//glippy:ignore goroutine-test-termination -- the fixture exercises the goroutine failure path
	go func() { t.Fatal() }()
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "testing"

func generated(t *testing.F) { go func() { t.Fatal() }() }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "testing"

func invalid(t *testing.F) {
	var broken string = 1
	_ = broken
	go func() { t.Fatal() }()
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
				"goroutine-test-termination": rules.SeverityError,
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
		t.Fatalf("goroutine-test-termination policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID !=
					"goroutine-test-termination" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed goroutine-test-termination result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded goroutine-test-termination result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestGoroutineTestTerminationMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"goroutine-test-termination": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 goroutine-test-termination selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("goroutine-test-termination")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireSSA ||
		len(metadata.NodeInterests) != 0 ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("goroutine-test-termination metadata = %#v, found = %v", metadata, found)
	}
}

func TestGoroutineTestTerminationRejectsIncompleteContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewGoroutineTestTerminationRule().(rules.SSARule)
	if findings, err := rule.RunSSA(nil); err == nil || findings != nil {
		t.Fatalf("RunSSA(nil) = %#v, %v", findings, err)
	}
}

func BenchmarkGoroutineTestTerminationPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/termination\n\ngo 1.25.0\n",
	)
	writeFixture(b, filepath.Join(root, "sample.go"), goroutineTestTerminationPositives)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	options := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: map[string]rules.Severity{
			"goroutine-test-termination": rules.SeverityWarn,
		},
		SourceGoVersion: "go1.25",
	}
	load := analysis.PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		ModuleMode: analysis.ModuleReadonly,
	}
	b.ReportAllocs()
	for b.Loop() {
		result, runErr := analysis.RunPackages(
			context.Background(),
			registry,
			options,
			load,
		)
		if runErr != nil ||
			len(result.Files) != 1 ||
			len(result.Files[0].Diagnostics) != 11 {
			b.Fatalf("benchmark result = %#v, error = %v", result, runErr)
		}
	}
}
