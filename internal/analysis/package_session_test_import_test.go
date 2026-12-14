package analysis_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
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

// TestPackageSessionLoadsInFullWhenHelperNewlyImportsRoot edits a helper
// that the external test of a package without an in-package test already
// imports, so that the helper newly imports the package. The helper is
// retained from before the edit and the package is in its retained import
// graph, so the session must not type-check the helper against that old
// copy of the package; the edit loads in full and reports the same nil
// dereferences as a cold run.
func TestPackageSessionLoadsInFullWhenHelperNewlyImportsRoot(t *testing.T) {
	t.Parallel()

	const config = "package p\n\ntype T struct{ F int }\n\n" +
		maybe +
		"\nfunc Read(ok bool) int {\n\treturn Maybe(ok).F\n}\n"
	const external = "package p_test\n\nimport (\n\t\"testing\"\n\n" +
		"\t\"example.com/m/helper\"\n\t\"example.com/m/p\"\n)\n\n" +
		"func TestExternal(t *testing.T) {\n\t_ = helper.Get(true)\n" +
		"\t_ = p.Maybe(t.Failed()).F\n}\n"
	const before = "package helper\n\nfunc Get(ok bool) bool {\n\treturn ok\n}\n"
	const after = "package helper\n\nimport \"example.com/m/p\"\n\n" +
		"func Get(ok bool) bool {\n\treturn p.Maybe(ok) != nil\n}\n"
	root := writeSessionFileSetTree(
		t,
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"p/config.go": config,
			"p/x_test.go": external,
			"helper/helper.go": before,
		},
	)
	helperPath := filepath.Join(root, "helper", "helper.go")
	configPath := filepath.Join(root, "p", "config.go")
	session := analysis.NewPackageSession()
	opened := map[string][]byte{helperPath: []byte(before), configPath: []byte(config)}
	want := []string{"config.go:13", "x_test.go:12"}
	if first := runSessionFileSetTree(t, root, "./p", opened, session);
		!slices.Equal(first, want) {
		t.Fatalf("first session run reports %q, want %q", first, want)
	}
	edited := map[string][]byte{helperPath: []byte(after), configPath: []byte(config)}
	second := runSessionFileSetTree(t, root, "./p", edited, session)
	if statistics := session.Statistics();
		statistics.IncrementalLoads != 0 || statistics.FullLoads != 2 {
		t.Fatalf("session statistics = %#v, want two full loads", statistics)
	}
	if !slices.Equal(second, want) {
		t.Fatalf("edited session run reports %q, want %q", second, want)
	}
	if cold := runSessionFileSetTree(t, root, "./p", edited, nil); !slices.Equal(second, cold) {
		t.Fatalf("edited session run reports %q, cold run %q, want equal", second, cold)
	}
}

// TestPackageSessionLoadsInFullWhenHelperNewlyImportsRootWithoutEffects
// repeats the helper edit with a rule that needs types but no effect
// facts. Such a reload re-checks the edited helper against the root from
// before the reload, so the graph holds two copies of the root; the edit
// loads in full and reports what a cold run reports instead of stopping
// on a conflicting package ID (DEVELOP-7473).
func TestPackageSessionLoadsInFullWhenHelperNewlyImportsRootWithoutEffects(t *testing.T) {
	t.Parallel()

	const config = "package p\n\nconst P = 1\n\nfunc Err() error {\n\treturn nil\n}\n\n" +
		"func Use() {\n\t_ = Err()\n}\n"
	const external = "package p_test\n\nimport (\n\t\"example.com/m/helper\"\n" +
		"\t\"example.com/m/p\"\n)\n\nvar _ = p.P + helper.H\n"
	const before = "package helper\n\nconst H = 1\n"
	const after = "package helper\n\nimport \"example.com/m/p\"\n\nconst H = p.P\n"
	root := writeSessionFileSetTree(
		t,
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"p/config.go": config,
			"p/x_test.go": external,
			"helper/helper.go": before,
		},
	)
	helperPath := filepath.Join(root, "helper", "helper.go")
	session := analysis.NewPackageSession()
	want := []string{"config.go:10"}
	opened := map[string][]byte{helperPath: []byte(before)}
	if first := runBlankErrorDiscardTree(t, root, opened, session); !slices.Equal(first, want) {
		t.Fatalf("first session run reports %q, want %q", first, want)
	}
	edited := map[string][]byte{helperPath: []byte(after)}
	second := runBlankErrorDiscardTree(t, root, edited, session)
	if statistics := session.Statistics();
		statistics.IncrementalLoads != 0 || statistics.FullLoads != 2 {
		t.Fatalf("session statistics = %#v, want two full loads", statistics)
	}
	if !slices.Equal(second, want) {
		t.Fatalf("edited session run reports %q, want %q", second, want)
	}
	if cold := runBlankErrorDiscardTree(t, root, edited, nil); !slices.Equal(second, cold) {
		t.Fatalf("edited session run reports %q, cold run %q, want equal", second, cold)
	}
}

// runBlankErrorDiscardTree runs blank-error-discard, a rule that needs
// types but no effect facts, with tests over ./p and returns each finding
// as its file's base name and line.
func runBlankErrorDiscardTree(
	t *testing.T,
	root string,
	overlay map[string][]byte,
	session *analysis.PackageSession,
) []string {
	t.Helper()
	registry, err := rules.NewRegistry(rules.NewBlankErrorDiscardRule())
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Preset: rules.PresetCorrectness,
			Only: []string{"blank-error-discard"},
			SourceGoVersion: "go1.26",
			PackageSession: session,
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./p"},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
			Overlay: overlay,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	reported := make([]string, 0)
	for _, file := range result.Files {
		content, err := os.ReadFile(file.Path)
		if err != nil {
			t.Fatal(err)
		}
		for _, diagnostic := range file.Diagnostics {
			line := 1 + bytes.Count(content[:diagnostic.Range.Start], []byte("\n"))
			reported = append(
				reported,
				fmt.Sprintf("%s:%d", filepath.Base(file.Path), line),
			)
		}
	}
	slices.Sort(reported)
	return reported
}
