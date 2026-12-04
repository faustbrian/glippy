package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

type unusedInterfaceOrGenericRule struct{}

// NewUnusedInterfaceOrGenericRule constructs the rule for exported interfaces
// and generic declarations in internal packages that nothing in the module
// uses.
func NewUnusedInterfaceOrGenericRule() Rule {
	return unusedInterfaceOrGenericRule{}
}

func (unusedInterfaceOrGenericRule) Metadata() Metadata {
	return Metadata{
		ID: "unused-interface-or-generic",
		Summary: "detects internal interfaces nothing implements or uses and generic declarations never instantiated in the module",
		Documentation: "Code under an internal directory can only be imported from below its parent directory, so linting that tree finds every use of it. An exported interface there that no type in the module implements and no code refers to, or an exported generic function or type that the module never instantiates, is dead abstraction: it still shapes how readers understand the package. unused-identifier and Staticcheck treat every exported identifier as used, so they cannot report these.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresDependencySyntax: true,
		Categories: []Category{CategoryMaintainability},
		TargetMatrix: TargetMatrixMerge{Intersect: true},
		KnownLimitations: []string{
			"Only exported declarations in internal packages are reported; unexported ones with no use are unused-identifier's, and exported API outside internal packages may have users in other modules.",
			"Uses are counted across every module package and test in the load, so lint the whole tree; a partial load, or a nested module under the internal directory's parent that the load leaves out, can hide the only use. Modules whose own path has an internal element are skipped.",
			"Loads that do not include every test variant, such as file= queries from editors, report nothing, because they cannot see the package's importers.",
			"A type error in any loaded module package disables the rule for the load, because its syntax may have lost the only use.",
			"A reference from another dead declaration still counts as a use, so only the outermost of two dead abstractions that mention each other is reported.",
			"In a module with a main package, an exported generic function nothing calls, an unused interface, or a generic type never instantiated is also reported by unreachable-from-main when both rules are enabled.",
			"A reference inside the declaration itself, or inside the methods of a generic type, is not a use, because it cannot instantiate the declaration with a concrete type.",
			"An interface counts as implemented when a package-level named type of its module or a module nested below it, or a pointer to one, implements it, even if no value of that type ever reaches the interface; types declared inside functions and instantiations of generic types are not considered.",
			"Uses in files the build selection excludes are not seen unless analysis.targets adds a target that compiles them; a target matrix reports only what every target compiling the file reports.",
			"No fix is offered because removing an abstraction is a design decision.",
		},
		Examples: []Example{
			{
				Title: "Remove a generic helper nothing instantiates",
				Incorrect: "// internal/collections/collections.go\nfunc Map[T, U any](values []T, convert func(T) U) []U { ... } // never called",
				Correct: "// internal/collections/collections.go: delete Map",
			},
		},
	}
}

func (unusedInterfaceOrGenericRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("unused-interface-or-generic requires type information")
	}
	// A load without every test variant, such as a file= query from an editor,
	// cannot see the package's importers, so it cannot prove anything unused.
	if !internalPackagePath(ctx.Package().Path()) || !ctx.Tests().Loaded {
		return []PackageFinding{}, nil
	}
	// A module whose own path has an internal element is importable by its
	// sibling modules, which the load may not include.
	module := packageModulePath(ctx)
	if module == "" || internalPackagePath(module) {
		return []PackageFinding{}, nil
	}
	value, err := ctx.ProgramValue(
		"loaded uses",
		func() (any, error) {
			views, found := ctx.ProgramPackages()
			if !found {
				return nil, fmt.Errorf(
					"unused-interface-or-generic requires program packages",
				)
			}
			return collectModuleUses(views), nil
		},
	)
	if err != nil {
		return nil, err
	}
	uses := value.(*moduleUses)
	if uses.incomplete {
		return []PackageFinding{}, nil
	}
	ownMethods := genericMethodRanges(ctx)
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !file.Target() ||
			file.Syntax() == nil ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		for _, candidate := range unusedCandidates(ctx.Info(), file.Syntax()) {
			if uses.usedOutside(
				ctx.FileSet(),
				candidate.object,
				candidate.own,
				ownMethods[candidate.object],
			) {
				continue
			}
			if candidate.kind == "interface" &&
				uses.implemented(candidate.object, module) {
				continue
			}
			range_, err := file.Range(candidate.name)
			if err != nil {
				return nil, err
			}
			message := fmt.Sprintf(
				"generic %s %s is never instantiated in the load",
				candidate.kind,
				candidate.name.Name,
			)
			help := "remove the generic " +
				candidate.kind +
				" or instantiate it where it is needed"
			if candidate.kind == "interface" {
				message = fmt.Sprintf(
					"interface %s has no use and no package-level implementation in the load",
					candidate.name.Name,
				)
				help = "remove the interface or implement and use it"
			}
			findings = append(
				findings,
				PackageFinding{
					File: file,
					Finding: Finding{
						MessageKey: "unused-interface-or-generic",
						Message: message,
						Range: range_,
						Help: help,
					},
				},
			)
		}
	}
	return findings, nil
}

type unusedAbstraction struct {
	kind string
	name *ast.Ident
	object types.Object
	own ast.Node
}

// unusedCandidates returns the exported generic functions, generic types, and
// non-generic interfaces with methods that a file declares at package level.
func unusedCandidates(info *types.Info, file *ast.File) []unusedAbstraction {
	candidates := make([]unusedAbstraction, 0)
	for _, declaration := range file.Decls {
		switch value := declaration.(type) {
		case *ast.FuncDecl:
			if value.Recv == nil &&
				value.Name.IsExported() &&
				value.Type.TypeParams != nil {
				if object := info.Defs[value.Name]; object != nil {
					candidates = append(
						candidates,
						unusedAbstraction{
							"function",
							value.Name,
							object,
							value,
						},
					)
				}
			}
		case *ast.GenDecl:
			if value.Tok != token.TYPE {
				continue
			}
			for _, spec := range value.Specs {
				typeSpec, _ := spec.(*ast.TypeSpec)
				if typeSpec == nil ||
					!typeSpec.Name.IsExported() ||
					typeSpec.Assign.IsValid() {
					continue
				}
				object := info.Defs[typeSpec.Name]
				if object == nil {
					continue
				}
				if typeSpec.TypeParams != nil {
					candidates = append(
						candidates,
						unusedAbstraction{
							"type",
							typeSpec.Name,
							object,
							typeSpec,
						},
					)
					continue
				}
				if interface_, ok := object.Type().Underlying().(*types.Interface);
					ok &&
						interface_.NumMethods() != 0 &&
						interface_.IsMethodSet() {
					candidates = append(
						candidates,
						unusedAbstraction{
							"interface",
							typeSpec.Name,
							object,
							typeSpec,
						},
					)
				}
			}
		}
	}
	return candidates
}

// genericMethodRanges maps each generic type of the package to the method
// declarations written for it, whose references cannot instantiate it.
func genericMethodRanges(ctx *PackageContext) map[types.Object][]ast.Node {
	result := make(map[types.Object][]ast.Node)
	for _, file := range ctx.Files() {
		if file.Syntax() == nil {
			continue
		}
		for _, declaration := range file.Syntax().Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function == nil || function.Recv == nil || len(function.Recv.List) != 1 {
				continue
			}
			receiver := function.Recv.List[0].Type
			if star, ok := receiver.(*ast.StarExpr); ok {
				receiver = star.X
			}
			switch index := receiver.(type) {
			case *ast.IndexExpr:
				receiver = index.X
			case *ast.IndexListExpr:
				receiver = index.X
			default:
				continue
			}
			if name, ok := receiver.(*ast.Ident); ok {
				if object := ctx.Info().Uses[name]; object != nil {
					result[object] = append(result[object], function)
				}
			}
		}
	}
	return result
}

type sourceKey struct {
	file string
	offset int
}

type moduleUses struct {
	fileSet *token.FileSet
	// incomplete is set when a module package in the load has type errors,
	// because its syntax may have lost the only use.
	incomplete bool
	// references maps a declared object's position to the positions of the
	// identifiers that refer to it anywhere in the module.
	references map[sourceKey][]sourceKey
	named []types.Type
}

// collectModuleUses indexes every reference to an exported internal
// declaration made by any module package or test variant in the load. Go
// lets every package under an internal directory's parent import it, which
// includes nested modules, so uses are not limited to one module.
func collectModuleUses(views []PackageDependency) *moduleUses {
	uses := &moduleUses{references: make(map[sourceKey][]sourceKey)}
	for _, view := range views {
		if view.ModulePath() == "" || view.Info() == nil || view.FileSet() == nil {
			continue
		}
		if view.IllTyped() {
			uses.incomplete = true
		}
		uses.fileSet = view.FileSet()
		for identifier, object := range view.Info().Uses {
			if object == nil ||
				object.Pkg() == nil ||
				!object.Exported() ||
				!internalPackagePath(object.Pkg().Path()) {
				continue
			}
			declared := positionKey(view.FileSet(), object.Pos())
			uses.references[declared] = append(
				uses.references[declared],
				positionKey(view.FileSet(), identifier.Pos()),
			)
		}
		if view.Package() == nil || testPackageID(view.PackageID()) {
			continue
		}
		scope := view.Package().Scope()
		for _, name := range scope.Names() {
			typeName, ok := scope.Lookup(name).(*types.TypeName)
			if !ok || typeName.IsAlias() || types.IsInterface(typeName.Type()) {
				continue
			}
			uses.named = append(uses.named, typeName.Type())
		}
	}
	return uses
}

func positionKey(fileSet *token.FileSet, position token.Pos) sourceKey {
	physical := fileSet.PositionFor(position, false)
	return sourceKey{physical.Filename, physical.Offset}
}

// usedOutside reports whether any reference to the object lies outside its
// own declaration and the given method declarations.
func (u *moduleUses) usedOutside(
	fileSet *token.FileSet,
	object types.Object,
	own ast.Node,
	methods []ast.Node,
) bool {
	if u.fileSet == nil {
		return true
	}
	regions := append([]ast.Node{own}, methods...)
	for _, reference := range u.references[positionKey(fileSet, object.Pos())] {
		inside := false
		for _, region := range regions {
			start := positionKey(fileSet, region.Pos())
			end := positionKey(fileSet, region.End())
			if reference.file == start.file &&
				reference.offset >= start.offset &&
				reference.offset < end.offset {
				inside = true
				break
			}
		}
		if !inside {
			return true
		}
	}
	return false
}

// implemented reports whether a package-level named type declared in a
// non-test package of the module or of a module nested below it, or a
// pointer to one, implements the interface. Types from unrelated modules,
// such as dependencies, do not count: they cannot have been written for it.
func (u *moduleUses) implemented(object types.Object, module string) bool {
	interface_, ok := object.Type().Underlying().(*types.Interface)
	if !ok {
		return true
	}
	for _, named := range u.named {
		path := ""
		if typeName, isNamed := named.(*types.Named);
			isNamed && typeName.Obj().Pkg() != nil {
			path = typeName.Obj().Pkg().Path()
		}
		if path != module && !strings.HasPrefix(path, module + "/") {
			continue
		}
		if types.Implements(named, interface_) ||
			types.Implements(types.NewPointer(named), interface_) {
			return true
		}
	}
	return false
}
