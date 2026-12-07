package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"path"
	"slices"

	"golang.org/x/tools/go/types/typeutil"
)

type unwrappedExternalErrorRule struct{}

// NewUnwrappedExternalErrorRule constructs the rule for errors from another
// package returned without added context.
func NewUnwrappedExternalErrorRule() Rule {
	return unwrappedExternalErrorRule{}
}

// errorConstructorNames are the function names, in any package, that wrap
// an error rather than report a failure of their own, as in wrapcheck's
// default ignoreSigs; errors.New, errors.Unwrap and errors.Join are matched
// in the errors package only.
var errorConstructorNames = map[string]bool{
	"Errorf": true,
	"Wrap": true,
	"Wrapf": true,
	"WithMessage": true,
	"WithMessagef": true,
	"WithStack": true,
}

// defaultIgnoredErrorCalls are well-known constructors of protocol errors
// whose result is the error a handler means to return.
var defaultIgnoredErrorCalls = []string{
	"google.golang.org/grpc/status.Error",
	"google.golang.org/grpc/status.Errorf",
	"connectrpc.com/connect.NewError",
	"github.com/labstack/echo/v4.NewHTTPError",
}

func (unwrappedExternalErrorRule) Metadata() Metadata {
	includeTestsDefault := BooleanOption(false)
	ignoreCallsDefault := StringsOption(defaultIgnoredErrorCalls)
	return Metadata{
		ID: "unwrapped-external-error",
		Summary: "detects errors from another package returned without added context",
		Documentation: "return err, where err came straight from another package, hands the caller a message such as \"connection refused\" or \"EOF\" with no trace of which operation failed. Wrapping it, as in fmt.Errorf(\"load invoice %d: %w\", id, err), keeps the error for errors.Is and errors.As and says where it happened. The rule reports a return of an error whose value is a call to a function or method of another package, directly, through a forwarded call such as return strconv.Atoi(s), or through the variable's latest assignment before the return, including a bare return of a named error. Calls that wrap errors by name, such as fmt.Errorf and Wrap, and errors.New, errors.Unwrap and errors.Join are not reported, and neither are ctx.Err() and context.Cause, whose cancellation errors callers compare rather than read. Other constructors of errors meant to be returned as they are, such as gRPC's status.Error, are listed in ignore-calls, whose default holds a few well-known ones. A return is not reported when an earlier statement of the same list checks if err != nil and leaves, so err is nil there, or when a deferred call assigns the named error result or takes its address, as the deferred-wrap idiom does. The rule is modeled on golangci-lint's wrapcheck; unlike wrapcheck it does not report the context errors, skips those two nil and deferred-wrap shapes, and skips test files unless include-tests is set.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		Options: []OptionMetadata{
			{
				Name: "include-tests",
				Summary: "report unwrapped external errors in files whose base name ends in _test.go",
				Kind: OptionBoolean,
				Default: &includeTestsDefault,
			},
			{
				Name: "ignore-calls",
				Summary: "functions whose returned error is not reported: full names such as connectrpc.com/connect.NewError, path.Match patterns over full names, or package paths",
				Kind: OptionStrings,
				Default: &ignoreCallsDefault,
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
			"A nil check is recognized only in the same statement list as the return, so a return nested in a later block is still reported.",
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
	ignored, found := ctx.StringsOption("ignore-calls")
	if !found {
		return nil, fmt.Errorf("unwrapped-external-error requires the ignore-calls option")
	}
	results := signature.Results().Len()
	errorResult := signature.Results().At(results - 1)
	if errorResult.Name() != "" && deferChangesVariable(ctx.Info(), body, errorResult) {
		// A deferred function that rewrites the named error, such as one that
		// wraps it, decides what leaves the function.
		return nil, nil
	}
	assignments := errorAssignments(ctx.Info(), body)
	checked := checkedReturns(ctx.Info(), body)
	var findings []Finding
	var runErr error
	walkFunctionBody(
		body,
		func(node ast.Node) {
			returned, ok := node.(*ast.ReturnStmt)
			if !ok || runErr != nil {
				return
			}
			var value ast.Expr
			var variable types.Object
			switch len(returned.Results) {
			case results:
				value = ast.Unparen(returned.Results[results - 1])
				if identifier, isIdent := value.(*ast.Ident); isIdent {
					variable = ctx.Info().Uses[identifier]
				}
			case 1:
				// return f(), forwarding a call's results.
				value = ast.Unparen(returned.Results[0])
			default:
				// A bare return of named results; type-checked code has no
				// other count.
				variable = errorResult
			}
			source := value
			if variable != nil {
				if checked[returned][variable] {
					return
				}
				source = latestAssignment(assignments[variable], returned.Pos())
			}
			callee := externalCallee(ctx, source, ignored)
			if callee == nil {
				return
			}
			anchor := ast.Node(returned)
			if value != nil {
				anchor = value
			}
			range_, err := ctx.Range(anchor)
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

// deferChangesVariable reports whether a deferred call assigns variable or
// takes its address.
func deferChangesVariable(info *types.Info, body *ast.BlockStmt, variable types.Object) bool {
	changes := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			deferred, ok := node.(*ast.DeferStmt)
			if !ok || changes {
				return !changes
			}
			ast.Inspect(
				deferred,
				func(inner ast.Node) bool {
					switch inner := inner.(type) {
					case *ast.AssignStmt:
						for _, target := range inner.Lhs {
							identifier, isIdent := ast.Unparen(
								target,
							).(*ast.Ident)
							changes = changes ||
								(isIdent &&
									info.Uses[identifier] ==
										variable)
						}
					case *ast.UnaryExpr:
						identifier, isIdent := ast.Unparen(
							inner.X,
						).(*ast.Ident)
						changes = changes ||
							(inner.Op == token.AND &&
								isIdent &&
								info.Uses[identifier] == variable)
					}
					return !changes
				},
			)
			return false
		},
	)
	return changes
}

// checkedReturns lists, for each return statement, the variables that an
// earlier statement of the same statement list proves nil: an if statement
// whose whole condition is variable != nil and whose body ends by leaving.
func checkedReturns(
	info *types.Info,
	body *ast.BlockStmt,
) map[*ast.ReturnStmt]map[types.Object]bool {
	checked := make(map[*ast.ReturnStmt]map[types.Object]bool)
	visitList := func(statements []ast.Stmt) {
		proven := make(map[types.Object]bool)
		for _, statement := range statements {
			switch statement := statement.(type) {
			case *ast.ReturnStmt:
				checked[statement] = maps.Clone(proven)
			case *ast.IfStmt:
				if variable := nonNilCheck(info, statement); variable != nil {
					proven[variable] = true
				}
			case *ast.AssignStmt:
				// A later assignment may make the variable non-nil again.
				for _, target := range statement.Lhs {
					if identifier, isIdent := ast.Unparen(target).(*ast.Ident);
						isIdent {
						delete(proven, info.ObjectOf(identifier))
					}
				}
			}
		}
	}
	walkFunctionBody(
		body,
		func(node ast.Node) {
			switch node := node.(type) {
			case *ast.BlockStmt:
				visitList(node.List)
			case *ast.CaseClause:
				visitList(node.Body)
			case *ast.CommClause:
				visitList(node.Body)
			}
		},
	)
	return checked
}

// nonNilCheck returns the variable of if variable != nil { ...; leave }.
func nonNilCheck(info *types.Info, statement *ast.IfStmt) types.Object {
	comparison, ok := ast.Unparen(statement.Cond).(*ast.BinaryExpr)
	if !ok || comparison.Op != token.NEQ || len(statement.Body.List) == 0 {
		return nil
	}
	identifier, isIdent := ast.Unparen(comparison.X).(*ast.Ident)
	if !isIdent || !info.Types[ast.Unparen(comparison.Y)].IsNil() {
		return nil
	}
	switch last := statement.Body.List[len(statement.Body.List) - 1].(type) {
	case *ast.ReturnStmt, *ast.BranchStmt:
		return info.Uses[identifier]
	case *ast.ExprStmt:
		call, isCall := ast.Unparen(last.X).(*ast.CallExpr)
		if isCall {
			if builtin, isBuiltin := info.Uses[identifierOfCall(call)].(*types.Builtin);
				isBuiltin && builtin.Name() == "panic" {
				return info.Uses[identifier]
			}
		}
	}
	return nil
}

func identifierOfCall(call *ast.CallExpr) *ast.Ident {
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	return identifier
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
// to another package, does not wrap or build an error, and is not ignored.
func externalCallee(ctx *TypesContext, expression ast.Expr, ignored []string) *types.Func {
	call, ok := ast.Unparen(expression).(*ast.CallExpr)
	if !ok {
		return nil
	}
	callee, _ := typeutil.Callee(ctx.Info(), call).(*types.Func)
	if callee == nil ||
		callee.Pkg() == nil ||
		callee.Pkg().Path() == ctx.Package().Path() ||
		errorConstructorNames[callee.Name()] ||
		(callee.Pkg().Path() == "errors" &&
			slices.Contains([]string{"New", "Unwrap", "Join"}, callee.Name())) ||
		callee.FullName() == "(context.Context).Err" ||
		callee.FullName() == "context.Cause" ||
		ignoredErrorCall(callee, ignored) {
		return nil
	}
	return callee
}

// ignoredErrorCall reports whether an ignore-calls entry names callee: its
// full name, a path.Match pattern over full names, or its package path.
func ignoredErrorCall(callee *types.Func, ignored []string) bool {
	for _, entry := range ignored {
		matched, _ := path.Match(entry, callee.FullName())
		if matched || entry == callee.Pkg().Path() {
			return true
		}
	}
	return false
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
