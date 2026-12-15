package analysis

import (
	"context"
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"
)

type httpBodyDefinition struct {
	declaration *ast.FuncDecl
	info *types.Info
	summaries map[int]rules.HTTPBodyEffect
	started map[int]bool
}

// httpBodyAnalysis summarizes body parameters for
// http-response-body-not-closed only. Its allowlist is strict: a use it
// does not list makes the summary unknown, which the rule treats as a
// hand-off, so a missing form can hide a report but never add one.
type httpBodyAnalysis struct {
	ctx context.Context
	definitions map[*types.Func]*httpBodyDefinition
	effects *nativeEffectFacts
	noReturns *noReturnAnalysis
}

func newHTTPBodyAnalysis(
	ctx context.Context,
	packages_ []*packages.Package,
	effects *nativeEffectFacts,
	noReturns *noReturnAnalysis,
) *httpBodyAnalysis {
	analysis := &httpBodyAnalysis{
		ctx: ctx,
		definitions: make(map[*types.Func]*httpBodyDefinition),
		effects: effects,
		noReturns: noReturns,
	}
	for _, pkg := range packages_ {
		if pkg == nil || pkg.TypesInfo == nil || pkg.IllTyped {
			continue
		}
		for _, file := range pkg.Syntax {
			if !effects.buildInvariant(pkg, file) {
				continue
			}
			for _, declaration := range file.Decls {
				function, ok := declaration.(*ast.FuncDecl)
				if !ok || function.Body == nil {
					continue
				}
				if object, _ := pkg.TypesInfo.Defs[function.Name].(*types.Func);
					object != nil {
					analysis.definitions[object] = &httpBodyDefinition{
						declaration: function,
						info: pkg.TypesInfo,
						summaries: make(map[int]rules.HTTPBodyEffect),
						started: make(map[int]bool),
					}
				}
			}
		}
	}
	return analysis
}

func (a *httpBodyAnalysis) buildAll() {
	for function, definition := range a.definitions {
		for index := range function.Signature().Params().Len() {
			if a.ctx.Err() == nil {
				a.build(function, definition, index)
			}
		}
	}
}

// summary returns a statically resolved callee's effect on a parameter.
func (a *httpBodyAnalysis) summary(callee *types.Func, index int) rules.HTTPBodyEffect {
	if definition := a.definitions[callee.Origin()]; definition != nil {
		return a.build(callee.Origin(), definition, index)
	}
	return a.effects.HTTPBodyEffect(callee, index)
}

func (a *httpBodyAnalysis) build(
	function *types.Func,
	definition *httpBodyDefinition,
	index int,
) rules.HTTPBodyEffect {
	parameter := function.Signature().Params().At(index)
	if summary, built := definition.summaries[index];
		built ||
			definition.started[index] ||
			!rules.HTTPResponsePointer(parameter.Type()) &&
				types.TypeString(parameter.Type(), nil) != "io.ReadCloser" {
		return summary
	}
	definition.started[index] = true
	defer delete(definition.started, index)
	summary := a.summarize(definition, parameter)
	definition.summaries[index] = summary
	return summary
}

// summarize classifies every use of the parameter, then requires either an
// ending use on every path to a normal return or none on any path.
func (a *httpBodyAnalysis) summarize(
	definition *httpBodyDefinition,
	parameter *types.Var,
) rules.HTTPBodyEffect {
	info := definition.info
	ends := make(httpBodyEnds)
	known := true
	conditional := 0
	ast.PreorderStack(
		definition.declaration.Body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			identifier, ok := node.(*ast.Ident)
			if !ok || info.Uses[identifier] != parameter {
				return known
			}
			effect := a.useEffect(info, identifier, stack)
			if effect == rules.HTTPBodyEnded &&
				httpBodyShortCircuit(info, identifier, stack, parameter) {
				effect = conditionalBodyEnd(stack)
				conditional++
			}
			if slices.ContainsFunc(stack, asynchronousNode) {
				effect = rules.HTTPBodyUnknown
			}
			known = effect != rules.HTTPBodyUnknown
			ends[identifier] = effect == rules.HTTPBodyEnded
			return false
		},
	)
	// Two conditional ends may cover each other, as in
	// _ = flag && r.Body.Close() == nil || r.Body.Close() == nil, so
	// only a single one can leave the body open on some path.
	if !known || conditional > 1 {
		return rules.HTTPBodyUnknown
	}
	graph := a.noReturns.graphFor(definition.declaration, definition.declaration.Body, info)
	ended, open := false, false
	visited := make(map[int32]bool)
	work := slices.Clone(graph.Blocks[:1])
	for len(work) > 0 {
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		if !block.Live || visited[block.Index] {
			continue
		}
		visited[block.Index] = true
		if slices.ContainsFunc(block.Nodes, ends.reaches) {
			ended = true
			continue
		}
		if block.Return() != nil {
			open = true
			continue
		}
		work = append(work, block.Succs...)
	}
	switch {
	case !ended:
		return rules.HTTPBodyBorrowed
	case !open:
		return rules.HTTPBodyEnded
	}
	return rules.HTTPBodyUnknown
}

type httpBodyEnds map[ast.Node]bool

// reaches reports whether a graph node contains an ending use.
func (ends httpBodyEnds) reaches(node ast.Node) bool {
	found := false
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			found = found || ends[current]
			return !found
		},
	)
	return found
}

// httpBodyShortCircuit reports whether a use of the parameter lies on the
// right of && or || in one control-flow node, so it runs only when the
// left operand does not decide the result. go/cfg keeps a whole condition,
// return, assignment or call argument in one node. A left operand that
// proves the parameter or a response parameter's body nil whenever it
// skips the right one, as rules.HTTPResponseShortCircuitGuard decides,
// lets the right operand run whenever there is a body to end.
func httpBodyShortCircuit(
	info *types.Info,
	use ast.Node,
	stack []ast.Node,
	parameter *types.Var,
) bool {
	return slices.ContainsFunc(
		stack,
		func(ancestor ast.Node) bool {
			binary, ok := ancestor.(*ast.BinaryExpr)
			return ok &&
				(binary.Op == token.LAND || binary.Op == token.LOR) &&
				use.Pos() >= binary.Y.Pos() &&
				!rules.HTTPResponseShortCircuitGuard(info, binary, parameter)
		},
	)
}

// conditionalBodyEnd classifies an end that runs only on some paths. The
// innermost call on the stack is the ending call itself. Only an
// assignment to blank identifiers whose value reaches that call through
// parentheses, ! and binary operators alone, with no call after it,
// discards whether the body closed there, so the caller keeps the body as
// after a borrow. A caller that can learn the helper's condition anyway,
// by recomputing it or from a result, pointer or variable the helper sets
// from it, is reported where it skips the close. An expression statement always holds a call, which receives the
// value, as closed.Store(flag && r.Body.Close() == nil) does, and a call
// between, a return, a condition or any other statement may pass it on
// too, as in return bad && r.Body.Close() == nil with a caller that
// returns when it is true, so every other end is unknown and the caller
// treats it as a hand-off.
func conditionalBodyEnd(stack []ast.Node) rules.HTTPBodyEffect {
	// An ending use is always inside its call, and the function body
	// encloses every use, so both are found.
	index := len(stack) - 1
	for !callNode(stack[index]) {
		index--
	}
	ending := stack[index]
	index--
	for !statementNode(stack[index]) {
		if !discardingExpression(stack[index]) {
			return rules.HTTPBodyUnknown
		}
		index--
	}
	assignment, _ := stack[index].(*ast.AssignStmt)
	if assignment != nil &&
		!slices.ContainsFunc(assignment.Lhs, notBlank) &&
		!slices.ContainsFunc(assignment.Rhs, callAfter(ending.End())) {
		return rules.HTTPBodyBorrowed
	}
	return rules.HTTPBodyUnknown
}

// callAfter returns a predicate that reports whether an expression holds
// a call starting after position, which runs only after the ending call
// and so may record whether it ran, as mark in
// _ = flag && r.Body.Close() == nil && mark(closed) does.
func callAfter(position token.Pos) func(ast.Expr) bool {
	return func(expression ast.Expr) bool {
		found := false
		ast.Inspect(
			expression,
			func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				found = found || ok && call.Pos() > position
				return !found
			},
		)
		return found
	}
}

// callNode reports whether a node is a call.
func callNode(node ast.Node) bool {
	_, call := node.(*ast.CallExpr)
	return call
}

// discardingExpression reports whether an expression between a discarded
// value and an ending call only combines values, so whether the body
// closed reaches no callee.
func discardingExpression(node ast.Node) bool {
	switch node := node.(type) {
	case *ast.ParenExpr, *ast.BinaryExpr:
		return true
	case *ast.UnaryExpr:
		return node.Op == token.NOT
	}
	return false
}

// statementNode reports whether a node is a statement.
func statementNode(node ast.Node) bool {
	_, statement := node.(ast.Stmt)
	return statement
}

// notBlank reports whether an assignment target is not the blank
// identifier.
func notBlank(target ast.Expr) bool {
	identifier, _ := target.(*ast.Ident)
	return identifier == nil || identifier.Name != "_"
}

// useEffect classifies one use of the parameter. A *http.Response may be
// compared, passed to a *http.Response parameter with a known summary or a
// formatter, read through fields, Cookies, Location or ProtoAtLeast, or
// have its Body used; an io.ReadCloser is itself a body.
func (a *httpBodyAnalysis) useEffect(
	info *types.Info,
	identifier *ast.Ident,
	stack []ast.Node,
) rules.HTTPBodyEffect {
	if !rules.HTTPResponsePointer(info.Uses[identifier].Type()) {
		return a.bodyEffect(info, identifier, stack)
	}
	switch parent := stack[len(stack) - 1].(type) {
	case *ast.SelectorExpr:
		call, _ := stack[len(stack) - 2].(*ast.CallExpr)
		switch {
		case parent.Sel.Name == "Body":
			return a.bodyEffect(info, parent, stack[:len(stack) - 1])
		case info.Selections[parent].Kind() == types.FieldVal:
			return rules.HTTPBodyBorrowed
		case call != nil &&
			call.Fun == parent &&
			slices.Contains(
				[]string{"Cookies", "Location", "ProtoAtLeast"},
				parent.Sel.Name,
			):
			return rules.HTTPBodyBorrowed
		}
	case *ast.CallExpr:
		return a.argumentEffect(info, parent, identifier)
	case *ast.BinaryExpr:
		// Only == and != take a pointer or an interface operand.
		return rules.HTTPBodyBorrowed
	}
	return rules.HTTPBodyUnknown
}

// bodyEffect classifies a use of a body: Close ends it, Read and the exact
// io reads borrow it, and a net/http request body or a helper whose
// io.ReadCloser parameter ends or borrows it does the same.
func (a *httpBodyAnalysis) bodyEffect(
	info *types.Info,
	body ast.Expr,
	stack []ast.Node,
) rules.HTTPBodyEffect {
	switch parent := stack[len(stack) - 1].(type) {
	case *ast.SelectorExpr:
		call, _ := stack[len(stack) - 2].(*ast.CallExpr)
		switch {
		case call == nil || call.Fun != parent:
		case parent.Sel.Name == "Close" && len(call.Args) == 0:
			return rules.HTTPBodyEnded
		case parent.Sel.Name == "Read":
			return rules.HTTPBodyBorrowed
		}
	case *ast.CallExpr:
		index := slices.Index(parent.Args, body)
		switch {
		case index >= 0 && rules.IOReaderArgument(info, parent) == index:
			return rules.HTTPBodyBorrowed
		case rules.HTTPRequestBodySink(info, parent, index):
			return rules.HTTPBodyEnded
		}
		return a.argumentEffect(info, parent, body)
	case *ast.BinaryExpr:
		// Only == and != take a pointer or an interface operand.
		return rules.HTTPBodyBorrowed
	}
	return rules.HTTPBodyUnknown
}

// argumentEffect returns the summary of the parameter an argument binds
// when it has the argument's own covered type, and a borrow for a
// formatter.
func (a *httpBodyAnalysis) argumentEffect(
	info *types.Info,
	call *ast.CallExpr,
	argument ast.Expr,
) rules.HTTPBodyEffect {
	index := slices.Index(call.Args, argument)
	if rules.FormattingBorrow(info, call, index) {
		return rules.HTTPBodyBorrowed
	}
	callee := typeutil.StaticCallee(info, call)
	parameter, valid := rules.StaticCallParameter(info, call, callee, index)
	if !valid ||
		callee.Signature().Variadic() &&
			parameter == callee.Signature().Params().Len() - 1 ||
		!types.Identical(
			callee.Signature().Params().At(parameter).Type(),
			info.TypeOf(argument),
		) {
		return rules.HTTPBodyUnknown
	}
	return a.summary(callee, parameter)
}

// asynchronousNode reports whether a node may run its body after the
// function returns.
func asynchronousNode(node ast.Node) bool {
	switch node.(type) {
	case *ast.FuncLit, *ast.GoStmt:
		return true
	}
	return false
}
