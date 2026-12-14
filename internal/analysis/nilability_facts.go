package analysis

import (
	"context"
	"encoding/binary"
	"go/ast"
	"go/token"
	"go/types"
	"hash"
	"maps"
	"slices"
	"sort"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/types/objectpath"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/nilability"
)

// addNilabilityFacts solves the nilability summaries of packages_ in
// dependency order, wave by wave like the purity facts, and records the
// facts of their exported functions and methods. Each package reads the
// facts of the packages before it. This is phase 1 of the design note's
// Facts And Cache section: the facts are bound into the native effects
// digest, and the per-package cache bridge is a separate step.
//
// noReturn tells which calls never return, so their blocks end as they do in
// the rule tier's SSA.
func addNilabilityFacts(
	ctx context.Context,
	packages_ []*packages.Package,
	facts *nativeEffectFacts,
	fieldOwners *contracts.FieldOwners,
	noReturn func(*types.Func) bool,
) error {
	facts.noteTestVariants(packages_)
	facts.noteForeignGlobalWrites(packages_)
	facts.noteBuildVariants(packages_)
	// A package recompiled for another package's test shares the ordinary
	// package's identity; solving it would join a test's view into the
	// facts its ordinary importers read.
	packages_ = slices.DeleteFunc(slices.Clone(packages_), recompiledForTest)
	// The caller's index spans its whole solve, so each declaring package
	// is walked once however many waves read it (DEVELOP-7389).
	declaredField := func(field *types.Var) (nilability.State, bool) {
		return facts.NilabilityField(fieldOwners, field)
	}
	for _, wave := range purityWaves(packages_) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(wave) > 0 {
			facts.nilabilityPrograms++
		}
		for _, ssaPackage := range buildNilabilityWave(wave, noReturn) {
			if err := ctx.Err(); err != nil {
				return err
			}
			solved := nilability.NewPackage(
				ssaPackage,
				nilability.Config{
					Dependency: facts.Nilability,
					Declared: facts.NilabilityDeclared,
					DependencyGlobal: facts.DependencyGlobalState,
					WrittenElsewhere: facts.WrittenElsewhere,
					DeclaredField: declaredField,
					BuildVariant: facts.BuildVariant,
					BuildVariantFile: facts.BuildVariantFile,
				},
			)
			if err := facts.addPackageNilability(solved); err != nil {
				return err
			}
		}
	}
	return nil
}

// noteNilabilityWriters records the test variants and the writers of other
// packages' variables among the roots and the other loaded packages before
// any summary is solved, so every loaded writer is known whatever layer it
// is in (DEVELOP-7150). It keeps the roots' writes into the local packages
// the layers solve, within prefixes, which a session compares after an
// edit to tell whether the summaries must be solved again.
func (f *nativeEffectFacts) noteNilabilityWriters(
	roots []*packages.Package,
	loaded []*packages.Package,
	prefixes []string,
) {
	f.noteTestVariants(append(slices.Clone(roots), loaded...))
	f.rootGlobalWrites = f.localGlobalIdentities(f.noteForeignGlobalWrites(roots), prefixes)
	f.noteForeignGlobalWrites(loaded)
}

// rootGlobalWrites lists, as noteNilabilityWriters keeps them, the roots'
// writes into the variables of local packages within prefixes.
func rootGlobalWrites(roots []*packages.Package, prefixes []string) []string {
	scratch := newNativeEffectFacts()
	scratch.noteTestVariants(roots)
	return scratch.localGlobalIdentities(scratch.noteForeignGlobalWrites(roots), prefixes)
}

// localGlobalIdentities keys, sorted and once each, the variables of the
// local packages within prefixes. A test variant's variables are kept,
// keyed by the variant: the variant's own summaries read them as Unknown
// only while a write exists, so a session that adds or removes such a
// write must load its facts again (DEVELOP-7439).
func (f *nativeEffectFacts) localGlobalIdentities(
	variables []*types.Var,
	prefixes []string,
) []string {
	encoder := new(objectpath.Encoder)
	identities := make([]string, 0, len(variables))
	for _, variable := range variables {
		if !effectPathWithinModules(variable.Pkg().Path(), prefixes) {
			continue
		}
		if identity, named := f.variantIdentity(variable, encoder); named {
			identities = append(identities, identity)
		}
	}
	slices.Sort(identities)
	return slices.Compact(identities)
}

// addPackageNilability records the facts of one solved package's exported
// functions and methods.
func (f *nativeEffectFacts) addPackageNilability(solved *nilability.Package) error {
	exports, err := solved.Export()
	if err != nil {
		return err
	}
	// One encoder per package shares objectpath's traversal.
	encoder := new(objectpath.Encoder)
	for _, export := range exports {
		if err := f.addNilability(export.Object, export.Fact, encoder); err != nil {
			return err
		}
	}
	states := make(map[string]nilability.State)
	for variable, state := range solved.ExportedGlobalStates() {
		if identity, named := f.variantIdentity(variable, encoder); named {
			states[identity] = state
			f.nilabilityPaths[variable.Pkg().Path()] = true
		}
	}
	// Each variant has its own identities, so a package solved twice
	// records the same facts; a variable keeps its state only if both
	// solves agree, and is Unknown otherwise.
	for _, identity := range
		solved.ExportedGlobalIdentities(
			func(variable *types.Var) (string, bool) {
				return f.variantIdentity(variable, encoder)
			},
		) {
		state, known := states[identity]
		if !known {
			state = nilability.Unknown
		}
		if existing, seen := f.globalStates[identity]; seen && existing != state {
			state = nilability.Unknown
		}
		f.globalStates[identity] = state
	}
	return nil
}

// objectIdentity keys a package-level object by its package path and
// objectpath.
func objectIdentity(object types.Object, encoder *objectpath.Encoder) (string, bool) {
	if object == nil || object.Pkg() == nil {
		return "", false
	}
	path, err := encoder.For(object)
	if err != nil {
		return "", false
	}
	return object.Pkg().Path() + "\x00" + string(path), true
}

// noteTestVariants records, for packages and everything they import, the
// types of the variants that compile a package's test files, its internal
// test variant and its external test package, and the package each tests.
// It runs before any of them is solved or read, so identities never change
// once computed. A package only recompiled for a test keeps the ordinary
// identity: nothing solves it, and its readers read the ordinary facts.
func (f *nativeEffectFacts) noteTestVariants(packages_ []*packages.Package) {
	f.nilabilityMutex.Lock()
	defer f.nilabilityMutex.Unlock()
	packages.Visit(
		packages_,
		nil,
		func(pkg *packages.Package) {
			if pkg.ForTest != "" && pkg.Types != nil && !recompiledForTest(pkg) {
				f.testVariants[pkg.Types] = pkg.ForTest
			}
		},
	)
}

// recompiledForTest reports whether a package is an ordinary package
// recompiled because it imports another package's internal test variant,
// rather than a variant that compiles test files.
func recompiledForTest(pkg *packages.Package) bool {
	return pkg.ForTest != "" &&
		pkg.PkgPath != pkg.ForTest &&
		pkg.PkgPath != pkg.ForTest + "_test"
}

// variantIdentity keys a package-level object by objectIdentity, marked
// with the package a test variant's object tests, so each variant's facts
// stay apart. A non-test importer reads only the ordinary package's.
func (f *nativeEffectFacts) variantIdentity(
	object types.Object,
	encoder *objectpath.Encoder,
) (string, bool) {
	identity, named := objectIdentity(object, encoder)
	if !named {
		return "", false
	}
	return f.variantPrefix(object.Pkg()) + identity, true
}

// variantPrefix marks the identities of a test variant's objects.
func (f *nativeEffectFacts) variantPrefix(pkg *types.Package) string {
	if forTest, test := f.testVariants[pkg]; test {
		return "[" + forTest + ".test]\x00"
	}
	return ""
}

// noteForeignGlobalWrites records the exported package variables that a
// package stores into, or takes the address of, from outside the package
// that declares them, as main setting a library's default before use. Such
// a variable's state after its package's initialization says nothing about
// what its readers see, so it reads as Unknown. It returns the variables
// it records.
func (f *nativeEffectFacts) noteForeignGlobalWrites(packages_ []*packages.Package) []*types.Var {
	if f == nil {
		return nil
	}
	f.nilabilityMutex.Lock()
	defer f.nilabilityMutex.Unlock()
	encoder := new(objectpath.Encoder)
	var noted []*types.Var
	for _, pkg := range packages_ {
		if pkg == nil || pkg.TypesInfo == nil || pkg.Types == nil {
			continue
		}
		for _, variable := range foreignGlobalWrites(pkg) {
			// A test package's write into an ordinary package's variable
			// runs only in a test binary, so it leaves what production
			// readers see alone (DEVELOP-7174).
			if pkg.ForTest != "" && f.variantPrefix(variable.Pkg()) == "" {
				continue
			}
			if identity, named := f.variantIdentity(variable, encoder); named {
				f.foreignWrittenGlobals[identity] = true
				noted = append(noted, variable)
			}
		}
	}
	return noted
}

// foreignGlobalWrites lists the exported package variables of other
// packages that pkg's syntax assigns, increments or takes the address of.
func foreignGlobalWrites(pkg *packages.Package) []*types.Var {
	var written []*types.Var
	note := func(expression ast.Expr) {
		expression = ast.Unparen(expression)
		var name *ast.Ident
		switch target := expression.(type) {
		case *ast.Ident:
			name = target
		case *ast.SelectorExpr:
			name = target.Sel
		default:
			return
		}
		variable, isVar := pkg.TypesInfo.Uses[name].(*types.Var)
		if isVar &&
			variable.Exported() &&
			variable.Pkg() != nil &&
			variable.Pkg() != pkg.Types &&
			variable.Parent() == variable.Pkg().Scope() {
			written = append(written, variable)
		}
	}
	for _, file := range pkg.Syntax {
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.AssignStmt:
					if node.Tok != token.DEFINE {
						for _, target := range node.Lhs {
							note(target)
						}
					}
				case *ast.IncDecStmt:
					note(node.X)
				case *ast.RangeStmt:
					if node.Tok == token.ASSIGN {
						note(node.Key)
						note(node.Value)
					}
				case *ast.UnaryExpr:
					if node.Op == token.AND {
						note(node.X)
					}
				}
				return true
			},
		)
	}
	return written
}

// DependencyGlobalState returns the state a dependency's facts record for
// an exported package variable after its package's initialization, NonNil
// or MayNil, and whether one is recorded.
func (f *nativeEffectFacts) DependencyGlobalState(variable *types.Var) (nilability.State, bool) {
	if f == nil ||
		variable == nil ||
		variable.Pkg() == nil ||
		!f.nilabilityPaths[variable.Pkg().Path()] {
		return nilability.Unknown, false
	}
	f.nilabilityMutex.Lock()
	identity, named := f.variantIdentity(variable, new(objectpath.Encoder))
	f.nilabilityMutex.Unlock()
	if !named || f.foreignWrittenGlobals[identity] {
		return nilability.Unknown, false
	}
	switch state := f.globalStates[identity]; state {
	case nilability.NonNil, nilability.MayNil:
		return state, true
	}
	return nilability.Unknown, false
}

// WrittenElsewhere reports whether a loaded package stores into a package
// variable, or takes its address, from outside the package that declares
// it, as noteForeignGlobalWrites records. The declaring package's own
// summaries then read it as Unknown, as its readers in other packages do
// (DEVELOP-7439).
func (f *nativeEffectFacts) WrittenElsewhere(variable *types.Var) bool {
	if f == nil || variable == nil || variable.Pkg() == nil {
		return false
	}
	f.nilabilityMutex.Lock()
	defer f.nilabilityMutex.Unlock()
	identity, named := f.variantIdentity(variable, new(objectpath.Encoder))
	return named && f.foreignWrittenGlobals[identity]
}

// buildNilabilityWave builds the SSA packages of one wave in dependency
// order, with their imports created from export data. Like the rule tier's
// SSA, calls to functions known never to return end their blocks, so a
// dependency is summarized the same way as when it is linted.
func buildNilabilityWave(wave []*packages.Package, noReturn func(*types.Func) bool) []*ssa.Package {
	if len(wave) == 0 {
		return nil
	}
	program := ssa.NewProgram(wave[0].Fset, ssa.BuilderMode(0))
	program.SetNoReturn(noReturn)
	created := make(map[*types.Package]bool)
	built := make([]*ssa.Package, 0, len(wave))
	for _, pkg := range wave {
		created[pkg.Types] = true
		built = append(
			built,
			program.CreatePackage(pkg.Types, pkg.Syntax, pkg.TypesInfo, true),
		)
	}
	visited := make(map[*packages.Package]bool)
	var createImports func(*packages.Package)
	createImports = func(pkg *packages.Package) {
		if visited[pkg] {
			return
		}
		visited[pkg] = true
		for _, path := range sortedImportPaths(pkg) {
			imported := pkg.Imports[path]
			if imported == nil || imported.Types == nil {
				continue
			}
			if !created[imported.Types] {
				created[imported.Types] = true
				program.CreatePackage(imported.Types, nil, nil, true)
			}
			createImports(imported)
		}
	}
	for _, pkg := range wave {
		createImports(pkg)
	}
	for _, ssaPackage := range built {
		ssaPackage.Build()
	}
	return built
}

// nilabilityIdentity keys a function's fact by its package path and
// objectpath, the persistent identity the cache specification defines. It
// reports false for an object objectpath cannot name.
func nilabilityIdentity(function *types.Func, encoder *objectpath.Encoder) (string, bool) {
	if function == nil || function.Pkg() == nil {
		return "", false
	}
	path, err := encoder.For(function.Origin())
	if err != nil {
		return "", false
	}
	return function.Pkg().Path() + "\x00" + string(path), true
}

// addNilability records a fact. Each variant of a package records its
// functions under its own identity; a package solved twice records the
// same fact, and joining them keeps it.
func (f *nativeEffectFacts) addNilability(
	function *types.Func,
	fact nilability.FunctionNilability,
	encoder *objectpath.Encoder,
) error {
	identity, named := nilabilityIdentity(function, encoder)
	if !named {
		return nil
	}
	f.nilabilityMutex.Lock()
	identity = f.variantPrefix(function.Pkg()) + identity
	f.nilabilityMutex.Unlock()
	f.nilabilityPaths[function.Pkg().Path()] = true
	if existing, found := f.nilability[identity]; found {
		joined, err := nilability.NewFact(
			nilability.JoinSummaries(existing.Summary(), fact.Summary()),
		)
		if err != nil {
			return err
		}
		fact = joined
	}
	f.nilability[identity] = fact
	return nil
}

// Nilability implements rules.EffectFacts: the summary a dependency's
// facts record for an exported function or method.
func (f *nativeEffectFacts) Nilability(function *types.Func) (nilability.Summary, bool) {
	// Most calls go to packages with no facts, such as the standard
	// library; they need no objectpath, which is costly to compute.
	if f == nil ||
		function == nil ||
		function.Pkg() == nil ||
		!f.nilabilityPaths[function.Pkg().Path()] {
		return nilability.Summary{}, false
	}
	identity, named := f.cachedNilabilityIdentity(function)
	if !named {
		return nilability.Summary{}, false
	}
	fact, found := f.nilability[identity]
	if !found {
		return nilability.Summary{}, false
	}
	return fact.Summary(), true
}

// cachedNilabilityIdentity memoizes nilabilityIdentity, since the rule
// tier looks up the same callees many times.
func (f *nativeEffectFacts) cachedNilabilityIdentity(function *types.Func) (string, bool) {
	f.nilabilityMutex.Lock()
	defer f.nilabilityMutex.Unlock()
	if identity, found := f.nilabilityIdentities[function]; found {
		return identity, identity != ""
	}
	identity, named := nilabilityIdentity(function, new(objectpath.Encoder))
	if named {
		identity = f.variantPrefix(function.Pkg()) + identity
	}
	f.nilabilityIdentities[function] = identity
	return identity, named
}

func cloneNilabilityFact(fact nilability.FunctionNilability) nilability.FunctionNilability {
	fact.Results = slices.Clone(fact.Results)
	fact.Params = slices.Clone(fact.Params)
	return fact
}

// writeNilabilityDigest binds every fact's identity and canonical encoding
// into the native effects digest, so a changed summary changes it.
func writeNilabilityDigest(f *nativeEffectFacts, digest hash.Hash, scratch []byte) {
	identities := make([]string, 0)
	if f != nil {
		for identity := range f.nilability {
			identities = append(identities, identity)
		}
	}
	sort.Strings(identities)
	for _, identity := range identities {
		fact := f.nilability[identity]
		encoded, err := fact.MarshalBinary()
		if err != nil {
			// addNilability only stores facts NewFact validated.
			panic("nilability fact does not encode: " + err.Error())
		}
		writeEffectDigestTag(digest, effectDigestTagNilability)
		writeEffectIdentity(digest, scratch, identity)
		binary.BigEndian.PutUint64(scratch, uint64(len(encoded)))
		_, _ = digest.Write(scratch)
		_, _ = digest.Write(encoded)
	}
	globals := make([]string, 0)
	if f != nil {
		for identity, state := range f.globalStates {
			switch state {
			case nilability.NonNil, nilability.MayNil:
				globals = append(globals, identity)
			}
		}
	}
	if f != nil {
		written := make([]string, 0, len(f.foreignWrittenGlobals))
		for identity := range f.foreignWrittenGlobals {
			written = append(written, identity)
		}
		sort.Strings(written)
		for _, identity := range written {
			writeEffectDigestTag(digest, effectDigestTagForeignWrittenGlobal)
			writeEffectIdentity(digest, scratch, identity)
		}
	}
	sort.Strings(globals)
	for _, identity := range globals {
		writeEffectDigestTag(digest, effectDigestTagGlobalState)
		_, _ = digest.Write([]byte{byte(f.globalStates[identity])})
		writeEffectIdentity(digest, scratch, identity)
	}
}

// recordedNoReturn is the no-return predicate of the dependency layers: the
// authoritative functions and those the facts record, which each layer adds
// before its nilability facts.
func recordedNoReturn(facts *nativeEffectFacts) func(*types.Func) bool {
	return func(function *types.Func) bool {
		return isAuthoritativeNoReturn(function) || facts.noReturn(function)
	}
}

// noteBuildVariants classifies the functions and package variables
// packages_ define in build-variant or cgo files, or none for one target
// of a configured matrix. A function withheld in any run stays so.
func (f *nativeEffectFacts) noteBuildVariants(packages_ []*packages.Package) {
	for function, use := range f.variantUses(packages_) {
		f.buildVariants[function] = max(f.buildVariants[function], use)
	}
	if !f.perTarget {
		maps.Copy(f.buildVariantFiles, buildVariantFiles(packages_))
	}
}

// BuildVariant implements rules.EffectFacts: whether function is defined
// in a build-variant or cgo file, so its nilability fact is not exported,
// and whether its summary is withheld from callers in its package too.
func (f *nativeEffectFacts) BuildVariant(function *types.Func) (variant bool, withheld bool) {
	if f == nil {
		return false, false
	}
	use := f.buildVariants[function]
	return use != buildInvariant, use == variantWithheld
}

// BuildVariantFile implements rules.EffectFacts: whether a file is a
// build-variant or cgo file, whose package variables keep only a non-nil
// state (DEVELOP-7462).
func (f *nativeEffectFacts) BuildVariantFile(file *token.File) bool {
	return f != nil && f.buildVariantFiles[file]
}
