package analysis

import (
	"github.com/faustbrian/glippy/internal/contracts"
	"context"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/nilability"
	"github.com/faustbrian/glippy/internal/rules"
)

// variantTargetPackage type-checks files as one package of one target.
func variantTargetPackage(t *testing.T, files map[string]string) *packages.Package {
	t.Helper()
	fileSet := token.NewFileSet()
	syntax := make([]*ast.File, 0, len(files))
	for _, name := range slices.Sorted(maps.Keys(files)) {
		file, err := parser.ParseFile(fileSet, name, files[name], parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		syntax = append(syntax, file)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
		Implicits: make(map[ast.Node]types.Object),
		Instances: make(map[*ast.Ident]types.Instance),
		Scopes: make(map[ast.Node]*types.Scope),
		FileVersions: make(map[*ast.File]string),
	}
	config := &types.Config{Importer: importer.Default(), FakeImportC: true}
	checked, err := config.Check("example.com/fixture", fileSet, syntax, info)
	if err != nil {
		t.Fatal(err)
	}
	return &packages.Package{
		ID: "example.com/fixture",
		PkgPath: "example.com/fixture",
		Fset: fileSet,
		Types: checked,
		TypesInfo: info,
		Syntax: syntax,
	}
}

const variantFixtureSource = "package fixture\n\nfunc Exit() {}\nfunc (*nop) Shut() {}\n"

const variantSharedFixture = "package fixture\ntype nop struct{}\nfunc Shared() {}\n"

// newVariantTargetRegistry registers a control-flow rule that reads
// effect facts and one that does not.
func newVariantTargetRegistry(t *testing.T) *rules.Registry {
	t.Helper()
	effect := rules.Metadata{
		ID: "effect-cache",
		Summary: "consumes imported effects",
		Documentation: "Full effect-aware rule documentation.",
		DefaultSeverity: rules.SeverityWarn,
		Presets: []rules.Preset{rules.PresetCorrectness},
		MinimumGoVersion: "1.22",
		Requirement: rules.RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []rules.Category{rules.CategoryCorrectness},
		Examples: []rules.Example{{Incorrect: "bad()", Correct: "good()"}},
		Scope: rules.ScopePackage,
	}
	plain := effect
	plain.ID = "plain-cache"
	plain.RequiresEffectFacts = false
	registry, err := rules.NewRegistry(
		nativeCacheControlFlowRule{metadata: effect},
		nativeCacheControlFlowRule{metadata: plain},
	)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

// variantTargetModule writes a module whose Exit never returns on linux
// and darwin, and whose shared Run calls it.
func variantTargetModule(t *testing.T) string {
	t.Helper()
	exits := "package fixture\nimport \"os\"\nfunc Exit() { os.Exit(1) }\n"
	return writeBuildVariantModule(
		t,
		map[string]string{
			"go.mod": "module example.com/fixture\n\ngo 1.22\n",
			"shared.go": "package fixture\nfunc Run() { Exit() }\n",
			"exit_linux.go": exits,
			"exit_darwin.go": exits,
		},
	)
}

func TestConfiguredTargetFactsKeepBuildVariants(t *testing.T) {
	t.Parallel()

	package_ := variantTargetPackage(
		t,
		map[string]string{
			"shared.go": variantSharedFixture,
			"exit_linux.go": variantFixtureSource,
		},
	)
	withheld := newNativeEffectFacts()
	target := newNativeEffectFacts()
	target.perTarget = true
	if len(withheld.variantUses([]*packages.Package{package_})) == 0 ||
		len(target.variantUses([]*packages.Package{package_})) != 0 {
		t.Error("a configured target classified build variants as other runs do")
	}
	for _, file := range package_.Syntax {
		if !target.buildInvariant(package_, file) {
			t.Errorf(
				"a configured target withholds %s",
				package_.Fset.File(file.Pos()).Name(),
			)
		}
	}
	if withheld.digest() == target.digest() {
		t.Error("a configured target's facts digest like withheld ones")
	}
	if !cloneNativeEffectFacts(target).perTarget {
		t.Error("a clone lost the configured target")
	}
}

// TestConfiguredTargetFactsKeepVariableStates covers package variables
// on one target of a configured matrix: a nil store in a variant file
// keeps the variable may-nil there, as the target's own run sees it,
// while other runs leave it Unknown (DEVELOP-7462).
func TestConfiguredTargetFactsKeepVariableStates(t *testing.T) {
	t.Parallel()

	package_ := variantTargetPackage(
		t,
		map[string]string{
			"shared.go": "package fixture\nvar Default *int\nfunc Read() int { return *Default }\n",
			"reset_linux.go": "package fixture\nfunc Reset() { Default = nil }\n",
		},
	)
	variable := package_.Types.Scope().Lookup("Default").(*types.Var)
	for _, perTarget := range []bool{false, true} {
		facts := newNativeEffectFacts()
		facts.perTarget = perTarget
		err := addNilabilityFacts(
			context.Background(),
			[]*packages.Package{package_},
			facts,
			contracts.NewFieldOwners(),
			nil,
		)
		if err != nil {
			t.Fatal(err)
		}
		want := nilability.Unknown
		if perTarget {
			want = nilability.MayNil
		}
		if got, _ := facts.DependencyGlobalState(variable); got != want {
			t.Errorf("per target %t: Default = %s, want %s", perTarget, got, want)
		}
		// The files are sorted, so reset_linux.go comes first.
		reset := package_.Fset.File(package_.Syntax[0].FileStart)
		if got := facts.BuildVariantFile(reset); got == perTarget {
			t.Errorf("per target %t: %s variant = %t", perTarget, reset.Name(), got)
		}
	}
}

func TestConfiguredTargetRunsKeepTheirOwnCacheEntries(t *testing.T) {
	t.Parallel()

	store, err := cache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			_ = store.Close()
		},
	)
	root := variantTargetModule(t)
	// A second root, so the run keys root groups too.
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, "sub", "sub.go"),
		[]byte("package sub\n"),
		0o600,
	);
		err != nil {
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
	run := func(configured bool) uint64 {
		statistics := NewStatistics()
		_, err := RunPackages(
			context.Background(),
			newVariantTargetRegistry(t),
			RunOptions{
				Preset: rules.PresetCorrectness,
				Only: []string{"effect-cache"},
				Statistics: statistics,
				Cache: &PackageCacheOptions{
					Store: store,
					ToolVersion: "v0.1.0",
					BuildGoVersion: "go1.27",
					SourceGoVersion: "1.26",
					Configuration: cache.DigestOf([]byte("configuration")),
					FormatterMode: "glippy-v1",
					WholeRun: true,
					PartialRoots: true,
				},
			},
			PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				GOOS: "linux",
				GOARCH: "amd64",
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				ConfiguredTarget: configured,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return statistics.Snapshot().AnalysisLoads
	}
	// A configured target keeps facts that other runs withhold, so
	// neither restores the other's result.
	for _, step := range
		[]struct {
			configured bool
			loads uint64
		}{{false, 1}, {true, 1}, {true, 0}, {false, 0}} {
		if loads := run(step.configured); loads != step.loads {
			t.Fatalf(
				"configured %t: %d loads, want %d",
				step.configured,
				loads,
				step.loads,
			)
		}
	}
}

func TestRunPackagesRejectsConfiguredTargetSessions(t *testing.T) {
	t.Parallel()

	_, err := RunPackages(
		context.Background(),
		newVariantTargetRegistry(t),
		RunOptions{
			Preset: rules.PresetCorrectness,
			Only: []string{"effect-cache"},
			PackageSession: &PackageSession{},
		},
		PackageLoadOptions{
			Dir: t.TempDir(),
			Patterns: []string{"./..."},
			ConfiguredTarget: true,
		},
	)
	if err == nil ||
		!strings.Contains(
			err.Error(),
			"configured target cannot run in a package session",
		) {
		t.Errorf("RunPackages() error = %v", err)
	}
}

func TestPackageRunLoadOptionsRejectsUnknownRules(t *testing.T) {
	t.Parallel()

	_, err := packageRunLoadOptions(
		newVariantTargetRegistry(t),
		[]rules.Selection{{ID: "no-such-rule"}},
		RunOptions{},
		PackageLoadOptions{},
	)
	if err == nil {
		t.Error("an unknown selected rule was accepted")
	}
}
