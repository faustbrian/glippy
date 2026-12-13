package rulecatalog_test

import (
	"maps"
	"slices"
	"runtime"
	"os/exec"
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesLoadsOnlyReachedRootsWithAFullRunsFindings covers a cached
// run after an edit that loads only the roots the edit reached, with the
// catalog's rules: its findings, files and package paths equal a full
// uncached run's, for an edit to a leaf, to a package other roots import,
// and to a test file.
func TestRunPackagesLoadsOnlyReachedRootsWithAFullRunsFindings(t *testing.T) {
	t.Parallel()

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
	backdate := func() {
		t.Helper()
		old := time.Now().Add(-time.Hour)
		if err := filepath.WalkDir(
			root,
			func(path string, _ os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				return os.Chtimes(path, old, old)
			},
		);
			err != nil {
			t.Fatal(err)
		}
	}
	// b's facts reach a across roots: Fail never returns, Logf is a printf
	// wrapper, and Lookup may return nil.
	bSource := func(code int) string {
		return fmt.Sprintf(
			"package b\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\n// Fail never returns.\nfunc Fail() { os.Exit(%d) }\n\n" +
				"// Value returns a value.\nfunc Value() int { return 1 }\n\n" +
				"// Logf prints a formatted line.\nfunc Logf(format string, args ...any) { fmt.Printf(format, args...) }\n\n" +
				"// Lookup returns a value only when found.\nfunc Lookup(found bool) *int {\n\tif found {\n\t\tvalue := 1\n\t\treturn &value\n\t}\n\treturn nil\n}\n",
			code,
		)
	}
	aSource := func(assigned int) string {
		return fmt.Sprintf(
			"package a\n\nimport \"example.com/partial/b\"\n\n// Check fails on a negative value.\n" +
				"func Check(value int) int {\n\tif value < 0 {\n\t\tb.Fail()\n\t\tvalue = %d\n\t}\n" +
				"\tb.Logf(\"%%d\\n\", \"text\")\n\treturn value + b.Value() + *b.Lookup(value > 1)\n}\n",
			assigned,
		)
	}
	write("go.mod", "module example.com/partial\n\ngo 1.26.0\n")
	write("b/b.go", bSource(1))
	write(
		"b/b_test.go",
		"package b\n\nimport \"testing\"\n\nfunc TestValue(t *testing.T) {\n\tif Value() != 1 {\n\t\tt.Fatal(\"value\")\n\t}\n}\n",
	)
	write("a/a.go", aSource(0))
	write(
		"c/c.go",
		"package c\n\n// Same compares a value with itself.\nfunc Same(value int) bool { return value == value }\n",
	)
	write(
		"d/d.go",
		"package d\n\nimport \"example.com/partial/a\"\n\n// Use checks one.\nfunc Use() int { return a.Check(1) }\n",
	)
	backdate()
	registry, err := rulecatalog.NewRegistry()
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
	defaultPresets := []rules.Preset{
		rules.PresetCorrectness,
		rules.PresetSuspicious,
		rules.PresetPerformance,
		rules.PresetPedantic,
	}
	var overrides map[string]rules.Severity
	partialRoots := true
	run := func(cached bool) (analysis.PackageResult, analysis.StatisticsSnapshot) {
		t.Helper()
		statistics := analysis.NewStatistics()
		options := analysis.RunOptions{
			Presets: defaultPresets,
			Overrides: overrides,
			SourceGoVersion: "go1.26",
			Statistics: statistics,
		}
		if cached {
			options.Cache = &analysis.PackageCacheOptions{
				Store: store,
				ToolVersion: "v0.1.0",
				BuildGoVersion: "go1.27",
				SourceGoVersion: "1.26",
				Configuration: cache.DigestOf([]byte("configuration")),
				FormatterMode: "glippy-v1",
				WholeRun: true,
				PartialRoots: partialRoots,
			}
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			options,
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				Tests: true,
				ModuleMode: analysis.ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: "linux",
				GOARCH: "amd64",
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return result, statistics.Snapshot()
	}
	same := func(name string, cached analysis.PackageResult) {
		t.Helper()
		uncached, _ := run(false)
		if !reflect.DeepEqual(cached.Files, uncached.Files) ||
			!reflect.DeepEqual(cached.LoadDiagnostics, uncached.LoadDiagnostics) ||
			!reflect.DeepEqual(cached.SourceProblems, uncached.SourceProblems) ||
			!reflect.DeepEqual(cached.DirectoryReads, uncached.DirectoryReads) ||
			!reflect.DeepEqual(cached.RootPackagePaths, uncached.RootPackagePaths) ||
			!reflect.DeepEqual(
				cached.DependencyPackagePaths,
				uncached.DependencyPackagePaths,
			) ||
			!reflect.DeepEqual(
				moduleSources(cached, root),
				moduleSources(uncached, root),
			) {
			t.Fatalf(
				"after %s a partial run differs from a full run:\n%#v\n%#v",
				name,
				cached.Files,
				uncached.Files,
			)
		}
	}
	first, _ := run(true)
	// b.Fail never returns, which a's findings know only through b's
	// effect facts, so the comparisons below cover facts across roots.
	reported := make(map[string]bool)
	for _, file := range first.Files {
		if strings.HasSuffix(file.Path, filepath.Join("a", "a.go")) {
			for _, diagnostic := range file.Diagnostics {
				reported[diagnostic.RuleID] = true
			}
		}
	}
	for _, rule := range []string{"unreachable-code", "printf-arguments"} {
		if !reported[rule] {
			t.Fatalf(
				"the fixture's a reports no %s finding from b's facts: %v",
				rule,
				reported,
			)
		}
	}
	// A cached run that loads every root again loads this many files.
	everyRootFiles := 0
	// Editing b reaches most roots, so that run loads every root; the
	// others load only what they reached, which a run of every root
	// before them measures.
	for _, edit := range
		[]struct {
			path string
			contents string
			partial bool
		}{
			{"b/b.go", bSource(2), false},
			{
				"c/c.go",
				"package c\n\n// Same compares a value with itself.\nfunc Same(value int) bool { return value == value || false }\n",
				true,
			},
			{"a/a.go", aSource(1), true},
			{
				"b/b_test.go",
				"package b\n\nimport \"testing\"\n\nfunc TestValue(t *testing.T) {\n\tif Value() != 1 {\n\t\tt.Error(\"value\")\n\t}\n}\n",
				true,
			},
			{"b/b.go", bSource(3), false},
		} {
		write(edit.path, edit.contents)
		backdate()
		cached, statistics := run(true)
		if !edit.partial {
			everyRootFiles = statistics.Files
		}
		if edit.partial && statistics.Files >= everyRootFiles {
			t.Fatalf(
				"after editing %s the run loaded %d files, a full run %d",
				edit.path,
				statistics.Files,
				everyRootFiles,
			)
		}
		same(edit.path, cached)
		// The unchanged run after it reads the whole-run entry the partial
		// run stored.
		again, againStatistics := run(true)
		if againStatistics.Cache.Hits == 0 || againStatistics.Cache.Misses != 0 {
			t.Fatalf(
				"after editing %s the next run missed the cache: %+v",
				edit.path,
				againStatistics.Cache,
			)
		}
		same(edit.path + " again", again)
	}
	// A partial load with a type error runs again in full.
	write(
		"c/c.go",
		"package c\n\n// Same compares a value with itself.\nfunc Same(value int) bool { return value == missing }\n",
	)
	backdate()
	broken, _ := run(true)
	same("a broken c", broken)
	// A rule that reads its imports' source or syntax loads only the
	// reached roots when its findings are tested not to change with the
	// root set, and every root otherwise; nil-flow, whose layer nilability
	// binds only the roots' models, and partial loading turned off load
	// every root.
	type mode struct {
		rule string
		partial bool
		everyRoot bool
	}
	modes := []mode{{"nil-flow", true, true}, {"", false, true}}
	for _, id := range registry.IDs() {
		metadata, _ := registry.Metadata(id)
		if metadata.ReadsImportSource || metadata.RequiresDependencySyntax {
			modes = append(
				modes,
				mode{
					metadata.ID,
					true,
					!analysis.PartialRootInvariant(metadata.ID),
				},
			)
		}
	}
	for _, mode := range modes {
		overrides, partialRoots = nil, mode.partial
		if mode.rule != "" {
			overrides = map[string]rules.Severity{mode.rule: rules.SeverityWarn}
		}
		name := cmp.Or(mode.rule, "partial off")
		write(
			"c/c.go",
			"package c\n\n// Same compares a value with itself.\nfunc Same(value int) bool { return value == value }\n",
		)
		backdate()
		run(true)
		write(
			"c/c.go",
			"package c\n\n// Same compares a value with itself.\nfunc Same(value int) bool { return value == value || true }\n",
		)
		backdate()
		cached, statistics := run(true)
		if mode.everyRoot != (statistics.Files >= everyRootFiles) {
			t.Fatalf(
				"%s: after editing c the run loaded %d files, a run of every root %d, want every root %t",
				name,
				statistics.Files,
				everyRootFiles,
				mode.everyRoot,
			)
		}
		same(name, cached)
	}
}

// TestRunPackagesKeepsEffectFactsAcrossGOPATHRoots covers a GOPATH run, whose
// packages belong to no module, so an unchanged root's facts reach the
// others only while it loads as a root: after an edit, the run still
// reports what a full run reports from those facts.
func TestRunPackagesKeepsEffectFactsAcrossGOPATHRoots(t *testing.T) {
	t.Parallel()

	gopath := t.TempDir()
	root := filepath.Join(gopath, "src", "example.com", "partial")
	write := func(path, contents string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-time.Hour)
		if err := filepath.WalkDir(
			gopath,
			func(path string, _ os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				return os.Chtimes(path, old, old)
			},
		);
			err != nil {
			t.Fatal(err)
		}
	}
	write(
		"b/b.go",
		"package b\n\nimport \"os\"\n\n// Fail never returns.\nfunc Fail() { os.Exit(1) }\n",
	)
	check := func(value int) string {
		return fmt.Sprintf(
			"package a\n\nimport \"example.com/partial/b\"\n\n// Check fails on a negative value.\n" +
				"func Check(value int) int {\n\tif value < 0 {\n\t\tb.Fail()\n\t\tvalue = %d\n\t}\n\treturn value\n}\n",
			value,
		)
	}
	write("a/a.go", check(0))
	write("c/c.go", "package c\n\n// C returns one.\nfunc C() int { return 1 }\n")
	write("d/d.go", "package d\n\n// D returns two.\nfunc D() int { return 2 }\n")
	registry, err := rulecatalog.NewRegistry()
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
	run := func(cached bool) analysis.PackageResult {
		t.Helper()
		options := analysis.RunOptions{
			Presets: []rules.Preset{rules.PresetCorrectness},
			SourceGoVersion: "go1.26",
		}
		if cached {
			options.Cache = &analysis.PackageCacheOptions{
				Store: store,
				ToolVersion: "v0.1.0",
				BuildGoVersion: "go1.27",
				SourceGoVersion: "1.26",
				Configuration: cache.DigestOf([]byte("configuration")),
				FormatterMode: "glippy-v1",
				WholeRun: true,
				PartialRoots: true,
			}
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			options,
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				ModuleMode: analysis.ModuleGOPATH,
				Env: append(
					os.Environ(),
					"GOPATH=" + gopath,
					"GOFLAGS=",
					"CGO_ENABLED=0",
					"GOENV=off",
				),
				GOOS: "linux",
				GOARCH: "amd64",
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	unreachable := func(result analysis.PackageResult) bool {
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				if diagnostic.RuleID == "unreachable-code" &&
					strings.HasSuffix(file.Path, filepath.Join("a", "a.go")) {
					return true
				}
			}
		}
		return false
	}
	if !unreachable(run(true)) {
		t.Fatal("a full run reports no unreachable code after b.Fail")
	}
	write("a/a.go", check(1))
	cached, uncached := run(true), run(false)
	if !unreachable(cached) || !reflect.DeepEqual(cached.Files, uncached.Files) {
		t.Fatalf(
			"after editing a the run differs from a full run:\n%#v\n%#v",
			cached.Files,
			uncached.Files,
		)
	}
}

// TestRunPackagesReadsGeneratedSourcesFromTheCurrentBuildCache covers a run
// whose build cache moved since the reused roots were stored: a test
// binary's generated main then lies in the new cache, and the run's
// sources name it there, as a full run's do, whether or not it loads only
// some roots.
func TestRunPackagesReadsGeneratedSourcesFromTheCurrentBuildCache(t *testing.T) {
	t.Parallel()

	for _, partial := range []bool{true, false} {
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
			old := time.Now().Add(-time.Hour)
			if err := filepath.WalkDir(
				root,
				func(path string, _ os.DirEntry, err error) error {
					if err != nil {
						return err
					}
					return os.Chtimes(path, old, old)
				},
			);
				err != nil {
				t.Fatal(err)
			}
		}
		write("go.mod", "module example.com/moved\n\ngo 1.26.0\n")
		write("a/a.go", "package a\n\n// A returns one.\nfunc A() int { return 1 }\n")
		write("b/b.go", "package b\n\n// B returns two.\nfunc B() int { return 2 }\n")
		write(
			"b/b_test.go",
			"package b\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {\n\tif B() != 2 {\n\t\tt.Fatal(\"b\")\n\t}\n}\n",
		)
		write("c/c.go", "package c\n\n// C returns three.\nfunc C() int { return 3 }\n")
		registry, err := rulecatalog.NewRegistry()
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
		var files int
		run := func(cached bool, buildCache string) analysis.PackageResult {
			t.Helper()
			statistics := analysis.NewStatistics()
			defer func() {
				files = statistics.Snapshot().Files
			}()
			options := analysis.RunOptions{
				Presets: []rules.Preset{rules.PresetCorrectness},
				SourceGoVersion: "go1.26",
				Statistics: statistics,
			}
			if cached {
				options.Cache = &analysis.PackageCacheOptions{
					Store: store,
					ToolVersion: "v0.1.0",
					BuildGoVersion: "go1.27",
					SourceGoVersion: "1.26",
					Configuration: cache.DigestOf([]byte("configuration")),
					FormatterMode: "glippy-v1",
					WholeRun: true,
					PartialRoots: partial,
				}
			}
			result, err := analysis.RunPackages(
				context.Background(),
				registry,
				options,
				analysis.PackageLoadOptions{
					Dir: root,
					Patterns: []string{"./..."},
					Tests: true,
					ModuleMode: analysis.ModuleReadonly,
					Env: append(
						os.Environ(),
						"CGO_ENABLED=0",
						"GOENV=off",
						"GOCACHE=" + buildCache,
					),
					GOOS: "linux",
					GOARCH: "amd64",
				},
			)
			if err != nil {
				t.Fatal(err)
			}
			return result
		}
		first, second := t.TempDir(), t.TempDir()
		// The old cache stays, as another session's would.
		run(true, first)
		write("a/a.go", "package a\n\n// A returns one.\nfunc A() int { return 1 + 0 }\n")
		cached := run(true, second)
		cachedFiles := files
		uncached := run(false, second)
		// With partial roots on, the edit of a loads less than a run of
		// every root.
		if partial && cachedFiles >= files {
			t.Fatalf("partial run loaded %d files, a full run %d", cachedFiles, files)
		}
		if !reflect.DeepEqual(cached.Files, uncached.Files) ||
			!reflect.DeepEqual(cached.Sources.Paths(), uncached.Sources.Paths()) {
			t.Fatalf(
				"partial %v: after the build cache moved the run differs from a full run:\n%v\n%v",
				partial,
				cached.Sources.Paths(),
				uncached.Sources.Paths(),
			)
		}
		for _, path := range cached.Sources.Paths() {
			if strings.HasPrefix(path, first) {
				t.Fatalf(
					"partial %v: the run kept %s from the old build cache",
					partial,
					path,
				)
			}
		}
	}
}

// partialFixture writes a module under root, backdated so the whole-run
// cache keys it, and returns a writer and a run of patterns, cached with
// partial roots as given or uncached, with its statistics.
func partialFixture(
	t *testing.T,
	files map[string]string,
	env []string,
	partial bool,
) (
	write func(path, contents string),
	run func(
		cached bool,
		patterns ...string,
	) (analysis.PackageResult, analysis.StatisticsSnapshot),
) {
	t.Helper()
	root := t.TempDir()
	write = func(path, contents string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-time.Hour)
		err := filepath.WalkDir(
			root,
			func(path string, _ os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				return os.Chtimes(path, old, old)
			},
		)
		if err != nil {
			t.Fatal(err)
		}
	}
	for path, contents := range files {
		write(path, contents)
	}
	registry, err := rulecatalog.NewRegistry()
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
	run = func(
		cached bool,
		patterns ...string,
	) (analysis.PackageResult, analysis.StatisticsSnapshot) {
		t.Helper()
		statistics := analysis.NewStatistics()
		options := analysis.RunOptions{
			Presets: []rules.Preset{rules.PresetCorrectness, rules.PresetSuspicious},
			SourceGoVersion: "go1.26",
			Statistics: statistics,
		}
		if cached {
			options.Cache = &analysis.PackageCacheOptions{
				Store: store,
				ToolVersion: "v0.1.0",
				BuildGoVersion: "go1.27",
				SourceGoVersion: "1.26",
				Configuration: cache.DigestOf([]byte("configuration")),
				FormatterMode: "glippy-v1",
				CGOEnabled: slices.Contains(env, "CGO_ENABLED=1"),
				WholeRun: true,
				PartialRoots: partial,
			}
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			options,
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: patterns,
				Tests: true,
				ModuleMode: analysis.ModuleReadonly,
				Env: append(os.Environ(), env...),
				GOOS: runtime.GOOS,
				GOARCH: runtime.GOARCH,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return result, statistics.Snapshot()
	}
	return write, run
}

// samePartialResult fails when a cached run differs from an uncached one.
func samePartialResult(t *testing.T, name string, cached, uncached analysis.PackageResult) {
	t.Helper()
	if !reflect.DeepEqual(cached.Files, uncached.Files) ||
		!reflect.DeepEqual(cached.LoadDiagnostics, uncached.LoadDiagnostics) ||
		!reflect.DeepEqual(cached.RootPackagePaths, uncached.RootPackagePaths) ||
		!reflect.DeepEqual(cached.Sources.Paths(), uncached.Sources.Paths()) {
		t.Fatalf(
			"%s: the cached run differs from a full run:\n%#v\n%#v",
			name,
			cached,
			uncached,
		)
	}
}

// TestRunPackagesWithPartialRootsReusesEveryRoot covers a run that misses
// the whole-run cache but finds every root group, as one naming the same
// roots by other patterns does: with partial roots on it has no root to
// load partially, so it loads every root and reuses them all.
func TestRunPackagesWithPartialRootsReusesEveryRoot(t *testing.T) {
	t.Parallel()

	_, run := partialFixture(
		t,
		map[string]string{
			"go.mod": "module example.com/every\n\ngo 1.26.0\n",
			"a/a.go": "package a\n\n// Same compares a value with itself.\nfunc Same(value int) bool { return value == value }\n",
			"b/b.go": "package b\n\nimport \"example.com/every/a\"\n\n// Use uses a.\nfunc Use() bool { return a.Same(1) }\n",
		},
		[]string{"CGO_ENABLED=0", "GOENV=off"},
		true,
	)
	run(true, "./...")
	cached, statistics := run(true, "./a", "./b")
	// Only the whole-run lookup misses; every root group and package hits.
	if statistics.Cache.Hits == 0 || statistics.Cache.Misses != 1 {
		t.Fatalf("the run did not reuse every root: %+v", statistics.Cache)
	}
	uncached, _ := run(false, "./a", "./b")
	samePartialResult(t, "every root reused", cached, uncached)
}

// TestRunPackagesWithPartialRootsLoadsEveryRootBesideACgoRoot covers a
// module with a cgo root, whose load reports a cgo boundary no root group
// stores: an edit to another root loads every root, so the boundary stays
// in the result.
func TestRunPackagesWithPartialRootsLoadsEveryRootBesideACgoRoot(t *testing.T) {
	t.Parallel()

	compiler, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(compiler))
	if len(fields) == 0 {
		t.Skip("the go command has no C compiler")
	}
	if _, err := exec.LookPath(fields[0]); err != nil {
		t.Skip("cgo needs the go command's C compiler")
	}
	files := map[string]string{
		"go.mod": "module example.com/cgopartial\n\ngo 1.26.0\n",
		"native/native.go": "package native\n\n// int answer(void) { return 42; }\nimport \"C\"\n\n// Answer answers.\nfunc Answer() int { return int(C.answer()) }\n",
		"native/plain.go": "package native\n\n// G does nothing.\nfunc G() {}\n",
		"b/b.go": "package b\n\n// F does nothing.\nfunc F() {}\n",
		"c/c.go": "package c\n\n// F does nothing.\nfunc F() {}\n",
	}
	env := []string{"CGO_ENABLED=1", "GOENV=off"}
	// An edit of b with partial roots off loads every root.
	edit := func(
		partial bool,
	) (
		analysis.PackageResult,
		analysis.StatisticsSnapshot,
		func(bool, ...string) (analysis.PackageResult, analysis.StatisticsSnapshot),
	) {
		t.Helper()
		write, run := partialFixture(t, maps.Clone(files), env, partial)
		run(true, "./...")
		write("b/b.go", "package b\n\n// F does something.\nfunc F() { _ = 1 }\n")
		cached, statistics := run(true, "./...")
		return cached, statistics, run
	}
	_, everyRoot, _ := edit(false)
	// Without cgo the same edit loads only what it reached, so the cgo
	// root is what keeps this run loading every root.
	plain := files["native/native.go"]
	files["native/native.go"] = "package native\n\n// Answer answers.\nfunc Answer() int { return 42 }\n"
	_, withoutCgo, _ := edit(true)
	files["native/native.go"] = plain
	if withoutCgo.Files >= everyRoot.Files {
		t.Fatalf(
			"without cgo the edit loaded %d files, a run of every root %d",
			withoutCgo.Files,
			everyRoot.Files,
		)
	}
	cached, statistics, run := edit(true)
	if statistics.Files != everyRoot.Files {
		t.Fatalf(
			"the edit loaded %d files, a run of every root %d",
			statistics.Files,
			everyRoot.Files,
		)
	}
	boundary := false
	for _, diagnostic := range cached.LoadDiagnostics {
		boundary = boundary || diagnostic.IsCgoBoundary()
	}
	if !boundary {
		t.Fatalf("the run lost the cgo boundary: %#v", cached.LoadDiagnostics)
	}
	uncached, _ := run(false, "./...")
	samePartialResult(t, "beside a cgo root", cached, uncached)
}

// TestRunPackagesWithPartialRootsLoadsEveryRootForPackagePatterns covers a
// run named by import path rather than by directory: a pattern may select
// test variants a directory pattern would not, so an edit loads every root
// and matches a full run.
func TestRunPackagesWithPartialRootsLoadsEveryRootForPackagePatterns(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"go.mod": "module example.com/named\n\ngo 1.26.0\n",
		"a/a.go": "package a\n\n// A returns one.\nfunc A() int { return 1 }\n",
		"b/b.go": "package b\n\n// B returns two.\nfunc B() int { return 2 }\n",
		"b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {}\n",
	}
	edit := func(
		partial bool,
		patterns ...string,
	) (analysis.PackageResult, analysis.StatisticsSnapshot, analysis.PackageResult) {
		t.Helper()
		write, run := partialFixture(
			t,
			maps.Clone(files),
			[]string{"CGO_ENABLED=0", "GOENV=off"},
			partial,
		)
		run(true, patterns...)
		write("a/a.go", "package a\n\n// A returns one.\nfunc A() int { return 1 + 0 }\n")
		cached, statistics := run(true, patterns...)
		uncached, _ := run(false, patterns...)
		return cached, statistics, uncached
	}
	// The same edit under a directory pattern loads only a.
	_, everyRoot, _ := edit(false, "./...")
	_, directory, _ := edit(true, "./...")
	if directory.Files >= everyRoot.Files {
		t.Fatalf(
			"a directory pattern loaded %d files, a run of every root %d",
			directory.Files,
			everyRoot.Files,
		)
	}
	cached, statistics, uncached := edit(true, "example.com/named/...")
	if statistics.Files < everyRoot.Files {
		t.Fatalf(
			"a package pattern loaded %d files, a run of every root %d",
			statistics.Files,
			everyRoot.Files,
		)
	}
	samePartialResult(t, "a package pattern", cached, uncached)
}
