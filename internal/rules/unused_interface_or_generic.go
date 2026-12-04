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
		Documentation: "Code under an internal directory can only be used by its own module, so the module holds every use of it. An exported interface there that no type in the module implements and no code refers to, or an exported generic function or type that the module never instantiates, is dead abstraction: it still shapes how readers understand the package. unused-identifier and Staticcheck treat every exported identifier as used, so they cannot report these.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresDependencySyntax: true,
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Only exported declarations in internal packages are reported; unexported ones with no use are unused-identifier's, and exported API outside internal packages may have users in other modules.",
			"Uses are counted across the module's packages and tests in the load, so lint the whole module; a partial load can miss the only use.",
			"A reference inside the declaration itself, or inside the methods of a generic type, is not a use, because it cannot instantiate the declaration with a concrete type.",
			"An interface counts as implemented when any named type declared in the module implements it, even if no value of that type ever reaches the interface.",
			"Uses in files the current build tags exclude are not seen.",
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
	if !internalPackagePath(ctx.Package().Path()) {
		return []PackageFinding{}, nil
	}
	module := packageModulePath(ctx)
	if module == "" {
		return []PackageFinding{}, nil
	}
	value, err := ctx.ProgramValue(
		"module uses " + module,
		func() (any, error) {
			views, found := ctx.ProgramPackages()
			if !found {
				return nil, fmt.Errorf(
					"unused-interface-or-generic requires program packages",
				)
			}
			return collectModuleUses(views, module), nil
		},
	)
	if err != nil {
		return nil, err
	}
	uses := value.(*moduleUses)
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
			if candidate.kind == "interface" && uses.implemented(candidate.object) {
				continue
			}
			range_, err := file.Range(candidate.name)
			if err != nil {
				return nil, err
			}
			message := fmt.Sprintf(
				"generic %s %s is never instantiated in its module",
				candidate.kind,
				candidate.name.Name,
			)
			help := "remove the generic " +
				candidate.kind +
				" or instantiate it where it is needed"
			if candidate.kind == "interface" {
				message = fmt.Sprintf(
					"interface %s has no implementation and no use in its module",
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
	// references maps a declared object's position to the positions of the
	// identifiers that refer to it anywhere in the module.
	references map[sourceKey][]sourceKey
	named []types.Type
}

// collectModuleUses indexes every reference to an exported internal
// declaration made by the module's packages and test variants.
func collectModuleUses(views []PackageDependency, module string) *moduleUses {
	uses := &moduleUses{references: make(map[sourceKey][]sourceKey)}
	for _, view := range views {
		if view.ModulePath() != module || view.Info() == nil || view.FileSet() == nil {
			continue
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

// implemented reports whether a named type declared in a non-test package of
// the module, or a pointer to one, implements the interface.
func (u *moduleUses) implemented(object types.Object) bool {
	interface_, ok := object.Type().Underlying().(*types.Interface)
	if !ok {
		return true
	}
	for _, named := range u.named {
		if types.Implements(named, interface_) ||
			types.Implements(types.NewPointer(named), interface_) {
			return true
		}
	}
	return false
}
