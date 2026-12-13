package analysis

import (
	"context"
	"time"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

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

func collectVariantTarget(t *testing.T, root, goos string, only ...string) *TargetFacts {
	t.Helper()
	facts, err := CollectTargetFacts(
		context.Background(),
		newVariantTargetRegistry(t),
		RunOptions{Preset: rules.PresetCorrectness, Only: only},
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			GOOS: goos,
			GOARCH: "amd64",
			Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return facts
}

func TestCollectTargetFactsSharesAgreeingFacts(t *testing.T) {
	t.Parallel()

	root := variantTargetModule(t)
	linux := collectVariantTarget(t, root, "linux", "effect-cache")
	darwin := collectVariantTarget(t, root, "darwin", "effect-cache")
	merged := IntersectTargetFacts([]*TargetFacts{linux, darwin})
	checkVariantKinds(t, merged, map[string][]variantAtomKind{"Exit": {variantNoReturn}})
	options, err := linux.use(merged, linux.options)
	if err != nil {
		t.Fatal(err)
	}
	exit := merged.functions["example.com/fixture.Exit"].identity
	if _, found := linux.effects.noReturns[exit];
		!found || options.effectFacts != linux.effects {
		t.Error("the run does not read the shared no-return fact")
	}
	// Rules that read no effect facts collect nothing.
	if facts := collectVariantTarget(t, root, "linux", "plain-cache"); facts != nil {
		t.Error("a run without effect rules collected target facts")
	}
}

func TestTargetFactsRejectMismatchedUse(t *testing.T) {
	t.Parallel()

	root := variantTargetModule(t)
	linux := collectVariantTarget(t, root, "linux", "effect-cache")
	merged := IntersectTargetFacts([]*TargetFacts{linux})
	other := clonePackageLoadOptions(linux.options)
	other.GOOS = "darwin"
	var missing *TargetFacts
	for name, use := range
		map[string]func() (PackageLoadOptions, error){
			"variants without target facts": func() (PackageLoadOptions, error) {
				return missing.use(merged, linux.options)
			},
			"target facts without variants": func() (PackageLoadOptions, error) {
				return linux.use(nil, linux.options)
			},
			"another selection": func() (PackageLoadOptions, error) {
				return linux.use(merged, other)
			},
			// A record from a load with other test coverage, or of only
			// some roots, does not describe this run's load.
			"other test coverage": func() (PackageLoadOptions, error) {
				changed := clonePackageLoadOptions(linux.options)
				changed.Tests = !changed.Tests
				return linux.use(merged, changed)
			},
			"partial roots": func() (PackageLoadOptions, error) {
				changed := clonePackageLoadOptions(linux.options)
				changed.Patterns = []string{"./sub"}
				return linux.use(merged, changed)
			},
		} {
		if _, err := use(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := missing.use(nil, other); err != nil {
		t.Errorf("a run without a matrix: %v", err)
	}
	_, err := RunPackages(
		context.Background(),
		newVariantTargetRegistry(t),
		RunOptions{
			Preset: rules.PresetCorrectness,
			Only: []string{"effect-cache"},
			VariantFacts: merged,
		},
		PackageLoadOptions{Dir: root, Patterns: []string{"./..."}},
	)
	if err == nil {
		t.Error("a run took variant facts without its target facts")
	}
}

func TestCollectTargetFactsRejectsSessionsAndBadLoads(t *testing.T) {
	t.Parallel()

	registry := newVariantTargetRegistry(t)
	root := variantTargetModule(t)
	for name, test := range
		map[string]struct {
			run RunOptions
			dir string
		}{
			"session": {
				RunOptions{
					Preset: rules.PresetCorrectness,
					PackageSession: &PackageSession{},
				},
				root,
			},
			"conflicting presets": {
				RunOptions{
					Preset: rules.PresetCorrectness,
					Presets: []rules.Preset{rules.PresetCorrectness},
				},
				root,
			},
			"unknown rule": {
				RunOptions{
					Preset: rules.PresetCorrectness,
					Only: []string{"no-such-rule"},
				},
				root,
			},
			"missing directory": {
				RunOptions{
					Preset: rules.PresetCorrectness,
					Only: []string{"effect-cache"},
				},
				root + "/missing",
			},
		} {
		_, err := CollectTargetFacts(
			context.Background(),
			registry,
			test.run,
			PackageLoadOptions{Dir: test.dir, Patterns: []string{"./..."}},
		)
		if err == nil {
			t.Errorf("%s: collected", name)
		}
	}
}

func TestVariantFactsDigestFollowsFacts(t *testing.T) {
	t.Parallel()

	record := func(observed variantObservations) *VariantFacts {
		return variantFixtureRecord(t, "exit_linux.go", observed)
	}
	agreeing := record(variantAgreeing).digest()
	if agreeing != record(variantAgreeing).digest() {
		t.Error("equal records digest differently")
	}
	if agreeing == record(nil).digest() {
		t.Error("records with different facts digest alike")
	}
}

func TestAddVariantFactsKeepsContracts(t *testing.T) {
	t.Parallel()

	package_ := variantTargetPackage(
		t,
		map[string]string{
			"shared.go": variantSharedFixture,
			"exit_linux.go": variantFixtureSource,
		},
	)
	exit := variantFixtureFunction(package_, "Exit")
	shut := variantFixtureFunction(package_, "nop.Shut")
	facts := newNativeEffectFacts()
	configured := rules.ParameterEffectSummary{Known: true, Kinds: rules.ParameterEffectClose}
	facts.parameters[stableFunctionIdentity(exit)] = map[int]rules.ParameterEffectSummary{
		0: configured,
	}
	facts.receivers[stableFunctionIdentity(shut)] = configured
	variants := newVariantFacts()
	observeVariantPackage(variants, package_, variantAgreeing)
	facts.addVariantFacts(variants)
	checks := map[string]bool{
		"no return": facts.noReturn(exit),
		"testing skip": facts.testingSkip(exit),
		"contract parameter": facts.ParameterEffect(exit, 0) == configured,
		"contract receiver": facts.ReceiverEffect(shut) == configured,
		"http body": facts.HTTPBodyEffect(exit, 0) == rules.HTTPBodyEnded,
		"http response": facts.OwnedHTTPResponseResult(exit, 0),
	}
	for name, holds := range checks {
		if !holds {
			t.Errorf("%s fact missing", name)
		}
	}
	// Without a contract the agreed parameter and receiver effects apply.
	facts = newNativeEffectFacts()
	facts.addVariantFacts(variants)
	if facts.ParameterEffect(exit, 0) != variantClosesAtom.parameter ||
		facts.ReceiverEffect(shut) != variantReceiverAtom.parameter {
		t.Error("agreed parameter or receiver effect missing")
	}
	failure := newVariantFacts()
	observeVariantPackage(
		failure,
		package_,
		variantObservations{
			"Exit": {variantNoReturnFamily: {variantNoReturnAtom, variantFailureAtom}},
		},
	)
	facts.addVariantFacts(failure)
	if !facts.testingFailure(exit) {
		t.Error("testing failure fact missing")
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

func TestLoadRejectsCollectingFromReusedFacts(t *testing.T) {
	t.Parallel()

	root := variantTargetModule(t)
	linux := collectVariantTarget(t, root, "linux", "effect-cache")
	options := clonePackageLoadOptions(linux.options)
	options.effectFacts = linux.effects
	options.CollectVariantFacts = true
	if _, err := LoadPackages(context.Background(), options); err == nil {
		t.Error("a load collected variant facts from reused effect facts")
	}
}

// runVariantTarget runs the effect rule on root for linux with the shared
// facts, through a whole-run cache, and returns its statistics.
func runVariantTarget(
	ctx context.Context,
	t *testing.T,
	store *cache.Store,
	linux *TargetFacts,
	merged *VariantFacts,
) StatisticsSnapshot {
	t.Helper()
	statistics := NewStatistics()
	_, err := RunPackages(
		ctx,
		newVariantTargetRegistry(t),
		RunOptions{
			Preset: rules.PresetCorrectness,
			Only: []string{"effect-cache"},
			Statistics: statistics,
			TargetFacts: linux,
			VariantFacts: merged,
			Cache: &PackageCacheOptions{
				Store: store,
				ToolVersion: "v0.1.0",
				BuildGoVersion: "go1.27",
				SourceGoVersion: "1.26",
				Configuration: cache.DigestOf([]byte("configuration")),
				FormatterMode: "glippy-v1",
				WholeRun: true,
			},
		},
		linux.options,
	)
	if err != nil {
		t.Fatal(err)
	}
	return statistics.Snapshot()
}

func TestRunPackagesKeepsNoResultFromStaleTargetFacts(t *testing.T) {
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
	shared := filepath.Join(root, "shared.go")
	// Sources keep an old modification time, which the whole-run key
	// needs; only their contents tell the edits apart.
	edit := func(body string) {
		source := "package fixture\nfunc Run() { Exit() }\n" + body
		old := time.Now().Add(-time.Hour)
		if err := os.WriteFile(shared, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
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
	collect := func() (*TargetFacts, *VariantFacts) {
		linux := collectVariantTarget(t, root, "linux", "effect-cache")
		return linux, IntersectTargetFacts([]*TargetFacts{linux})
	}
	edit("")
	// A source saved between the facts' load and the run: the run derives
	// its own facts and stores nothing under the stale facts' key, so a
	// run with current facts loads.
	linux, merged := collect()
	edit("func Other() {}\n")
	runVariantTarget(context.Background(), t, store, linux, merged)
	linux, merged = collect()
	if snapshot := runVariantTarget(context.Background(), t, store, linux, merged);
		snapshot.AnalysisLoads != 1 {
		t.Fatalf("a run with current facts restored a stale result: %+v", snapshot.Cache)
	}
	// It stored its result, which the next run restores.
	if snapshot := runVariantTarget(context.Background(), t, store, linux, merged);
		snapshot.AnalysisLoads != 0 {
		t.Fatalf("a run with current facts was not restored: %+v", snapshot.Cache)
	}
	// A file added to an analyzed package between the facts' load and the
	// run, even one this target does not compile, keeps nothing either.
	edit("func Added() {}\n")
	linux, merged = collect()
	if err := os.WriteFile(
		filepath.Join(root, "only_darwin.go"),
		[]byte("package fixture\nfunc Only() {}\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	edit("func Added() {}\n")
	runVariantTarget(context.Background(), t, store, linux, merged)
	linux, merged = collect()
	if snapshot := runVariantTarget(context.Background(), t, store, linux, merged);
		snapshot.AnalysisLoads != 1 {
		t.Fatalf("a run after an added file restored a stale result: %+v", snapshot.Cache)
	}
	// The facts take one record only.
	if _, err := linux.use(newVariantFacts(), linux.options); err == nil {
		t.Error("target facts took a second, different record")
	}
}

func TestCollectTargetFactsRecordsEffectLayerSources(t *testing.T) {
	t.Parallel()

	root := writeBuildVariantModule(
		t,
		map[string]string{
			"go.mod": "module example.com/fixture\n\ngo 1.22\n",
			"shared.go": "package fixture\nimport \"example.com/fixture/sub\"\nfunc Run() { sub.Exit() }\n",
			"sub/exit_linux.go": "package sub\nimport \"os\"\nfunc Exit() { os.Exit(1) }\n",
		},
	)
	facts, err := CollectTargetFacts(
		context.Background(),
		newVariantTargetRegistry(t),
		RunOptions{Preset: rules.PresetCorrectness, Only: []string{"effect-cache"}},
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			GOOS: "linux",
			GOARCH: "amd64",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	// The record keeps the load's own path form, which a temporary
	// directory behind a symbolic link, as on macOS, does not resolve.
	layer, _ := filepath.EvalSymlinks(filepath.Join(root, "sub", "exit_linux.go"))
	found := false
	for path := range facts.effects.variants.sources {
		resolved, _ := filepath.EvalSymlinks(path)
		found = found || resolved == layer
	}
	if !found {
		t.Errorf(
			"effect layer source %s not recorded: %v",
			layer,
			facts.effects.variants.sources,
		)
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

func TestRunPackagesRejectsTargetFactsForConfiguredTargets(t *testing.T) {
	t.Parallel()

	root := variantTargetModule(t)
	linux := collectVariantTarget(t, root, "linux", "effect-cache")
	for name, change := range
		map[string]func(
			*RunOptions,
			*PackageLoadOptions,
		){
			"target facts": func(run *RunOptions, _ *PackageLoadOptions) {
				run.TargetFacts = linux
				run.VariantFacts = IntersectTargetFacts([]*TargetFacts{linux})
			},
			"collection": func(_ *RunOptions, load *PackageLoadOptions) {
				load.CollectVariantFacts = true
			},
		} {
		run := RunOptions{Preset: rules.PresetCorrectness, Only: []string{"effect-cache"}}
		load := clonePackageLoadOptions(linux.options)
		load.ConfiguredTarget = true
		change(&run, &load)
		_, err := RunPackages(context.Background(), newVariantTargetRegistry(t), run, load)
		if err == nil || !strings.Contains(err.Error(), "reads its own facts") {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

func TestCollectTargetFactsRejectsConfiguredTargets(t *testing.T) {
	t.Parallel()

	_, err := CollectTargetFacts(
		context.Background(),
		newVariantTargetRegistry(t),
		RunOptions{Preset: rules.PresetCorrectness, Only: []string{"effect-cache"}},
		PackageLoadOptions{
			Dir: t.TempDir(),
			Patterns: []string{"./..."},
			ConfiguredTarget: true,
		},
	)
	if err == nil || !strings.Contains(err.Error(), "reads its own facts") {
		t.Errorf("CollectTargetFacts() error = %v", err)
	}
}
