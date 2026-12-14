package analysis

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestPackageSessionHelperNewlyImportsRootTypesOnly edits a helper that
// p's external test already imports so that it newly imports p, in a
// session that loads types without effect facts. The reload re-checks the
// helper against p from before the reload, so the graph would hold two
// copies of p; the session loads in full instead (DEVELOP-7473).
func TestPackageSessionHelperNewlyImportsRootTypesOnly(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for _, directory := range []string{"p", "helper"} {
		if err := os.MkdirAll(filepath.Join(root, directory), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writePackageSessionFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/m\n\ngo 1.26.0\n",
	)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "p", "p.go"),
		"package p\n\nconst P = 1\n",
	)
	writePackageSessionFixture(
		t,
		filepath.Join(root, "p", "x_test.go"),
		"package p_test\n\nimport (\n\t\"example.com/m/helper\"\n\t\"example.com/m/p\"\n)\n\nvar _ = p.P + helper.H\n",
	)
	helperPath := filepath.Join(root, "helper", "helper.go")
	writePackageSessionFixture(t, helperPath, "package helper\n\nconst H = 1\n")
	session := NewPackageSession()
	options := PackageLoadOptions{
		Dir: filepath.Join(root, "p"),
		Patterns: []string{"."},
		Requirement: rules.RequireTypes,
		Tests: true,
		ModuleMode: ModuleReadonly,
		Overlay: map[string][]byte{helperPath: []byte("package helper\n\nconst H = 1\n")},
	}
	if _, err := session.load(context.Background(), "1.26", options); err != nil {
		t.Fatal(err)
	}
	options.Overlay = map[string][]byte{
		helperPath: []byte(
			"package helper\n\nimport \"example.com/m/p\"\n\nconst H = p.P\n",
		),
	}
	loaded, err := session.load(context.Background(), "1.26", options)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := packageGraphPaths(loaded.Packages); err != nil {
		t.Errorf("graph: %v", err)
	}
	if statistics := session.Statistics();
		statistics.FullLoads != 2 || statistics.IncrementalLoads != 0 {
		t.Errorf("session statistics = %#v, want two full loads", statistics)
	}
}
