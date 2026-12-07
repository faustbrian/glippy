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
		Documentation: "A function that returns a pointer, interface, map, channel or function together with an error usually promises that a nil error means a usable value. return nil, nil breaks that promise: the caller checks the error, finds nil, and dereferences or calls a nil value. When absence is a normal outcome, a sentinel error such as ErrNotFound or an extra found result says so in the signature. Many code bases use nil, nil deliberately for optional values, so this rule is opt-in. It follows golangci-lint's nilnil linter with its default checked types.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"Only functions with exactly two results, the second of the predeclared error type, are checked, and only return statements whose two operands are the untyped nil, with or without parentheses. A bare return of nil named results and a converted nil such as (*T)(nil) are not reported.",
			"The first result must be a pointer, an interface with methods, a map, channel, function or unsafe.Pointer, as in nilnil's defaults. Slices are not reported because a nil slice is a usable empty value, the empty interface any because nil is an ordinary value of it with no method to call, as in an analyzer's Run result or a decoded JSON null, and type parameters because their zero value need not be nil.",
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
	literal, _ := node.(*ast.FuncLit)
	if declaration == nil && literal == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a function and type information",
			nilNilReturnID,
		)
	}
	info := ctx.Info()
	var signature *types.Signature
	var body *ast.BlockStmt
	if declaration != nil {
		if object := info.Defs[declaration.Name]; object != nil {
			signature, _ = object.Type().(*types.Signature)
		}
		body = declaration.Body
	} else {
		signature, _ = info.TypeOf(literal).(*types.Signature)
		body = literal.Body
	}
	if signature == nil || body == nil || !nilNilSignature(signature) {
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
	case *types.Interface:
		return underlying.NumMethods() > 0
	case *types.Pointer, *types.Map, *types.Chan, *types.Signature:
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
