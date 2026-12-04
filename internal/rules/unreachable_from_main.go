package rules

import (
	"fmt"
	"go/ast"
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
		Summary: "detects exported functions and methods in internal packages that no main package reaches",
		Documentation: "Code under an internal directory can only be imported by its own module, so in an application module an exported function or method there that no main package can reach is dead, even though unused-identifier and Staticcheck treat every exported identifier as used. The rule builds the whole program and runs rapid type analysis (RTA) from the init and main functions of every main package in the load, the analysis golang.org/x/tools/cmd/deadcode uses, and reports exported functions and methods in internal packages that it never reaches.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresDependencySyntax: true,
		Categories: []Category{CategoryMaintainability},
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
			"Reachability is judged from the main packages in the load, so lint the whole module; a load without a main package reports nothing, and a load that omits some main packages reports what only those reach.",
			"Calls made only through go:linkname, assembly, or reflection on method names RTA cannot model are not seen; list such entry points in roots.",
			"The result holds for one GOOS, GOARCH, and build-tag configuration; code used only under other tags is reported.",
			"Empty methods whose names match a method of an interface in the same package are treated as marker methods and not reported.",
			"Packages with type errors anywhere in the program disable the rule for the load rather than risk reporting live code.",
			"The whole program, including the standard library, is loaded from source and converted to SSA, which costs seconds on a large application.",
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
	if !internalPackagePath(ctx.Package().Path()) {
		return []PackageFinding{}, nil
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
	if !reachability.analyzed {
		return []PackageFinding{}, nil
	}
	findings := make([]PackageFinding, 0)
	interfaceMethods := packageInterfaceMethodNames(ctx.Package())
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
			if function.Recv != nil &&
				len(function.Body.List) == 0 &&
				interfaceMethods[function.Name.Name] {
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
				kind, name = unreachableFunctionDescription(object)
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
	return findings, nil
}

func unreachableFunctionDescription(function *types.Func) (string, string) {
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return "function", function.Name()
	}
	receiver := types.TypeString(
		signature.Recv().Type(),
		func(*types.Package) string {
			return ""
		},
	)
	if strings.HasPrefix(receiver, "*") {
		return "method", "(" + receiver + ")." + function.Name()
	}
	return "method", receiver + "." + function.Name()
}

// internalPackagePath reports whether an import path has an internal element,
// which limits its importers to the enclosing tree.
func internalPackagePath(path string) bool {
	return slices.Contains(strings.Split(path, "/"), "internal")
}

func packageInterfaceMethodNames(package_ *types.Package) map[string]bool {
	names := make(map[string]bool)
	scope := package_.Scope()
	for _, name := range scope.Names() {
		typeName, ok := scope.Lookup(name).(*types.TypeName)
		if !ok {
			continue
		}
		if interface_, ok := typeName.Type().Underlying().(*types.Interface); ok {
			for method := range interface_.Methods() {
				names[method.Name()] = true
			}
		}
	}
	return names
}

type mainReachabilityKey struct {
	file string
	offset int
}

type mainReachability struct {
	analyzed bool
	reachable map[mainReachabilityKey]bool
}

// analyzeMainReachability builds SSA for the whole program and returns the
// source positions of every function RTA reaches from the main packages.
// It reports analyzed=false when the load has no main package or a package
// with type errors.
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
		if view.IllTyped() {
			return &mainReachability{}, nil
		}
		if !includeTests && testPackageID(view.PackageID()) {
			continue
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
		files := viewSyntax(view)
		if found && len(files) != 0 {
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

	rootSet := make(map[string]bool, len(extraRoots))
	for _, root := range extraRoots {
		rootSet[root] = true
	}
	roots := make([]*ssa.Function, 0)
	mains := 0
	for _, view := range selected {
		ssaPackage := created[view.Package()]
		if ssaPackage == nil {
			continue
		}
		testVariant := testPackageID(view.PackageID())
		if view.Package().Name() == "main" && !testVariant {
			if main := ssaPackage.Func("main"); main != nil {
				mains++
				roots = append(roots, main)
				if initializer := ssaPackage.Func("init"); initializer != nil {
					roots = append(roots, initializer)
				}
			}
		}
		if testVariant {
			if initializer := ssaPackage.Func("init"); initializer != nil {
				roots = append(roots, initializer)
			}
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
				isRoot := rootSet[qualifiedFunctionName(object)] ||
					(testVariant &&
						testFile &&
						function.Recv == nil &&
						testEntryPoint(function.Name.Name))
				if !isRoot {
					continue
				}
				if value := program.FuncValue(object); value != nil {
					roots = append(roots, value)
				}
			}
		}
	}
	if mains == 0 {
		return &mainReachability{}, nil
	}
	result := rta.Analyze(roots, false)
	reachable := make(map[mainReachabilityKey]bool, len(result.Reachable))
	for function := range result.Reachable {
		if function.Pos().IsValid() {
			position := fileSet.PositionFor(function.Pos(), false)
			reachable[mainReachabilityKey{position.Filename, position.Offset}] = true
		}
	}
	return &mainReachability{analyzed: true, reachable: reachable}, nil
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

// testPackageID reports whether a go/packages ID names a test variant, an
// external test package, or a generated test main.
func testPackageID(id string) bool {
	return strings.Contains(id, " [") || strings.HasSuffix(id, ".test")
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
	signature, _ := function.Type().(*types.Signature)
	if signature != nil && signature.Recv() != nil {
		receiver := signature.Recv().Type()
		if pointer, ok := receiver.(*types.Pointer); ok {
			receiver = pointer.Elem()
		}
		if named, ok := types.Unalias(receiver).(*types.Named); ok {
			return function.Pkg().Path() +
				"." +
				named.Obj().Name() +
				"." +
				function.Name()
		}
	}
	return function.Pkg().Path() + "." + function.Name()
}
