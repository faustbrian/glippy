package rulecatalog_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// importedIgnoreFixture declares enums whose //exhaustive:ignore doc
// comments live in a dependency, on a member, a type, an alias and a whole
// type group, and in a package use reaches only through mid. Near misses
// are a directive that is not a doc comment, a block comment, a directive on
// a neighboring type, and a directive in a file the build excludes.
var importedIgnoreFixture = map[string]string{
	"go.mod": "module example.com/enum\n\ngo 1.25.0\n",
	"dep/dep.go": `package dep

type (
	//exhaustive:ignore
	Ignored int
	Neighbor int
)

const (
	IgnoredA Ignored = 0
	NeighborA Neighbor = 0
)

type Members int

const (
	MembersA Members = iota
	//exhaustive:ignore
	MembersB
)

//exhaustive:ignore
const MembersC Members = 2

type Trailing int //exhaustive:ignore

const TrailingA Trailing = 0

//exhaustive:ignore

type Detached int

const DetachedA Detached = 0

func local() {
	//exhaustive:ignore
	type Neighbor int
	//exhaustive:ignore
	const MembersA = 0
}

type Mode int

//exhaustive:ignore
type M2 = Mode

const ModeA M2 = 0

const ModeB Mode = 1

/*exhaustive:ignore*/
type Block int

const BlockA Block = 0

//exhaustive:ignore
type (
	GroupA int
	GroupB int
)

const (
	GroupAOne GroupA = 0
	GroupBOne GroupB = 0
)
`,
	"deep/deep.go": `package deep

//exhaustive:ignore
type Deep int

const DeepA Deep = 0

type Kept int

const KeptA Kept = 0
`,
	"mid/mid.go": `package mid

import "example.com/enum/deep"

func Deep() deep.Deep { return deep.DeepA }

func Kept() deep.Kept { return deep.KeptA }
`,
	"use/more.go": `package use

import (
	"example.com/enum/dep"
	"example.com/enum/mid"
)

func more(mode dep.Mode, block dep.Block, a dep.GroupA, b dep.GroupB) {
	switch mode {
	}
	switch block {
	}
	switch a {
	}
	switch b {
	}
	switch mid.Deep() {
	}
	switch mid.Kept() {
	}
}
`,
	"off/off.go": "//go:build !never\n\npackage off\n\ntype Mode int\n\nconst ModeA Mode = 0\n",
	"off/off_never.go": "//go:build never\n\npackage off\n\n//exhaustive:ignore\ntype Mode int\n\nconst ModeA Mode = 0\n",
	"use/use.go": `package use

import (
	"example.com/enum/dep"
	"example.com/enum/off"
)

func check(
	ignored dep.Ignored,
	neighbor dep.Neighbor,
	members dep.Members,
	trailing dep.Trailing,
	detached dep.Detached,
	mode off.Mode,
) {
	switch ignored {
	}
	switch neighbor {
	}
	switch members {
	case dep.MembersA:
	}
	switch members {
	}
	switch trailing {
	}
	switch detached {
	}
	switch mode {
	}
}

var (
	ignoredTable = map[dep.Ignored]int{0: 1}
	neighborTable = map[dep.Neighbor]int{1: 1}
	membersTable = map[dep.Members]int{dep.MembersA: 1}
	modeTable = map[off.Mode]int{1: 1}
)
`,
}

func TestMissingEnumRulesHonorImportedDeclarationDirectives(t *testing.T) {
	t.Parallel()

	switches := []string{
		"use/more.go:9: missing-cases: missing cases in switch of type dep.Mode: dep.ModeB",
		"use/more.go:11: missing-cases: missing cases in switch of type dep.Block: dep.BlockA",
		"use/use.go:18: missing-cases: missing cases in switch of type dep.Neighbor: dep.NeighborA",
		"use/use.go:23: missing-cases: missing cases in switch of type dep.Members: dep.MembersA",
		"use/use.go:25: missing-cases: missing cases in switch of type dep.Trailing: dep.TrailingA",
		"use/use.go:27: missing-cases: missing cases in switch of type dep.Detached: dep.DetachedA",
		"use/use.go:29: missing-cases: missing cases in switch of type off.Mode: off.ModeA",
	}
	maps := []string{
		"use/use.go:35: missing-keys: missing keys in map of key type dep.Neighbor: dep.NeighborA",
		"use/use.go:37: missing-keys: missing keys in map of key type off.Mode: off.ModeA",
	}
	root := writeEnumModule(t, importedIgnoreFixture)
	for _, test := range
		[]struct {
			rule string
			want []string
		}{
			{rule: "missing-enum-switch-case", want: switches},
			{rule: "missing-enum-map-key", want: maps},
		} {
		// "./use" reads dep's facts from the dependency fact waves and
		// "./..." from dep analyzed as a root.
		for _, pattern := range []string{"./use", "./..."} {
			want := test.want
			if pattern == "./..." && test.rule == "missing-enum-switch-case" {
				// Only a root load gives deep's whole scope; through mid's
				// export data deep.KeptA is unknown, so deep.Kept is not
				// an enum there. With deep's members known, the ignored
				// deep.Deep stays unreported.
				want = append(
					[]string{
						want[0],
						want[1],
						"use/more.go:19: missing-cases: missing cases in switch of type deep.Kept: deep.KeptA",
					},
					want[2:]...,
				)
			}
			got, _ := runEnumRuleIn(t, root, test.rule, pattern, enumRun{})
			if !reflect.DeepEqual(got, want) {
				t.Errorf(
					"%s %s diagnostics:\n%s\nwant:\n%s",
					test.rule,
					pattern,
					strings.Join(got, "\n"),
					strings.Join(want, "\n"),
				)
			}
		}
	}
}

func TestMissingEnumSwitchCaseRestoresImportedDirectivesFromTheFactCache(t *testing.T) {
	t.Parallel()

	fixture := map[string]string{
		"second/second.go": strings.Replace(
			importedIgnoreFixture["use/use.go"],
			"package use",
			"package second",
			1,
		),
	}
	for path, content := range importedIgnoreFixture {
		fixture[path] = content
	}
	root := writeEnumModule(t, fixture)
	options := enumCacheOptions(t)
	// The second run selects another root, so its only cache hits are
	// the restored facts of dep and deep, which it does not load; only
	// the roots' sources are observable, so that is all it can show.
	for run, pattern := range []string{"./use", "./second"} {
		statistics := analysis.NewStatistics()
		got, sources := runEnumRuleIn(
			t,
			root,
			"missing-enum-switch-case",
			pattern,
			enumRun{cache: options, statistics: statistics},
		)
		snapshot := statistics.Snapshot()
		if len(got) != 7 - 2 * run ||
			len(sources) != 2 - run ||
			strings.Contains(strings.Join(got, "\n"), "dep.Ignored") ||
			strings.Contains(strings.Join(got, "\n"), "dep.MembersB") ||
			(run == 1 &&
				(snapshot.Cache.Hits == 0 || snapshot.Cache.Invalidations != 0)) {
			t.Fatalf(
				"run %d diagnostics = %q, sources = %q, cache = %#v",
				run,
				got,
				sources,
				snapshot.Cache,
			)
		}
	}
}

func TestMissingEnumSwitchCaseRereadsAChangedDirective(t *testing.T) {
	t.Parallel()

	root := writeEnumModule(t, importedIgnoreFixture)
	options := enumCacheOptions(t)
	dep := filepath.Join(root, "dep", "dep.go")
	directive := "\t//exhaustive:ignore\n\tIgnored int"
	finding := "use/use.go:16: missing-cases: missing cases in switch of type dep.Ignored: dep.IgnoredA"
	// Only the comment changes, so the type information stays the same.
	for run, replacement := range []string{directive, "\tIgnored int", directive} {
		content := strings.Replace(
			importedIgnoreFixture["dep/dep.go"],
			directive,
			replacement,
			1,
		)
		writeFixture(t, dep, content)
		backdateEnumModule(t, root, run + 1)
		got, _ := runEnumRuleIn(
			t,
			root,
			"missing-enum-switch-case",
			"./use",
			enumRun{cache: options},
		)
		if slices.Contains(got, finding) != (run == 1) {
			t.Fatalf("run %d diagnostics = %q", run, got)
		}
	}
}

func TestMissingEnumSwitchCaseReadsTestVariantDirectives(t *testing.T) {
	t.Parallel()

	root := writeEnumModule(
		t,
		map[string]string{
			"go.mod": "module example.com/enum\n\ngo 1.25.0\n",
			"tv/tv.go": "package tv\n\ntype Plain int\n\nconst PlainA Plain = 0\n",
			"tv/export_test.go": "package tv\n\n//exhaustive:ignore\ntype TestOnly int\n\nconst TestOnlyA TestOnly = 0\n",
			"tv/tv_ext_test.go": "package tv_test\n\nimport \"example.com/enum/tv\"\n\nfunc check(only tv.TestOnly, plain tv.Plain) {\n\tswitch only {\n\t}\n\tswitch plain {\n\t}\n}\n",
		},
	)
	got, _ := runEnumRuleIn(t, root, "missing-enum-switch-case", "./tv", enumRun{tests: true})
	want := []string{
		"tv/tv_ext_test.go:8: missing-cases: missing cases in switch of type tv.Plain: tv.PlainA",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("test variant diagnostics = %q", got)
	}
}

func TestMissingEnumRulesGiveNoHelpLink(t *testing.T) {
	t.Parallel()

	root := writeEnumModule(t, importedIgnoreFixture)
	for _, rule := range []string{"missing-enum-switch-case", "missing-enum-map-key"} {
		var helps []string
		_, _ = runEnumRuleIn(t, root, rule, "./use", enumRun{helps: &helps})
		if len(helps) == 0 ||
			slices.ContainsFunc(
				helps,
				func(help string) bool {
					return help != ""
				},
			) {
			t.Fatalf("%s helps = %q", rule, helps)
		}
	}
}

// writeEnumModule writes a module whose files predate the run, since the
// fact cache refuses sources changed within its stamp grace.
func writeEnumModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for path, content := range files {
		writeFixture(t, filepath.Join(root, filepath.FromSlash(path)), content)
	}
	backdateEnumModule(t, root, 1)
	return root
}

// backdateEnumModule sets every file's times hours before now; a larger
// age gives a rewritten file a stamp distinct from its earlier one.
func backdateEnumModule(t *testing.T, root string, age int) {
	t.Helper()
	old := time.Now().Add(-time.Duration(age) * time.Hour)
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

func enumCacheOptions(t *testing.T) *analysis.PackageCacheOptions {
	t.Helper()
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
	return &analysis.PackageCacheOptions{
		Store: store,
		ToolVersion: "v0.1.0",
		BuildGoVersion: runtime.Version(),
		SourceGoVersion: "1.25",
		Configuration: cache.DigestOf([]byte("configuration")),
		FormatterMode: "glippy-v1",
	}
}

// enumRun holds the optional settings of one runEnumRuleIn analysis.
type enumRun struct {
	cache *analysis.PackageCacheOptions
	statistics *analysis.Statistics
	tests bool
	helps *[]string
}

// runEnumRuleIn analyzes the pattern in a written module and renders each
// diagnostic as "path:line: key: message" in reporting order, with the
// loaded source paths.
func runEnumRuleIn(
	t *testing.T,
	root string,
	ruleID string,
	pattern string,
	settings enumRun,
) ([]string, []string) {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	loadOptions := analysis.PackageLoadOptions{
		Dir: root,
		Patterns: []string{pattern},
		ModuleMode: analysis.ModuleReadonly,
		Tests: settings.tests,
	}
	if settings.cache != nil {
		loadOptions.Env = append(os.Environ(), "CGO_ENABLED=0", "GOENV=off")
		loadOptions.GOOS = runtime.GOOS
		loadOptions.GOARCH = runtime.GOARCH
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			RuleOptions: map[string]rules.OptionSet{ruleID: rules.NewOptionSet(nil)},
			SourceGoVersion: "go1.25",
			Cache: settings.cache,
			Statistics: settings.statistics,
		},
		loadOptions,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("load diagnostics = %#v", result.LoadDiagnostics)
	}
	got := []string{}
	for _, file := range result.Files {
		relative, err := filepath.Rel(root, file.Path)
		if err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(file.Path)
		if err != nil {
			t.Fatal(err)
		}
		for _, diagnostic := range file.Diagnostics {
			line := strings.Count(string(content[:diagnostic.Range.Start]), "\n") + 1
			got = append(
				got,
				fmt.Sprintf(
					"%s:%d: %s: %s",
					filepath.ToSlash(relative),
					line,
					diagnostic.MessageKey,
					diagnostic.Message,
				),
			)
			if settings.helps != nil {
				*settings.helps = append(*settings.helps, diagnostic.Help)
			}
		}
	}
	return got, result.Sources.Paths()
}
