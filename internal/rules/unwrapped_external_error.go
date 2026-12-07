package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"path"
	"slices"

	"golang.org/x/tools/go/cfg"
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
		Documentation: "return err, where err came straight from another package, hands the caller a message such as \"connection refused\" or \"EOF\" with no trace of which operation failed. Wrapping it, as in fmt.Errorf(\"load invoice %d: %w\", id, err), keeps the error for errors.Is and errors.As and says where it happened. The rule reports a return of an error whose value is a call to a function or method of another package, directly, through a forwarded call such as return strconv.Atoi(s), or through the variable's latest assignment before the return, including a bare return of a named error. Calls that wrap errors by name, such as fmt.Errorf and Wrap, and errors.New, errors.Unwrap and errors.Join are not reported, and neither are ctx.Err() and context.Cause, whose cancellation errors callers compare rather than read. Other constructors of errors meant to be returned as they are, such as gRPC's status.Error, are listed in ignore-calls, whose default holds a few well-known ones. A return is not reported when control flow proves the returned variable nil there, because every path to it passes the false edge of err != nil or the true edge of err == nil with no write to err after; an assignment, a declaration or a range with = ends that proof, and only if, for and untagged switch conditions refine it. A variable whose address is taken, that a function literal assigns, or that a function literal captures from outside is not traced at all, and case expressions of tagged switches do not refine. Nor is a return after a deferred call that rewrites the named error from itself, as in err = wrap(err), or passes &err, as the deferred-wrap idiom does. The rule is modeled on golangci-lint's wrapcheck; unlike wrapcheck it does not report the context errors, skips the proven-nil and deferred-wrap returns, and skips test files unless include-tests is set.",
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
				Summary: "functions whose returned error is not reported: full names such as connectrpc.com/connect.NewError, path.Match patterns over full names, or package paths; a configured list replaces the default",
				Kind: OptionStrings,
				Default: &ignoreCallsDefault,
			},
		},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Test files are excluded by default; include-tests enables the rule for tests.",
			"The latest assignment is found by source position, not by control flow, so an assignment in another branch can stand for the one that reaches the return.",
			"Every other package counts as external, including packages of the same module.",
			"Errors passed through a function's parameters, error variables whose address is taken or that a function literal assigns, and variables a function literal captures from outside are not traced.",
			"A configured ignore-calls list replaces the default list, so repeat the defaults to keep them.",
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

func (unwrappedExternalErrorRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Graph() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"unwrapped-external-error requires a complete control-flow context",
		)
	}
	includeTests, found := ctx.BooleanOption("include-tests")
	if !found {
		return nil, fmt.Errorf("unwrapped-external-error requires the include-tests option")
	}
	ignored, found := ctx.StringsOption("ignore-calls")
	if !found {
		return nil, fmt.Errorf("unwrapped-external-error requires the ignore-calls option")
	}
	for _, entry := range ignored {
		if _, err := path.Match(entry, ""); err != nil {
			return nil, fmt.Errorf(
				"unwrapped-external-error ignore-calls entry %q: %w",
				entry,
				err,
			)
		}
	}
	if !includeTests && isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	info := ctx.Info()
	var signature *types.Signature
	switch function := ctx.Function().(type) {
	case *ast.FuncDecl:
		if object := info.Defs[function.Name]; object != nil {
			signature, _ = object.Type().(*types.Signature)
		}
	case *ast.FuncLit:
		signature, _ = info.TypeOf(function).(*types.Signature)
	}
	body := ctx.Body()
	if body == nil ||
		signature == nil ||
		signature.Results().Len() == 0 ||
		!isBuiltinErrorType(signature.Results().At(signature.Results().Len() - 1).Type()) {
		return nil, nil
	}
	results := signature.Results().Len()
	errorResult := signature.Results().At(results - 1)
	wrappedAfter := deferredWrapPosition(info, body, errorResult)
	assignments := errorAssignments(info, body)
	escaped := escapedVariables(info, body)
	proofs := nilProofAtEntry(info, ctx.Graph(), escaped, ctx.Function())
	var findings []Finding
	for _, block := range ctx.Graph().Blocks {
		if !block.Live {
			continue
		}
		proven := maps.Clone(proofs[block])
		killRangeWrites(info, block, proven)
		for _, node := range block.Nodes {
			returned, ok := node.(*ast.ReturnStmt)
			if !ok {
				killWrittenVariables(info, node, proven)
				continue
			}
			if wrappedAfter.IsValid() && returned.Pos() > wrappedAfter {
				continue
			}
			finding, err := unwrappedReturnFinding(
				ctx,
				returned,
				results,
				errorResult,
				assignments,
				proven,
				escaped,
				ignored,
			)
			if err != nil {
				return nil, err
			}
			if finding != nil {
				findings = append(findings, *finding)
			}
		}
	}
	slices.SortFunc(
		findings,
		func(left, right Finding) int {
			return left.Range.Start - right.Range.Start
		},
	)
	return findings, nil
}

// unwrappedReturnFinding reports one return whose error comes straight from
// another package, unless the error variable is proven nil there.
func unwrappedReturnFinding(
	ctx *ControlFlowContext,
	returned *ast.ReturnStmt,
	results int,
	errorResult *types.Var,
	assignments map[types.Object][]errorAssignment,
	proven map[types.Object]bool,
	escaped map[types.Object]bool,
	ignored []string,
) (*Finding, error) {
	info := ctx.Info()
	var value ast.Expr
	var variable types.Object
	switch len(returned.Results) {
	case results:
		value = ast.Unparen(returned.Results[results - 1])
		if identifier, isIdent := value.(*ast.Ident); isIdent {
			variable = info.Uses[identifier]
		}
	case 1:
		// return f(), forwarding a call's results.
		value = ast.Unparen(returned.Results[0])
	default:
		// A bare return of named results; type-checked code has no other
		// count.
		variable = errorResult
	}
	source := value
	if variable != nil {
		// A variable a pointer or a closure may write is not traced, like a
		// parameter: its latest assignment need not be what reaches here.
		// A variable declared outside the analysed function, captured by a
		// function literal, is not traced either: other calls of the
		// literal or its enclosing function may set it.
		function := ctx.Function()
		if proven[variable] ||
			escaped[variable] ||
			variable.Pos() < function.Pos() ||
			variable.Pos() >= function.End() {
			return nil, nil
		}
		source = latestAssignment(assignments[variable], returned.Pos())
	}
	callee := externalCallee(info, ctx.Package(), source, ignored)
	if callee == nil {
		return nil, nil
	}
	anchor := ast.Node(returned)
	if value != nil {
		anchor = value
	}
	range_, err := ctx.Range(anchor)
	if err != nil {
		return nil, err
	}
	return &Finding{
		MessageKey: "unwrapped-external-error",
		Message: "returns the error from " +
			callee.Pkg().Name() +
			"." +
			callee.Name() +
			" without saying which operation failed",
		Range: range_,
		Help: "wrap it with fmt.Errorf(\"...: %w\", err)",
	}, nil
}

// deferredWrapPosition returns the position of the first deferred call that
// rewrites the named error result from itself, as in err = wrap(err), or
// passes its address, or token.NoPos. Returns after it leave the decision to
// the deferred call.
func deferredWrapPosition(info *types.Info, body *ast.BlockStmt, errorResult *types.Var) token.Pos {
	if errorResult.Name() == "" {
		return token.NoPos
	}
	position := token.NoPos
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			deferred, ok := node.(*ast.DeferStmt)
			if !ok || position.IsValid() {
				return !position.IsValid()
			}
			if deferWrapsError(info, deferred, errorResult) {
				position = deferred.Pos()
			}
			return false
		},
	)
	return position
}

func deferWrapsError(info *types.Info, deferred *ast.DeferStmt, errorResult *types.Var) bool {
	wraps := false
	ast.Inspect(
		deferred,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.UnaryExpr:
				identifier, isIdent := ast.Unparen(node.X).(*ast.Ident)
				wraps = wraps ||
					(node.Op == token.AND &&
						isIdent &&
						info.Uses[identifier] == errorResult)
			case *ast.AssignStmt:
				for index, target := range node.Lhs {
					identifier, isIdent := ast.Unparen(target).(*ast.Ident)
					if !isIdent || info.Uses[identifier] != errorResult {
						continue
					}
					value := node.Rhs[0]
					if len(node.Rhs) == len(node.Lhs) {
						value = node.Rhs[index]
					}
					wraps = wraps || mentionsVariable(info, value, errorResult)
				}
			}
			return !wraps
		},
	)
	return wraps
}

func mentionsVariable(info *types.Info, root ast.Node, variable types.Object) bool {
	found := false
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident);
				ok && info.Uses[identifier] == variable {
				found = true
			}
			return !found
		},
	)
	return found
}

// escapedVariables lists the variables whose address is taken anywhere in
// body or that a function literal assigns; a write through a pointer or a
// closure can happen anywhere, so they are never proven nil.
func escapedVariables(info *types.Info, body *ast.BlockStmt) map[types.Object]bool {
	escaped := make(map[types.Object]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.UnaryExpr:
				if identifier, isIdent := ast.Unparen(node.X).(*ast.Ident);
					isIdent && node.Op == token.AND {
					escaped[info.Uses[identifier]] = true
				}
			case *ast.FuncLit:
				markAssignedVariables(info, node.Body, escaped)
			}
			return true
		},
	)
	return escaped
}

// markAssignedVariables marks every variable that root assigns.
func markAssignedVariables(info *types.Info, root ast.Node, marked map[types.Object]bool) {
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					if identifier, isIdent := ast.Unparen(target).(*ast.Ident);
						isIdent {
						marked[info.ObjectOf(identifier)] = true
					}
				}
			case *ast.RangeStmt:
				for _, target := range []ast.Expr{node.Key, node.Value} {
					if identifier, isIdent := ast.Unparen(target).(*ast.Ident);
						isIdent {
						marked[info.ObjectOf(identifier)] = true
					}
				}
			case *ast.ValueSpec:
				for _, name := range node.Names {
					marked[info.ObjectOf(name)] = true
				}
			}
			return true
		},
	)
}

// killWrittenVariables removes from proven every variable that one graph
// node writes.
func killWrittenVariables(info *types.Info, node ast.Node, proven map[types.Object]bool) {
	written := make(map[types.Object]bool)
	markAssignedVariables(info, node, written)
	for object := range written {
		delete(proven, object)
	}
}

// killRangeWrites removes the key and value that a range loop assigns with =
// on entry to its body block, where the builder leaves no node for them.
func killRangeWrites(info *types.Info, block *cfg.Block, proven map[types.Object]bool) {
	loop, ok := block.Stmt.(*ast.RangeStmt)
	if !ok || block.Kind != cfg.KindRangeBody || loop.Tok != token.ASSIGN {
		return
	}
	for _, target := range []ast.Expr{loop.Key, loop.Value} {
		if identifier, isIdent := ast.Unparen(target).(*ast.Ident); isIdent {
			delete(proven, info.Uses[identifier])
		}
	}
}

// nilProofAtEntry computes, for each block, the error variables proven nil
// on every path into it: a variable becomes nil on the edge where a
// comparison of it with nil, as the block's condition, says so, and stops
// being proven at any write.
func nilProofAtEntry(
	info *types.Info,
	graph *cfg.CFG,
	escaped map[types.Object]bool,
	function ast.Node,
) map[*cfg.Block]map[types.Object]bool {
	taggedCases := taggedSwitchCases(function)
	// The builder always creates the entry block, even for an empty body.
	entry := make(map[*cfg.Block]map[types.Object]bool, len(graph.Blocks))
	entry[graph.Blocks[0]] = map[types.Object]bool{}
	work := []*cfg.Block{graph.Blocks[0]}
	for len(work) > 0 {
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		out := maps.Clone(entry[block])
		killRangeWrites(info, block, out)
		for _, node := range block.Nodes {
			killWrittenVariables(info, node, out)
		}
		for index, successor := range block.Succs {
			edge := maps.Clone(out)
			// Only the function's own variables are proven; a captured
			// variable may change between calls.
			if variable := nilOnEdge(info, block, index, taggedCases);
				variable != nil &&
					!escaped[variable] &&
					variable.Pos() >= function.Pos() &&
					variable.Pos() < function.End() {
				edge[variable] = true
			}
			current, seen := entry[successor]
			merged := edge
			if seen {
				merged = make(map[types.Object]bool)
				for object := range current {
					if edge[object] {
						merged[object] = true
					}
				}
				if len(merged) == len(current) {
					continue
				}
			}
			entry[successor] = merged
			work = append(work, successor)
		}
	}
	return entry
}

// taggedSwitchCases lists the case expressions of tagged switches in root,
// which are compared with the tag rather than evaluated as conditions.
func taggedSwitchCases(root ast.Node) map[ast.Expr]bool {
	cases := make(map[ast.Expr]bool)
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			if statement, ok := node.(*ast.SwitchStmt); ok && statement.Tag != nil {
				for _, clause := range statement.Body.List {
					for _, expression := range clause.(*ast.CaseClause).List {
						cases[expression] = true
					}
				}
			}
			return true
		},
	)
	return cases
}

// nilOnEdge returns the error variable that a conditional block's last node,
// a comparison with nil, proves nil on its successor index: the false edge
// of != and the true edge of ==.
func nilOnEdge(
	info *types.Info,
	block *cfg.Block,
	successor int,
	taggedCases map[ast.Expr]bool,
) types.Object {
	// Only the conditions of if, for and untagged switch statements branch
	// on their value.
	if len(block.Succs) != 2 ||
		len(block.Nodes) == 0 ||
		!slices.Contains(
			[]cfg.BlockKind{cfg.KindIfThen, cfg.KindForBody, cfg.KindSwitchCaseBody},
			block.Succs[0].Kind,
		) {
		return nil
	}
	// The builder ends a branching block with its condition expression.
	condition, _ := block.Nodes[len(block.Nodes) - 1].(ast.Expr)
	if taggedCases[condition] {
		// A tagged switch compares the case with its tag, not with true.
		return nil
	}
	comparison, ok := ast.Unparen(condition).(*ast.BinaryExpr)
	if !ok {
		return nil
	}
	operand := comparison.X
	if info.Types[ast.Unparen(operand)].IsNil() {
		operand = comparison.Y
	} else if !info.Types[ast.Unparen(comparison.Y)].IsNil() {
		return nil
	}
	identifier, isIdent := ast.Unparen(operand).(*ast.Ident)
	if !isIdent {
		return nil
	}
	if (comparison.Op == token.NEQ && successor == 1) ||
		(comparison.Op == token.EQL && successor == 0) {
		return info.Uses[identifier]
	}
	return nil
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
			case *ast.RangeStmt:
				if node.Tok == token.ASSIGN {
					// Range writes the key and value on every iteration, from
					// no call.
					record(
						[]ast.Expr{node.Key, node.Value},
						nil,
						node.Body.Pos(),
					)
				}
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
func externalCallee(
	info *types.Info,
	current *types.Package,
	expression ast.Expr,
	ignored []string,
) *types.Func {
	call, ok := ast.Unparen(expression).(*ast.CallExpr)
	if !ok {
		return nil
	}
	callee, _ := typeutil.Callee(info, call).(*types.Func)
	if callee == nil ||
		callee.Pkg() == nil ||
		callee.Pkg().Path() == current.Path() ||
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
		if entry == callee.FullName() || entry == callee.Pkg().Path() {
			return true
		}
		// Entries were validated by path.Match before the run.
		if matched, _ := path.Match(entry, callee.FullName()); matched {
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
