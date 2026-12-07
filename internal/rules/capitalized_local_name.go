package rules

import (
	"fmt"
	"go/ast"
	"go/token"
)

const capitalizedLocalNameID = "capitalized-local-name"

type capitalizedLocalNameRule struct{}

// NewCapitalizedLocalNameRule constructs the rule for capitalized
// parameter and local variable names.
func NewCapitalizedLocalNameRule() Rule {
	return capitalizedLocalNameRule{}
}

func (capitalizedLocalNameRule) Metadata() Metadata {
	paramsOnlyDefault := BooleanOption(true)
	return Metadata{
		ID: capitalizedLocalNameID,
		Summary: "detects parameters and local names that start with an upper-case letter",
		Documentation: "In Go a leading capital letter means exported. A parameter, result or receiver named like an exported identifier, such as func f(IN int) (ERR error), reads as if it were visible outside the package although it never can be, and it stands out from the lower-case names around it. The rule reports function parameters, results and receivers whose name starts with an upper-case letter. With params-only set to false it also reports local variables and constants declared in the function body. This is gocritic's captLocal, whose paramsOnly option also defaults to true.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryStyle},
		Options: []OptionMetadata{
			{
				Name: "params-only",
				Summary: "report only parameters, results and receivers, not local variables and constants",
				Kind: OptionBoolean,
				Default: &paramsOnlyDefault,
			},
		},
		KnownLimitations: []string{
			"Only the parameters of function and method declarations are checked, as in gocritic, not those of function literals. With params-only set to false, names declared anywhere in the body are reported, including inside function literals, which gocritic skips when the literal is on the right of an assignment.",
			"Local type declarations are not reported.",
			"No fix is offered, because renaming touches every use of the name.",
			"identifier-naming may also report the same name when it is in ALL_CAPS with underscores.",
		},
		Examples: []Example{
			{
				Title: "Name parameters in lower case",
				Incorrect: "func copyTo(IN io.Reader, OUT io.Writer) error",
				Correct: "func copyTo(in io.Reader, out io.Writer) error",
			},
		},
	}
}

func (capitalizedLocalNameRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok {
		return nil, fmt.Errorf("%s requires a function declaration", capitalizedLocalNameID)
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", capitalizedLocalNameID)
	}
	paramsOnly, configured := ctx.BooleanOption("params-only")
	paramsOnly = paramsOnly || !configured
	names := make([]*ast.Ident, 0)
	for _, list := range []*ast.FieldList{declaration.Type.Params, declaration.Type.Results} {
		names = append(names, fieldListNames(list)...)
	}
	if declaration.Recv != nil && len(declaration.Recv.List) != 0 {
		names = append(names, declaration.Recv.List[0].Names...)
	}
	if !paramsOnly && declaration.Body != nil {
		names = append(names, localDefinitionNames(ctx, declaration.Body)...)
	}
	findings := make([]Finding, 0)
	for _, name := range names {
		if !ast.IsExported(name.Name) {
			continue
		}
		range_, err := ctx.Range(name)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: capitalizedLocalNameID,
				Message: fmt.Sprintf(
					"local name %s should not be capitalized",
					name.Name,
				),
				Range: range_,
				Help: "start the name with a lower-case letter",
			},
		)
	}
	return findings, nil
}

func fieldListNames(list *ast.FieldList) []*ast.Ident {
	if list == nil {
		return nil
	}
	names := make([]*ast.Ident, 0, len(list.List))
	for _, field := range list.List {
		names = append(names, field.Names...)
	}
	return names
}

// localDefinitionNames returns the names a function body declares with :=,
// var or const, in source order, counting only names := newly defines.
func localDefinitionNames(ctx *TypesContext, body *ast.BlockStmt) []*ast.Ident {
	names := make([]*ast.Ident, 0)
	ast.Inspect(
		body,
		func(current ast.Node) bool {
			switch statement := current.(type) {
			case *ast.AssignStmt:
				if statement.Tok != token.DEFINE {
					return true
				}
				for _, left := range statement.Lhs {
					if identifier, isIdentifier := left.(*ast.Ident);
						isIdentifier && ctx.Info().Defs[identifier] != nil {
						names = append(names, identifier)
					}
				}
			case *ast.GenDecl:
				if statement.Tok != token.VAR && statement.Tok != token.CONST {
					return false
				}
				for _, spec := range statement.Specs {
					names = append(names, spec.(*ast.ValueSpec).Names...)
				}
			}
			return true
		},
	)
	return names
}
