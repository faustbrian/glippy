package analysis

import (
	"context"
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"
)

type httpResponseResultDefinition struct {
	function *types.Func
	declaration *ast.FuncDecl
	signature *types.Signature
	info *types.Info
}

// httpResponseResultAnalysis finds the *http.Response results whose open
// body a function hands to its caller: every explicit return yields nil, a
// response acquired from net/http or from another such helper, or a local
// bound once to one, and no path from a body use, close or hand-off reaches
// a return that yields the local.
type httpResponseResultAnalysis struct {
	ctx context.Context
	definitions []httpResponseResultDefinition
	definitionsByFunction map[*types.Func]*httpResponseResultDefinition
	// variants holds the definitions of build-variant files, which no
	// caller reads; only a target matrix's variant facts build them.
	variants []httpResponseResultDefinition
	effects *nativeEffectFacts
	noReturns *noReturnAnalysis
	summaries map[*types.Func]map[int]struct{}
	summariesBuilt map[*types.Func]bool
	summariesStarted map[*types.Func]bool
}

func newHTTPResponseResultAnalysis(
	ctx context.Context,
	packages_ []*packages.Package,
	effects *nativeEffectFacts,
	noReturns *noReturnAnalysis,
) *httpResponseResultAnalysis {
	analysis := &httpResponseResultAnalysis{
		ctx: ctx,
		definitions: make([]httpResponseResultDefinition, 0),
		definitionsByFunction: make(map[*types.Func]*httpResponseResultDefinition),
		effects: effects,
		noReturns: noReturns,
		summaries: make(map[*types.Func]map[int]struct{}),
		summariesBuilt: make(map[*types.Func]bool),
		summariesStarted: make(map[*types.Func]bool),
	}
	for _, pkg := range packages_ {
		if pkg == nil || pkg.TypesInfo == nil || pkg.IllTyped {
			continue
		}
		for _, file := range pkg.Syntax {
			definitions := &analysis.definitions
			if !effects.buildInvariant(pkg, file) {
				definitions = &analysis.variants
			}
			for _, declaration := range file.Decls {
				function, ok := declaration.(*ast.FuncDecl)
				if !ok || function.Body == nil {
					continue
				}
				object, _ := pkg.TypesInfo.Defs[function.Name].(*types.Func)
				if object == nil || !returnsHTTPResponse(object.Signature()) {
					continue
				}
				*definitions = append(
					*definitions,
					httpResponseResultDefinition{
						function: object,
						declaration: function,
						signature: object.Signature(),
						info: pkg.TypesInfo,
					},
				)
			}
		}
	}
	for index := range analysis.definitions {
		definition := &analysis.definitions[index]
		analysis.definitionsByFunction[definition.function] = definition
	}
	return analysis
}

func returnsHTTPResponse(signature *types.Signature) bool {
	for index := range signature.Results().Len() {
		if rules.HTTPResponsePointer(signature.Results().At(index).Type()) {
			return true
		}
	}
	return false
}

func (a *httpResponseResultAnalysis) buildAll() {
	for index := range a.definitions {
		if a.ctx.Err() != nil {
			return
		}
		a.buildDefinition(&a.definitions[index])
	}
}

func (a *httpResponseResultAnalysis) buildDefinition(
	definition *httpResponseResultDefinition,
) map[int]struct{} {
	if a.summariesBuilt[definition.function] {
		return a.summaries[definition.function]
	}
	if a.summariesStarted[definition.function] {
		return nil
	}
	// A function is started at most once on the stack, so recursion stops
	// within the number of definitions; a recursive result is not owned.
	a.summariesStarted[definition.function] = true
	defer delete(a.summariesStarted, definition.function)
	summaries := make(map[int]struct{})
	results := definition.signature.Results()
	var graph *cfg.CFG
	for result := range results.Len() {
		if !rules.HTTPResponsePointer(results.At(result).Type()) {
			continue
		}
		if graph == nil {
			graph = a.noReturns.graphFor(
				definition.declaration,
				definition.declaration.Body,
				definition.info,
			)
		}
		if a.resultOwned(definition, graph, result) {
			summaries[result] = struct{}{}
		}
	}
	if len(summaries) != 0 {
		a.summaries[definition.function] = summaries
	}
	a.summariesBuilt[definition.function] = true
	return summaries
}

func (a *httpResponseResultAnalysis) resultOwned(
	definition *httpResponseResultDefinition,
	graph *cfg.CFG,
	result int,
) bool {
	results := definition.signature.Results()
	resultCount := results.Len()
	if namedResultEscapes(definition.info, definition.declaration.Body, results.At(result)) {
		return false
	}
	owned := false
	for _, returned := range explicitFunctionReturns(definition.declaration.Body) {
		switch {
		case len(returned.Results) == resultCount:
			expression := ast.Unparen(returned.Results[result])
			if identifier, ok := expression.(*ast.Ident); ok {
				if definition.info.Uses[identifier] ==
					types.Universe.Lookup("nil") {
					continue
				}
				if !a.localOwned(definition, graph, identifier, returned) ||
					errorMayAccompany(definition.info, results, returned) {
					return false
				}
				owned = true
				continue
			}
			call, _ := expression.(*ast.CallExpr)
			if call == nil ||
				!a.callOwned(definition.info, call, 0) ||
				errorMayAccompany(definition.info, results, returned) {
				return false
			}
			owned = true
		case len(returned.Results) == 1:
			call, _ := ast.Unparen(returned.Results[0]).(*ast.CallExpr)
			if call == nil || !a.callOwned(definition.info, call, result) {
				return false
			}
			owned = true
		default:
			return false
		}
	}
	return owned
}

// namedResultEscapes reports whether a defer statement or function literal
// mentions a named result, which can change or close the response after the
// return statement sets it.
func namedResultEscapes(info *types.Info, body *ast.BlockStmt, result *types.Var) bool {
	escapes := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node.(type) {
			case *ast.DeferStmt, *ast.FuncLit:
				escapes = escapes ||
					expressionUsesObjectForEffects(info, node, result)
				return false
			}
			return !escapes
		},
	)
	return escapes
}

// errorMayAccompany reports whether a return statement may yield a non-nil
// error beside the response, which callers commonly drop on the error path
// without closing the body.
func errorMayAccompany(info *types.Info, results *types.Tuple, returned *ast.ReturnStmt) bool {
	for index, expression := range returned.Results {
		if types.Identical(
			results.At(index).Type(),
			types.Universe.Lookup("error").Type(),
		) &&
			!info.Types[expression].IsNil() {
			return true
		}
	}
	return false
}

// callOwned reports whether a call's result at index is a response whose
// open body the caller owns.
func (a *httpResponseResultAnalysis) callOwned(
	info *types.Info,
	call *ast.CallExpr,
	result int,
) bool {
	if rules.HTTPResponseAcquisitionCall(info, call) {
		return result == 0
	}
	function := typeutil.StaticCallee(info, call)
	if function == nil {
		return false
	}
	function = function.Origin()
	if definition := a.definitionsByFunction[function]; definition != nil {
		_, owned := a.buildDefinition(definition)[result]
		return owned
	}
	return a.effects.OwnedHTTPResponseResult(function, result)
}

// localOwned reports whether a returned local holds a response acquired
// once by an owning call, used afterwards only for field reads, nil
// comparisons, returns and formatting, with no body use and no call that
// receives the response able to reach the return. Parameter effects do not
// say whether a helper closes a response's body, so any other call
// argument counts as a possible close.
func (a *httpResponseResultAnalysis) localOwned(
	definition *httpResponseResultDefinition,
	graph *cfg.CFG,
	identifier *ast.Ident,
	returned *ast.ReturnStmt,
) bool {
	info := definition.info
	object, _ := info.Uses[identifier].(*types.Var)
	body := definition.declaration.Body
	if object == nil || object.Pos() < body.Pos() || object.Pos() >= body.End() {
		return false
	}
	bindings := 0
	consumers := make([]token.Pos, 0)
	valid := true
	ast.PreorderStack(
		body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			if !valid {
				return false
			}
			current, ok := node.(*ast.Ident)
			if !ok || info.ObjectOf(current) != object {
				return true
			}
			for _, ancestor := range stack {
				switch ancestor.(type) {
				case *ast.FuncLit, *ast.DeferStmt, *ast.GoStmt:
					valid = false
				}
			}
			if !valid {
				return false
			}
			parent := stack[len(stack) - 1]
			switch parent := parent.(type) {
			case *ast.ValueSpec:
				if len(parent.Values) == 0 {
					// A zero-value declaration holds nil.
					return true
				}
				valid = a.bindingOwned(info, parent, current)
				bindings++
			case *ast.AssignStmt:
				valid = a.bindingOwned(info, parent, current)
				bindings++
			case *ast.ReturnStmt:
			case *ast.BinaryExpr:
				other := parent.X
				if other == current {
					other = parent.Y
				}
				valid = (parent.Op == token.EQL || parent.Op == token.NEQ) &&
					info.Types[other].IsNil()
			case *ast.SelectorExpr:
				// The body, and methods such as Write that read it.
				if selection := info.Selections[parent];
					parent.Sel.Name == "Body" ||
						selection != nil &&
							selection.Kind() == types.MethodVal {
					consumers = append(consumers, current.Pos())
				}
			case *ast.CallExpr:
				index := slices.Index(parent.Args, ast.Expr(current))
				if !rules.FormattingBorrow(info, parent, index) &&
					!a.borrowsHTTPResponse(info, parent, index) {
					consumers = append(consumers, current.Pos())
				}
			default:
				valid = false
			}
			return valid
		},
	)
	if !valid || bindings != 1 {
		return false
	}
	for _, position := range consumers {
		if positionReachesNode(graph, position, returned) {
			return false
		}
	}
	return true
}

// borrowsHTTPResponse reports whether argument index of a call is a
// *http.Response parameter whose summary proves that the callee neither
// closes nor hands on the body on any path.
func (a *httpResponseResultAnalysis) borrowsHTTPResponse(
	info *types.Info,
	call *ast.CallExpr,
	index int,
) bool {
	callee, parameter, response := rules.HTTPResponseParameter(info, call, index)
	if !response {
		return false
	}
	return a.effects.HTTPBodyEffect(callee, parameter) == rules.HTTPBodyBorrowed
}

// bindingOwned reports whether an assignment or specification binds the
// identifier to an owned response result of a single call.
func (a *httpResponseResultAnalysis) bindingOwned(
	info *types.Info,
	node ast.Node,
	identifier *ast.Ident,
) bool {
	binding, found := httpResponseBindingAt(node)
	return found &&
		a.callOwned(
			info,
			binding.call,
			slices.Index(binding.identifiers, ast.Expr(identifier)),
		)
}

func httpResponseBindingAt(node ast.Node) (httpResponseBinding, bool) {
	var (
		values []ast.Expr
		identifiers []ast.Expr
	)
	switch node := node.(type) {
	case *ast.AssignStmt:
		values = node.Rhs
		identifiers = node.Lhs
	case *ast.ValueSpec:
		values = node.Values
		for _, name := range node.Names {
			identifiers = append(identifiers, name)
		}
	}
	if len(values) != 1 {
		return httpResponseBinding{}, false
	}
	call, _ := ast.Unparen(values[0]).(*ast.CallExpr)
	return httpResponseBinding{call: call, identifiers: identifiers}, call != nil
}

type httpResponseBinding struct {
	call *ast.CallExpr
	identifiers []ast.Expr
}

// positionReachesNode reports whether control can flow from the innermost
// graph node that contains position to target, including through loops.
func positionReachesNode(graph *cfg.CFG, position token.Pos, target ast.Node) bool {
	var (
		start *cfg.Block
		offset int
		span token.Pos
	)
	for _, block := range graph.Blocks {
		for index, node := range block.Nodes {
			if node.Pos() <= position &&
				position < node.End() &&
				(start == nil || node.End() - node.Pos() < span) {
				start, offset, span = block, index, node.End() - node.Pos()
			}
		}
	}
	return start != nil &&
		(slices.Contains(start.Nodes[offset:], target) ||
			blocksReachNode(start.Succs, target))
}

// blocksReachNode reports whether target lies in one of the blocks or in a
// block they lead to.
func blocksReachNode(blocks []*cfg.Block, target ast.Node) bool {
	seen := make(map[*cfg.Block]bool)
	work := slices.Clone(blocks)
	for len(work) > 0 {
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		if seen[block] {
			continue
		}
		seen[block] = true
		if slices.Contains(block.Nodes, target) {
			return true
		}
		work = append(work, block.Succs...)
	}
	return false
}
