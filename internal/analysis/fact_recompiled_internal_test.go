package analysis

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestPackageFactPlanListsDependenciesATestRecompiles covers a root p with an
// internal test file whose external test imports helper, which imports p
// and deep, which imports p too, and other, which imports neither: the plan
// lists deep and then helper as recompiled for p's test, and neither other
// nor any root.
func TestPackageFactPlanListsDependenciesATestRecompiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/recompiled\n\ngo 1.26.0\n",
			"p/p.go": "package p\n",
			"p/p_internal_test.go": "package p\n\nconst Test = 1\n",
			"other/other.go": "package other\n",
			"deep/deep.go": "package deep\n\nimport _ \"example.com/recompiled/p\"\n",
			"helper/helper.go": "package helper\n\nimport (\n\t_ \"example.com/recompiled/deep\"\n\t_ \"example.com/recompiled/p\"\n)\n",
			"p/p_test.go": "package p_test\n\nimport (\n\t_ \"example.com/recompiled/helper\"\n\t_ \"example.com/recompiled/other\"\n)\n",
		} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./p"},
			Requirement: rules.RequireTypes,
			Tests: true,
			ModuleMode: ModuleReadonly,
			Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
			GOOS: runtime.GOOS,
			GOARCH: runtime.GOARCH,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := preparePackageFactPlan(loaded)
	if err != nil {
		t.Fatal(err)
	}
	want := []packageFactRecompiled{
		{
			id: "example.com/recompiled/deep [example.com/recompiled/p.test]",
			path: "example.com/recompiled/deep",
			forTest: "example.com/recompiled/p",
		},
		{
			id: "example.com/recompiled/helper [example.com/recompiled/p.test]",
			path: "example.com/recompiled/helper",
			forTest: "example.com/recompiled/p",
		},
	}
	if !slices.Equal(plan.recompiled, want) {
		t.Fatalf("recompiled = %#v, want %#v", plan.recompiled, want)
	}
}
