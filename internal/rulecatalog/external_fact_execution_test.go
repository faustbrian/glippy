package rulecatalog_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestExternalFactRulesMatchInProcessExecution runs every rule that executes
// through the go vet tool both in-process and through a real Glippy vet tool,
// and requires the same diagnostics, including message keys, help links,
// related locations, fixes and option-dependent results.
func TestExternalFactRulesMatchInProcessExecution(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"go.mod": "module example.com/external\n\ngo 1.25.0\n",
		"old/old.go": "package old\n\n//go:fix inline\nfunc Old(x int) int { return New(x) }\n\nfunc New(x int) int { return x }\n",
		"wrapped/wrapped.go": "package wrapped\n\nimport \"fmt\"\n\nfunc Warnf(format string, arguments ...any) { fmt.Printf(format, arguments...) }\n",
		"shape/shape.go": "package shape\n\n//sumtype:decl\ntype Shape interface{ isShape() }\n\ntype Circle struct{}\n\nfunc (Circle) isShape() {}\n\ntype Square struct{}\n\nfunc (Square) isShape() {}\n",
		"app/app.go": `package app

import (
	"example.com/external/old"
	"example.com/external/shape"
	"example.com/external/wrapped"
)

type point struct{ x int }

func run(items []point, value shape.Shape) int {
	item := items[0]
	item.x = 1
	wrapped.Warnf("%d", "text")
	var boxed interface{} = 1
	_ = boxed
	switch value.(type) {
	case shape.Circle:
	}
	return old.Old(2)
}
`,
		"app/atomic.go": "package app\n\nimport \"sync/atomic\"\n\nvar hits int64\n\nfunc count() { atomic.AddInt64(&hits, 1) }\n",
		// A file the build ignores; go vet passes it to the vet tool, the
		// in-process adapter does not, and modernize's atomictypes reads it.
		"app/app_windows.go": "package app\n",
		"app/app_test.go": "package app\n\nfunc copyIsolation(items []point) {\n\titem := items[0]\n\titem.x = 2\n}\n",
	}
	for name, contents := range files {
		writeFixture(t, filepath.Join(root, name), contents)
	}
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(t.TempDir(), "glippy")
	build := exec.Command("go", "build", "-o", executable, "./cmd/glippy")
	build.Dir = filepath.Clean(filepath.Join(workingDirectory, "..", ".."))
	build.Env = append(os.Environ(), "GOWORK=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build Glippy vettool: %v: %s", err, output)
	}
	runner, err := analysis.NewUnitcheckerFactAnalyzerRunner(
		analysis.UnitcheckerFactAnalyzerRunnerOptions{Executable: executable},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	// The vet tool runs printf-arguments and unused-struct-write; the other
	// fact rules stay in-process in both runs and check the merge.
	external := []string{
		"go-fix-inline",
		"modernize",
		"printf-arguments",
		"unused-struct-write",
	}
	overrides := make(map[string]rules.Severity, len(external))
	for _, id := range external {
		overrides[id] = rules.SeverityWarn
	}
	run := func(ctx context.Context) []rules.Diagnostic {
		t.Helper()
		result, err := analysis.RunPackages(
			ctx,
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: overrides,
				RuleOptions: map[string]rules.OptionSet{
					"unused-struct-write": rules.NewOptionSet(
						map[string]rules.OptionValue{
							"include-tests": rules.BooleanOption(true),
						},
					),
				},
				SourceGoVersion: "go1.25",
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./app"},
				Tests: true,
				ModuleMode: analysis.ModuleReadonly,
				Env: append(
					os.Environ(),
					"GOWORK=off",
					"GOENV=off",
					"CGO_ENABLED=0",
				),
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		var diagnostics []rules.Diagnostic
		for _, file := range result.Files {
			diagnostics = append(diagnostics, file.Diagnostics...)
		}
		return diagnostics
	}
	inProcess := run(context.Background())
	vetTool := run(analysis.WithPackageFactAnalyzerRunner(context.Background(), runner))
	seen := make(map[string]bool)
	for _, diagnostic := range inProcess {
		seen[diagnostic.RuleID] = true
		seen[diagnostic.RuleID + "/" + diagnostic.MessageKey] = true
	}
	if !seen["modernize/atomictypes"] {
		t.Error("fixture produces no modernize atomictypes diagnostic in-process")
	}
	for _, id := range external {
		if !seen[id] {
			t.Errorf("fixture produces no %s diagnostic in-process", id)
		}
	}
	if !reflect.DeepEqual(vetTool, inProcess) {
		t.Fatalf(
			"vet tool diagnostics = %#v\nin-process diagnostics = %#v",
			vetTool,
			inProcess,
		)
	}
}
