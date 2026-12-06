package rules

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/callgraph/rta"
	"golang.org/x/tools/go/ssa"
)

type unreachableFromMainRule struct{}

// NewUnreachableFromMainRule constructs the rule for exported functions and
// methods in internal packages that no main package can reach.
func NewUnreachableFromMainRule() Rule {
	return unreachableFromMainRule{}
}

func (unreachableFromMainRule) Metadata() Metadata {
	includeTestsDefault := BooleanOption(false)
	rootsDefault := StringsOption([]string{})
	return Metadata{
		ID: "unreachable-from-main",
		Summary: "detects exported functions, methods, types, fields, constants, and variables in internal packages that no main package reaches or uses",
		Documentation: "Code under an internal directory can only be imported from below its parent directory, so in an application module an exported function or method there that no main package can reach is dead, even though unused-identifier and Staticcheck treat every exported identifier as used. The rule builds the whole program and runs rapid type analysis (RTA) from the init and main functions of every main package in the load, the analysis golang.org/x/tools/cmd/deadcode uses, and reports exported functions and methods in internal packages that it never reaches. It also reports exported types, constants, package variables, and fields of used struct types there that no reachable code refers to, directly or through another used declaration.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresDependencySyntax: true,
		Categories: []Category{CategoryMaintainability},
		TargetMatrix: TargetMatrixMerge{
			Intersect: true,
			PackageMessageKeys: []string{"unmatched-root"},
		},
		Options: []OptionMetadata{
			{
				Name: "include-tests",
				Summary: "also start the analysis from the tests, benchmarks, fuzz targets, and examples of every package in the load",
				Kind: OptionBoolean,
				Default: &includeTestsDefault,
			},
			{
				Name: "roots",
				Summary: "extra entry points reached by reflection, plugins, or generated registries, written as import/path.Function or import/path.Type.Method",
				Kind: OptionStrings,
				Default: &rootsDefault,
			},
		},
		KnownLimitations: []string{
			"Reachability is judged from the main packages in the load, so lint the whole module; a load without a main package reports nothing, and a load that omits some main packages reports what only those reach. A configured root in a loaded package that matches no function is reported on that package.",
			"Calls made only through go:linkname, assembly, or reflection on method names RTA cannot model are not seen; list such entry points in roots.",
			"Code with no SSA body, a cgo file or every file of a package whose cgo file initializes a package variable, is read from its type information alone, so everything it names counts as reached and used, even inside functions nothing reaches, along with every method of the named types it names.",
			"The result holds for one GOOS, GOARCH, cgo, and build-tag selection, so code used only under another is reported unless analysis.targets lists it; a target matrix reports only what every target compiling the file reports, and a root is unmatched only when no target compiling its package resolves it.",
			"A target matrix entry that loads no main package, or no main package in a module, abstains for that module's packages, so the matrix judges their findings and unmatched roots by the other targets alone.",
			"Methods promoted into a generic exported type from an embedded internal type are not entry points, so they are reported when only that type's users could call them.",
			"Configured roots declared only in test files are reported as unmatched while include-tests is off, because test files are then not loaded into the analysis.",
			"A module nested below the application's path can import its internal packages; its public API counts as an entry point only when the load includes it, for example through a go.work workspace.",
			"Only modules that contain a main package are judged, and the exported functions and methods of their public, non-main packages, and the exported methods of every named type that API accepts or returns or that implements an interface it exposes, count as entry points, so internal code used only by that API is not reported.",
			"Packages with type errors anywhere in the program disable the rule for the load rather than risk reporting live code.",
			"The whole program, including the standard library, is loaded from source and converted to SSA, which costs seconds on a large application.",
			"A value converted to an interface counts as using every exported field of its struct type, because encoders and other reflection may read them; a compile-time assertion such as var _ I = (*T)(nil) counts as a use of I and T.",
			"Constants count as used together with the rest of their const block.",
			"An exported package variable whose initializer calls anything other than a conversion, a builtin, errors.New, or fmt.Errorf is never reported, because it may be kept for a side effect such as a registration.",
			"No fix is offered because removing an unreachable function may leave other code unused and is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Remove an unreachable internal function",
				Incorrect: "// internal/store/store.go\nfunc Load() {}\nfunc LegacyLoad() {} // no main package calls it",
				Correct: "// internal/store/store.go\nfunc Load() {}",
			},
		},
	}
}

func (unreachableFromMainRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("unreachable-from-main requires type information")
	}
	includeTests, _ := ctx.BooleanOption("include-tests")
	roots, _ := ctx.StringsOption("roots")
	key := fmt.Sprintf("reachability tests=%t roots=%q", includeTests, roots)
	value, err := ctx.ProgramValue(
		key,
		func() (any, error) {
			views, found := ctx.ProgramPackages()
			if !found {
				return nil, fmt.Errorf(
					"unreachable-from-main requires program packages",
				)
			}
			return analyzeMainReachability(views, includeTests, roots)
		},
	)
	if err != nil {
		return nil, err
	}
	reachability := value.(*mainReachability)
	if reachability.illTyped {
		return []PackageFinding{}, nil
	}
	if !reachability.analyzed || !reachability.mainModules[packageModulePath(ctx)] {
		ctx.Abstain()
		return []PackageFinding{}, nil
	}
	findings, err := unmatchedRootFindings(
		ctx,
		reachability.unmatchedRoots[ctx.Package().Path()],
	)
	if err != nil || !internalPackagePath(ctx.Package().Path()) {
		return findings, err
	}
	for _, file := range ctx.Files() {
		if !file.Target() ||
			file.Syntax() == nil ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		for _, declaration := range file.Syntax().Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function == nil || function.Body == nil || !function.Name.IsExported() {
				continue
			}
			position := ctx.FileSet().PositionFor(function.Name.Pos(), false)
			if reachability.reachable[mainReachabilityKey{
				position.Filename,
				position.Offset,
			}] {
				continue
			}
			range_, err := file.Range(function.Name)
			if err != nil {
				return nil, err
			}
			kind, name := "function", function.Name.Name
			if object, ok := ctx.Info().Defs[function.Name].(*types.Func); ok {
				kind, name = unusedObjectDescription(object)
			}
			findings = append(
				findings,
				PackageFinding{
					File: file,
					Finding: Finding{
						MessageKey: "unreachable-from-main",
						Message: fmt.Sprintf(
							"%s %s is not reachable from any main package",
							kind,
							name,
						),
						Range: range_,
						Help: "remove the unreachable " +
							kind +
							", or list it in the rule's roots option when it is reached another way",
					},
				},
			)
		}
	}
	declarations, err := unreachableDeclarationFindings(ctx, reachability.used)
	if err != nil {
		return nil, err
	}
	return append(findings, declarations...), nil
}

// unmatchedRootFindings reports configured roots that name this package but
// match none of its functions, at the package clause of its first non-test
// target file, so a stale root does not silently keep reporting.
func unmatchedRootFindings(ctx *PackageContext, roots []string) ([]PackageFinding, error) {
	findings := make([]PackageFinding, 0, len(roots))
	if len(roots) == 0 {
		return findings, nil
	}
	for _, file := range ctx.Files() {
		if !file.Target() ||
			file.Syntax() == nil ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		range_, err := file.Range(file.Syntax().Name)
		if err != nil {
			return nil, err
		}
		for _, root := range roots {
			findings = append(
				findings,
				PackageFinding{
					File: file,
					Finding: Finding{
						MessageKey: "unmatched-root",
						Message: fmt.Sprintf(
							"configured root %q matches no function in this package",
							root,
						),
						Range: range_,
						Help: "correct or remove the entry in the rule's roots option",
					},
				},
			)
		}
		return findings, nil
	}
	return findings, nil
}

// internalPackagePath reports whether an import path has an internal element,
// which limits its importers to the enclosing tree.
func internalPackagePath(path string) bool {
	return slices.Contains(strings.Split(path, "/"), "internal")
}

// nestedInMainModule reports whether a module is, or nests below, a main one.
func nestedInMainModule(module string, mainModules map[string]bool) bool {
	for main := range mainModules {
		if module != "" && (module == main || strings.HasPrefix(module, main + "/")) {
			return true
		}
	}
	return false
}

// packageModulePath returns the module path recorded for the callback's own
// package among the program views, or an empty path.
func packageModulePath(ctx *PackageContext) string {
	views, _ := ctx.ProgramPackages()
	for _, view := range views {
		if view.PackageID() == ctx.PackageID() {
			return view.ModulePath()
		}
	}
	return ""
}

type mainReachabilityKey struct {
	file string
	offset int
}

type mainReachability struct {
	analyzed bool
	// illTyped reports that the load has a selected package with type
	// errors, which disables the rule without abstaining from the target.
	illTyped bool
	mainModules map[string]bool
	reachable map[mainReachabilityKey]bool
	// used holds the declaration positions of package-level types,
	// constants, variables, and fields that reachable code uses.
	used map[mainReachabilityKey]bool
	// unmatchedRoots maps a loaded package path to the configured roots that
	// name it but match no function in it.
	unmatchedRoots map[string][]string
}

// analyzeMainReachability builds SSA for the whole program and returns the
// source positions of every function RTA reaches from the main packages.
// It reports analyzed=false when the load has no main package or a selected
// package with type errors. Only modules that contain a main package are
// judged, and their exported non-internal API counts as an entry point.
func analyzeMainReachability(
	views []PackageDependency,
	includeTests bool,
	extraRoots []string,
) (*mainReachability, error) {
	selected := make([]PackageDependency, 0, len(views))
	for _, view := range views {
		if view.Package() == nil || view.Info() == nil || view.FileSet() == nil {
			return nil, fmt.Errorf(
				"program package %q is missing type information",
				view.PackageID(),
			)
		}
		if !includeTests && testPackageID(view.PackageID()) {
			continue
		}
		if view.IllTyped() {
			return &mainReachability{illTyped: true}, nil
		}
		selected = append(selected, view)
	}
	if len(selected) == 0 {
		return &mainReachability{}, nil
	}
	fileSet := selected[0].FileSet()
	byTypes := make(map[*types.Package]PackageDependency, len(selected))
	for _, view := range selected {
		if view.FileSet() != fileSet {
			return nil, fmt.Errorf("program packages do not share one file set")
		}
		byTypes[view.Package()] = view
	}
	program, created := buildProgramSSA(fileSet, selected, byTypes)

	rootSet := make(map[string]bool, len(extraRoots))
	for _, root := range extraRoots {
		rootSet[normalizeRootName(root)] = true
	}
	matchedRoots := make(map[string]bool, len(rootSet))
	mainModules := make(map[string]bool)
	for _, view := range selected {
		if view.Package().Name() == "main" &&
			!testPackageID(view.PackageID()) &&
			created[view.Package()] != nil &&
			created[view.Package()].Func("main") != nil {
			mainModules[view.ModulePath()] = true
		}
	}
	if len(mainModules) == 0 {
		return &mainReachability{}, nil
	}
	roots := make([]*ssa.Function, 0)
	rootPositions := make([]token.Pos, 0)
	concrete := concreteTypes(selected)
	loadedPaths := make(map[string]bool, len(selected))
	for _, view := range selected {
		ssaPackage := created[view.Package()]
		if ssaPackage == nil {
			continue
		}
		testVariant := testPackageID(view.PackageID())
		if !testVariant {
			loadedPaths[view.Package().Path()] = true
		}
		// A public, non-main package of a module with a main package, or of a
		// module nested below one, is API that other modules may call, and a
		// nested module may import the parent's internal packages, so its
		// exported functions are roots.
		library := nestedInMainModule(view.ModulePath(), mainModules) &&
			!testVariant &&
			view.Package().Name() != "main" &&
			!internalPackagePath(view.Package().Path())
		if view.Package().Name() == "main" && !testVariant {
			if main := ssaPackage.Func("main"); main != nil {
				roots = append(roots, main)
			}
		}
		if (view.Package().Name() == "main" || testVariant || library) &&
			ssaPackage.Func("init") != nil {
			roots = append(roots, ssaPackage.Func("init"))
		}
		if library {
			roots = append(
				roots,
				exportedMethodRoots(program, view.Package(), concrete)...,
			)
		}
		for _, syntax := range viewSyntax(view) {
			testFile := strings.HasSuffix(
				fileSet.PositionFor(syntax.Pos(), false).Filename,
				"_test.go",
			)
			for _, declaration := range syntax.Decls {
				function, _ := declaration.(*ast.FuncDecl)
				if function == nil {
					continue
				}
				object, _ := view.Info().Defs[function.Name].(*types.Func)
				if object == nil {
					continue
				}
				name := qualifiedFunctionName(object)
				configured := rootSet[name]
				if configured {
					matchedRoots[name] = true
				}
				isRoot := configured ||
					(library && !testFile && exportedAPIFunction(object)) ||
					(testVariant &&
						testFile &&
						function.Recv == nil &&
						testEntryPoint(function.Name.Name))
				if !isRoot {
					continue
				}
				rootPositions = append(rootPositions, function.Name.Pos())
				concrete, live := concreteRoots(program.FuncValue(object))
				roots = append(roots, concrete...)
				rootPositions = append(rootPositions, live...)
			}
		}
	}
	// Code without SSA bodies in a judged module, such as a cgo file or a
	// package built from its types alone, may call or use anything its type
	// information records, so what it uses counts as reached and used.
	hiddenUses := make([]types.Object, 0)
	for _, view := range selected {
		if !nestedInMainModule(view.ModulePath(), mainModules) {
			continue
		}
		hiddenRoots, live := hiddenCallRoots(
			program,
			usesOutside(fileSet, view.Info(), ssaSyntax(view)),
		)
		roots = append(roots, hiddenRoots...)
		rootPositions = append(rootPositions, live...)
		hiddenUses = append(
			hiddenUses,
			usesOutside(fileSet, view.Info(), viewSyntax(view))...,
		)
	}
	unmatchedRoots := make(map[string][]string)
	for root := range rootSet {
		if path := rootPackagePath(root); !matchedRoots[root] && loadedPaths[path] {
			unmatchedRoots[path] = append(unmatchedRoots[path], root)
		}
	}
	for path := range unmatchedRoots {
		slices.Sort(unmatchedRoots[path])
	}
	result := rta.Analyze(roots, false)
	reachable := make(map[mainReachabilityKey]bool, len(result.Reachable) + len(rootPositions))
	for _, position := range rootPositions {
		physical := fileSet.PositionFor(position, false)
		reachable[mainReachabilityKey{physical.Filename, physical.Offset}] = true
	}
	for function := range result.Reachable {
		if function.Pos().IsValid() {
			position := fileSet.PositionFor(function.Pos(), false)
			reachable[mainReachabilityKey{position.Filename, position.Offset}] = true
		}
	}
	return &mainReachability{
		analyzed: true,
		mainModules: mainModules,
		reachable: reachable,
		used: usedDeclarations(
			selected,
			fileSet,
			reachable,
			result.Reachable,
			mainModules,
			hiddenUses,
		),
		unmatchedRoots: unmatchedRoots,
	}, nil
}

// buildProgramSSA builds SSA for the selected packages and every package
// they import, from syntax where a view has it and from export data
// otherwise.
func buildProgramSSA(
	fileSet *token.FileSet,
	selected []PackageDependency,
	byTypes map[*types.Package]PackageDependency,
) (*ssa.Program, map[*types.Package]*ssa.Package) {
	program := ssa.NewProgram(fileSet, ssa.InstantiateGenerics)
	created := make(map[*types.Package]*ssa.Package)
	var create func(*types.Package)
	create = func(package_ *types.Package) {
		if _, found := created[package_]; found {
			return
		}
		created[package_] = nil
		for _, imported := range package_.Imports() {
			create(imported)
		}
		view, found := byTypes[package_]
		if files := ssaSyntax(view); found && len(files) != 0 {
			created[package_] = program.CreatePackage(
				package_,
				files,
				view.Info(),
				true,
			)
			return
		}
		created[package_] = program.CreatePackage(package_, nil, nil, true)
	}
	for _, view := range selected {
		create(view.Package())
	}
	program.Build()
	return program, created
}

// ssaSyntax returns the syntax a view's SSA package is built from: all of
// the view's syntax, or none when that syntax misses a variable the type
// checker initializes and the package must be built from its types alone.
func ssaSyntax(view PackageDependency) []*ast.File {
	files := viewSyntax(view)
	if view.Info() == nil || !syntaxDeclaresInitializers(files, view.Info()) {
		return nil
	}
	return files
}

// usesOutside returns the objects that a package's type information records
// as used at positions outside the given syntax files, such as in cgo files
// the view has no syntax for, ordered by the position of their first use.
func usesOutside(fileSet *token.FileSet, info *types.Info, files []*ast.File) []types.Object {
	type use struct {
		position token.Pos
		object types.Object
	}
	covered := make(map[*token.File]bool, len(files))
	for _, file := range files {
		covered[fileSet.File(file.FileStart)] = true
	}
	uses := make([]use, 0)
	for identifier, object := range info.Uses {
		if object == nil || covered[fileSet.File(identifier.Pos())] {
			continue
		}
		uses = append(uses, use{identifier.Pos(), object})
	}
	slices.SortFunc(
		uses,
		func(left, right use) int {
			return cmp.Compare(left.position, right.position)
		},
	)
	objects := make([]types.Object, 0, len(uses))
	seen := make(map[types.Object]bool, len(uses))
	for _, item := range uses {
		if !seen[item.object] {
			seen[item.object] = true
			objects = append(objects, item.object)
		}
	}
	return objects
}

// hiddenCallRoots returns RTA roots and live positions for what code without
// SSA bodies uses: the functions and methods it names, and every method of
// the named types it names, which it may call or convert to an interface.
// Such code is a cgo file the view has no syntax for, or a whole package
// built from its types alone.
func hiddenCallRoots(program *ssa.Program, objects []types.Object) ([]*ssa.Function, []token.Pos) {
	roots := make([]*ssa.Function, 0)
	positions := make([]token.Pos, 0)
	for _, object := range objects {
		switch value := object.(type) {
		case *types.Func:
			positions = append(positions, value.Pos())
			// A method of an instantiated generic type has no SSA function of
			// its own; its generic origin holds the body.
			concrete, live := concreteRoots(program.FuncValue(value.Origin()))
			roots = append(roots, concrete...)
			positions = append(positions, live...)
		case *types.TypeName:
			named, ok := types.Unalias(value.Type()).(*types.Named)
			if !ok || types.IsInterface(named) {
				continue
			}
			for method := range named.Methods() {
				positions = append(positions, method.Pos())
				concrete, live := concreteRoots(program.FuncValue(method))
				roots = append(roots, concrete...)
				positions = append(positions, live...)
			}
		}
	}
	return roots, positions
}

// syntaxDeclaresInitializers reports whether the syntax files declare every
// package variable the type checker initializes. A view can lack the syntax
// of some files, such as cgo-generated ones, and building its package from
// partial syntax panics in go/ssa when an initializer names a variable from
// a missing file; such a package is created from its types alone.
func syntaxDeclaresInitializers(files []*ast.File, info *types.Info) bool {
	for _, initializer := range info.InitOrder {
		for _, variable := range initializer.Lhs {
			if !slices.ContainsFunc(
				files,
				func(file *ast.File) bool {
					return file.FileStart <= variable.Pos() &&
						variable.Pos() < file.FileEnd
				},
			) {
				return false
			}
		}
	}
	return true
}

// concreteRoots returns RTA roots for an entry point and the source
// positions of the functions it makes live. A function without type
// parameters is its own root. A generic function has no callable instance of
// its own, so its body, its closures, and the bodies of the generic functions
// it calls are walked: concrete functions and instances they reference become
// roots, and every generic function on the way counts as live by position.
func concreteRoots(function *ssa.Function) ([]*ssa.Function, []token.Pos) {
	if function == nil {
		return nil, nil
	}
	if function.TypeParams().Len() == 0 {
		return []*ssa.Function{function}, nil
	}
	roots := make([]*ssa.Function, 0)
	positions := make([]token.Pos, 0)
	seen := make(map[*ssa.Function]bool)
	pending := []*ssa.Function{function}
	for len(pending) != 0 {
		current := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		if seen[current] {
			continue
		}
		seen[current] = true
		positions = append(positions, current.Pos())
		visit := func(candidate *ssa.Function) {
			if candidate == nil || seen[candidate] {
				return
			}
			// An instantiation over the caller's type parameters has no body of
			// its own; its generic origin holds the callees.
			if origin := candidate.Origin();
				origin != nil && len(candidate.Blocks) == 0 {
				seen[candidate] = true
				pending = append(pending, origin)
				return
			}
			if candidate.TypeParams().Len() == 0 && candidate.Parent() == nil {
				seen[candidate] = true
				roots = append(roots, candidate)
				return
			}
			pending = append(pending, candidate)
		}
		for _, anonymous := range current.AnonFuncs {
			visit(anonymous)
		}
		for _, block := range current.Blocks {
			for _, instruction := range block.Instrs {
				if call, ok := instruction.(ssa.CallInstruction); ok {
					visit(call.Common().StaticCallee())
				}
				for _, operand := range instruction.Operands(nil) {
					if operand == nil {
						continue
					}
					if referenced, ok := (*operand).(*ssa.Function); ok {
						visit(referenced)
					}
				}
			}
		}
	}
	return roots, positions
}

// concreteTypes returns the non-generic, non-interface package-level named
// types of the non-test packages in the analysis.
func concreteTypes(selected []PackageDependency) []types.Type {
	result := make([]types.Type, 0)
	for _, view := range selected {
		if testPackageID(view.PackageID()) {
			continue
		}
		scope := view.Package().Scope()
		for _, name := range scope.Names() {
			typeName, ok := scope.Lookup(name).(*types.TypeName)
			if !ok || typeName.IsAlias() {
				continue
			}
			named, ok := typeName.Type().(*types.Named)
			if ok && named.TypeParams().Len() == 0 && !types.IsInterface(named) {
				result = append(result, named)
			}
		}
	}
	return result
}

// exportedMethodRoots returns the concrete exported methods, including
// promoted ones, of every named type a public package exposes: its exported
// types and aliases and, transitively, the named types its exported
// functions, variables, fields, and methods accept or return, and the types
// that implement an exposed interface, since callers in other modules can
// call methods on any of them.
func exportedMethodRoots(
	program *ssa.Program,
	package_ *types.Package,
	concrete []types.Type,
) []*ssa.Function {
	roots := make([]*ssa.Function, 0)
	seen := make(map[types.Type]bool)
	var expose func(types.Type)
	expose = func(type_ types.Type) {
		if type_ == nil || seen[type_] {
			return
		}
		seen[type_] = true
		// MethodValue returns nil for the methods of an uninstantiated generic
		// type, so instantiations such as Cache[string] keep their methods.
		if named, ok := types.Unalias(type_).(*types.Named);
			ok && !types.IsInterface(named) {
			for _, receiver := range []types.Type{named, types.NewPointer(named)} {
				for selection := range
					program.MethodSets.MethodSet(receiver).Methods() {
					if !selection.Obj().Exported() {
						continue
					}
					if method := program.MethodValue(selection); method != nil {
						roots = append(roots, method)
						expose(method.Signature)
					}
				}
			}
		}
		switch value := type_.Underlying().(type) {
		case *types.Pointer:
			expose(value.Elem())
		case *types.Slice:
			expose(value.Elem())
		case *types.Array:
			expose(value.Elem())
		case *types.Chan:
			expose(value.Elem())
		case *types.Map:
			expose(value.Key())
			expose(value.Elem())
		case *types.Signature:
			for variable := range value.Params().Variables() {
				expose(variable.Type())
			}
			for variable := range value.Results().Variables() {
				expose(variable.Type())
			}
		case *types.Struct:
			for field := range value.Fields() {
				if field.Exported() || field.Embedded() {
					expose(field.Type())
				}
			}
		case *types.Interface:
			// Callers reach an exposed interface's methods on whatever
			// implements it, so the implementing types are exposed too.
			for method := range value.Methods() {
				expose(method.Type())
			}
			if value.NumMethods() != 0 {
				for _, candidate := range concrete {
					if types.Implements(candidate, value) ||
						types.Implements(
							types.NewPointer(candidate),
							value,
						) {
						expose(candidate)
					}
				}
			}
		}
	}
	scope := package_.Scope()
	for _, name := range scope.Names() {
		object := scope.Lookup(name)
		if !object.Exported() {
			continue
		}
		switch object.(type) {
		case *types.TypeName, *types.Var, *types.Func:
			expose(object.Type())
		}
	}
	return roots
}

func viewSyntax(view PackageDependency) []*ast.File {
	files := view.Files()
	result := make([]*ast.File, 0, len(files))
	for _, file := range files {
		if file.Syntax() != nil {
			result = append(result, file.Syntax())
		}
	}
	return result
}

// testPackageID reports whether a go/packages ID names a test variant or an
// external test package. The loader drops generated test mains.
func testPackageID(id string) bool {
	return strings.Contains(id, " [")
}

// exportedAPIFunction reports whether another module can call the function:
// an exported function, or an exported method of an exported type.
func exportedAPIFunction(function *types.Func) bool {
	receiver := receiverTypeName(function)
	return function.Exported() && (receiver == nil || receiver.Exported())
}

// receiverTypeName returns the named receiver type of a method, or nil.
func receiverTypeName(function *types.Func) *types.TypeName {
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return nil
	}
	receiver := signature.Recv().Type()
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = pointer.Elem()
	}
	if named, ok := types.Unalias(receiver).(*types.Named); ok {
		return named.Obj()
	}
	return nil
}

// normalizeRootName accepts the import/path.(*Type).Method and
// import/path.(Type).Method spellings the rule prints and returns the
// import/path.Type.Method form.
func normalizeRootName(root string) string {
	root = strings.ReplaceAll(root, ".(*", ".")
	root = strings.ReplaceAll(root, ".(", ".")
	return strings.ReplaceAll(root, ").", ".")
}

// rootPackagePath returns the import path part of a configured root.
func rootPackagePath(root string) string {
	slash := strings.LastIndex(root, "/")
	dot := strings.Index(root[slash + 1:], ".")
	if dot < 0 {
		return root
	}
	return root[:slash + 1 + dot]
}

// testEntryPoint reports whether go test runs a function with this name: a
// Test, Benchmark, Fuzz, or Example prefix not followed by a lowercase letter.
func testEntryPoint(name string) bool {
	for _, prefix := range []string{"Test", "Benchmark", "Fuzz", "Example"} {
		rest, found := strings.CutPrefix(name, prefix)
		if !found {
			continue
		}
		if rest == "" {
			return true
		}
		first, _ := utf8.DecodeRuneInString(rest)
		return !unicode.IsLower(first)
	}
	return false
}

// qualifiedFunctionName returns import/path.Function for a function and
// import/path.Type.Method for a method.
func qualifiedFunctionName(function *types.Func) string {
	if function.Pkg() == nil {
		return function.Name()
	}
	if receiver := receiverTypeName(function); receiver != nil {
		return function.Pkg().Path() + "." + receiver.Name() + "." + function.Name()
	}
	return function.Pkg().Path() + "." + function.Name()
}
