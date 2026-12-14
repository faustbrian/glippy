package analysis

import (
	"context"
	"slices"
	"go/types"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"weak"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/nilability"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/objectpath"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestNilabilityFactsBindTheEffectDigest(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePurityInternalFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writePurityInternalFile(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\n\ntype T struct{ F int }\n\nfunc Get() *T { return nil }\n\nfunc (T) Method() *T { return &T{} }\n\ntype inner struct{}\n\nfunc (inner) Exported() *T { return nil }\n\nfunc (inner) hidden() *T { return nil }\n\nfunc New() any { return inner{} }\n",
	)
	writePurityInternalFile(
		t,
		filepath.Join(root, "user", "user.go"),
		"package user\n\nimport \"example.com/project/dep\"\n\nfunc Use() int { return dep.Get().F }\n",
	)
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"./user"},
		Requirement: rules.RequireSSA,
		LoadEffectFacts: true,
		LoadNilabilityFacts: true,
	}
	loaded, err := LoadPackages(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	facts := loaded.effectFacts
	dep := loaded.Packages[0].Imports["example.com/project/dep"]
	get := purityInternalFunction(dep, "Get")
	summary, found := facts.Nilability(get)
	if !found || summary.Results[0].State != nilability.ResultMayNil {
		t.Fatalf("dep.Get summary = %+v, %t", summary, found)
	}
	named := dep.Types.Scope().Lookup("T").Type().(*types.Named)
	if summary, found := facts.Nilability(named.Method(0));
		!found || summary.Results[0].State != nilability.ResultNonNil {
		t.Errorf("method T.Method across loads = %+v, %t", summary, found)
	}
	identities := make([]string, 0, len(facts.nilability))
	for identity := range facts.nilability {
		identities = append(identities, identity)
	}
	slices.Sort(identities)
	want := []string{
		"example.com/project/dep\x00Get",
		"example.com/project/dep\x00New",
		"example.com/project/dep\x00T.M0",
		"example.com/project/dep\x00inner.M0",
	}
	if !slices.Equal(identities, want) {
		t.Errorf("facts for %q, want %q", identities, want)
	}
	if _, found := cloneNativeEffectFacts(facts).Nilability(get); !found {
		t.Error("cloning lost a nilability fact")
	}
	before := facts.digest()
	identity, _ := nilabilityIdentity(get, new(objectpath.Encoder))
	changed, err := nilability.NewFact(
		nilability.Summary{Results: []nilability.Result{{State: nilability.ResultNonNil}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	facts.nilability[identity] = changed
	if facts.digest() == before {
		t.Error("a changed summary kept the effect digest")
	}
	without := newNativeEffectFacts()
	if without.digest() == before {
		t.Error("nilability facts do not reach the effect digest")
	}
	var missing *nativeEffectFacts
	if _, found := missing.Nilability(get); found {
		t.Error("missing facts reported a summary")
	}
}

func TestNilabilityVariantsJoin(t *testing.T) {
	t.Parallel()

	pkg := types.NewPackage("example.com/project/dep", "dep")
	signature := types.NewSignatureType(
		nil,
		nil,
		nil,
		nil,
		types.NewTuple(types.NewParam(0, pkg, "", types.NewPointer(types.Typ[types.Int]))),
		false,
	)
	function := types.NewFunc(0, pkg, "Get", signature)
	pkg.Scope().Insert(function)
	nonNil, _ := nilability.NewFact(
		nilability.Summary{Results: []nilability.Result{{State: nilability.ResultNonNil}}},
	)
	mayNil, _ := nilability.NewFact(
		nilability.Summary{
			Results: []nilability.Result{
				{
					State: nilability.ResultMayNil,
					Reason: nilability.ReturnsNilLiteral,
				},
			},
		},
	)
	mapRead, _ := nilability.NewFact(
		nilability.Summary{
			Results: []nilability.Result{
				{State: nilability.ResultMayNil, Reason: nilability.ReturnsMapRead},
			},
		},
	)
	for _, order := range
		[][]nilability.FunctionNilability{
			{nonNil, mapRead, mayNil},
			{mayNil, mapRead, nonNil},
		} {
		facts := newNativeEffectFacts()
		for _, fact := range order {
			if err := facts.addNilability(function, fact, new(objectpath.Encoder));
				err != nil {
				t.Fatal(err)
			}
		}
		summary, _ := facts.Nilability(function)
		if summary.Results[0].State != nilability.ResultMayNil ||
			summary.Results[0].Reason != nilability.ReturnsNilLiteral {
			t.Errorf("joined variants = %+v", summary.Results[0])
		}
	}
}

func TestNilabilityVariantsIntersectConditions(t *testing.T) {
	t.Parallel()

	pkg := types.NewPackage("example.com/project/dep", "dep")
	errorType := types.Universe.Lookup("error").Type()
	signature := types.NewSignatureType(
		nil,
		nil,
		nil,
		types.NewTuple(types.NewParam(0, pkg, "err", errorType)),
		types.NewTuple(types.NewParam(0, pkg, "", types.Typ[types.Bool])),
		false,
	)
	function := types.NewFunc(0, pkg, "IsClosed", signature)
	pkg.Scope().Insert(function)
	plain := nilability.Summary{
		Results: []nilability.Result{{State: nilability.ResultNonNil}},
		Params: []nilability.Param{{}},
	}
	conditioned := plain
	conditioned.TrueOnlyIf = []nilability.Condition{
		{Param: 0, Holds: nilability.ConditionNonNil, Inferred: true},
	}
	without, err := nilability.NewFact(plain)
	if err != nil {
		t.Fatal(err)
	}
	with, err := nilability.NewFact(conditioned)
	if err != nil {
		t.Fatal(err)
	}
	for _, order := range [][]nilability.FunctionNilability{{without, with}, {with, without}} {
		facts := newNativeEffectFacts()
		for _, fact := range order {
			if err := facts.addNilability(function, fact, new(objectpath.Encoder));
				err != nil {
				t.Fatal(err)
			}
		}
		summary, _ := facts.Nilability(function)
		if len(summary.TrueOnlyIf) != 0 {
			t.Errorf("joined variants keep %v, want no condition", summary.TrueOnlyIf)
		}
	}
}

func TestNilabilityFactsSeeNoReturnCalls(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePurityInternalFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writePurityInternalFile(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\n\nimport (\n\t\"log\"\n\t\"os\"\n)\n\ntype T struct{ F int }\n\nvar m map[string]*T\n\nfunc stop() { os.Exit(1) }\n\nfunc MustLoad(k string) *T {\n\tt := m[k]\n\tif t == nil {\n\t\tlog.Fatalf(\"missing %s\", k)\n\t}\n\treturn t\n}\n\nfunc MustFind(k string) *T {\n\tt := m[k]\n\tif t == nil {\n\t\tstop()\n\t}\n\treturn t\n}\n",
	)
	writePurityInternalFile(
		t,
		filepath.Join(root, "user", "user.go"),
		"package user\n\nimport \"example.com/project/dep\"\n\nfunc Use() int { return dep.MustLoad(\"a\").F }\n",
	)
	loaded, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./user"},
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	dep := loaded.Packages[0].Imports["example.com/project/dep"]
	for _, name := range []string{"MustLoad", "MustFind"} {
		summary, found := loaded.effectFacts.Nilability(purityInternalFunction(dep, name))
		if !found || summary.Results[0].State == nilability.ResultMayNil {
			t.Errorf(
				"%s: a result checked before a no-return call = %+v, %t",
				name,
				summary,
				found,
			)
		}
	}
}

func TestNilabilityFactsRecordNonNilSentinels(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePurityInternalFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writePurityInternalFile(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\n\nimport \"errors\"\n\nvar ErrSentinel = errors.New(\"sentinel\")\n\nvar Unset error\n\nvar Set error\n\nfunc Configure() { Set = errors.New(\"set\") }\n\nvar Out error\n\nfunc init() { setup(&Out) }\n\nfunc setup(target *error) { *target = errors.New(\"out\") }\n\nvar Hook func()\n\nvar hidden = errors.New(\"hidden\")\n\nfunc Hidden() error { return hidden }\n",
	)
	writePurityInternalFile(
		t,
		filepath.Join(root, "user", "user.go"),
		"package user\n\nimport \"example.com/project/dep\"\n\nfunc Use() error { return dep.ErrSentinel }\n",
	)
	loaded, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./user"},
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	facts := loaded.effectFacts
	dep := loaded.Packages[0].Imports["example.com/project/dep"]
	variable := func(name string) *types.Var {
		return dep.Types.Scope().Lookup(name).(*types.Var)
	}
	// Unset is never stored, so it may be nil (DEVELOP-7150); Set is
	// stored outside initialization, so it is Unknown and recorded as
	// nothing.
	for name, want := range
		map[string]nilability.State{
			"ErrSentinel": nilability.NonNil,
			"Unset": nilability.MayNil,
			"Set": nilability.Unknown,
			// An escaped variable and a function variable record nothing.
			"Out": nilability.Unknown,
			"Hook": nilability.Unknown,
		} {
		got, known := facts.DependencyGlobalState(variable(name))
		if got != want || known != (want != nilability.Unknown) {
			t.Errorf(
				"DependencyGlobalState(%s) = %s, %t, want %s",
				name,
				got,
				known,
				want,
			)
		}
	}
	if state, _ := cloneNativeEffectFacts(facts).DependencyGlobalState(variable("ErrSentinel"));
		state != nilability.NonNil {
		t.Error("cloning lost a sentinel fact")
	}
	before := facts.digest()
	facts.globalStates["example.com/project/dep\x00ErrSentinel"] = nilability.MayNil
	if facts.digest() == before {
		t.Error("a changed sentinel state kept the effect digest")
	}
	delete(facts.globalStates, "example.com/project/dep\x00ErrSentinel")
	if facts.digest() == before {
		t.Error("a dropped sentinel fact kept the effect digest")
	}
}

// TestTestVariantIdentities checks which variants get their own fact
// identities: the internal test variant and the external test package do,
// and an ordinary package recompiled for a test keeps the ordinary one,
// since nothing solves it and its readers read the ordinary facts.
func TestTestVariantIdentities(t *testing.T) {
	t.Parallel()

	variant := func(path, forTest string) *packages.Package {
		return &packages.Package{
			ID: path + " [" + forTest + ".test]",
			PkgPath: path,
			ForTest: forTest,
			Types: types.NewPackage(path, "x"),
		}
	}
	ordinary := &packages.Package{
		ID: "m/p",
		PkgPath: "m/p",
		Types: types.NewPackage("m/p", "p"),
	}
	internal := variant("m/p", "m/p")
	external := variant("m/p_test", "m/p")
	recompiled := variant("m/q", "m/p")
	external.Imports = map[string]*packages.Package{"m/p": internal, "m/q": recompiled}
	facts := newNativeEffectFacts()
	facts.noteTestVariants([]*packages.Package{ordinary, external})
	for _, test := range
		[]struct {
			pkg *packages.Package
			want string
		}{
			{ordinary, ""},
			{internal, "[m/p.test]\x00"},
			{external, "[m/p.test]\x00"},
			{recompiled, ""},
		} {
		if got := facts.variantPrefix(test.pkg.Types); got != test.want {
			t.Errorf("%s: prefix %q, want %q", test.pkg.ID, got, test.want)
		}
	}
	if recompiledForTest(internal) ||
		recompiledForTest(external) ||
		!recompiledForTest(recompiled) {
		t.Error("recompiledForTest does not single out the recompiled package")
	}
}

// TestLayerSolveWalksADeclaringPackageOnce checks that the effect
// layers read declared fields through one index for the whole solve, so
// a declaring package read at two heights is walked once, and that the
// index is dropped with the solve while its facts live on
// (DEVELOP-7389). It replaces the index constructor, so it does not run
// in parallel.
func TestLayerSolveWalksADeclaringPackageOnce(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/project\n\ngo 1.26.0\n",
		"config/config.go": "package config\n\ntype Config struct {\n\tNext *int\n\tName *int\n}\n",
		"mid/mid.go": "package mid\n\nimport \"example.com/project/config\"\n\nfunc Next(c *config.Config) *int { return c.Next }\n",
		"top/top.go": "package top\n\nimport (\n\t\"example.com/project/config\"\n\t\"example.com/project/mid\"\n)\n\nfunc Name(c *config.Config) *int {\n\t_ = mid.Next(c)\n\treturn c.Name\n}\n",
		"user/user.go": "package user\n\nimport (\n\t\"example.com/project/config\"\n\t\"example.com/project/top\"\n)\n\nfunc Use(c *config.Config) *int { return top.Name(c) }\n",
	}
	for name, contents := range files {
		writePurityInternalFile(t, filepath.Join(root, filepath.FromSlash(name)), contents)
	}
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "c.toml",
				Bytes: []byte(
					"version = 1\n[[fields]]\nsymbol = \"example.com/project/config.Config.Next\"\nstate = \"nilable\"\n" +
						"[[fields]]\nsymbol = \"example.com/project/config.Config.Name\"\nstate = \"non-nil\"\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var indexes []*contracts.FieldOwners
	original := newLayerFieldOwners
	t.Cleanup(
		func() {
			newLayerFieldOwners = original
		},
	)
	newLayerFieldOwners = func() *contracts.FieldOwners {
		owners := original()
		indexes = append(indexes, owners)
		return owners
	}
	loaded, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./user"},
			Requirement: rules.RequireSSA,
			LoadEffectFacts: true,
			LoadNilabilityFacts: true,
			Contracts: set,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	walks := 0
	for _, owners := range indexes {
		walks += owners.Walks()
	}
	if walks != 1 {
		t.Errorf(
			"two heights reading one declaring package walked it %d times through %d indexes, want 1",
			walks,
			len(indexes),
		)
	}
	// The facts live on; the solve's indexes must not.
	solved := make([]weak.Pointer[contracts.FieldOwners], 0, len(indexes))
	for _, owners := range indexes {
		solved = append(solved, weak.Make(owners))
	}
	indexes = nil
	released := false
	for range 20 {
		runtime.GC()
		if !slices.ContainsFunc(
			solved,
			func(owners weak.Pointer[contracts.FieldOwners]) bool {
				return owners.Value() != nil
			},
		) {
			released = true
			break
		}
	}
	runtime.KeepAlive(loaded)
	if !released {
		t.Error("the layer solve's field owner index outlived the solve")
	}
}

// TestFactsHoldNoFieldOwnerIndex checks that the facts, which outlive a
// run, hold no field owner index, so each run's index goes with the run
// and keeps no package copy past an editor reload (DEVELOP-7389).
func TestFactsHoldNoFieldOwnerIndex(t *testing.T) {
	t.Parallel()

	index := reflect.TypeFor[*contracts.FieldOwners]()
	for field := range reflect.TypeFor[nativeEffectFacts]().Fields() {
		if field.Type == index {
			t.Errorf("nativeEffectFacts.%s keeps a run's field owner index", field.Name)
		}
	}
}
