package rules

import (
	"fmt"
	"go/ast"
)

const (
	contextParameterNameID = "context-parameter-name"
	renameToCtxFix = "rename-to-ctx"
)

type contextParameterNameRule struct{}

// NewContextParameterNameRule constructs the restriction rule for
// context.Context parameters named context.
func NewContextParameterNameRule() Rule {
	return contextParameterNameRule{}
}

func (contextParameterNameRule) Metadata() Metadata {
	return Metadata{
		ID: contextParameterNameID,
		Summary: "detects context.Context parameters named context, which hide the context package",
		Documentation: "A parameter named context hides the context package for the whole function body, so the function cannot derive a child with context.WithTimeout or name context.Context without renaming the parameter first, and readers see context.Value and must check which context is meant. go-skills and the Go standard library name the parameter ctx; other names that describe a derivation, such as parent, are left alone, because the standard library itself uses them. This restriction rule reports a parameter of a function with a body whose name is context and whose type is context.Context.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: renameToCtxFix,
				Description: "rename the parameter and its uses to ctx",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Parameters of interface methods and function types are not reported, because they hide nothing.",
			"The fix is offered only when the name ctx appears nowhere in the function and is not declared at package level or imported under that name, so the rename cannot capture or be captured by another ctx.",
		},
		Examples: []Example{
			{
				Title: "Name the context ctx",
				Incorrect: "func load(context context.Context) error {\n\treturn context.Err()\n}",
				Correct: "func load(ctx context.Context) error {\n\treturn ctx.Err()\n}",
			},
		},
	}
}

func (contextParameterNameRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	var signature *ast.FuncType
	var body *ast.BlockStmt
	switch function := node.(type) {
	case *ast.FuncDecl:
		signature, body = function.Type, function.Body
	case *ast.FuncLit:
		signature, body = function.Type, function.Body
	}
	if signature == nil || ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf(
			"%s requires a function and type information",
			contextParameterNameID,
		)
	}
	if body == nil {
		return nil, nil
	}
	info := ctx.Info()
	findings := []Finding{}
	for _, field := range signature.Params.List {
		for _, name := range field.Names {
			parameter := info.Defs[name]
			if name.Name != "context" ||
				parameter == nil ||
				!isContextType(parameter.Type()) {
				continue
			}
			range_, err := ctx.Range(name)
			if err != nil {
				return nil, err
			}
			finding := Finding{
				MessageKey: contextParameterNameID,
				Message: "parameter named context hides the context package; name it ctx",
				Range: range_,
				Help: "rename the parameter to ctx",
			}
			if ctxNameFree(ctx, node) {
				edits := []Edit{{Range: range_, NewText: "ctx"}}
				var failure error
				ast.Inspect(
					body,
					func(node ast.Node) bool {
						use, ok := node.(*ast.Ident)
						if ok &&
							info.Uses[use] == parameter &&
							failure == nil {
							useRange, err := ctx.Range(use)
							failure = err
							edits = append(
								edits,
								Edit{
									Range: useRange,
									NewText: "ctx",
								},
							)
						}
						return failure == nil
					},
				)
				if failure != nil {
					return nil, failure
				}
				finding.Fixes = []Fix{
					{Name: renameToCtxFix, Safety: FixSafe, Edits: edits},
				}
			}
			findings = append(findings, finding)
		}
	}
	return findings, nil
}

// ctxNameFree reports whether no identifier ctx appears in function and no
// package-level declaration or import of the file is named ctx.
func ctxNameFree(ctx *TypesContext, function ast.Node) bool {
	fileScope := ctx.Info().Scopes[ctx.Syntax()]
	if ctx.Package().Scope().Lookup("ctx") != nil ||
		fileScope != nil && fileScope.Lookup("ctx") != nil {
		return false
	}
	free := true
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident); ok && identifier.Name == "ctx" {
				free = false
			}
			return free
		},
	)
	return free
}
