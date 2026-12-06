package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

type deferBeforeParallelSubtestsRule struct{}

// NewDeferBeforeParallelSubtestsRule constructs the rule for a deferred call
// that releases state the function's parallel subtests still use.
func NewDeferBeforeParallelSubtestsRule() Rule {
	return deferBeforeParallelSubtestsRule{}
}

func (deferBeforeParallelSubtestsRule) Metadata() Metadata {
	return Metadata{
		ID: "defer-before-parallel-subtests",
		Summary: "detects a defer that releases state its parallel subtests still use",
		Documentation: "A subtest that calls t.Parallel pauses until its parent's function returns, and only then runs. Deferred calls in the parent run when that function returns, so they run before the parallel subtests start: a deferred db.Close, cancel, srv.Close, or os.RemoveAll has already released what the subtests then use, and they fail or test nothing. t.Cleanup runs after every subtest, including parallel ones, has finished. The rule reports a defer whose call uses a local variable that a parallel subtest literal of the same function also uses, or that calls a function declared with such a variable by one multi-result call, as cancel is declared with ctx.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only _test.go files are checked. A parallel subtest is a function literal passed directly to Run on the function's own *testing.T or *testing.B parameter whose body calls Parallel on its own parameter outside nested function literals; subtests run inside a group Run are not counted, because the group waits for them.",
			"A defer is reported only when it uses a local variable or parameter, other than a testing value, that such a subtest also uses, outside the arguments of a logging call, or when it calls a function that one multi-result call declared together with such a variable, such as cancel next to the ctx the subtests use; error variables do not link. Defers that touch nothing the subtests use, such as an unrelated cleanup, or that only log a shared value with fmt's Print and Fprint functions, log, log/slog, or t.Log, are correct and not reported.",
			"A value released through another value from the same call is missed when the deferred function is not itself that value, as in r, w := io.Pipe() with defer w.Close() while the subtests read r.",
			"Deferred calls on values from package sync, such as mu.Unlock, are not reported, because releasing a lock before the subtests start is harmless.",
			"Helpers that run subtests, and subtests passed as named functions, are not followed.",
			"No fix is offered: t.Cleanup evaluates the call's arguments when the cleanup runs, not at the defer statement, and runs cleanups in a different order relative to the function's other defers.",
		},
		Examples: []Example{
			{
				Title: "Release shared state in t.Cleanup",
				Incorrect: "db := openDB(t)\ndefer db.Close()\nfor _, tc := range cases {\n\tt.Run(tc.name, func(t *testing.T) {\n\t\tt.Parallel()\n\t\tcheck(t, db, tc)\n\t})\n}",
				Correct: "db := openDB(t)\nt.Cleanup(func() { db.Close() })\nfor _, tc := range cases {\n\tt.Run(tc.name, func(t *testing.T) {\n\t\tt.Parallel()\n\t\tcheck(t, db, tc)\n\t})\n}",
			},
		},
	}
}

func (deferBeforeParallelSubtestsRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	file, _ := node.(*ast.File)
	if ctx == nil || ctx.Info() == nil || file == nil {
		return nil, fmt.Errorf(
			"defer-before-parallel-subtests requires type information and a file",
		)
	}
	if !strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	var reports []prematureDefer
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.FuncDecl:
				reports = append(
					reports,
					prematureDefers(info, node, typed.Type, typed.Body)...,
				)
			case *ast.FuncLit:
				reports = append(
					reports,
					prematureDefers(info, node, typed.Type, typed.Body)...,
				)
			}
			return true
		},
	)
	findings := make([]Finding, 0, len(reports))
	for _, report := range reports {
		range_, err := ctx.Range(report.statement.Call)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "defer-before-parallel-subtests",
				Message: fmt.Sprintf(
					"deferred call runs before the parallel subtests that use %s",
					report.shared,
				),
				Range: range_,
				Help: "register it with t.Cleanup, which runs after parallel subtests finish",
			},
		)
	}
	return findings, nil
}

type prematureDefer struct {
	statement *ast.DeferStmt
	shared string
}

// prematureDefers returns the defers of one function body whose call uses
// a local variable that a parallel subtest of the same function also uses.
func prematureDefers(
	info *types.Info,
	scope ast.Node,
	function *ast.FuncType,
	body *ast.BlockStmt,
) []prematureDefer {
	own := functionTestingParameter(info, function)
	if own == nil || body == nil {
		return nil
	}
	local := func(object types.Object) bool {
		variable, _ := object.(*types.Var)
		return variable != nil &&
			!variable.IsField() &&
			variable.Pos() >= scope.Pos() &&
			variable.Pos() < scope.End() &&
			testingContextType(variable.Type()) == ""
	}
	var defers []*ast.DeferStmt
	shared := make(map[types.Object]bool)
	inspectOwnBody(
		body,
		func(node ast.Node) {
			switch typed := node.(type) {
			case *ast.DeferStmt:
				defers = append(defers, typed)
			case *ast.CallExpr:
				literal := testingRunLiteral(info, typed)
				if literal == nil || !callsOn(info, typed.Fun, own) {
					return
				}
				sub := functionTestingParameter(info, literal.Type)
				if sub == nil || !callsParallel(info, literal.Body, sub) {
					return
				}
				ast.Inspect(
					literal.Body,
					func(inner ast.Node) bool {
						if identifier, ok := inner.(*ast.Ident); ok {
							object := info.Uses[identifier]
							if local(object) &&
								(object.Pos() < literal.Pos() ||
									object.Pos() >=
										literal.End()) {
								shared[object] = true
							}
						}
						return true
					},
				)
			}
		},
	)
	if len(shared) == 0 {
		return nil
	}
	siblings := declarationSiblings(info, body)
	var reports []prematureDefer
	for _, statement := range defers {
		if deferredSyncCall(info, statement.Call) {
			continue
		}
		name := ""
		// A deferred call of a function declared together with a shared
		// value by one multi-result call, such as cancel next to ctx,
		// releases that value.
		if identifier, ok := ast.Unparen(statement.Call.Fun).(*ast.Ident); ok {
			for _, sibling := range siblings[info.Uses[identifier]] {
				if shared[sibling] {
					name = sibling.Name()
				}
			}
		}
		ast.Inspect(
			statement.Call,
			func(node ast.Node) bool {
				if name != "" {
					return false
				}
				if call, ok := node.(*ast.CallExpr); ok && loggingCall(info, call) {
					return false
				}
				identifier, _ := node.(*ast.Ident)
				if identifier != nil &&
					local(info.Uses[identifier]) &&
					shared[info.Uses[identifier]] {
					name = identifier.Name
				}
				return true
			},
		)
		if name != "" {
			reports = append(
				reports,
				prematureDefer{statement: statement, shared: name},
			)
		}
	}
	return reports
}

// callsOn reports whether a call's function is a method selected on the
// given variable.
func callsOn(info *types.Info, function ast.Expr, receiver types.Object) bool {
	selector, _ := ast.Unparen(function).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	identifier, _ := ast.Unparen(selector.X).(*ast.Ident)
	return identifier != nil && info.Uses[identifier] == receiver
}

// callsParallel reports whether a body calls Parallel on the given testing
// parameter outside nested function literals.
func callsParallel(info *types.Info, body *ast.BlockStmt, parameter types.Object) bool {
	return firstParallelCall(info, body, parameter) != nil
}

// firstParallelCall returns the first call of Parallel on the given testing
// parameter in a body, outside nested function literals.
func firstParallelCall(
	info *types.Info,
	body *ast.BlockStmt,
	parameter types.Object,
) *ast.CallExpr {
	var found *ast.CallExpr
	inspectOwnBody(
		body,
		func(node ast.Node) {
			call, _ := node.(*ast.CallExpr)
			if found != nil ||
				call == nil ||
				len(call.Args) != 0 ||
				!callsOn(info, call.Fun, parameter) {
				return
			}
			selector := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			method, _ := info.Uses[selector.Sel].(*types.Func)
			if selector.Sel.Name == "Parallel" &&
				method != nil &&
				method.Pkg() != nil &&
				method.Pkg().Path() == "testing" {
				found = call
			}
		},
	)
	return found
}

// declarationSiblings maps each variable to the other non-error variables
// that one multi-result call declares with it, in a := assignment or a var
// specification with a single value.
func declarationSiblings(info *types.Info, body *ast.BlockStmt) map[types.Object][]types.Object {
	siblings := make(map[types.Object][]types.Object)
	group := func(names []*ast.Ident) {
		var objects []types.Object
		for _, identifier := range names {
			object := info.Defs[identifier]
			if object == nil {
				object = info.Uses[identifier]
			}
			if object != nil &&
				!types.Identical(
					object.Type(),
					types.Universe.Lookup("error").Type(),
				) {
				objects = append(objects, object)
			}
		}
		for _, object := range objects {
			for _, other := range objects {
				if other != object {
					siblings[object] = append(siblings[object], other)
				}
			}
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.AssignStmt:
				if typed.Tok == token.DEFINE &&
					len(typed.Rhs) == 1 &&
					len(typed.Lhs) > 1 {
					names := make([]*ast.Ident, len(typed.Lhs))
					for index, expression := range typed.Lhs {
						names[index] = expression.(*ast.Ident)
					}
					group(names)
				}
			case *ast.ValueSpec:
				if len(typed.Values) == 1 && len(typed.Names) > 1 {
					group(typed.Names)
				}
			}
			return true
		},
	)
	return siblings
}

// loggingCall reports whether a call only reads its arguments to print or
// log them: an fmt Print or Fprint function, a log or log/slog function or
// logger method, or a testing Log or Logf method.
func loggingCall(info *types.Info, call *ast.CallExpr) bool {
	function, _ := restrictionCallObject(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return false
	}
	name := function.Name()
	switch function.Pkg().Path() {
	case "fmt":
		return strings.HasPrefix(name, "Print") || strings.HasPrefix(name, "Fprint")
	case "log", "log/slog":
		return true
	case "testing":
		return name == "Log" || name == "Logf"
	}
	return false
}

// deferredSyncCall reports whether a deferred call is a method of a value
// from package sync, such as mu.Unlock or wg.Done.
func deferredSyncCall(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	method, _ := info.Uses[selector.Sel].(*types.Func)
	return method != nil &&
		method.Pkg() != nil &&
		method.Pkg().Path() == "sync" &&
		method.Type().(*types.Signature).Recv() != nil
}
