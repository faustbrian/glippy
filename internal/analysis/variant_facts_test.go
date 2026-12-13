package analysis

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"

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

// variantObservations holds, by function name or Type.Method, the atoms
// each family observes.
type variantObservations map[string]map[variantFamily][]variantAtom

// variantFixtureFunction looks up a function or method of package_.
func variantFixtureFunction(package_ *packages.Package, name string) *types.Func {
	typeName, method, isMethod := strings.Cut(name, ".")
	if !isMethod {
		return package_.Types.Scope().Lookup(name).(*types.Func)
	}
	named := package_.Types.Scope().Lookup(typeName).Type()
	object, _, _ := types.LookupFieldOrMethod(
		types.NewPointer(named),
		true,
		package_.Types,
		method,
	)
	return object.(*types.Func)
}

// observeVariantPackage notes package_ in facts and records observed.
func observeVariantPackage(
	facts *VariantFacts,
	package_ *packages.Package,
	observed variantObservations,
) {
	facts.noteLayer([]*packages.Package{package_})
	for name, families := range observed {
		for family, atoms := range families {
			facts.observe(variantFixtureFunction(package_, name), family, atoms...)
		}
	}
}

// variantRecord builds one target's record from files and observations.
func variantRecord(
	t *testing.T,
	files map[string]string,
	observed variantObservations,
) *VariantFacts {
	t.Helper()
	facts := newVariantFacts()
	observeVariantPackage(facts, variantTargetPackage(t, files), observed)
	return facts
}

// intersectVariantTargets intersects targets, failing the test on error.
func intersectVariantTargets(t *testing.T, targets ...*VariantFacts) *VariantFacts {
	t.Helper()
	merged, err := IntersectVariantFacts(targets...)
	if err != nil {
		t.Fatal(err)
	}
	return merged
}

// variantAtoms lists the atoms a record keeps for a function, or nil when
// it keeps no record of the function.
func variantAtoms(facts *VariantFacts, name string) []variantAtom {
	function := facts.functions["example.com/fixture." + name]
	if function == nil {
		return nil
	}
	atoms := make([]variantAtom, 0)
	for _, observed := range function.families {
		atoms = append(atoms, slices.Collect(maps.Keys(observed))...)
	}
	slices.SortFunc(
		atoms,
		func(left, right variantAtom) int {
			return int(left.kind) - int(right.kind)
		},
	)
	return atoms
}

// variantKinds lists the kinds of the atoms a record keeps for name.
func variantKinds(facts *VariantFacts, name string) []variantAtomKind {
	atoms := variantAtoms(facts, name)
	if atoms == nil {
		return nil
	}
	kinds := make([]variantAtomKind, 0, len(atoms))
	for _, atom := range atoms {
		kinds = append(kinds, atom.kind)
	}
	return kinds
}

func checkVariantKinds(t *testing.T, facts *VariantFacts, want map[string][]variantAtomKind) {
	t.Helper()
	for name, kinds := range want {
		if got := variantKinds(facts, name); !slices.Equal(got, kinds) {
			t.Errorf("%s facts = %v, want %v", name, got, kinds)
		}
	}
}

const variantFixtureSource = `package fixture

func Exit() {}
func (*nop) Shut() {}
`

const variantSharedFixture = "package fixture\ntype nop struct{}\nfunc Shared() {}\n"

var (
	variantNoReturnAtom = variantAtom{kind: variantNoReturn}
	variantSkipAtom = variantAtom{kind: variantTestingSkip}
	variantFailureAtom = variantAtom{kind: variantTestingFailure}
	variantClosesAtom = variantAtom{
		kind: variantParameter,
		parameter: rules.ParameterEffectSummary{Known: true, Always: true},
	}
	variantMayCloseAtom = variantAtom{
		kind: variantParameter,
		parameter: rules.ParameterEffectSummary{Known: true},
	}
	variantReceiverAtom = variantAtom{
		kind: variantReceiver,
		parameter: rules.ParameterEffectSummary{Known: true},
	}
	variantEndedAtom = variantAtom{kind: variantHTTPBody, body: rules.HTTPBodyEnded}
	variantBorrowedAtom = variantAtom{kind: variantHTTPBody, body: rules.HTTPBodyBorrowed}
	variantOwnedAtom = variantAtom{kind: variantHTTPResponse}
)

// variantFixtureRecord records Exit and nop.Shut in file with the given
// observations, beside a shared file.
func variantFixtureRecord(t *testing.T, file string, observed variantObservations) *VariantFacts {
	t.Helper()
	return variantRecord(
		t,
		map[string]string{"shared.go": variantSharedFixture, file: variantFixtureSource},
		observed,
	)
}

// variantAgreeing observes one atom of every kind.
var variantAgreeing = variantObservations{
	"Exit": {
		variantNoReturnFamily: {variantNoReturnAtom, variantSkipAtom},
		variantParameterFamily: {variantClosesAtom},
		variantHTTPBodyFamily: {variantEndedAtom},
		variantHTTPResponseFamily: {variantOwnedAtom},
	},
	"nop.Shut": {variantParameterFamily: {variantReceiverAtom}},
}

func TestIntersectVariantFactsKeepsAgreeingFacts(t *testing.T) {
	t.Parallel()

	linux := variantFixtureRecord(t, "exit_linux.go", variantAgreeing)
	merged := intersectVariantTargets(
		t,
		linux,
		variantFixtureRecord(t, "exit_darwin.go", variantAgreeing),
	)
	if alone := intersectVariantTargets(t, linux); !reflect.DeepEqual(merged, alone) {
		t.Error("agreeing targets lost facts")
	}
	checkVariantKinds(
		t,
		merged,
		map[string][]variantAtomKind{
			"Exit": {
				variantNoReturn,
				variantTestingSkip,
				variantParameter,
				variantHTTPBody,
				variantHTTPResponse,
			},
			"nop.Shut": {variantReceiver},
			// Shared functions are not variant functions.
			"Shared": nil,
		},
	)
}

func TestIntersectVariantFactsComparesValues(t *testing.T) {
	t.Parallel()

	merged := intersectVariantTargets(
		t,
		variantFixtureRecord(
			t,
			"exit_linux.go",
			variantObservations{
				"Exit": {
					variantNoReturnFamily: {
						variantNoReturnAtom,
						variantSkipAtom,
					},
					variantParameterFamily: {variantClosesAtom},
					variantHTTPBodyFamily: {variantEndedAtom},
				},
			},
		),
		variantFixtureRecord(
			t,
			"exit_darwin.go",
			variantObservations{
				"Exit": {
					variantNoReturnFamily: {
						variantNoReturnAtom,
						variantFailureAtom,
					},
					variantParameterFamily: {variantMayCloseAtom},
					variantHTTPBodyFamily: {variantBorrowedAtom},
				},
			},
		),
	)
	// Both never return, but one skips the test and the other fails it.
	if got := variantAtoms(merged, "Exit");
		!slices.Equal(got, []variantAtom{variantNoReturnAtom}) {
		t.Errorf("Exit facts = %v", got)
	}
}

func TestIntersectVariantFactsDropsUnobservedFamilies(t *testing.T) {
	t.Parallel()

	// Darwin defines Exit, but no analysis derived anything for it, as
	// for a body written in assembly.
	merged := intersectVariantTargets(
		t,
		variantFixtureRecord(t, "exit_linux.go", variantAgreeing),
		variantFixtureRecord(t, "exit_darwin.go", nil),
	)
	checkVariantKinds(t, merged, map[string][]variantAtomKind{"Exit": {}, "nop.Shut": {}})
}

func TestIntersectVariantFactsWithholdsOtherBuildTerms(t *testing.T) {
	t.Parallel()

	for header, kept := range
		map[string]bool{
			"//go:build linux && integration\n\n": false,
			"//go:build go1.21\n\n": false,
			"// +build linux,gccgo\n\n": false,
			"//go:build (linux || darwin) && !cgo\n\n": true,
			"//go:build unix && amd64\n\n": true,
			"// +build linux darwin\n\n": true,
			cgoOutputHeader + "\n\n": true,
			"import \"C\"\n": true,
		} {
		source := header + variantFixtureSource
		if strings.HasPrefix(header, "import") {
			source = strings.Replace(variantFixtureSource, "\n", "\n" + header, 1)
		}
		record := variantRecord(
			t,
			map[string]string{"shared.go": variantSharedFixture, "helper.go": source},
			variantAgreeing,
		)
		merged := intersectVariantTargets(t, record, record)
		if got := variantAtoms(merged, "Exit") != nil; got != kept {
			t.Errorf("%q kept Exit = %t, want %t", header, got, kept)
		}
	}
	if variantEligible("//go:build linux &&") {
		t.Error("malformed build line is eligible")
	}
}

func TestIntersectVariantFactsSkipsTargetsWithoutTheFunction(t *testing.T) {
	t.Parallel()

	linux := variantRecord(
		t,
		map[string]string{
			"shared.go": variantSharedFixture,
			"only_linux.go": "package fixture\nfunc Only() {}\nfunc Sig(int) {}\n",
		},
		variantObservations{
			"Only": {variantNoReturnFamily: {variantNoReturnAtom}},
			"Sig": {variantNoReturnFamily: {variantNoReturnAtom}},
		},
	)
	darwin := variantRecord(
		t,
		map[string]string{
			"shared.go": variantSharedFixture,
			"sig_darwin.go": "package fixture\nfunc Sig(string) {}\n",
		},
		variantObservations{"Sig": {variantNoReturnFamily: {variantNoReturnAtom}}},
	)
	merged := intersectVariantTargets(t, linux, darwin)
	// Darwin analyzed the package without defining Only, so it cannot
	// call it; siblings whose signatures differ keep nothing.
	checkVariantKinds(
		t,
		merged,
		map[string][]variantAtomKind{"Only": {variantNoReturn}, "Sig": nil},
	)
	// A target whose load never reached the package might define Only.
	if got := intersectVariantTargets(t, linux, newVariantFacts()); len(got.functions) != 0 {
		t.Errorf(
			"kept %d functions of a package one target did not analyze",
			len(got.functions),
		)
	}
	if _, err := IntersectVariantFacts(linux, nil); err == nil {
		t.Error("a missing target record was accepted")
	}
	if got := intersectVariantTargets(t); len(got.functions) != 0 {
		t.Error("no targets kept functions")
	}
}

func TestVariantFactsIntersectPackageVariantsOfOneTarget(t *testing.T) {
	t.Parallel()

	// A package and its test variant define Exit in one target.
	facts := newVariantFacts()
	for _, observed := range
		[]variantObservations{
			variantAgreeing,
			{"Exit": {variantNoReturnFamily: {variantNoReturnAtom}}},
		} {
		package_ := variantTargetPackage(
			t,
			map[string]string{
				"shared.go": variantSharedFixture,
				"exit_linux.go": variantFixtureSource,
			},
		)
		observeVariantPackage(facts, package_, observed)
	}
	checkVariantKinds(
		t,
		intersectVariantTargets(t, facts),
		map[string][]variantAtomKind{
			"Exit": {
				variantNoReturn,
				variantParameter,
				variantHTTPBody,
				variantHTTPResponse,
			},
		},
	)
}

func TestIntersectVariantFactsIgnoresTargetOrder(t *testing.T) {
	t.Parallel()

	targets := func() []*VariantFacts {
		return []*VariantFacts{
			variantFixtureRecord(t, "exit_linux.go", variantAgreeing),
			variantFixtureRecord(
				t,
				"exit_darwin.go",
				variantObservations{
					"Exit": {variantNoReturnFamily: {variantNoReturnAtom}},
				},
			),
			variantFixtureRecord(t, "exit_windows.go", variantAgreeing),
		}
	}
	inputs := targets()
	forward := intersectVariantTargets(t, inputs...)
	backward := intersectVariantTargets(t, inputs[2], inputs[1], inputs[0])
	if !reflect.DeepEqual(forward, backward) {
		t.Error("intersection depends on target order")
	}
	if !reflect.DeepEqual(inputs, targets()) {
		t.Error("intersection changed its inputs")
	}
}

func TestVariantFactsNoteOnlyTypedPackages(t *testing.T) {
	t.Parallel()

	facts := newVariantFacts()
	facts.noteLayer([]*packages.Package{nil, {}})
	if len(facts.functions) != 0 || len(facts.packages) != 0 {
		t.Error("packages without type information were noted")
	}
}

func TestVariantFunctionKeyUnaliasesReceivers(t *testing.T) {
	t.Parallel()

	package_ := variantTargetPackage(
		t,
		map[string]string{
			"alias.go": "package fixture\ntype nop struct{}\ntype alias = nop\n" +
				"func (alias) M() {}\nfunc (*alias) P() {}\n",
		},
	)
	for _, name := range []string{"M", "P"} {
		key := variantFunctionKey(variantFixtureFunction(package_, "nop." + name))
		if key != "example.com/fixture.nop." + name {
			t.Errorf("%s key = %q", name, key)
		}
	}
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
