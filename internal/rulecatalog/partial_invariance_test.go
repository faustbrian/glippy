package rulecatalog_test

import (
	"strings"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"runtime"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestPartialRootInvariantRulesReportAsInAFullRun covers each rule that
// reads its imports' source or dependency syntax and is allowed in a
// partial load, and project contracts: dep is a root whose source or
// declarations the rule reads when it analyzes user. After an edit of
// user, a cached run with partial roots on loads only user, dep loads as
// a dependency without its tests, and the findings equal an uncached run
// of every root.
func TestPartialRootInvariantRulesReportAsInAFullRun(t *testing.T) {
	t.Parallel()

	cases := []struct {
		rule string
		dep string
		user func(int) string
		contract string
		// depEdit, when set, replaces dep after the user edit: a run
		// must then analyze user again although user did not change.
		depEdit string
		// alsoReports names another rule the full run must report.
		alsoReports string
	}{
		{
			rule: "callee-drops-context",
			dep: "package dep\n\nimport \"context\"\n\n// Work starts its own context.\nfunc Work() { _ = context.Background() }\n",
			user: func(edit int) string {
				return "package user\n\nimport (\n\t\"context\"\n\n\t\"example.com/invariant/dep\"\n)\n\n" +
					"// Handle drops ctx.\nfunc Handle(ctx context.Context) {\n\t_ = ctx\n\tdep.Work()\n\t_ = " +
					itoa(edit) +
					"\n}\n"
			},
		},
		{
			rule: "deprecated-identifier-use",
			dep: "package dep\n\nimport \"os\"\n\n// Old is old.\n//\n// Deprecated: use New.\nfunc Old() {}\n\n// New is new.\nfunc New() {}\n\n// Exit exits.\nfunc Exit() { os.Exit(1) }\n",
			user: func(edit int) string {
				return "package user\n\nimport \"example.com/invariant/dep\"\n\n// Use uses Old.\nfunc Use() {\n\tdep.Old()\n\t_ = " +
					itoa(edit) +
					"\n}\n\n// Stop exits first.\nfunc Stop() {\n\tdep.Exit()\n\tprintln(" +
					itoa(edit) +
					")\n}\n"
			},
			// With dependency syntax, dep's effect facts come from the
			// main load, and Stop's unreachable line needs them.
			alsoReports: "unreachable-code",
		},
		{
			rule: "odd-pair-argument",
			dep: "package dep\n\n// Pairs needs pairs.\nfunc Pairs(values ...string) {\n\tif len(values)%2 != 0 {\n\t\tpanic(\"odd\")\n\t}\n}\n",
			user: func(edit int) string {
				return "package user\n\nimport \"example.com/invariant/dep\"\n\n// Use passes one value.\nfunc Use() {\n\tdep.Pairs(\"a\")\n\t_ = " +
					itoa(edit) +
					"\n}\n"
			},
		},
		{
			rule: "missing-enum-map-key",
			dep: "package dep\n\n// Color is a color.\ntype Color int\n\n// Red, Green and Blue are colors.\nconst Red, Green, Blue Color = 0, 1, 2\n\n// Mode is a mode.\n//\n//exhaustive:ignore\ntype Mode int\n\n// On and Off are modes.\nconst On, Off Mode = 0, 1\n\n// Size is a size.\ntype Size int\n\n// Small is small.\nconst Small Size = 0\n\n//exhaustive:ignore\nconst Large Size = 1\n",
			depEdit: enumDepWithoutModeIgnore,
			user: func(edit int) string {
				return "package user\n\nimport \"example.com/invariant/dep\"\n\n// Names misses Green and Blue.\nvar Names = map[dep.Color]string{dep.Red: \"red\"}\n\n// Modes is ignored.\nvar Modes = map[dep.Mode]string{dep.On: \"on\"}\n\n// Sizes ignores Large.\nvar Sizes = map[dep.Size]string{dep.Small: \"s\"}\n\nvar _ = " +
					itoa(edit) +
					"\n"
			},
		},
		{
			rule: "missing-enum-switch-case",
			dep: "package dep\n\n// Color is a color.\ntype Color int\n\n// Red, Green and Blue are colors.\nconst Red, Green, Blue Color = 0, 1, 2\n\n// Mode is a mode.\n//\n//exhaustive:ignore\ntype Mode int\n\n// On and Off are modes.\nconst On, Off Mode = 0, 1\n\n// Size is a size.\ntype Size int\n\n// Small is small.\nconst Small Size = 0\n\n//exhaustive:ignore\nconst Large Size = 1\n",
			depEdit: enumDepWithoutModeIgnore,
			user: func(edit int) string {
				return "package user\n\nimport \"example.com/invariant/dep\"\n\n// Name misses Green and Blue.\nfunc Name(c dep.Color) string {\n\t_ = " +
					itoa(edit) +
					"\n\tswitch c {\n\tcase dep.Red:\n\t\treturn \"red\"\n\t}\n\treturn \"\"\n}\n\n// Mode is ignored.\nfunc Mode(m dep.Mode) {\n\tswitch m {\n\tcase dep.On:\n\t}\n}\n\n// Size ignores Large.\nfunc Size(s dep.Size) {\n\tswitch s {\n\tcase dep.Small:\n\t}\n}\n"
			},
		},
		{
			rule: "unreachable-code",
			dep: "package dep\n\n// Stop stops.\n//\n//go:noinline\nfunc Stop() {}\n",
			user: func(edit int) string {
				return "package user\n\nimport \"example.com/invariant/dep\"\n\n// Use stops first.\nfunc Use() {\n\tdep.Stop()\n\tprintln(" +
					itoa(edit) +
					")\n}\n"
			},
			contract: "version = 1\n[[functions]]\nsymbol = \"example.com/invariant/dep.Stop\"\nnoreturn = true\n",
		},
	}
	// Every rule the partial-load list lifts has a case here, and declares
	// what the list lifts; the contract case's rule needs neither.
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var tested []string
	for _, test := range cases {
		if test.contract != "" {
			continue
		}
		tested = append(tested, test.rule)
		metadata, _ := registry.Metadata(test.rule)
		if !metadata.ReadsImportSource && !metadata.RequiresDependencySyntax {
			t.Errorf("%s reads neither import source nor dependency syntax", test.rule)
		}
	}
	slices.Sort(tested)
	if want := analysis.PartialRootInvariantRules(); !slices.Equal(tested, want) {
		t.Errorf("the cases test %q, the partial-load list lifts %q", tested, want)
	}
	for _, test := range cases {
		t.Run(
			test.rule,
			func(t *testing.T) {
				t.Parallel()
				assertPartialInvariance(
					t,
					test.rule,
					test.dep,
					test.user,
					test.contract,
					test.depEdit,
					test.alsoReports,
				)
			},
		)
	}
}

// enumDepWithoutModeIgnore is the enum fixtures' dep with the directive
// that ignores Mode removed, which only dep's source text shows.
const enumDepWithoutModeIgnore = "package dep\n\n// Color is a color.\ntype Color int\n\n// Red, Green and Blue are colors.\nconst Red, Green, Blue Color = 0, 1, 2\n\n// Mode is a mode.\ntype Mode int\n\n// On and Off are modes.\nconst On, Off Mode = 0, 1\n\n// Size is a size.\ntype Size int\n\n// Small is small.\nconst Small Size = 0\n\n//exhaustive:ignore\nconst Large Size = 1\n"

func itoa(value int) string {
	return string(rune('0' + value))
}

func assertPartialInvariance(
	t *testing.T,
	rule, dep string,
	user func(int) string,
	contract, depEdit, alsoReports string,
) {
	t.Helper()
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
	write("go.mod", "module example.com/invariant\n\ngo 1.26.0\n")
	write("dep/dep.go", dep)
	// A partial load leaves out the tests of the roots it does not load, so
	// dep's test shows that the edit loaded only user.
	write(
		"dep/dep_test.go",
		"package dep\n\nimport \"testing\"\n\nfunc TestDep(t *testing.T) {}\n",
	)
	write("user/user.go", user(1))
	var set contracts.Set
	if contract != "" {
		var err error
		set, err = contracts.ParseFiles(
			[]contracts.File{{Path: "contracts.toml", Bytes: []byte(contract)}},
		)
		if err != nil {
			t.Fatal(err)
		}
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
	run := func(cached bool) (analysis.PackageResult, analysis.StatisticsSnapshot) {
		t.Helper()
		statistics := analysis.NewStatistics()
		options := analysis.RunOptions{
			// The correctness preset's effect-fact rules make the run derive
			// effect layers too.
			Presets: []rules.Preset{rules.PresetCorrectness},
			Overrides: map[string]rules.Severity{rule: rules.SeverityWarn},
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
				Tests: true,
				ModuleMode: analysis.ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: runtime.GOOS,
				GOARCH: runtime.GOARCH,
				Contracts: set,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return result, statistics.Snapshot()
	}
	run(true)
	write("user/user.go", user(2))
	reported := assertPartialMatchesFull(t, rule, alsoReports, root, run, true)
	if depEdit == "" {
		return
	}
	// The directive edit leaves dep's types as they were, so only a key
	// that covers dep's source makes user miss.
	write("dep/dep.go", depEdit)
	if again := assertPartialMatchesFull(t, rule, "", root, run, false); again == reported {
		t.Fatalf(
			"user still reports %d %s findings after dep's directive edit",
			again,
			rule,
		)
	}
}

// assertPartialMatchesFull runs the edited module with partial roots and
// without a cache, requires the partial run to match the full run, and to
// load less when loadsLess is set, and returns the full run's findings of
// the rule; the full run must also report alsoReports, when set.
func assertPartialMatchesFull(
	t *testing.T,
	rule, alsoReports, root string,
	run func(bool) (analysis.PackageResult, analysis.StatisticsSnapshot),
	loadsLess bool,
) int {
	t.Helper()
	partial, statistics := run(true)
	full, fullStatistics := run(false)
	if loadsLess && statistics.Files >= fullStatistics.Files {
		t.Fatalf(
			"the edit loaded %d files, a run of every root %d",
			statistics.Files,
			fullStatistics.Files,
		)
	}
	count := func(id string) int {
		reported := 0
		for _, file := range full.Files {
			for _, diagnostic := range file.Diagnostics {
				if diagnostic.RuleID == id {
					reported++
				}
			}
		}
		return reported
	}
	reported := count(rule)
	if reported == 0 {
		t.Fatalf("the fixture's user reports no %s finding", rule)
	}
	if alsoReports != "" && count(alsoReports) == 0 {
		t.Fatalf("the fixture's user reports no %s finding", alsoReports)
	}
	if !reflect.DeepEqual(partial.Files, full.Files) ||
		!reflect.DeepEqual(partial.LoadDiagnostics, full.LoadDiagnostics) ||
		!reflect.DeepEqual(partial.RootPackagePaths, full.RootPackagePaths) ||
		!reflect.DeepEqual(partial.DependencyPackagePaths, full.DependencyPackagePaths) ||
		!reflect.DeepEqual(moduleSources(partial, root), moduleSources(full, root)) {
		t.Fatalf(
			"the partial run differs from a full run: %v and %v sources\n%#v\n%#v",
			moduleSources(partial, root),
			moduleSources(full, root),
			partial.Files,
			full.Files,
		)
	}
	return reported
}

// moduleSources returns the sources under the module root. With dependency
// syntax a run also holds the sources of every dependency it loaded, and a
// partial run does not load those only an unchanged root's tests reach; no
// finding, fix or cached entry of the run's roots reads them.
func moduleSources(result analysis.PackageResult, root string) []string {
	var paths []string
	for _, path := range result.Sources.Paths() {
		if strings.HasPrefix(path, root + string(filepath.Separator)) {
			paths = append(paths, path)
		}
	}
	return paths
}
