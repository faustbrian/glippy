package analysis_test

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// TestRunPackagesReusesRootsBesideACgoRootWithAnExternalFactRule covers an
// external fact rule, such as printf-arguments, in a module with a cgo
// root. The cgo boundary makes the go vet request report package errors,
// and per-root reuse still runs. An edit to one plain root analyzes only
// that root again, whether go vet answers or comes back incomplete so the
// rule runs in process, and each result equals an uncached run, also when
// go vet answered for the run that stored the reused roots and comes back
// incomplete for the next.
func TestRunPackagesReusesRootsBesideACgoRootWithAnExternalFactRule(t *testing.T) {
	t.Parallel()

	compiler, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath(strings.TrimSpace(string(compiler))); err != nil {
		t.Skip("cgo needs the go command's C compiler")
	}
	for _, test := range
		[]struct {
			name string
			first, later bool
		}{
			{name: "go vet answers"},
			{name: "go vet is incomplete", first: true, later: true},
			{name: "go vet answers, then is incomplete", later: true},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				assertCgoReuseWithExternalFactRule(t, test.first, test.later)
			},
		)
	}
}

// assertCgoReuseWithExternalFactRule runs the first, cache-filling run with
// go vet incomplete when first is set, and the later runs when later is.
func assertCgoReuseWithExternalFactRule(t *testing.T, first, later bool) {
	t.Helper()
	incomplete := first
	const module = "example.com/cgofacts"
	root := t.TempDir()
	write := func(path, contents string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module " + module + "\n\ngo 1.26.0\n")
	write(
		"native/native.go",
		"package native\n\n// int answer(void) { return 42; }\nimport \"C\"\n\nfunc Answer() int { return int(C.answer()) }\n",
	)
	write("native/plain.go", "package native\n\nfunc G() {}\n")
	plain := []string{"b", "c", "d"}
	for _, name := range plain {
		write(name + "/" + name + ".go", "package " + name + "\nfunc F() {}\n")
	}
	backdate(t, root)

	var mu sync.Mutex
	ran := map[string]bool{}
	probe := ssaRule{
		metadata: ssaMetadata("cgo-external-probe"),
		run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
			mu.Lock()
			ran[ctx.Package().Path()] = true
			mu.Unlock()
			return []rules.Finding{}, nil
		},
	}
	// Run in process or in go vet, the rule reports each plain package's
	// name with the same message, as the exact printf analyzer reports the
	// same findings either way.
	const message = "fact finding"
	inProcess := 0
	analyzer := &goanalysis.Analyzer{
		Name: "externalfacts",
		Doc: "runs through an exact external fact driver",
		Run: func(pass *goanalysis.Pass) (any, error) {
			mu.Lock()
			inProcess++
			mu.Unlock()
			if slices.Contains(plain, pass.Pkg.Name()) {
				pass.ReportRangef(pass.Files[0].Name, message)
			}
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	options := adapterOptions("cgo-external-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	options.ExternalFactExecution = &analysis.AnalyzerExternalFactExecution{
		Identity: "externalfacts-v1",
		Analyzer: "externalfacts",
		Audited: true,
	}
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	unscoped, err := rules.NewRegistry(probe, adapted)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := unscoped.WithScopes(
		map[string]rules.Scope{
			"cgo-external-probe": rules.ScopeClosure,
			"cgo-external-facts": rules.ScopeClosure,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	requests := 0
	runner := packageFactAnalyzerRunnerFunc(
		func(
			_ context.Context,
			request analysis.PackageFactAnalyzerRequest,
		) ([]analysis.PackageFactAnalyzerDiagnostic, error) {
			mu.Lock()
			requests++
			incomplete := incomplete
			mu.Unlock()
			if !request.PackageErrors {
				t.Error(
					"the request does not report the cgo boundary as a package error",
				)
			}
			if incomplete {
				return nil, analysis.ErrPackageFactAnalyzerIncomplete
			}
			diagnostics := make([]analysis.PackageFactAnalyzerDiagnostic, 0, len(plain))
			for _, name := range plain {
				start := len("package ")
				diagnostics = append(
					diagnostics,
					analysis.PackageFactAnalyzerDiagnostic{
						Analyzer: "externalfacts",
						Path: filepath.Join(root, name, name + ".go"),
						Range: source.Range{
							Start: start,
							End: start + len(name),
						},
						Message: message,
					},
				)
			}
			return diagnostics, nil
		},
	)
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	lint := func(cached bool) (analysis.PackageResult, []string) {
		t.Helper()
		mu.Lock()
		clear(ran)
		requests = 0
		inProcess = 0
		mu.Unlock()
		runOptions := analysis.RunOptions{Preset: rules.PresetCorrectness}
		if cached {
			runOptions.Cache = &analysis.PackageCacheOptions{
				Store: store,
				ToolVersion: "v0.1.0",
				BuildGoVersion: "go1.27",
				SourceGoVersion: "1.26",
				Configuration: cache.DigestOf([]byte("configuration")),
				FormatterMode: "glippy-v1",
				CGOEnabled: true,
				WholeRun: true,
			}
		}
		result, err := analysis.RunPackages(
			analysis.WithPackageFactAnalyzerRunner(context.Background(), runner),
			registry,
			runOptions,
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				ModuleMode: analysis.ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=1", "GOENV=off"),
				GOOS: runtime.GOOS,
				GOARCH: runtime.GOARCH,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		if requests != 1 {
			t.Fatalf("external runner requests = %d, want 1", requests)
		}
		// The rule runs in process only when go vet comes back incomplete.
		if (inProcess > 0) != incomplete {
			t.Fatalf(
				"in-process runs = %d with go vet incomplete %t",
				inProcess,
				incomplete,
			)
		}
		return result, slices.Sorted(maps.Keys(ran))
	}
	findings := func(result analysis.PackageResult) []string {
		var found []string
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				if diagnostic.RuleID == "cgo-external-facts" {
					found = append(
						found,
						filepath.Base(file.Path) +
							": " +
							diagnostic.Message,
					)
				}
			}
		}
		slices.Sort(found)
		return found
	}
	want := []string{"b.go: " + message, "c.go: " + message, "d.go: " + message}

	stored, analyzed := lint(true)
	every := []string{module + "/b", module + "/c", module + "/d", module + "/native"}
	if !slices.Equal(analyzed, every) {
		t.Fatalf("the first run analyzed %v, want %v", analyzed, every)
	}
	if got := findings(stored); !slices.Equal(got, want) {
		t.Fatalf("the first run found %v, want %v", got, want)
	}
	write("d/d.go", "package d\nfunc F() { _ = 1 }\n")
	backdate(t, root)
	mu.Lock()
	incomplete = later
	mu.Unlock()
	partial, analyzed := lint(true)
	if want := []string{module + "/d"}; !slices.Equal(analyzed, want) {
		t.Fatalf("an edit of d analyzed %v, want %v", analyzed, want)
	}
	if got := findings(partial); !slices.Equal(got, want) {
		t.Fatalf("the partial run found %v, want %v", got, want)
	}
	fresh, _ := lint(false)
	// When go vet answered for the stored roots and the edited root ran in
	// process, the reused findings carry no related list where the fresh
	// in-process ones carry an empty one. Reports print both alike, but a
	// target matrix compares them, which DEVELOP-7385 fixes; every other
	// field must match.
	if first != later {
		for _, result := range []analysis.PackageResult{partial, fresh} {
			for _, file := range result.Files {
				for index := range file.Diagnostics {
					if len(file.Diagnostics[index].Related) == 0 {
						file.Diagnostics[index].Related = nil
					}
				}
			}
		}
	}
	if !reflect.DeepEqual(partial.Files, fresh.Files) ||
		!reflect.DeepEqual(partial.LoadDiagnostics, fresh.LoadDiagnostics) {
		t.Fatalf("the run differs from an uncached run:\n%#v\n%#v", partial, fresh)
	}
}
