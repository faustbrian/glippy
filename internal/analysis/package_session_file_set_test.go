package analysis_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// maybe declares a function whose summary may return nil, so a field read
// of its result is a nil-flow finding.
const maybe = "func Maybe(ok bool) *T {\n\tif ok {\n\t\treturn &T{}\n\t}\n" + "\treturn nil\n}\n"

// writeSessionFileSetTree writes one module tree under a fresh directory.
func writeSessionFileSetTree(t *testing.T, files map[string]string) string {
	t.Helper()
	// A session keys sources by the path the go command reports, which
	// resolves a temporary directory's symbolic links, as on macOS.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// runSessionFileSetTree runs nil-flow with tests over pattern, as an
// editor does with its open documents in overlay, and returns each finding
// as its file's base name and line.
func runSessionFileSetTree(
	t *testing.T,
	root string,
	pattern string,
	overlay map[string][]byte,
	session *analysis.PackageSession,
) []string {
	t.Helper()
	registry, err := rules.NewRegistry(rules.NewNilFlowRule())
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{rules.PresetNursery, rules.PresetSuspicious},
			SourceGoVersion: "go1.26",
			PackageSession: session,
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{pattern},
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
		content, overlaid := overlay[file.Path]
		if !overlaid {
			content, err = os.ReadFile(file.Path)
			if err != nil {
				t.Fatal(err)
			}
		}
		for _, diagnostic := range file.Diagnostics {
			line := 1
			for _, character := range content[:diagnostic.Range.Start] {
				if character == '\n' {
					line++
				}
			}
			reported = append(
				reported,
				fmt.Sprintf("%s:%d", filepath.Base(file.Path), line),
			)
		}
	}
	slices.Sort(reported)
	return reported
}

// TestPackageSessionReloadsMainTestImportingLocalPackage edits a main
// package in a session whose test sets a local package's variable in
// TestMain. The main package and its test variant both import that
// package, and the reload must build them over one copy of it and in one
// file set, as a cold load does, so it reports the same nil dereferences
// as a cold run of the edited tree instead of stopping on a conflicting
// package ID (DEVELOP-7464).
func TestPackageSessionReloadsMainTestImportingLocalPackage(t *testing.T) {
	t.Parallel()

	const original = "package main\n\nimport \"example.com/m/dep\"\n\n" +
		"func main() {\n\tprintln(dep.Maybe(dep.Use() > 0).F)\n}\n"
	root := writeSessionFileSetTree(
		t,
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"dep/dep.go": "package dep\n\ntype T struct{ F int }\n\n" +
				"var Default *T\n\n" +
				maybe +
				"func Use() int {\n\tif Default == nil {\n\t\treturn 0\n\t}\n" +
				"\treturn Default.F\n}\n",
			"cmd/app/main.go": original,
			"cmd/app/main_test.go": "package main\n\nimport (\n" +
				"\t\"os\"\n\t\"testing\"\n\n\t\"example.com/m/dep\"\n)\n\n" +
				"func TestMain(m *testing.M) {\n" +
				"\tdep.Default = &dep.T{}\n\tos.Exit(m.Run())\n}\n",
		},
	)
	mainPath := filepath.Join(root, "cmd", "app", "main.go")
	session := analysis.NewPackageSession()
	opened := map[string][]byte{mainPath: []byte(original)}
	before := []string{"main.go:6"}
	if first := runSessionFileSetTree(t, root, "./cmd/app", opened, session);
		!slices.Equal(first, before) {
		t.Fatalf("first session run reports %q, want %q", first, before)
	}
	edited := map[string][]byte{
		mainPath: []byte(original + "\nfunc other() {\n\tprintln(dep.Maybe(false).F)\n}\n"),
	}
	after := runSessionFileSetTree(t, root, "./cmd/app", edited, session)
	if statistics := session.Statistics(); statistics.IncrementalLoads != 1 {
		t.Fatalf("session statistics = %#v, want an incremental reload", statistics)
	}
	want := []string{"main.go:10", "main.go:6"}
	if !slices.Equal(after, want) {
		t.Fatalf("reloaded session reports %q, want %q", after, want)
	}
	if cold := runSessionFileSetTree(t, root, "./cmd/app", edited, nil);
		!slices.Equal(after, cold) {
		t.Fatalf("reloaded session reports %q, cold run %q, want equal", after, cold)
	}
	// A second reload starts from the graph the first one retained.
	again := map[string][]byte{
		mainPath: []byte(
			"package main\n\nimport \"example.com/m/dep\"\n\n" +
				"func main() {\n\tprintln(dep.Use())\n}\n" +
				"\nfunc other() {\n\tprintln(dep.Maybe(false).F)\n}\n",
		),
	}
	third := runSessionFileSetTree(t, root, "./cmd/app", again, session)
	if statistics := session.Statistics(); statistics.IncrementalLoads != 2 {
		t.Fatalf("session statistics = %#v, want two incremental reloads", statistics)
	}
	if want := []string{"main.go:10"}; !slices.Equal(third, want) {
		t.Fatalf("second reload reports %q, want %q", third, want)
	}
	if cold := runSessionFileSetTree(t, root, "./cmd/app", again, nil);
		!slices.Equal(third, cold) {
		t.Fatalf("second reload reports %q, cold run %q, want equal", third, cold)
	}
}

// TestPackageSessionReloadsTestVariantsInOneFileSet edits a package's
// external test on disk between two session runs. The package reloads as its
// ordinary root, its in-package test variant and its external test, and
// the run's SSA needs every one of them in one file set, so the reload
// reports the same nil dereferences as a cold run of the edited tree
// (DEVELOP-7465).
func TestPackageSessionReloadsTestVariantsInOneFileSet(t *testing.T) {
	t.Parallel()

	const external = "package dep_test\n\nimport (\n\t\"testing\"\n\n" +
		"\t\"example.com/m/dep\"\n)\n\n" +
		"func TestExternal(t *testing.T) {\n\t_ = dep.Maybe(t.Failed()).F\n}\n"
	root := writeSessionFileSetTree(
		t,
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"dep/dep.go": "package dep\n\ntype T struct{ F int }\n\n" +
				maybe +
				"\nfunc Read(ok bool) int {\n\treturn Maybe(ok).F\n}\n",
			"dep/dep_test.go": "package dep\n\nimport \"testing\"\n\n" +
				"func TestInternal(t *testing.T) {\n\t_ = Maybe(t.Failed()).F\n}\n",
			"dep/x_test.go": external,
		},
	)
	session := analysis.NewPackageSession()
	before := []string{"dep.go:13", "dep_test.go:6", "x_test.go:10"}
	if first := runSessionFileSetTree(t, root, "./dep", nil, session);
		!slices.Equal(first, before) {
		t.Fatalf("first session run reports %q, want %q", first, before)
	}
	edited := external + "\nfunc TestMore(t *testing.T) {\n\t_ = dep.Maybe(!t.Failed()).F\n}\n"
	externalPath := filepath.Join(root, "dep", "x_test.go")
	if err := os.WriteFile(externalPath, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	after := runSessionFileSetTree(t, root, "./dep", nil, session)
	if statistics := session.Statistics(); statistics.IncrementalLoads != 1 {
		t.Fatalf("session statistics = %#v, want an incremental reload", statistics)
	}
	want := []string{"dep.go:13", "dep_test.go:6", "x_test.go:10", "x_test.go:14"}
	if !slices.Equal(after, want) {
		t.Fatalf("reloaded session reports %q, want %q", after, want)
	}
	if cold := runSessionFileSetTree(t, root, "./dep", nil, nil); !slices.Equal(after, cold) {
		t.Fatalf("reloaded session reports %q, cold run %q, want equal", after, cold)
	}
	// A second reload, of the in-package test this time, starts from the
	// graph the first one retained.
	internalPath := filepath.Join(root, "dep", "dep_test.go")
	if err := os.WriteFile(
		internalPath,
		[]byte(
			"package dep\n\nimport \"testing\"\n\n" +
				"func TestInternal(t *testing.T) {\n\t_ = Read(true)\n}\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	third := runSessionFileSetTree(t, root, "./dep", nil, session)
	if statistics := session.Statistics(); statistics.IncrementalLoads != 2 {
		t.Fatalf("session statistics = %#v, want two incremental reloads", statistics)
	}
	if want := []string{"dep.go:13", "x_test.go:10", "x_test.go:14"};
		!slices.Equal(third, want) {
		t.Fatalf("second reload reports %q, want %q", third, want)
	}
	if cold := runSessionFileSetTree(t, root, "./dep", nil, nil); !slices.Equal(third, cold) {
		t.Fatalf("second reload reports %q, cold run %q, want equal", third, cold)
	}
}

// TestPackageSessionReloadsRootImportedThroughTestHelper edits a package
// whose external test imports a helper that imports the package, so the
// test build recompiles the helper against the package's test variant.
// A reload of the package alone must leave no copy of the old test
// variant in the helper's imports, and so reports the same nil
// dereferences as a cold run of the edited tree.
func TestPackageSessionReloadsRootImportedThroughTestHelper(t *testing.T) {
	t.Parallel()
	// The retained helper [p.test] still imports the old p [p.test], which
	// a reload of p alone does not replace, so the reload stops on
	// "package analysis graph has conflicting package ID
	// \"example.com/m/p [example.com/m/p.test]\"".
	t.Skip("DEVELOP-7454: a root-only reload leaves the test helper on the old test variant")

	const config = "package p\n\ntype T struct{ F int }\n\n" +
		maybe +
		"\nfunc Read(ok bool) int {\n\treturn Maybe(ok).F\n}\n"
	root := writeSessionFileSetTree(
		t,
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"p/config.go": config,
			"p/p_test.go": "package p\n\nimport \"testing\"\n\n" +
				"func TestInternal(t *testing.T) {\n\t_ = Read(true)\n}\n",
			"p/x_test.go": "package p_test\n\nimport (\n\t\"testing\"\n\n" +
				"\t\"example.com/m/helper\"\n\t\"example.com/m/p\"\n)\n\n" +
				"func TestExternal(t *testing.T) {\n\t_ = helper.Get(true)\n" +
				"\t_ = p.Maybe(t.Failed()).F\n}\n",
			"helper/helper.go": "package helper\n\nimport \"example.com/m/p\"\n\n" +
				"func Get(ok bool) *p.T {\n\treturn p.Maybe(ok)\n}\n",
		},
	)
	configPath := filepath.Join(root, "p", "config.go")
	session := analysis.NewPackageSession()
	opened := map[string][]byte{configPath: []byte(config)}
	before := []string{"config.go:13", "x_test.go:12"}
	if first := runSessionFileSetTree(t, root, "./p", opened, session);
		!slices.Equal(first, before) {
		t.Fatalf("first session run reports %q, want %q", first, before)
	}
	edited := map[string][]byte{
		configPath: []byte(config + "\nfunc Other() int {\n\treturn Maybe(false).F\n}\n"),
	}
	after := runSessionFileSetTree(t, root, "./p", edited, session)
	if statistics := session.Statistics(); statistics.IncrementalLoads != 1 {
		t.Fatalf("session statistics = %#v, want an incremental reload", statistics)
	}
	want := []string{"config.go:13", "config.go:17", "x_test.go:12"}
	if !slices.Equal(after, want) {
		t.Fatalf("reloaded session reports %q, want %q", after, want)
	}
	if cold := runSessionFileSetTree(t, root, "./p", edited, nil); !slices.Equal(after, cold) {
		t.Fatalf("reloaded session reports %q, cold run %q, want equal", after, cold)
	}
}
