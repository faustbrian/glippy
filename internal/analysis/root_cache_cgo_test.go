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

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesReusesRootsBesideACgoRoot covers a module with a cgo root,
// whose load always reports a cgo boundary: an edit to another root
// analyzes only that root again, and the result equals an uncached run.
func TestRunPackagesReusesRootsBesideACgoRoot(t *testing.T) {
	t.Parallel()

	compiler, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath(strings.TrimSpace(string(compiler))); err != nil {
		t.Skip("cgo needs the go command's C compiler")
	}
	const module = "example.com/cgoroots"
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
	// The cgo root's plain file is analyzed as typed source, so the probe
	// sees whether the root is analyzed or reused.
	write("native/plain.go", "package native\n\nfunc G() {}\n")
	for _, name := range []string{"b", "c", "d"} {
		write(name + "/" + name + ".go", "package " + name + "\nfunc F() {}\n")
	}
	backdate(t, root)
	var mu sync.Mutex
	ran := map[string]bool{}
	unscoped, err := rules.NewRegistry(
		ssaRule{
			metadata: ssaMetadata("cgo-root-cache"),
			run: func(ctx *rules.SSAContext) ([]rules.Finding, error) {
				mu.Lock()
				ran[ctx.Package().Path()] = true
				mu.Unlock()
				range_, err := ctx.Range(ctx.Syntax())
				if err != nil {
					return nil, err
				}
				return []rules.Finding{
					{
						MessageKey: "function",
						Message: ctx.Function().Name(),
						Range: range_,
					},
				}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := unscoped.WithScopes(
		map[string]rules.Scope{"cgo-root-cache": rules.ScopeClosure},
	)
	if err != nil {
		t.Fatal(err)
	}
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
			context.Background(),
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
		return result, slices.Sorted(maps.Keys(ran))
	}
	first, analyzed := lint(true)
	every := []string{module + "/b", module + "/c", module + "/d", module + "/native"}
	if !slices.Equal(analyzed, every) {
		t.Fatalf("the first run analyzed %v, want %v", analyzed, every)
	}
	boundary := false
	for _, diagnostic := range first.LoadDiagnostics {
		boundary = boundary || diagnostic.IsCgoBoundary()
	}
	if !boundary {
		t.Fatalf("the cgo root reported no cgo boundary: %#v", first.LoadDiagnostics)
	}
	write("d/d.go", "package d\nfunc F() { _ = 1 }\n")
	backdate(t, root)
	partial, analyzed := lint(true)
	findings := 0
	for _, file := range partial.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID == "cgo-root-cache" {
				findings++
			}
		}
	}
	// One finding per function of b, c, d and native's plain file.
	if findings != 4 {
		t.Fatalf("the run reported %d rule findings, want 4", findings)
	}
	if want := []string{module + "/d"}; !slices.Equal(analyzed, want) {
		t.Fatalf("an edit of d analyzed %v, want %v", analyzed, want)
	}
	fresh, _ := lint(false)
	if !reflect.DeepEqual(partial.Files, fresh.Files) ||
		!reflect.DeepEqual(partial.LoadDiagnostics, fresh.LoadDiagnostics) {
		t.Fatalf("the run differs from an uncached run:\n%#v\n%#v", partial, fresh)
	}
}
