package rulecatalog_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/analysis"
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
`,
}

func TestMissingEnumRulesHonorImportedDeclarationDirectives(t *testing.T) {
	t.Parallel()

	const switchCase = "missing-enum-switch-case"
	cases := "missing-cases: missing cases in switch of type "
	switches := []string{
		"use/more.go:9: " + cases + "dep.Mode: dep.ModeB, dep.ModeC",
		"use/more.go:11: " + cases + "dep.Block: dep.BlockA",
		"use/use.go:18: " + cases + "dep.Neighbor: dep.NeighborA",
		"use/use.go:23: " + cases + "dep.Members: dep.MembersA",
		"use/use.go:25: " + cases + "dep.Trailing: dep.TrailingA",
		"use/use.go:27: " + cases + "dep.Detached: dep.DetachedA",
		"use/use.go:29: " + cases + "off.Mode: off.ModeA",
	}
	// Only a root load gives deep's whole scope; through mid's export data
	// deep.KeptA is unknown, so deep.Kept is not an enum there
	// (DEVELOP-7412). With deep's members known, the ignored deep.Deep
	// stays unreported.
	rootSwitches := slices.Insert(
		slices.Clone(switches),
		2,
		"use/more.go:19: " + cases + "deep.Kept: deep.KeptA",
	)
	root := writeEnumModule(t, importedIgnoreFixture)
	for _, test := range
		[]struct {
			rule, pattern string
			want []string
		}{{switchCase, "./use", switches}, {switchCase, "./...", rootSwitches}} {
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

// enumRun holds the optional settings of one runEnumRuleIn analysis.
type enumRun struct {
	helps *[]string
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
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			RuleOptions: map[string]rules.OptionSet{ruleID: rules.NewOptionSet(nil)},
			SourceGoVersion: "go1.25",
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
