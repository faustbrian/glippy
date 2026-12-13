package analysis

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/policy/analyzers/packagelayout"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestStoreRootFilesResultsUnderTheListingsTheyRead checks that a root
// that read no directory is stored at its key alone and found there, and
// that a root whose directory changed since it read it is not stored.
func TestStoreRootFilesResultsUnderTheListingsTheyRead(t *testing.T) {
	t.Parallel()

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
	c := &packageRunCache{plan: &packageCachePlan{options: PackageCacheOptions{Store: store}}}
	ctx := context.Background()
	entry := []byte(`{"version":1}`)

	plain := packageRootGroup{key: cache.Key(cache.DigestOf([]byte("plain")))}
	if err := c.storeRoot(ctx, plain, nil, entry, map[string]cache.Digest{}); err != nil {
		t.Fatal(err)
	}
	stored, found, err := store.Get(ctx, plain.key)
	if err != nil || !found || !bytes.Equal(stored, entry) {
		t.Fatalf("a root that read no directory: %q, %t, %v", stored, found, err)
	}
	if got, err := c.lookupRoot(ctx, plain, map[string]cache.Digest{});
		err != nil || !bytes.Equal(got, entry) {
		t.Fatalf("lookup of a root that read no directory: %q, %v", got, err)
	}

	stale := packageRootGroup{key: cache.Key(cache.DigestOf([]byte("stale")))}
	reads := map[string]map[string]cache.Digest{
		packagelayout.Rule.ID: {t.TempDir(): cache.DigestOf([]byte("an older listing"))},
	}
	if err := c.storeRoot(ctx, stale, reads, entry, map[string]cache.Digest{}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(ctx, stale.key); err != nil || found {
		t.Fatalf("a root whose directory changed was stored: %t, %v", found, err)
	}

	// Members that saw one directory list differently are not stored.
	mixed := packageRootGroup{
		key: cache.Key(cache.DigestOf([]byte("mixed"))),
		members: []string{"example.com/m/p", "example.com/m/p [example.com/m/p.test]"},
	}
	directory := t.TempDir()
	listed, err := packagelayout.ListingDigest(directory)
	if err != nil {
		t.Fatal(err)
	}
	core := packageRunCore{
		byPath: map[string][]rules.Diagnostic{},
		directoryReads: map[string]map[string]map[string]cache.Digest{
			mixed.members[0]: {
				packagelayout.Rule.ID: {directory: cache.DigestOf([]byte("first"))},
			},
			mixed.members[1]: {packagelayout.Rule.ID: {directory: listed}},
		},
	}
	if err := c.storeRoots(ctx, PackageResult{}, core, []packageRootGroup{mixed}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(ctx, mixed.key); err != nil || found {
		t.Fatalf(
			"a group whose members disagree on a listing was stored: %t, %v",
			found,
			err,
		)
	}
}

// TestPartialPatternsFallBackWhereALoadOfSomeRootsCouldDiffer covers each
// case in which a run must load every root: only a run that passes every
// check loads just the roots it must analyze again.
func TestPartialPatternsFallBackWhereALoadOfSomeRootsCouldDiffer(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewRegistry(
		rules.NewIdenticalOperandsRule(),
		rules.NewUnreachableCodeRule(),
		rules.NewMissingEnumSwitchCaseRule(),
		rules.NewDeprecatedIdentifierUseRule(),
		rules.NewBroadInterfaceParameterRule(),
	)
	if err != nil {
		t.Fatal(err)
	}
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"example.com/limits.Stop\"\nnoreturn = true\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	selected := func(ids ...string) []rules.Selection {
		selection := make([]rules.Selection, 0, len(ids))
		for _, id := range ids {
			selection = append(
				selection,
				rules.Selection{ID: id, Severity: rules.SeverityWarn},
			)
		}
		return selection
	}
	type state struct {
		partialRoots bool
		crossesIntoLocal bool
		cgo bool
		noMisses bool
		unmeasured bool
		outsideModules bool
		sources map[string]int64
		packages int
		pattern string
		options PackageLoadOptions
		selection []rules.Selection
	}
	base := func() state {
		return state{
			partialRoots: true,
			sources: map[string]int64{"/module/a/a.go": 10},
			packages: 1,
			pattern: "./a",
			options: PackageLoadOptions{
				Patterns: []string{"./..."},
				LoadEffectFacts: true,
			},
			selection: selected("identical-operands", "unreachable-code"),
		}
	}
	for _, test := range
		[]struct {
			name string
			change func(*state)
			partial bool
		}{
			{"every check passes", func(*state) {}, true},
			{
				"partial roots off",
				func(s *state) {
					s.partialRoots = false
				},
				false,
			},
			{
				"a non-local package imports a local one",
				func(s *state) {
					s.crossesIntoLocal = true
				},
				false,
			},
			{
				"a cgo root",
				func(s *state) {
					s.cgo = true
				},
				false,
			},
			{
				"every root reused",
				func(s *state) {
					s.noMisses = true
				},
				false,
			},
			{
				"a listed file has no size",
				func(s *state) {
					s.unmeasured = true
				},
				false,
			},
			{
				"contracts",
				func(s *state) {
					s.options.Contracts = set
				},
				true,
			},
			{
				"a root outside any module",
				func(s *state) {
					s.outsideModules = true
				},
				false,
			},
			{
				"nilability facts",
				func(s *state) {
					s.options.LoadNilabilityFacts = true
				},
				false,
			},
			{
				"an overlay",
				func(s *state) {
					s.options.Overlay = map[string][]byte{"/module/a/a.go": nil}
				},
				false,
			},
			{
				"more packages than the load allows",
				func(s *state) {
					s.packages = 2
					s.options.MaxPackages = 1
				},
				false,
			},
			{
				"a parent directory pattern",
				func(s *state) {
					s.options.Patterns = []string{"../x/..."}
				},
				false,
			},
			{
				"a package pattern",
				func(s *state) {
					s.options.Patterns = []string{"example.com/a"}
				},
				false,
			},
			{
				"dependency syntax",
				func(s *state) {
					s.options.LoadDependencySyntax = true
				},
				true,
			},
			{
				"an enum rule, whose member order needs source columns",
				func(s *state) {
					s.selection = selected("missing-enum-switch-case")
				},
				false,
			},
			{
				"a rule that reads dependency syntax, tested invariant",
				func(s *state) {
					s.selection = selected("deprecated-identifier-use")
				},
				true,
			},
			{
				"a rule that reads import source, not tested invariant",
				func(s *state) {
					s.selection = selected("broad-interface-parameter")
				},
				false,
			},
			{
				"a control-flow rule without effect facts",
				func(s *state) {
					s.options.LoadEffectFacts = false
				},
				false,
			},
			{
				"more files than the load allows",
				func(s *state) {
					s.options.MaxSourceFiles = 1
					s.sources["/module/b/b.go"] = 1
				},
				false,
			},
			{
				"more bytes than the load allows",
				func(s *state) {
					s.options.MaxSourceBytes = 5
				},
				false,
			},
			{
				"a root without a directory pattern",
				func(s *state) {
					s.pattern = ""
				},
				false,
			},
		} {
		current := base()
		test.change(&current)
		run := &packageRunCache{
			plan: &packageCachePlan{
				options: PackageCacheOptions{PartialRoots: current.partialRoots},
			},
			roots: packageRootIndex{
				crossesIntoLocal: current.crossesIntoLocal,
				cgo: current.cgo,
				unmeasured: current.unmeasured,
				outsideModules: current.outsideModules,
				sources: current.sources,
				packages: current.packages,
			},
		}
		reuse := &packageRootReuse{
			analyze: map[string]bool{"a": true},
			misses: []packageRootGroup{
				{path: "example.com/a", pattern: current.pattern},
			},
		}
		if current.noMisses {
			reuse.analyze = map[string]bool{}
			reuse.misses = nil
		}
		patterns, partial := run.partialPatterns(
			reuse,
			current.options,
			registry,
			current.selection,
		)
		if partial != test.partial {
			t.Errorf(
				"%s: partialPatterns() = %v, %v, want partial %v",
				test.name,
				patterns,
				partial,
				test.partial,
			)
		}
	}
}
