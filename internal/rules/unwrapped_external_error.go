package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

type unwrappedExternalErrorRule struct{}

// NewUnwrappedExternalErrorRule constructs the rule for errors from another
// package returned without added context.
func NewUnwrappedExternalErrorRule() Rule {
	return unwrappedExternalErrorRule{}
}

// errorConstructorNames are the functions that build or wrap an error rather
// than report a failure of their own, as in wrapcheck's default ignoreSigs.
var errorConstructorNames = map[string]bool{
	"Errorf": true,
	"New": true,
	"Unwrap": true,
	"Join": true,
	"Wrap": true,
	"Wrapf": true,
	"WithMessage": true,
	"WithMessagef": true,
	"WithStack": true,
}

func (unwrappedExternalErrorRule) Metadata() Metadata {
	includeTestsDefault := BooleanOption(false)
	return Metadata{
		ID: "unwrapped-external-error",
		Summary: "detects errors from another package returned without added context",
		Documentation: "return err, where err came straight from another package, hands the caller a message such as \"connection refused\" or \"EOF\" with no trace of which operation failed. Wrapping it, as in fmt.Errorf(\"load invoice %d: %w\", id, err), keeps the error for errors.Is and errors.As and says where it happened. The rule reports a return of an error whose value is a call to a function or method of another package, directly or through the variable's latest assignment before the return. Calls that build or wrap errors, such as fmt.Errorf, errors.New, errors.Join and Wrap, are not reported, and neither are ctx.Err() and context.Cause, whose cancellation errors callers compare rather than read. The rule is modeled on golangci-lint's wrapcheck; unlike wrapcheck it does not report the context errors, finds a variable's source by its latest assignment before the return rather than its declaration, and skips test files unless include-tests is set.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		Options: []OptionMetadata{
			{
				Name: "include-tests",
				Summary: "report unwrapped external errors in files whose base name ends in _test.go",
				Kind: OptionBoolean,
				Default: &includeTestsDefault,
			},
		},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Test files are excluded by default; include-tests enables the rule for tests.",
			"The latest assignment is found by source position, not by control flow, so an assignment in another branch can stand for the one that reaches the return.",
			"Every other package counts as external, including packages of the same module.",
			"Errors passed through a function's parameters are not traced.",
		},
		Examples: []Example{
			{
				Title: "Say which operation failed",
				Incorrect: "row, err := store.Load(ctx, id)\nif err != nil {\n\treturn err\n}",
				Correct: "row, err := store.Load(ctx, id)\nif err != nil {\n\treturn fmt.Errorf(\"load invoice %d: %w\", id, err)\n}",
			},
		},
	}
}

func (unwrappedExternalErrorRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("unwrapped-external-error requires type information")
	}
	includeTests, found := ctx.BooleanOption("include-tests")
	if !found {
		return nil, fmt.Errorf("unwrapped-external-error requires the include-tests option")
	}
	if !includeTests && isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	var body *ast.BlockStmt
	var signature *types.Signature
	switch function := node.(type) {
	case *ast.FuncDecl:
		body = function.Body
		if object := ctx.Info().Defs[function.Name]; object != nil {
			signature, _ = object.Type().(*types.Signature)
		}
	case *ast.FuncLit:
		body = function.Body
		signature, _ = ctx.Info().TypeOf(function).(*types.Signature)
	default:
		return nil, fmt.Errorf("unwrapped-external-error requires a function")
	}
	if body == nil ||
		signature == nil ||
		signature.Results().Len() == 0 ||
		!isBuiltinErrorType(signature.Results().At(signature.Results().Len() - 1).Type()) {
		return nil, nil
	}
	results := signature.Results().Len()
	assignments := errorAssignments(ctx.Info(), body)
	var findings []Finding
	var runErr error
	walkFunctionBody(
		body,
		func(node ast.Node) {
			returned, ok := node.(*ast.ReturnStmt)
			if !ok || runErr != nil || len(returned.Results) != results {
				return
			}
			value := ast.Unparen(returned.Results[results - 1])
			source := value
			if identifier, isIdent := value.(*ast.Ident); isIdent {
				source = latestAssignment(
					assignments[ctx.Info().Uses[identifier]],
					returned.Pos(),
				)
			}
			callee := externalCallee(ctx, source)
			if callee == nil {
				return
			}
			range_, err := ctx.Range(value)
			if err != nil {
				runErr = err
				return
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "unwrapped-external-error",
					Message: "returns the error from " +
						callee.Pkg().Name() +
						"." +
						callee.Name() +
						" without saying which operation failed",
					Range: range_,
					Help: "wrap it with fmt.Errorf(\"...: %w\", err)",
				},
			)
		},
	)
	if runErr != nil {
		return nil, runErr
	}
	return findings, nil
}

// errorAssignment is one call whose error result a variable receives.
type errorAssignment struct {
	position token.Pos
	call ast.Expr
}

// errorAssignments lists, for each variable, the calls it is assigned from in
// a function body, outside nested function literals. A value that is not a
// call is recorded with a nil call.
func errorAssignments(info *types.Info, body *ast.BlockStmt) map[types.Object][]errorAssignment {
	assignments := make(map[types.Object][]errorAssignment)
	record := func(targets []ast.Expr, values []ast.Expr, position token.Pos) {
		for index, target := range targets {
			identifier, ok := ast.Unparen(target).(*ast.Ident)
			if !ok {
				continue
			}
			object := info.ObjectOf(identifier)
			if object == nil {
				continue
			}
			var value ast.Expr
			if len(values) == len(targets) {
				value = values[index]
			} else if len(values) == 1 {
				value = values[0]
			}
			assignments[object] = append(
				assignments[object],
				errorAssignment{position: position, call: value},
			)
		}
	}
	walkFunctionBody(
		body,
		func(node ast.Node) {
			switch node := node.(type) {
			case *ast.AssignStmt:
				record(node.Lhs, node.Rhs, node.Pos())
			case *ast.ValueSpec:
				targets := make([]ast.Expr, len(node.Names))
				for index, name := range node.Names {
					targets[index] = name
				}
				record(targets, node.Values, node.Pos())
			}
		},
	)
	return assignments
}

// latestAssignment returns the value of the last assignment before position.
func latestAssignment(assignments []errorAssignment, position token.Pos) ast.Expr {
	var latest ast.Expr
	for _, assignment := range assignments {
		if assignment.position < position {
			latest = assignment.call
		}
	}
	return latest
}

// externalCallee returns the function that expression calls when it belongs
// to another package and does not build or wrap an error.
func externalCallee(ctx *TypesContext, expression ast.Expr) *types.Func {
	call, ok := ast.Unparen(expression).(*ast.CallExpr)
	if !ok {
		return nil
	}
	callee, _ := typeutil.Callee(ctx.Info(), call).(*types.Func)
	if callee == nil ||
		callee.Pkg() == nil ||
		callee.Pkg().Path() == ctx.Package().Path() ||
		errorConstructorNames[callee.Name()] ||
		callee.FullName() == "(context.Context).Err" ||
		callee.FullName() == "context.Cause" {
		return nil
	}
	return callee
}

// walkFunctionBody visits every node of a function body except those of
// nested function literals.
func walkFunctionBody(body *ast.BlockStmt, visit func(ast.Node)) {
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			if node != nil {
				visit(node)
			}
			return node != nil
		},
	)
}
