package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type unexportedReturnRule struct{}

// NewUnexportedReturnRule constructs the restriction rule for exported
// functions and methods that return an unexported type.
func NewUnexportedReturnRule() Rule {
	return unexportedReturnRule{}
}

func (unexportedReturnRule) Metadata() Metadata {
	return Metadata{
		ID: "unexported-return",
		Summary: "detects exported functions and methods that return an unexported type",
		Documentation: "A caller in another package can receive a value of an unexported type but cannot name the type, so it cannot declare a variable, field, or parameter of that type, and godoc shows a result the reader cannot follow. Go Code Review Comments and revive's unexported-return rule ask exported functions to return exported types, often an exported interface the unexported type implements. This restriction rule reports an exported function, or an exported method of an exported type, in an importable file whose result is an unexported named type, or a pointer, slice, array, channel, or map built from one.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"Files of package main and _test.go files are not checked, because nothing can import their declarations, as in revive.",
			"Exported methods of unexported types are not checked, because they usually implement an interface, such as sort.Interface, as in revive.",
			"Only the first offending result of a function is reported, as in revive.",
			"An unexported type nested in a struct, interface, or function type, or in a type argument, is not reported, as in revive.",
			"No fix is offered because exporting the type or returning an interface is an API decision.",
		},
		Examples: []Example{
			{
				Title: "Return an exported type",
				Incorrect: "type client struct{}\nfunc NewClient() *client { return &client{} }",
				Correct: "type Client struct{}\nfunc NewClient() *Client { return &Client{} }",
			},
		},
	}
}

func (unexportedReturnRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	function, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.fileSet == nil {
		return nil, fmt.Errorf(
			"unexported-return requires a function declaration and type information",
		)
	}
	if function.Type.Results == nil ||
		!function.Name.IsExported() ||
		ctx.Syntax().Name.Name == "main" ||
		ctx.fileIsTest(ctx.Syntax()) {
		return nil, nil
	}
	kind := "func"
	if function.Recv != nil && len(function.Recv.List) > 0 {
		kind = "method"
		if !ast.IsExported(receiverBaseName(function.Recv.List[0].Type)) {
			return nil, nil
		}
	}
	for _, result := range function.Type.Results.List {
		resultType := ctx.Info().TypeOf(result.Type)
		if exportedResultType(resultType) {
			continue
		}
		range_, err := ctx.Range(result.Type)
		if err != nil {
			return nil, err
		}
		return []Finding{
			{
				MessageKey: "unexported-return",
				Message: fmt.Sprintf(
					"exported %s %s returns unexported type %s, which can be annoying to use",
					kind,
					function.Name.Name,
					types.TypeString(
						resultType,
						types.RelativeTo(ctx.Package()),
					),
				),
				Range: range_,
				Help: "export the type, or return an exported type or interface",
			},
		}, nil
	}
	return nil, nil
}

// receiverBaseName returns the name of a receiver's base type, looking
// through pointers, parentheses, and type parameter lists.
func receiverBaseName(expression ast.Expr) string {
	for {
		switch value := expression.(type) {
		case *ast.StarExpr:
			expression = value.X
		case *ast.ParenExpr:
			expression = value.X
		case *ast.IndexExpr:
			expression = value.X
		case *ast.IndexListExpr:
			expression = value.X
		case *ast.Ident:
			return value.Name
		default:
			return ""
		}
	}
}

// exportedResultType reports whether a caller in another package can name
// the type. Like revive, it looks through pointers, slices, arrays,
// channels, and maps, and treats other unnamed types as exported.
func exportedResultType(type_ types.Type) bool {
	switch value := type_.(type) {
	case *types.Alias:
		return exportedTypeName(value.Obj())
	case *types.Named:
		return exportedTypeName(value.Obj())
	case *types.Map:
		return exportedResultType(value.Key()) && exportedResultType(value.Elem())
	case interface {
		Elem() types.Type
	}:
		return exportedResultType(value.Elem())
	}
	return true
}

// exportedTypeName reports whether a type name is exported or predeclared.
func exportedTypeName(name *types.TypeName) bool {
	return name.Pkg() == nil || name.Exported()
}
