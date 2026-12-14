package analysis_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
)

// TestPackageSessionLoadsInFullWhenTestNewlyImportsHelper edits the
// external test of a package without an in-package test so that it newly
// imports a helper that imports the package. The import resolved for the
// helper holds its own copy of the package, which the reloaded package
// does not replace, so the edit loads in full and reports the same nil
// dereferences as a cold run instead of stopping on a conflicting package
// ID (DEVELOP-7472).
func TestPackageSessionLoadsInFullWhenTestNewlyImportsHelper(t *testing.T) {
	t.Parallel()

	const config = "package p\n\ntype T struct{ F int }\n\n" +
		maybe +
		"\nfunc Read(ok bool) int {\n\treturn Maybe(ok).F\n}\n"
	const before = "package p_test\n\nimport (\n\t\"testing\"\n\n" +
		"\t\"example.com/m/p\"\n)\n\n" +
		"func TestExternal(t *testing.T) {\n\t_ = p.Maybe(t.Failed()).F\n}\n"
	const after = "package p_test\n\nimport (\n\t\"testing\"\n\n" +
		"\t\"example.com/m/helper\"\n\t\"example.com/m/p\"\n)\n\n" +
		"func TestExternal(t *testing.T) {\n\t_ = helper.Get(true)\n" +
		"\t_ = p.Maybe(t.Failed()).F\n}\n"
	root := writeSessionFileSetTree(
		t,
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"p/config.go": config,
			"p/x_test.go": before,
			"helper/helper.go": "package helper\n\nimport \"example.com/m/p\"\n\n" +
				"func Get(ok bool) *p.T {\n\treturn p.Maybe(ok)\n}\n",
		},
	)
	external := filepath.Join(root, "p", "x_test.go")
	configPath := filepath.Join(root, "p", "config.go")
	session := analysis.NewPackageSession()
	opened := map[string][]byte{external: []byte(before), configPath: []byte(config)}
	want := []string{"config.go:13", "x_test.go:10"}
	if first := runSessionFileSetTree(t, root, "./p", opened, session);
		!slices.Equal(first, want) {
		t.Fatalf("first session run reports %q, want %q", first, want)
	}
	edited := map[string][]byte{external: []byte(after), configPath: []byte(config)}
	second := runSessionFileSetTree(t, root, "./p", edited, session)
	if statistics := session.Statistics();
		statistics.IncrementalLoads != 0 || statistics.FullLoads != 2 {
		t.Fatalf("session statistics = %#v, want two full loads", statistics)
	}
	want = []string{"config.go:13", "x_test.go:12"}
	if !slices.Equal(second, want) {
		t.Fatalf("edited session run reports %q, want %q", second, want)
	}
	if cold := runSessionFileSetTree(t, root, "./p", edited, nil); !slices.Equal(second, cold) {
		t.Fatalf("edited session run reports %q, cold run %q, want equal", second, cold)
	}
}
