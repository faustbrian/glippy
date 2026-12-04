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

var unreachableFromMainModule = map[string]string{
	"cmd/app/main.go": `package main

import "example.com/app/internal/service"

func main() {
	var runner service.Runner = service.NewWorker()
	runner.Run()
	service.Live()
	_ = service.NewIdle()
}
`,
	"internal/service/service.go": `package service

type Runner interface{ Run() }

type marker interface{ sealed() }

type Worker struct{}

func NewWorker() *Worker { return &Worker{} }

func (w *Worker) Run() { helper() }

func (w *Worker) Stop() {}

func (w *Worker) Sealed() {}

func Live() {}

type Idle struct{}

func NewIdle() *Idle { return &Idle{} }

func (i *Idle) Work() {}

func Dead() {}

func DeadCaller() { Dead() }

func ReflectedEntry() {}

func TestedOnly() {}

func helper() {}

func Generic[T any](value T) T { return value }
`,
	"internal/service/service_test.go": `package service

import "testing"

func TestTestedOnly(t *testing.T) { TestedOnly() }
`,
	"pkg/public/public.go": `package public

func Unreachable() {}
`,
}

func TestUnreachableFromMainReportsUnreachableInternalFunctions(t *testing.T) {
	t.Parallel()

	got := unreachableFromMainMessages(t, unreachableFromMainModule, false, nil)
	want := []string{
		"service.go: function Dead is not reachable from any main package",
		"service.go: function DeadCaller is not reachable from any main package",
		"service.go: function Generic is not reachable from any main package",
		"service.go: function ReflectedEntry is not reachable from any main package",
		"service.go: function TestedOnly is not reachable from any main package",
		"service.go: method (*Idle).Work is not reachable from any main package",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unreachable-from-main diagnostics = %q, want %q", got, want)
	}
}

func TestUnreachableFromMainHonorsRootsAndTests(t *testing.T) {
	t.Parallel()

	got := unreachableFromMainMessages(
		t,
		unreachableFromMainModule,
		true,
		[]string{
			"example.com/app/internal/service.ReflectedEntry",
			"example.com/app/internal/service.Idle.Work",
		},
	)
	want := []string{
		"service.go: function Dead is not reachable from any main package",
		"service.go: function DeadCaller is not reachable from any main package",
		"service.go: function Generic is not reachable from any main package",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unreachable-from-main configured diagnostics = %q, want %q", got, want)
	}
}

func TestUnreachableFromMainSkipsMarkerMethods(t *testing.T) {
	t.Parallel()

	module := map[string]string{
		"cmd/app/main.go": "package main\n\nimport \"example.com/app/internal/shape\"\n\nfunc main() { _ = shape.Square{} }\n",
		"internal/shape/shape.go": "package shape\n\ntype Shape interface{ IsShape() }\n\ntype Square struct{}\n\nfunc (Square) IsShape() {}\n",
	}
	if got := unreachableFromMainMessages(t, module, false, nil); len(got) != 0 {
		t.Fatalf("unreachable-from-main marker diagnostics = %q", got)
	}
}

func TestUnreachableFromMainIgnoresLibraries(t *testing.T) {
	t.Parallel()

	module := map[string]string{
		"internal/store/store.go": "package store\n\nfunc Unused() {}\n",
		"api/api.go": "package api\n\nimport \"example.com/app/internal/store\"\n\nfunc Run() { store.Unused() }\n",
	}
	if got := unreachableFromMainMessages(t, module, false, nil); len(got) != 0 {
		t.Fatalf("unreachable-from-main library diagnostics = %q", got)
	}
}

func TestUnreachableFromMainSkipsProgramsWithTypeErrors(t *testing.T) {
	t.Parallel()

	module := map[string]string{
		"cmd/app/main.go": "package main\n\nimport \"example.com/app/internal/store\"\n\nfunc main() { var broken string = 1; _ = broken; store.Live() }\n",
		"internal/store/store.go": "package store\n\nfunc Live() {}\n\nfunc Dead() {}\n",
	}
	result := runUnreachableFromMain(t, module, false, nil)
	if len(result.LoadDiagnostics) == 0 {
		t.Fatalf("unreachable-from-main ill-typed load = %#v", result)
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("unreachable-from-main ill-typed result = %#v", file)
		}
	}
}

func TestUnreachableFromMainMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("unreachable-from-main")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!metadata.RequiresDependencySyntax ||
		len(metadata.NodeInterests) != 0 ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryMaintainability},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Options) != 2 ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("unreachable-from-main metadata = %#v, found = %v", metadata, found)
	}
}

func TestUnreachableFromMainRejectsMissingContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewUnreachableFromMainRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %#v, %v", findings, err)
	}
}

func unreachableFromMainMessages(
	t *testing.T,
	files map[string]string,
	includeTests bool,
	roots []string,
) []string {
	t.Helper()
	result := runUnreachableFromMain(t, files, includeTests, roots)
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"unreachable-from-main load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != "unreachable-from-main" ||
				diagnostic.MessageKey != "unreachable-from-main" {
				t.Fatalf("unreachable-from-main diagnostic = %#v", diagnostic)
			}
			got = append(got, filepath.Base(file.Path) + ": " + diagnostic.Message)
		}
	}
	slices.Sort(got)
	return got
}

func runUnreachableFromMain(
	t *testing.T,
	files map[string]string,
	includeTests bool,
	roots []string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/app\n\ngo 1.25.0\n")
	for name, content := range files {
		writeFixture(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if roots == nil {
		roots = []string{}
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"unreachable-from-main": rules.SeverityWarn,
			},
			RuleOptions: map[string]rules.OptionSet{
				"unreachable-from-main": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"include-tests": rules.BooleanOption(includeTests),
						"roots": rules.StringsOption(roots),
					},
				),
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
