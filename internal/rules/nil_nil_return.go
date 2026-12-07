package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const nilNilReturnID = "nil-nil-return"

type nilNilReturnRule struct{}

// NewNilNilReturnRule constructs the restriction rule for functions that
// return a nil value together with a nil error.
func NewNilNilReturnRule() Rule {
	return nilNilReturnRule{}
}

func (nilNilReturnRule) Metadata() Metadata {
	return Metadata{
		ID: nilNilReturnID,
		Summary: "detects return nil, nil from functions that return a nillable value and an error",
		Documentation: "A function that returns a pointer, interface, map, channel or function together with an error usually promises that a nil error means a usable value. return nil, nil breaks that promise: the caller checks the error, finds nil, and dereferences or calls a nil value. When absence is a normal outcome, a sentinel error such as ErrNotFound or an extra found result says so in the signature. Many code bases use nil, nil deliberately for optional values, so this rule is opt-in. A function the package stores or passes as a value, such as an analyzer's Run function, gets its results from that function type, whose contract may allow nil, nil, so it is not checked. It follows golangci-lint's nilnil linter with its default checked types.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"Only functions with exactly two results, the second of the predeclared error type, are checked, and only return statements whose two operands are the untyped nil, with or without parentheses. A bare return of nil named results and a converted nil such as (*T)(nil) are not reported.",
			"The first result must be a pointer, interface, map, channel, function or unsafe.Pointer, as in nilnil's defaults. Slices are not reported because a nil slice is a usable empty value, and type parameters because their zero value need not be nil.",
			"Function literals, and functions and methods the package uses as values rather than only calling them, such as an analyzer's Run function or a method value, are not checked, because the function type they are assigned to fixes their results and its contract may allow nil, nil. Uses in other packages are not seen.",
		},
		Examples: []Example{
			{
				Title: "Report absence with an error",
				Incorrect: "if row == nil {\n\treturn nil, nil\n}",
				Correct: "if row == nil {\n\treturn nil, ErrNotFound\n}",
			},
		},
	}
}

func (nilNilReturnRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, _ := node.(*ast.FuncDecl)
	if declaration == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			nilNilReturnID,
		)
	}
	info := ctx.Info()
	function, _ := info.Defs[declaration.Name].(*types.Func)
	body := declaration.Body
	if function == nil ||
		body == nil ||
		!nilNilSignature(function.Signature()) ||
		nilNilFunctionValues(ctx)[function] {
		return nil, nil
	}
	findings := make([]Finding, 0)
	var walkErr error
	ast.Inspect(
		body,
		func(current ast.Node) bool {
			if walkErr != nil {
				return false
			}
			switch statement := current.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				if len(statement.Results) != 2 ||
					!untypedNilOperand(info, statement.Results[0]) ||
					!untypedNilOperand(info, statement.Results[1]) {
					return false
				}
				range_, err := ctx.Range(statement)
				if err != nil {
					walkErr = err
					return false
				}
				findings = append(
					findings,
					Finding{
						MessageKey: nilNilReturnID,
						Message: "returns a nil value with a nil error, so callers cannot tell a missing value from success",
						Range: range_,
						Help: "return a sentinel error such as ErrNotFound, or add a found result",
					},
				)
				return false
			}
			return true
		},
	)
	return findings, walkErr
}

// nilNilSignature reports whether a signature returns exactly a nillable
// value of a type nilnil checks and the predeclared error.
func nilNilSignature(signature *types.Signature) bool {
	results := signature.Results()
	if results.Len() != 2 ||
		!types.Identical(results.At(1).Type(), types.Universe.Lookup("error").Type()) {
		return false
	}
	first := results.At(0).Type()
	if _, parameter := first.(*types.TypeParam); parameter {
		return false
	}
	switch underlying := first.Underlying().(type) {
	case *types.Pointer, *types.Interface, *types.Map, *types.Chan, *types.Signature:
		return true
	case *types.Basic:
		return underlying.Kind() == types.UnsafePointer
	}
	return false
}

// untypedNilOperand reports whether an operand is the predeclared nil.
func untypedNilOperand(info *types.Info, expression ast.Expr) bool {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if identifier == nil {
		return false
	}
	_, isNil := info.Uses[identifier].(*types.Nil)
	return isNil
}

// nilNilFunctionValues returns the functions and methods that some file of
// the package refers to other than as the function of a call, such as a
// function stored in a struct field, a method value or a method
// expression; the type they are stored as fixes their results.
func nilNilFunctionValues(ctx *TypesContext) map[*types.Func]bool {
	info := ctx.Info()
	build := func(files []*ast.File) map[*types.Func]bool {
		called := make(map[*ast.Ident]bool)
		for _, file := range files {
			ast.Inspect(
				file,
				func(node ast.Node) bool {
					if call, ok := node.(*ast.CallExpr); ok {
						if callee := nilNilCalledIdentifier(call.Fun);
							callee != nil {
							called[callee] = true
						}
					}
					return true
				},
			)
		}
		values := make(map[*types.Func]bool)
		for _, file := range files {
			ast.Inspect(
				file,
				func(node ast.Node) bool {
					identifier, ok := node.(*ast.Ident)
					if ok && !called[identifier] {
						if function, ok := info.Uses[identifier].(*types.Func);
							ok {
							values[function.Origin()] = true
						}
					}
					return true
				},
			)
		}
		return values
	}
	syntax := ctx.PackageSyntax()
	if syntax == nil {
		return build([]*ast.File{ctx.Syntax()})
	}
	return syntax.memoized(
		nilNilReturnID + "/values",
		func() any {
			files := make([]*ast.File, 0, syntax.Len())
			for index := range syntax.Len() {
				files = append(files, syntax.At(index))
			}
			return build(files)
		},
	).(map[*types.Func]bool)
}

// nilNilCalledIdentifier returns the identifier naming the function of a call,
// through parentheses and type-argument lists, or nil.
func nilNilCalledIdentifier(function ast.Expr) *ast.Ident {
	function = ast.Unparen(function)
	for {
		switch index := function.(type) {
		case *ast.IndexExpr:
			function = ast.Unparen(index.X)
			continue
		case *ast.IndexListExpr:
			function = ast.Unparen(index.X)
			continue
		case *ast.Ident:
			return index
		case *ast.SelectorExpr:
			return index.Sel
		}
		return nil
	}
}
