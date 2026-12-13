package rulecatalog_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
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

type M3 = Mode

const ModeC M3 = 2

//exhaustive:ignore
type M4 = Mode

type M5 = M4

const ModeD M5 = 3

// An alias of an ignored alias is ignored here as in importers.
func localMode(mode Mode) {
	switch mode {
	case ModeB, ModeC:
	}
}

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

	const switchCase, mapKey = "missing-enum-switch-case", "missing-enum-map-key"
	cases := "missing-cases: missing cases in switch of type "
	switches := []string{
		"use/more.go:9: " + cases + "dep.Mode: dep.ModeB, dep.ModeC",
		"use/more.go:11: " + cases + "dep.Block: dep.BlockA",
		"use/more.go:19: " + cases + "deep.Kept: deep.KeptA",
		"use/use.go:18: " + cases + "dep.Neighbor: dep.NeighborA",
		"use/use.go:23: " + cases + "dep.Members: dep.MembersA",
		"use/use.go:25: " + cases + "dep.Trailing: dep.TrailingA",
		"use/use.go:27: " + cases + "dep.Detached: dep.DetachedA",
		"use/use.go:29: " + cases + "off.Mode: off.ModeA",
	}
	// deep's members come from its sources whether or not it is a root,
	// so deep.Kept is checked through mid's export data too, while the
	// ignored deep.Deep stays unreported (DEVELOP-7412).
	maps := []string{
		"use/use.go:35: missing-keys: missing keys in map of key type dep.Neighbor: dep.NeighborA",
		"use/use.go:37: missing-keys: missing keys in map of key type off.Mode: off.ModeA",
	}
	root := writeEnumModule(t, importedIgnoreFixture)
	for _, test := range
		[]struct {
			rule, pattern string
			want []string
		}{
			{switchCase, "./use", switches},
			{switchCase, "./...", switches},
			{mapKey, "./use", maps},
			{mapKey, "./...", maps},
		} {
		var helps []string
		got := runEnumRuleIn(t, root, test.rule, test.pattern, enumRun{helps: &helps})
		if !reflect.DeepEqual(got, test.want) || strings.Join(helps, "") != "" {
			t.Errorf(
				"%s %s diagnostics = %q, helps = %q",
				test.rule,
				test.pattern,
				got,
				helps,
			)
		}
	}
}

// TestMissingEnumSwitchCaseCachesImportedDirectives restores a run from the
// cache without running the rule, then changes only the directive's text,
// so every position and type stays the same and only dep's compiled file
// differs, and back again; each change flips the finding.
func TestMissingEnumSwitchCaseCachesImportedDirectives(t *testing.T) {
	t.Parallel()

	root := writeEnumModule(t, importedIgnoreFixture)
	options := enumCacheOptions(t)
	directive := "\t//exhaustive:ignore\n\tIgnored int"
	finding := "use/use.go:16: missing-cases: missing cases in switch of type dep.Ignored: dep.IgnoredA"
	var first []string
	for run, replacement := range
		[]string{directive, directive, "\t//exhaustive:keeps\n\tIgnored int", directive} {
		if run > 1 {
			writeFixture(
				t,
				filepath.Join(root, "dep", "dep.go"),
				strings.Replace(
					importedIgnoreFixture["dep/dep.go"],
					directive,
					replacement,
					1,
				),
			)
			backdateEnumModule(t, root, run)
		}
		statistics := analysis.NewStatistics()
		got := runEnumRuleIn(
			t,
			root,
			"missing-enum-switch-case",
			"./use",
			enumRun{cache: options, statistics: statistics},
		)
		snapshot := statistics.Snapshot()
		if run == 0 {
			first = got
		}
		wantCount := 8
		if run == 2 {
			wantCount = 9
		}
		if slices.Contains(got, finding) != (run == 2) ||
			len(got) != wantCount ||
			run == 1 &&
				(!reflect.DeepEqual(got, first) ||
					snapshot.Cache.Hits == 0 ||
					snapshot.Cache.Hits != snapshot.Cache.Lookups ||
					len(snapshot.Rules) != 0) {
			t.Fatalf("run %d diagnostics = %q, snapshot = %#v", run, got, snapshot)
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
	got := runEnumRuleIn(t, root, "missing-enum-switch-case", "./tv", enumRun{tests: true})
	if want := "tv/tv_ext_test.go:8: missing-cases: missing cases in switch of type tv.Plain: tv.PlainA";
		!reflect.DeepEqual(got, []string{want}) {
		t.Fatalf("test variant diagnostics = %q", got)
	}
}

// TestMissingEnumSwitchCaseReadsDirectivesInACgoFile reads an ignore
// from a file that imports "C", which the go command lists as a
// cgo-processed compiled file.
func TestMissingEnumSwitchCaseReadsDirectivesInACgoFile(t *testing.T) {
	t.Parallel()

	environment, err := exec.Command("go", "env", "CGO_ENABLED", "CC").Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(environment)), "\n")
	compiler := strings.Fields(lines[len(lines) - 1])
	if len(lines) != 2 || strings.TrimSpace(lines[0]) != "1" || len(compiler) == 0 {
		t.Skip("cgo is disabled or has no C compiler")
	}
	if _, err := exec.LookPath(compiler[0]); err != nil {
		t.Skip("cgo needs the go command's C compiler")
	}
	root := writeEnumModule(
		t,
		map[string]string{
			"go.mod": "module example.com/enum\n\ngo 1.25.0\n",
			"native/native.go": "package native\n\n// #include <stdlib.h>\nimport \"C\"\n\n//exhaustive:ignore\ntype Mode int\n\nconst ModeA Mode = 0\n\ntype Kept int\n\nconst KeptA Kept = 0\n",
			"use/use.go": "package use\n\nimport \"example.com/enum/native\"\n\nfunc check(mode native.Mode, kept native.Kept) {\n\tswitch mode {\n\t}\n\tswitch kept {\n\t}\n}\n",
		},
	)
	got := runEnumRuleIn(t, root, "missing-enum-switch-case", "./use", enumRun{})
	if want := "use/use.go:8: missing-cases: missing cases in switch of type native.Kept: native.KeptA";
		!reflect.DeepEqual(got, []string{want}) {
		t.Fatalf("cgo diagnostics = %q", got)
	}
}

// writeEnumModule writes a module whose files predate the run, so a cache
// never refuses them as changed within its stamp grace.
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
	// goarch, when set, loads the module for linux on that architecture.
	goarch string
}

// runEnumRuleIn analyzes the pattern in a written module and renders each
// diagnostic as "path:line: key: message" in reporting order.
func runEnumRuleIn(
	t *testing.T,
	root string,
	ruleID string,
	pattern string,
	settings enumRun,
) []string {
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
	if settings.goarch != "" {
		loadOptions.Env = append(os.Environ(), "CGO_ENABLED=0")
		loadOptions.GOOS = "linux"
		loadOptions.GOARCH = settings.goarch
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
	return got
}
