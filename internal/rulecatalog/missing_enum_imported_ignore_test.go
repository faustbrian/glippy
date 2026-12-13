package rulecatalog_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// importedIgnoreFixture declares enums whose //exhaustive:ignore doc
// comments live in a dependency, next to three near misses: a directive
// that is not a doc comment, a directive on a neighboring type, and a
// directive in a file the build excludes.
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
			got := runEnumRuleIn(t, root, test.rule, pattern, nil, nil, nil)
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf(
					"%s %s diagnostics:\n%s\nwant:\n%s",
					test.rule,
					pattern,
					strings.Join(got, "\n"),
					strings.Join(test.want, "\n"),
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
	options := &analysis.PackageCacheOptions{
		Store: store,
		ToolVersion: "v0.1.0",
		BuildGoVersion: runtime.Version(),
		SourceGoVersion: "1.25",
		Configuration: cache.DigestOf([]byte("configuration")),
		FormatterMode: "glippy-v1",
	}
	// The second run selects another root, so only dep's cached facts
	// can carry its directives.
	for run, pattern := range []string{"./use", "./second"} {
		statistics := analysis.NewStatistics()
		got := runEnumRuleIn(
			t,
			root,
			"missing-enum-switch-case",
			pattern,
			nil,
			options,
			statistics,
		)
		snapshot := statistics.Snapshot()
		if len(got) != 5 ||
			strings.Contains(strings.Join(got, "\n"), "dep.Ignored") ||
			strings.Contains(strings.Join(got, "\n"), "dep.MembersB") ||
			(run == 1 &&
				(snapshot.Cache.Hits == 0 || snapshot.Cache.Invalidations != 0)) {
			t.Fatalf("run %d diagnostics = %q, cache = %#v", run, got, snapshot.Cache)
		}
	}
}

func writeEnumModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for path, content := range files {
		writeFixture(t, filepath.Join(root, filepath.FromSlash(path)), content)
	}
	return root
}

// runEnumRuleIn analyzes the pattern in a written module and renders each
// diagnostic as "path:line: key: message" in reporting order.
func runEnumRuleIn(
	t *testing.T,
	root string,
	ruleID string,
	pattern string,
	options map[string]rules.OptionValue,
	cacheOptions *analysis.PackageCacheOptions,
	statistics *analysis.Statistics,
) []string {
	t.Helper()
	got, err := runEnumRuleInResult(t, root, ruleID, pattern, options, cacheOptions, statistics)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func runEnumRuleInResult(
	t *testing.T,
	root string,
	ruleID string,
	pattern string,
	options map[string]rules.OptionValue,
	cacheOptions *analysis.PackageCacheOptions,
	statistics *analysis.Statistics,
) ([]string, error) {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	loadOptions := analysis.PackageLoadOptions{
		Dir: root,
		Patterns: []string{pattern},
		ModuleMode: analysis.ModuleReadonly,
	}
	if cacheOptions != nil {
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
			RuleOptions: map[string]rules.OptionSet{
				ruleID: rules.NewOptionSet(options),
			},
			SourceGoVersion: "go1.25",
			Cache: cacheOptions,
			Statistics: statistics,
		},
		loadOptions,
	)
	if err != nil {
		return nil, err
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
		}
	}
	return got, nil
}
