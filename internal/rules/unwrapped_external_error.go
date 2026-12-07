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
		Documentation: "return err, where err came straight from another package, hands the caller a message such as \"connection refused\" or \"EOF\" with no trace of which operation failed. Wrapping it, as in fmt.Errorf(\"load invoice %d: %w\", id, err), keeps the error for errors.Is and errors.As and says where it happened. The rule reports a return of an error that comes from a call to a function or method of another package: returned directly, forwarded as in return strconv.Atoi(s), or held in a variable, including a bare return of a named error, when a definition of that variable from such a call reaches the return. Reaching definitions are computed on the shared control-flow graph: a write replaces a variable's definitions, the edge on which an if, for or untagged switch condition proves the variable nil removes them, also through an err != nil disjunct of || on the false edge or an err == nil conjunct of && on the true edge, and joins take their union, so an error already returned or proven nil is never named. Calls that wrap errors by name, such as fmt.Errorf and Wrap, and errors.New, errors.Unwrap and errors.Join are not reported, and neither are ctx.Err() and context.Cause, whose cancellation errors callers compare rather than read. Other constructors of errors meant to be returned as they are, such as gRPC's status.Error, are listed in ignore-calls, whose default holds a few well-known ones. A variable whose address is taken, that a function literal assigns, or that a function literal captures from outside is not traced at all, and case expressions of tagged switches do not refine. Nor is a return after a deferred call that rewrites the named error from itself, as in err = wrap(err), or passes &err, as the deferred-wrap idiom does. The rule is modeled on golangci-lint's wrapcheck; unlike wrapcheck it does not report the context errors, skips the proven-nil and deferred-wrap returns, and skips test files unless include-tests is set.",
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
			"Every other package counts as external, including packages of the same module.",
			"Errors passed through a function's parameters, error variables whose address is taken or that a function literal assigns, and variables a function literal captures from outside are not traced.",
			"A configured ignore-calls list replaces the default list, so repeat the defaults to keep them.",
			"A negated nil check, such as if !(err == nil), does not prove the variable nil on either edge.",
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
	traced := tracedErrorVariables(info, body, ctx.Function())
	definitions := definitionsByNode{}
	reaching := reachingDefinitionsAtEntry(
		info,
		ctx.Graph(),
		ctx.Function(),
		traced,
		definitions,
	)
	var findings []Finding
	for _, block := range ctx.Graph().Blocks {
		if !block.Live {
			continue
		}
		state := cloneDefinitions(reaching[block])
		defineRangeTargets(info, block, traced, definitions, state)
		for _, node := range block.Nodes {
			returned, ok := node.(*ast.ReturnStmt)
			if !ok {
				defineWrites(info, node, traced, definitions, state)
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
				state,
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
	state map[types.Object]map[*errorDefinition]bool,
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
	var callee *types.Func
	if variable == nil {
		callee = externalCallee(info, ctx.Package(), value, ignored)
	} else {
		// Only definitions that reach the return count; an untraced
		// variable has none.
		definitions := slices.SortedFunc(
			maps.Keys(state[variable]),
			func(left, right *errorDefinition) int {
				return int(left.position - right.position)
			},
		)
		for _, definition := range definitions {
			if callee = externalCallee(info, ctx.Package(), definition.value, ignored);
				callee != nil {
				break
			}
		}
	}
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
		Label: "returned here without context",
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

// errorDefinition is one write of a traced variable: value is the call
// whose error the variable receives, or nil when it is not a call.
type errorDefinition struct {
	position token.Pos
	value ast.Expr
}

// tracedErrorVariables lists the function's own error variables, including
// named results, that no pointer or function literal may write.
func tracedErrorVariables(
	info *types.Info,
	body *ast.BlockStmt,
	function ast.Node,
) map[types.Object]bool {
	escaped := escapedVariables(info, body)
	traced := make(map[types.Object]bool)
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			identifier, ok := node.(*ast.Ident)
			if !ok {
				return true
			}
			variable, isVar := info.Defs[identifier].(*types.Var)
			if isVar && isBuiltinErrorType(variable.Type()) && !escaped[variable] {
				traced[variable] = true
			}
			return true
		},
	)
	return traced
}

func cloneDefinitions(
	state map[types.Object]map[*errorDefinition]bool,
) map[types.Object]map[*errorDefinition]bool {
	clone := make(map[types.Object]map[*errorDefinition]bool, len(state))
	for variable, definitions := range state {
		clone[variable] = maps.Clone(definitions)
	}
	return clone
}

// definitionsByNode memoizes one definition per write, so the fixed point
// compares the same pointers on every visit.
type definitionsByNode map[ast.Node]map[types.Object]*errorDefinition

func (d definitionsByNode) definition(
	node ast.Node,
	variable types.Object,
	value ast.Expr,
) *errorDefinition {
	if d[node] == nil {
		d[node] = make(map[types.Object]*errorDefinition)
	}
	if d[node][variable] == nil {
		d[node][variable] = &errorDefinition{position: node.Pos(), value: value}
	}
	return d[node][variable]
}

// defineWrites applies one graph node: each traced variable it writes gets
// the node's write as its only definition.
func defineWrites(
	info *types.Info,
	node ast.Node,
	traced map[types.Object]bool,
	definitions definitionsByNode,
	state map[types.Object]map[*errorDefinition]bool,
) {
	define := func(owner ast.Node, targets []ast.Expr, values []ast.Expr) {
		for index, target := range targets {
			identifier, isIdent := ast.Unparen(target).(*ast.Ident)
			if !isIdent {
				continue
			}
			variable := info.ObjectOf(identifier)
			if !traced[variable] {
				continue
			}
			var value ast.Expr
			if len(values) == len(targets) {
				value = values[index]
			} else if len(values) == 1 {
				value = values[0]
			}
			state[variable] = map[*errorDefinition]bool{
				definitions.definition(owner, variable, value): true,
			}
		}
	}
	switch node := node.(type) {
	case *ast.AssignStmt:
		define(node, node.Lhs, node.Rhs)
	case *ast.ValueSpec:
		targets := make([]ast.Expr, len(node.Names))
		for index, name := range node.Names {
			targets[index] = name
		}
		define(node, targets, node.Values)
	}
}

// defineRangeTargets applies a range loop's = assignment of its key and
// value on entry to its body block, where the builder leaves no node.
func defineRangeTargets(
	info *types.Info,
	block *cfg.Block,
	traced map[types.Object]bool,
	definitions definitionsByNode,
	state map[types.Object]map[*errorDefinition]bool,
) {
	loop, ok := block.Stmt.(*ast.RangeStmt)
	if !ok || block.Kind != cfg.KindRangeBody || loop.Tok != token.ASSIGN {
		return
	}
	for _, target := range []ast.Expr{loop.Key, loop.Value} {
		identifier, isIdent := ast.Unparen(target).(*ast.Ident)
		if isIdent && traced[info.Uses[identifier]] {
			state[info.Uses[identifier]] = map[*errorDefinition]bool{
				definitions.definition(loop, info.Uses[identifier], nil): true,
			}
		}
	}
}

// reachingDefinitionsAtEntry computes, for each block, the definitions of
// traced variables that reach it. Writes replace a variable's definitions,
// the edge on which a nil check proves a variable nil removes them, and
// joins take the union.
func reachingDefinitionsAtEntry(
	info *types.Info,
	graph *cfg.CFG,
	function ast.Node,
	traced map[types.Object]bool,
	definitions definitionsByNode,
) map[*cfg.Block]map[types.Object]map[*errorDefinition]bool {
	taggedCases := taggedSwitchCases(function)
	// The builder always creates the entry block, even for an empty body.
	entry := map[*cfg.Block]map[types.Object]map[*errorDefinition]bool{graph.Blocks[0]: {}}
	work := []*cfg.Block{graph.Blocks[0]}
	for len(work) > 0 {
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		out := cloneDefinitions(entry[block])
		defineRangeTargets(info, block, traced, definitions, out)
		for _, node := range block.Nodes {
			defineWrites(info, node, traced, definitions, out)
		}
		for index, successor := range block.Succs {
			edge := cloneDefinitions(out)
			for _, variable := range nilOnEdge(info, block, index, taggedCases) {
				delete(edge, variable)
			}
			current, seen := entry[successor]
			merged := cloneDefinitions(current)
			changed := !seen
			for variable, definitions := range edge {
				if merged[variable] == nil {
					merged[variable] = make(map[*errorDefinition]bool)
				}
				for definition := range definitions {
					if !merged[variable][definition] {
						merged[variable][definition] = true
						changed = true
					}
				}
			}
			if !changed {
				continue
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

// nilOnEdge returns the error variables that a conditional block's last
// node proves nil on its successor index: on the false edge every disjunct
// of an || chain fails, so each err != nil there makes err nil, and on the
// true edge every conjunct of an && chain holds, so each err == nil does.
func nilOnEdge(
	info *types.Info,
	block *cfg.Block,
	successor int,
	taggedCases map[ast.Expr]bool,
) []types.Object {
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
	chain, nilWhen := token.LAND, token.EQL
	if successor == 1 {
		chain, nilWhen = token.LOR, token.NEQ
	}
	var proven []types.Object
	for _, operand := range flattenLogicalChain(condition, chain) {
		comparison, ok := ast.Unparen(operand).(*ast.BinaryExpr)
		if !ok || comparison.Op != nilWhen {
			continue
		}
		compared := comparison.X
		if info.Types[ast.Unparen(compared)].IsNil() {
			compared = comparison.Y
		} else if !info.Types[ast.Unparen(comparison.Y)].IsNil() {
			continue
		}
		if identifier, isIdent := ast.Unparen(compared).(*ast.Ident); isIdent {
			proven = append(proven, info.Uses[identifier])
		}
	}
	return proven
}

// flattenLogicalChain flattens a chain of one logical operator.
func flattenLogicalChain(expression ast.Expr, operator token.Token) []ast.Expr {
	binary, ok := ast.Unparen(expression).(*ast.BinaryExpr)
	if !ok || binary.Op != operator {
		return []ast.Expr{expression}
	}
	return append(
		flattenLogicalChain(binary.X, operator),
		flattenLogicalChain(binary.Y, operator)...,
	)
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
