// Package sumtype checks that type switches over sealed interfaces declared
// with a //sumtype:decl comment name every variant. It reimplements the
// behavior of alecthomas/go-check-sumtype at ae6904d.
package sumtype

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
)

const (
	// DefaultSignifiesExhaustiveFlag makes a non-panicking default clause
	// satisfy the check.
	DefaultSignifiesExhaustiveFlag = "default-signifies-exhaustive"
	// IncludeSharedInterfacesFlag lets a case on another interface cover
	// every variant that implements it.
	IncludeSharedInterfacesFlag = "include-shared-interfaces"
	// Directive marks a sealed interface as a sum type.
	Directive = "//sumtype:decl"
)

// New returns an independent analyzer with its own flag storage.
func New() *analysis.Analyzer {
	analyzer := &analysis.Analyzer{
		Name: "sumtype",
		Doc: "check exhaustiveness of type switches over //sumtype:decl interfaces",
		FactTypes: []analysis.Fact{new(declarationsFact)},
	}
	defaultSignifiesExhaustive := analyzer.Flags.Bool(
		DefaultSignifiesExhaustiveFlag,
		false,
		"a non-panicking default clause satisfies exhaustiveness",
	)
	includeSharedInterfaces := analyzer.Flags.Bool(
		IncludeSharedInterfacesFlag,
		false,
		"a case on an interface covers the variants implementing it",
	)
	analyzer.Run = func(pass *analysis.Pass) (any, error) {
		run(pass, *defaultSignifiesExhaustive, *includeSharedInterfaces)
		return nil, nil
	}
	return analyzer
}

// PackageMayDeclare reports whether a compiled source may declare a sum type,
// so packages without the directive never need fact computation.
func PackageMayDeclare(source []byte) bool {
	// go/scanner drops carriage returns from comment text, so the
	// directive may be split by them in the raw bytes.
	return bytes.Contains(bytes.ReplaceAll(source, []byte("\r"), nil), []byte(Directive))
}

// declarationsFact lists a package's sum types and their variant names.
type declarationsFact struct {
	Declarations []declarationFact
}

type declarationFact struct {
	TypeName string
	Variants []string
}

func (*declarationsFact) AFact() {}

func (f *declarationsFact) String() string {
	parts := make([]string, len(f.Declarations))
	for index, declaration := range f.Declarations {
		parts[index] = declaration.TypeName + " " + strings.Join(declaration.Variants, ",")
	}
	return "sumtypes(" + strings.Join(parts, "; ") + ")"
}

type definition struct {
	name string
	qualified string
	face *types.Interface
	variants []types.Object
}

func run(pass *analysis.Pass, defaultSignifiesExhaustive, includeSharedInterfaces bool) {
	definitions := localDefinitions(pass)
	if len(definitions) > 0 {
		fact := &declarationsFact{}
		for _, definition := range definitions {
			names := make([]string, len(definition.variants))
			for index, variant := range definition.variants {
				names[index] = variant.Name()
			}
			fact.Declarations = append(
				fact.Declarations,
				declarationFact{TypeName: definition.name, Variants: names},
			)
		}
		pass.ExportPackageFact(fact)
	}
	for _, imported := range pass.Pkg.Imports() {
		var fact declarationsFact
		if pass.ImportPackageFact(imported, &fact) {
			definitions = append(definitions, importedDefinitions(imported, &fact)...)
		}
	}
	if len(definitions) == 0 {
		return
	}
	for _, file := range pass.Files {
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				statement, ok := node.(*ast.TypeSwitchStmt)
				if ok {
					checkSwitch(
						pass,
						definitions,
						statement,
						defaultSignifiesExhaustive,
						includeSharedInterfaces,
					)
				}
				return true
			},
		)
	}
}

// localDefinitions finds //sumtype:decl declarations in the package and
// reports the ones that cannot be sum types.
func localDefinitions(pass *analysis.Pass) []definition {
	var result []definition
	for _, file := range pass.Files {
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				declaration, ok := node.(*ast.GenDecl)
				if !ok || declaration.Doc == nil || !hasDirective(declaration.Doc) {
					return true
				}
				var spec *ast.TypeSpec
				for _, candidate := range declaration.Specs {
					if typeSpec, isType := candidate.(*ast.TypeSpec); isType {
						spec = typeSpec
					}
				}
				if spec == nil {
					pass.Reportf(
						declaration.Pos(),
						"%s must precede a type declaration",
						Directive,
					)
					return false
				}
				if definition, ok := newDefinition(pass, spec); ok {
					result = append(result, definition)
				}
				return true
			},
		)
	}
	return result
}

func hasDirective(group *ast.CommentGroup) bool {
	for _, comment := range group.List {
		if strings.HasPrefix(comment.Text, Directive) {
			return true
		}
	}
	return false
}

func newDefinition(pass *analysis.Pass, spec *ast.TypeSpec) (definition, bool) {
	name := spec.Name.Name
	object := pass.Pkg.Scope().Lookup(name)
	if object == nil {
		pass.Reportf(spec.Pos(), "type '%s' is not defined at package scope", name)
		return definition{}, false
	}
	face, ok := object.Type().Underlying().(*types.Interface)
	if !ok {
		pass.Reportf(spec.Pos(), "type '%s' is not an interface", name)
		return definition{}, false
	}
	sealed := false
	for method := range face.Methods() {
		sealed = sealed || !method.Exported()
	}
	if !sealed {
		pass.Reportf(
			spec.Pos(),
			"interface '%s' is not sealed (sealing requires at least one unexported method)",
			name,
		)
		return definition{}, false
	}
	result := definition{name: name, qualified: pass.Pkg.Name() + "." + name, face: face}
	scope := pass.Pkg.Scope()
	for _, candidate := range scope.Names() {
		typeName, ok := scope.Lookup(candidate).(*types.TypeName)
		if !ok {
			continue
		}
		named, ok := typeName.Type().(*types.Named)
		if !ok || types.Identical(named.Underlying(), face) || named.TypeParams() != nil {
			continue
		}
		if types.Implements(named, face) ||
			types.Implements(types.NewPointer(named), face) {
			result.variants = append(result.variants, typeName)
		}
	}
	return result, true
}

func importedDefinitions(imported *types.Package, fact *declarationsFact) []definition {
	var result []definition
	for _, declaration := range fact.Declarations {
		object := imported.Scope().Lookup(declaration.TypeName)
		if object == nil {
			continue
		}
		face, ok := object.Type().Underlying().(*types.Interface)
		if !ok {
			continue
		}
		current := definition{
			name: declaration.TypeName,
			qualified: imported.Name() + "." + declaration.TypeName,
			face: face,
		}
		for _, variant := range declaration.Variants {
			if object := imported.Scope().Lookup(variant); object != nil {
				current.variants = append(current.variants, object)
			}
		}
		result = append(result, current)
	}
	return result
}

func checkSwitch(
	pass *analysis.Pass,
	definitions []definition,
	statement *ast.TypeSwitchStmt,
	defaultSignifiesExhaustive bool,
	includeSharedInterfaces bool,
) {
	asserted := assertedExpression(statement)
	if asserted == nil {
		return
	}
	typ := pass.TypesInfo.TypeOf(asserted)
	if typ == nil {
		return
	}
	index := slices.IndexFunc(
		definitions,
		func(candidate definition) bool {
			return types.Identical(typ.Underlying(), candidate.face)
		},
	)
	if index < 0 {
		return
	}
	current := definitions[index]
	var cases []types.Type
	var defaultClause *ast.CaseClause
	for _, clause := range statement.Body.List {
		caseClause := clause.(*ast.CaseClause)
		if caseClause.List == nil {
			defaultClause = caseClause
		}
		for _, expression := range caseClause.List {
			if caseType := pass.TypesInfo.TypeOf(expression); caseType != nil {
				cases = append(cases, indirect(caseType))
			}
		}
	}
	if defaultSignifiesExhaustive && defaultClause != nil && !alwaysPanics(defaultClause) {
		return
	}
	var missing []string
	for _, variant := range current.variants {
		variantType := indirect(variant.Type())
		if isInterface(variantType) ||
			covered(variantType, cases, includeSharedInterfaces) {
			continue
		}
		missing = append(missing, variant.Name())
	}
	if len(missing) == 0 {
		return
	}
	slices.Sort(missing)
	pass.Report(
		analysis.Diagnostic{
			Pos: statement.Switch,
			End: statement.Switch + token.Pos(len("switch")),
			Message: fmt.Sprintf(
				"missing cases in type switch of sum type %s: %s",
				current.qualified,
				strings.Join(missing, ", "),
			),
		},
	)
}

func covered(variant types.Type, cases []types.Type, includeSharedInterfaces bool) bool {
	for _, caseType := range cases {
		if types.Identical(variant, caseType) {
			return true
		}
		if face, ok := caseType.Underlying().(*types.Interface);
			ok &&
				includeSharedInterfaces &&
				(types.Implements(variant, face) ||
					types.Implements(types.NewPointer(variant), face)) {
			return true
		}
	}
	return false
}

func assertedExpression(statement *ast.TypeSwitchStmt) ast.Expr {
	var expression ast.Expr
	switch assign := statement.Assign.(type) {
	case *ast.AssignStmt:
		if len(assign.Rhs) == 1 {
			expression = assign.Rhs[0]
		}
	case *ast.ExprStmt:
		expression = assign.X
	}
	assertion, ok := expression.(*ast.TypeAssertExpr)
	if !ok {
		return nil
	}
	return assertion.X
}

// alwaysPanics reports whether a default clause body is exactly one call to
// the panic builtin, matching upstream's best-effort heuristic.
func alwaysPanics(clause *ast.CaseClause) bool {
	if len(clause.Body) != 1 {
		return false
	}
	statement, ok := clause.Body[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := statement.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	function, ok := call.Fun.(*ast.Ident)
	return ok && function.Name == "panic"
}

func indirect(typ types.Type) types.Type {
	for {
		pointer, ok := typ.(*types.Pointer)
		if !ok {
			return typ
		}
		typ = pointer.Elem()
	}
}

func isInterface(typ types.Type) bool {
	_, ok := typ.Underlying().(*types.Interface)
	return ok
}
