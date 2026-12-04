package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type shadowedPredeclaredRule struct{}

// NewShadowedPredeclaredRule constructs the rule for declarations that reuse
// the name of a predeclared identifier.
func NewShadowedPredeclaredRule() Rule {
	return shadowedPredeclaredRule{}
}

func (shadowedPredeclaredRule) Metadata() Metadata {
	return Metadata{
		ID: "shadowed-predeclared",
		Summary: "detects declarations that shadow a predeclared identifier",
		Documentation: "A variable, constant, type, function, parameter, result, or import named after a predeclared identifier such as len, copy, max, error, or string hides that identifier for the rest of its scope. Later code that needs the builtin either fails to compile far from the declaration or, when the shadowing value happens to fit, silently uses the local instead. Renaming the declaration keeps the predeclared meaning available to every reader.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"Every shadowing declaration is reported, whether or not the predeclared identifier is needed later in its scope.",
			"Struct fields, methods, interface methods, labels, and the receivers, type parameters, and parameters of signatures without a body, such as function types and assembly-backed declarations, are not reported, because they do not hide the predeclared identifier from any code.",
			"No fix is offered because choosing a replacement name is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Rename a local that hides a builtin",
				Incorrect: "max := limits.Max\nreturn min(value, max)",
				Correct: "limit := limits.Max\nreturn min(value, limit)",
			},
		},
	}
}

func (shadowedPredeclaredRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("shadowed-predeclared requires type information")
	}
	file, ok := node.(*ast.File)
	if !ok {
		return nil, fmt.Errorf("shadowed-predeclared requires a file")
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var walkErr error
	report := func(node ast.Node, name string) {
		predeclared := types.Universe.Lookup(name)
		if predeclared == nil || walkErr != nil {
			return
		}
		range_, err := ctx.Range(node)
		if err != nil {
			walkErr = err
			return
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "shadowed-predeclared",
				Message: fmt.Sprintf(
					"%s shadows the predeclared %s %s",
					name,
					predeclaredKind(predeclared),
					name,
				),
				Range: range_,
				Help: "rename the declaration so the predeclared identifier stays usable in its scope",
			},
		)
	}
	withBody := make(map[*ast.FuncType]bool)
	for _, spec := range file.Imports {
		// An import without a name declares the imported package's own
		// name, which go/types records only in Implicits.
		if spec.Name != nil {
			continue
		}
		if object, _ := info.Implicits[spec].(*types.PkgName); object != nil {
			report(spec.Path, object.Name())
		}
	}
	ast.Inspect(
		file,
		func(current ast.Node) bool {
			switch value := current.(type) {
			case *ast.FuncDecl:
				// A declaration without a body, implemented in assembly,
				// only declares its name: its receiver, type parameters,
				// and parameters hide nothing.
				if value.Body == nil {
					if object := info.Defs[value.Name];
						object != nil && hidesPredeclared(object) {
						report(value.Name, value.Name.Name)
					}
					return false
				}
				withBody[value.Type] = true
			case *ast.FuncLit:
				withBody[value.Type] = true
			case *ast.FuncType:
				// Parameters of a signature without a body, such as an
				// interface method or a function type, hide nothing. A
				// parent with a body marks its signature before the walk
				// reaches it.
				return withBody[value]
			case *ast.TypeSwitchStmt:
				// The symbolic variable of a type switch has no object
				// of its own in types.Info.Defs.
				assign, _ := value.Assign.(*ast.AssignStmt)
				if assign != nil &&
					assign.Tok == token.DEFINE &&
					len(assign.Lhs) == 1 {
					if identifier, _ := assign.Lhs[0].(*ast.Ident);
						identifier != nil {
						report(identifier, identifier.Name)
					}
				}
			case *ast.Ident:
				if object := info.Defs[value];
					object != nil && hidesPredeclared(object) {
					report(value, value.Name)
				}
			}
			return true
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// hidesPredeclared reports whether the declared object lives in a lexical
// scope, where its name hides a predeclared identifier. Struct fields,
// methods, and labels live in other namespaces.
func hidesPredeclared(object types.Object) bool {
	switch value := object.(type) {
	case *types.Var:
		return !value.IsField()
	case *types.Func:
		signature, _ := value.Type().(*types.Signature)
		return signature != nil && signature.Recv() == nil
	case *types.Const, *types.TypeName, *types.PkgName:
		return true
	}
	return false
}

func predeclaredKind(object types.Object) string {
	switch object.(type) {
	case *types.TypeName:
		return "type"
	case *types.Const:
		return "constant"
	case *types.Builtin:
		return "function"
	}
	return "identifier"
}
