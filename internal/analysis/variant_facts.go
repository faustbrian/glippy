package analysis

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"go/ast"
	"go/build/constraint"
	"go/types"
	"maps"
	"strings"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/tools/go/packages"
)

// VariantFacts holds the effect facts one target derives for the functions
// its loaded packages define in build-variant and cgo files, which the
// target's own facts withhold. IntersectVariantFacts merges several
// targets' records into the facts every target agrees on.
type VariantFacts struct {
	functions map[string]*variantFunction
	// packages holds, by path, every package the target analyzed and
	// whether it analyzed the package's test variants too, so a function
	// missing from functions is known not to be defined there only when
	// its package was analyzed as completely as where it is defined.
	packages map[string]variantPackage
	// sources holds the digest of every source the target's facts were
	// derived from; it takes no part in the intersection.
	sources map[string]source.Digest
	// directories holds the Go files each source's directory listed, so
	// a file added to an analyzed package shows too.
	directories map[string][]string
}

// variantFunction records one variant function: the identity its target
// gives it, whether every file defining it selects only by GOOS, GOARCH
// and cgo, and the facts of each analysis that observed it.
type variantFunction struct {
	identity string
	packagePath string
	// testOnly marks a function that only test variants define, which
	// a target loaded without tests would not see.
	testOnly bool
	eligible bool
	families map[variantFamily]map[variantAtom]struct{}
}

// variantPackage records how a target loaded one package path.
type variantPackage struct {
	tests bool
}

// variantFamily names the analysis an atom comes from. Each analysis
// observes a definition once, so a family it never observed holds no fact.
type variantFamily uint8

const (
	variantNoReturnFamily variantFamily = iota
	variantParameterFamily
	variantHTTPBodyFamily
	variantHTTPResponseFamily
)

// variantAtomKind is one kind of effect fact.
type variantAtomKind uint8

const (
	variantNoReturn variantAtomKind = iota
	variantTestingSkip
	variantTestingFailure
	variantParameter
	variantReceiver
	variantHTTPBody
	variantHTTPResponse
)

// variantAtom is one fact: a kind, the parameter or result it is about,
// and its value.
type variantAtom struct {
	kind variantAtomKind
	index int
	parameter rules.ParameterEffectSummary
	body rules.HTTPBodyEffect
}

func newVariantFacts() *VariantFacts {
	return &VariantFacts{
		functions: make(map[string]*variantFunction),
		packages: make(map[string]variantPackage),
		sources: make(map[string]source.Digest),
		directories: make(map[string][]string),
	}
}

// IntersectVariantFacts returns the facts of each variant function that
// every given target defining it derives. A target that analyzed the
// function's package without defining it cannot call it, so it adds no
// constraint; a target that did not analyze the package might define it
// with other facts, so the function keeps none. A function whose signature
// differs between targets, or that some target defines in a file selected
// by any other build term, keeps no facts either.
func IntersectVariantFacts(targets ...*VariantFacts) (*VariantFacts, error) {
	for index, target := range targets {
		if target == nil {
			return nil, fmt.Errorf(
				"variant facts of target %d were not collected",
				index,
			)
		}
	}
	return intersectVariantFacts(targets), nil
}

func intersectVariantFacts(targets []*VariantFacts) *VariantFacts {
	merged := newVariantFacts()
	for _, target := range targets {
		for key, function := range target.functions {
			existing := merged.functions[key]
			if existing == nil {
				merged.functions[key] = function.clone()
				continue
			}
			existing.eligible = existing.eligible &&
				function.eligible &&
				existing.identity == function.identity
			existing.testOnly = existing.testOnly || function.testOnly
			for family, atoms := range existing.families {
				observed := function.families[family]
				maps.DeleteFunc(
					atoms,
					func(atom variantAtom, _ struct{}) bool {
						_, found := observed[atom]
						return !found
					},
				)
			}
		}
	}
	if len(targets) > 0 {
		merged.packages = maps.Clone(targets[0].packages)
	}
	for _, target := range targets {
		for path, loaded := range merged.packages {
			other, found := target.packages[path]
			if !found {
				delete(merged.packages, path)
				continue
			}
			merged.packages[path] = variantPackage{tests: loaded.tests && other.tests}
		}
	}
	maps.DeleteFunc(
		merged.functions,
		func(_ string, function *variantFunction) bool {
			loaded, found := merged.packages[function.packagePath]
			return !function.eligible || !found || function.testOnly && !loaded.tests
		},
	)
	return merged
}

func (f *variantFunction) clone() *variantFunction {
	cloned := &variantFunction{
		identity: f.identity,
		packagePath: f.packagePath,
		testOnly: f.testOnly,
		eligible: f.eligible,
		families: make(map[variantFamily]map[variantAtom]struct{}, len(f.families)),
	}
	for family, atoms := range f.families {
		cloned.families[family] = maps.Clone(atoms)
	}
	return cloned
}

// noteLayer records every function the packages define in a build-variant
// or cgo file, so a target that defines one but derives no fact for it
// still takes part in the intersection.
func (v *VariantFacts) noteLayer(packages_ []*packages.Package) {
	for _, pkg := range packages_ {
		if pkg == nil || pkg.TypesInfo == nil {
			continue
		}
		test := pkg.ForTest != ""
		v.packages[pkg.PkgPath] = variantPackage{
			tests: v.packages[pkg.PkgPath].tests || test,
		}
		for _, file := range pkg.Syntax {
			variant, known := sourceVariant(pkg, file)
			if known && variant == "" {
				continue
			}
			eligible := known && variantEligible(variant)
			for _, declaration := range file.Decls {
				function, _ := declaration.(*ast.FuncDecl)
				if function == nil {
					continue
				}
				if object, _ := pkg.TypesInfo.Defs[function.Name].(*types.Func);
					object != nil {
					v.note(test, object, eligible)
				}
			}
		}
	}
}

func (v *VariantFacts) note(test bool, function *types.Func, eligible bool) {
	key := variantFunctionKey(function)
	identity := stableFunctionIdentity(function)
	if existing := v.functions[key]; existing != nil {
		existing.eligible = existing.eligible && eligible && existing.identity == identity
		existing.testOnly = existing.testOnly && test
		return
	}
	v.functions[key] = &variantFunction{
		identity: identity,
		packagePath: function.Pkg().Path(),
		testOnly: test,
		eligible: eligible,
		families: make(map[variantFamily]map[variantAtom]struct{}),
	}
}

// observe records the facts one analysis derived for a definition, which
// noteLayer has noted. Package variants of one target, such as a package
// and its test variant, define the function more than once; only the
// facts every definition derives remain.
func (v *VariantFacts) observe(function *types.Func, family variantFamily, atoms ...variantAtom) {
	noted := v.functions[variantFunctionKey(function)]
	observed := make(map[variantAtom]struct{}, len(atoms))
	for _, atom := range atoms {
		observed[atom] = struct{}{}
	}
	existing, found := noted.families[family]
	if !found {
		noted.families[family] = observed
		return
	}
	maps.DeleteFunc(
		existing,
		func(atom variantAtom, _ struct{}) bool {
			_, kept := observed[atom]
			return !kept
		},
	)
}

// variantFunctionKey names a function by its package path, receiver type
// name and name, which a sibling on another target shares even when its
// signature differs.
func variantFunctionKey(function *types.Func) string {
	key := function.Pkg().Path() + "." + function.Name()
	if receiver := function.Signature().Recv(); receiver != nil {
		named := types.Unalias(receiver.Type())
		if pointer, ok := named.(*types.Pointer); ok {
			named = types.Unalias(pointer.Elem())
		}
		if typed, ok := named.(*types.Named); ok {
			key = function.Pkg().Path() +
				"." +
				typed.Obj().Name() +
				"." +
				function.Name()
		}
	}
	return key
}

// variantEligible reports whether a file's selection, as sourceVariant
// returns it, depends only on what a configured target enumerates: GOOS,
// GOARCH and cgo. Any other build term, such as a custom tag or a release
// tag, keeps the file's facts withheld.
func variantEligible(variant string) bool {
	for _, part := range strings.Split(variant, "\n") {
		if !constraint.IsGoBuild(part) && !constraint.IsPlusBuild(part) {
			// A cgo header or a file-name suffix.
			continue
		}
		expression, err := constraint.Parse(part)
		if err != nil {
			return false
		}
		eligible := true
		expression.Eval(
			func(tag string) bool {
				eligible = eligible &&
					(knownBuildOS[tag] ||
						knownBuildArch[tag] ||
						tag == "cgo" ||
						tag == "unix")
				return true
			},
		)
		if !eligible {
			return false
		}
	}
	return true
}

func (v *VariantFacts) observeNoReturn(function *types.Func, definition *noReturnDefinition) {
	atoms := make([]variantAtom, 0, 3)
	for kind, holds := range
		map[variantAtomKind]bool{
			variantNoReturn: definition.noReturn,
			variantTestingSkip: definition.testingSkip,
			variantTestingFailure: definition.testingFailure,
		} {
		if holds {
			atoms = append(atoms, variantAtom{kind: kind})
		}
	}
	v.observe(function, variantNoReturnFamily, atoms...)
}

// observeParameterEffects builds and records the parameter and receiver
// summaries of the analysis's variant definitions.
func (v *VariantFacts) observeParameterEffects(analysis *parameterEffectAnalysis) {
	for function, definition := range analysis.definitions {
		if !definition.variant || definition.signature == nil {
			continue
		}
		atoms := make([]variantAtom, 0)
		if definition.signature.Recv() != nil {
			if summary := analysis.buildReceiver(definition); summary.Known {
				atoms = append(
					atoms,
					variantAtom{kind: variantReceiver, parameter: summary},
				)
			}
		}
		for index := range definition.signature.Params().Len() {
			if summary := analysis.build(definition, index); summary.Known {
				atoms = append(
					atoms,
					variantAtom{
						kind: variantParameter,
						index: index,
						parameter: summary,
					},
				)
			}
		}
		v.observe(function, variantParameterFamily, atoms...)
	}
}

// observeHTTPBodies builds and records the body effects of the analysis's
// variant definitions.
func (v *VariantFacts) observeHTTPBodies(analysis *httpBodyAnalysis) {
	for function, definition := range analysis.variants {
		atoms := make([]variantAtom, 0)
		for index := range function.Signature().Params().Len() {
			if effect := analysis.build(function, definition, index);
				effect != rules.HTTPBodyUnknown {
				atoms = append(
					atoms,
					variantAtom{
						kind: variantHTTPBody,
						index: index,
						body: effect,
					},
				)
			}
		}
		v.observe(function, variantHTTPBodyFamily, atoms...)
	}
}

// observeHTTPResponseResults builds and records the owned response results
// of the analysis's variant definitions.
func (v *VariantFacts) observeHTTPResponseResults(analysis *httpResponseResultAnalysis) {
	for index := range analysis.variants {
		definition := &analysis.variants[index]
		atoms := make([]variantAtom, 0)
		for result := range analysis.buildDefinition(definition) {
			atoms = append(atoms, variantAtom{kind: variantHTTPResponse, index: result})
		}
		v.observe(definition.function, variantHTTPResponseFamily, atoms...)
	}
}

// noteSources records the sources a load read.
func (v *VariantFacts) noteSources(sources PackageSourceSet) {
	for _, path := range sources.Paths() {
		file, _ := sources.Lookup(path)
		v.sources[path] = file.Digest()
		directory := filepath.Dir(path)
		if _, listed := v.directories[directory]; !listed {
			v.directories[directory] = goFilesIn(directory)
		}
	}
}

// goFilesIn lists the Go files of a directory, or nil when it cannot be
// read.
func goFilesIn(directory string) []string {
	entries, _ := os.ReadDir(directory)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".go") {
			names = append(names, entry.Name())
		}
	}
	return names
}

// digest identifies the record's facts, which key every run that reads
// them.
func (v *VariantFacts) digest() cache.Digest {
	lines := make([]string, 0, len(v.functions))
	for key, function := range v.functions {
		for _, atoms := range function.families {
			for atom := range atoms {
				lines = append(
					lines,
					fmt.Sprintf("%s\x00%s\x00%v", key, function.identity, atom),
				)
			}
		}
	}
	slices.Sort(lines)
	return cache.DigestOf([]byte(strings.Join(lines, "\n")))
}

// addVariantFacts adds the facts every target agrees on to a target's own
// facts. A contract's parameter or receiver effect stays first.
func (f *nativeEffectFacts) addVariantFacts(variants *VariantFacts) {
	for _, function := range variants.functions {
		identity := function.identity
		for _, atoms := range function.families {
			for atom := range atoms {
				f.addVariantAtom(identity, atom)
			}
		}
	}
}

func (f *nativeEffectFacts) addVariantAtom(identity string, atom variantAtom) {
	switch atom.kind {
	case variantNoReturn:
		f.noReturns[identity] = struct{}{}
	case variantTestingSkip:
		f.testingSkips[identity] = struct{}{}
	case variantTestingFailure:
		f.testingFailures[identity] = struct{}{}
	case variantParameter:
		if f.parameters[identity] == nil {
			f.parameters[identity] = make(map[int]rules.ParameterEffectSummary)
		}
		if _, configured := f.parameters[identity][atom.index]; !configured {
			f.parameters[identity][atom.index] = atom.parameter
		}
	case variantReceiver:
		if _, configured := f.receivers[identity]; !configured {
			f.receivers[identity] = atom.parameter
		}
	case variantHTTPBody:
		if f.httpBodies[identity] == nil {
			f.httpBodies[identity] = make(map[int]rules.HTTPBodyEffect)
		}
		f.httpBodies[identity][atom.index] = atom.body
	case variantHTTPResponse:
		if f.httpResponses[identity] == nil {
			f.httpResponses[identity] = make(map[int]struct{})
		}
		f.httpResponses[identity][atom.index] = struct{}{}
	}
}
