package analysis

import (
	"context"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strconv"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"
)

type parameterEffectDefinition struct {
	function ast.Node
	body *ast.BlockStmt
	info *types.Info
	signature *types.Signature
	closeMethod bool
	noOpClose bool
	// variant marks a definition in a build-variant or cgo file. It
	// exports only its no-op Close fact, which can only hide a report.
	variant bool
	// withheld marks a variant definition referenced from another
	// variant, whose summaries no caller reads.
	withheld bool
	summaries map[int]rules.ParameterEffectSummary
	receiver rules.ParameterEffectSummary
	receiverBuilt bool
}

// summaryFrame names one summary: a parameter by index, or the receiver
// as index -1.
type summaryFrame struct {
	definition *parameterEffectDefinition
	index int
}

type parameterEffectAnalysis struct {
	ctx context.Context
	definitions map[*types.Func]*parameterEffectDefinition
	ordered []*parameterEffectDefinition
	effects *nativeEffectFacts
	noReturns *noReturnAnalysis
	// rebound holds every variable that some selected function body,
	// including its function literals, assigns, ranges into or takes the
	// address of.
	rebound map[types.Object]bool
	// copying is the statement whose copy of a value is being summarized;
	// it gives the copy its value rather than rebinding it.
	copying ast.Node
	// copyTarget is the variable that receives the copy copying makes.
	copyTarget *types.Var
	// loopBody is the graph of the range loop body whose elements are
	// being summarized and aroundLoop the graph that holds the loop. The
	// body graph ends in a return of its own and holds neither the code
	// before the loop nor the returns after it, so a copy made in the body
	// is walked in aroundLoop.
	loopBody, aroundLoop *cfg.CFG
	// The summaries form a graph through receiver calls, method values
	// and parameter calls; solve finds its strongly connected components
	// with Tarjan's algorithm as it summarizes. order numbers each summary
	// in progress or on the component stack, lows holds its lowlink,
	// pending holds its value until its component closes, and current is
	// the summary being computed.
	order map[summaryFrame]int
	lows map[summaryFrame]int
	pending map[summaryFrame]rules.ParameterEffectSummary
	selfLoops map[summaryFrame]bool
	// called marks a cycle member that another member read through a call
	// rather than a method value, and methodValueRead marks a read that
	// methodBorrows makes.
	called map[summaryFrame]bool
	methodValueRead bool
	// passedUnknown marks a node whose walk passed a receiver call with an
	// unknown summary.
	passedUnknown bool
	// receiverCopies caches the copy result of each receiver-copy method,
	// or -1 for any other function.
	receiverCopies map[*types.Func]int
	// endedFields holds the field paths of the value that a node's walk
	// ended, as file in value.file.Close().
	endedFields []string
	stack []summaryFrame
	visits int
	// While markRebounds runs, reboundReader is the summary being
	// marked, and reboundDependents holds, for each final summary, the
	// summaries whose walks read it. reboundWalks counts those walks.
	reboundReader summaryFrame
	reboundDependents map[summaryFrame]map[summaryFrame]bool
	reboundWalks int
	current summaryFrame
}

func newParameterEffectAnalysis(
	ctx context.Context,
	packages_ []*packages.Package,
	effects *nativeEffectFacts,
	noReturns *noReturnAnalysis,
) *parameterEffectAnalysis {
	analysis := &parameterEffectAnalysis{
		ctx: ctx,
		definitions: make(map[*types.Func]*parameterEffectDefinition),
		ordered: make([]*parameterEffectDefinition, 0),
		effects: effects,
		noReturns: noReturns,
		rebound: make(map[types.Object]bool),
		order: make(map[summaryFrame]int),
		lows: make(map[summaryFrame]int),
		pending: make(map[summaryFrame]rules.ParameterEffectSummary),
		selfLoops: make(map[summaryFrame]bool),
		called: make(map[summaryFrame]bool),
		receiverCopies: make(map[*types.Func]int),
	}
	variants := effects.variantUses(packages_)
	for _, pkg := range packages_ {
		if ctx.Err() != nil {
			break
		}
		if pkg == nil || pkg.TypesInfo == nil || pkg.IllTyped {
			continue
		}
		for _, file := range pkg.Syntax {
			for _, declaration := range file.Decls {
				function, ok := declaration.(*ast.FuncDecl)
				if !ok || function.Body == nil {
					continue
				}
				object, _ := pkg.TypesInfo.Defs[function.Name].(*types.Func)
				if object == nil {
					continue
				}
				signature, _ := object.Type().(*types.Signature)
				if signature == nil {
					continue
				}
				definition := &parameterEffectDefinition{
					variant: variants[object] != buildInvariant,
					withheld: variants[object] == variantWithheld,
					function: function,
					body: function.Body,
					info: pkg.TypesInfo,
					signature: signature,
					closeMethod: conventionalCloseMethod(object, signature),
					noOpClose: sourceProvesNoOpClose(function, pkg.TypesInfo),
					summaries: make(map[int]rules.ParameterEffectSummary),
				}
				markReboundVariables(pkg.TypesInfo, function.Body, analysis.rebound)
				analysis.definitions[object] = definition
				analysis.ordered = append(analysis.ordered, definition)
			}
		}
	}
	return analysis
}

// markReboundVariables records each variable that body assigns,
// increments, ranges into or takes the address of, explicitly or through a
// method selection that takes it implicitly, along with newly declared
// ones.
func markReboundVariables(info *types.Info, body *ast.BlockStmt, rebound map[types.Object]bool) {
	mark := func(expressions ...ast.Expr) {
		for _, expression := range expressions {
			if identifier, ok := ast.Unparen(expression).(*ast.Ident); ok {
				rebound[info.ObjectOf(identifier)] = true
			}
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				// A short declaration may redeclare a parameter, so its
				// targets count too; marking a new variable is harmless. A
				// target that plainly takes its own value back keeps it.
				plain := node.Tok == token.ASSIGN || node.Tok == token.DEFINE
				for index, target := range node.Lhs {
					if !plain ||
						len(node.Lhs) != len(node.Rhs) ||
						!sameVariable(info, target, node.Rhs[index]) {
						mark(target)
					}
				}
			case *ast.IncDecStmt:
				mark(node.X)
			case *ast.RangeStmt:
				mark(node.Key, node.Value)
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					mark(node.X)
				}
			case *ast.SelectorExpr:
				// A pointer-receiver method selected on a variable that is
				// not itself a pointer takes its address implicitly.
				if selection := info.Selections[node];
					selection != nil &&
						selection.Kind() == types.MethodVal &&
						pointerReceiverMethod(selection.Obj()) &&
						!isPointer(info.TypeOf(node.X)) {
					mark(node.X)
				}
			}
			return true
		},
	)
}

// handOffSummary is the summary of a value handed off on every path.
func handOffSummary() rules.ParameterEffectSummary {
	return rules.ParameterEffectSummary{
		Known: true,
		Always: true,
		Kinds: rules.ParameterEffectTransfer,
		GuaranteedKinds: rules.ParameterEffectTransfer,
	}
}

// markRebounds marks each final summary that ends its value on every
// path when the function may lose the value first, so the value it ends
// may not be the caller's. Marking reads callee summaries, so it runs
// after every summary is final, where those reads cannot close a cycle
// in solve. A mark only turns on, and a summary that delegates to a
// marked one may be marked in turn, so each walk records the summary it
// runs for as a dependent of every summary it reads, and a new mark
// walks its dependents again. Each summary is walked once, and again
// only once for each summary it reads that is marked later.
func (a *parameterEffectAnalysis) markRebounds() {
	// A withheld definition builds no summary, so it adds no work.
	work := make([]summaryFrame, 0)
	for _, definition := range a.ordered {
		if definition.receiverBuilt {
			work = append(work, summaryFrame{definition: definition, index: -1})
		}
		for index := range definition.signature.Params().Len() {
			if _, built := definition.summaries[index]; built {
				work = append(
					work,
					summaryFrame{definition: definition, index: index},
				)
			}
		}
	}
	a.reboundDependents = make(map[summaryFrame]map[summaryFrame]bool)
	for len(work) > 0 && a.ctx.Err() == nil {
		frame := work[len(work) - 1]
		work = work[:len(work) - 1]
		if a.markFrameRebound(frame) {
			for dependent := range a.reboundDependents[frame] {
				work = append(work, dependent)
			}
			delete(a.reboundDependents, frame)
		}
	}
	a.reboundDependents = nil
}

// markFrameRebound marks the summary frame names while recording the
// summaries its walk reads, and reports whether the mark is new.
func (a *parameterEffectAnalysis) markFrameRebound(frame summaryFrame) bool {
	a.reboundReader = frame
	definition := frame.definition
	if frame.index < 0 {
		return a.markRebound(definition, definition.signature.Recv(), &definition.receiver)
	}
	summary := definition.summaries[frame.index]
	if !a.markRebound(definition, definition.signature.Params().At(frame.index), &summary) {
		return false
	}
	definition.summaries[frame.index] = summary
	return true
}

// readRebound records the summary being marked as a dependent of frame,
// whose final summary its walk reads.
func (a *parameterEffectAnalysis) readRebound(frame summaryFrame) {
	if a.reboundDependents == nil {
		return
	}
	dependents := a.reboundDependents[frame]
	if dependents == nil {
		dependents = make(map[summaryFrame]bool)
		a.reboundDependents[frame] = dependents
	}
	dependents[a.reboundReader] = true
}

// markRebound marks one summary and reports whether the mark is new.
func (a *parameterEffectAnalysis) markRebound(
	definition *parameterEffectDefinition,
	variable types.Object,
	summary *rules.ParameterEffectSummary,
) bool {
	if summary.Rebound || !summary.Known || !summary.Always {
		return false
	}
	a.reboundWalks++
	if !a.reboundBeforeUse(definition, variable) {
		return false
	}
	summary.Rebound = true
	return true
}

// reboundUse is what one node does with a variable: it only reads it,
// may give it another value, or may end the value.
type reboundUse uint8

const (
	reboundRead reboundUse = iota
	reboundReplaced
	reboundEnded
)

// reboundBeforeUse reports whether some path through the function may
// give variable another value before it may end the value: it assigns
// or ranges into the variable, passes its address straight to a call
// that may write through it, or hands it to a call whose own summary is
// rebound, after only comparing it and lending it, or its address, to
// calls that borrow it. A path on which the variable is nil has no value
// to lose, so the walk leaves it at the comparison that proves it.
func (a *parameterEffectAnalysis) reboundBeforeUse(
	definition *parameterEffectDefinition,
	variable types.Object,
) bool {
	graph := a.graphFor(definition)
	work := []*cfg.Block{graph.Blocks[0]}
	seen := make(map[*cfg.Block]bool)
	for len(work) > 0 {
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		if seen[block] {
			continue
		}
		seen[block] = true
		use := reboundRead
		for _, node := range block.Nodes {
			if use = a.nodeReboundUse(definition.info, block, node, variable);
				use != reboundRead {
				break
			}
		}
		if use == reboundReplaced {
			return true
		}
		if use == reboundEnded {
			continue
		}
		successors := block.Succs
		if len(successors) == 2 && len(block.Nodes) != 0 {
			// The last node is the condition, with the true successor
			// first; a range loop's header has no node.
			switch nilComparison(
				definition.info,
				block.Nodes[len(block.Nodes) - 1],
				variable,
			) {
			case token.EQL:
				successors = successors[1:]
			case token.NEQ:
				successors = successors[:1]
			}
		}
		work = append(work, successors...)
	}
	return false
}

// nilComparison returns the operator of node when it compares variable
// with nil, as variable == nil or nil != variable, and token.ILLEGAL
// otherwise.
func nilComparison(info *types.Info, node ast.Node, variable types.Object) token.Token {
	comparison, _ := node.(ast.Expr)
	binary, _ := ast.Unparen(comparison).(*ast.BinaryExpr)
	if binary == nil {
		return token.ILLEGAL
	}
	for _, operands := range [2][2]ast.Expr{{binary.X, binary.Y}, {binary.Y, binary.X}} {
		identifier := identifierOf(operands[0])
		if identifier != nil &&
			info.Uses[identifier] == variable &&
			info.Types[operands[1]].IsNil() {
			return binary.Op
		}
	}
	return token.ILLEGAL
}

// nodeReboundUse returns what node does with variable: its most
// consequential use, where an end outweighs a replacement made beside it.
func (a *parameterEffectAnalysis) nodeReboundUse(
	info *types.Info,
	block *cfg.Block,
	node ast.Node,
	variable types.Object,
) reboundUse {
	// go/cfg adds a range loop's key and value as bare nodes before it.
	if loop := rangeLoopStatement(block);
		loop != nil &&
			(node == loop.Key || node == loop.Value) &&
			directEffectObject(info, node.(ast.Expr)) == variable {
		return reboundReplaced
	}
	use := reboundRead
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			if literal, nested := current.(*ast.FuncLit); nested {
				if expressionUsesObjectForEffects(info, literal.Body, variable) {
					use = reboundEnded
				}
				return false
			}
			if identifier, ok := current.(*ast.Ident);
				ok && info.ObjectOf(identifier) == variable {
				use = max(use, a.identifierReboundUse(info, identifier, stack))
			}
			return use != reboundEnded
		},
	)
	return use
}

// rangeLoopStatement returns the range statement whose loop block is the
// only successor of block, if any.
func rangeLoopStatement(block *cfg.Block) *ast.RangeStmt {
	if len(block.Succs) != 1 || block.Succs[0].Kind != cfg.KindRangeLoop {
		return nil
	}
	return block.Succs[0].Stmt.(*ast.RangeStmt)
}

// identifierReboundUse returns what one use of a variable, or of the
// value a pointer points to, does with it. Only a comparison, a call that
// borrows the value and an address passed to a call that only borrows
// through it read it; any use it does not recognize may end it.
func (a *parameterEffectAnalysis) identifierReboundUse(
	info *types.Info,
	identifier ast.Expr,
	stack []ast.Node,
) reboundUse {
	child, parent, outer := unparenthesizedParent(identifier, stack)
	switch parent := parent.(type) {
	case *ast.AssignStmt:
		if slices.Contains(parent.Lhs, child) &&
			(parent.Tok == token.ASSIGN || parent.Tok == token.DEFINE) {
			return reboundReplaced
		}
	case *ast.BinaryExpr:
		if parent.Op == token.EQL || parent.Op == token.NEQ {
			return reboundRead
		}
	case *ast.UnaryExpr:
		address, enclosing, _ := unparenthesizedParent(parent, outer)
		call, _ := enclosing.(*ast.CallExpr)
		if parent.Op == token.AND && call != nil {
			if argument := slices.Index(call.Args, address); argument >= 0 {
				summary := a.argumentSummary(info, call, argument)
				switch {
				case !summary.OnlyReadsThrough:
					return reboundReplaced
				case summary.OnlyBorrowsThrough:
					return reboundRead
				}
			}
		}
	case *ast.SelectorExpr:
		selection := info.Selections[parent]
		_, enclosing, _ := unparenthesizedParent(parent, outer)
		call, _ := enclosing.(*ast.CallExpr)
		if selection.Kind() != types.MethodVal ||
			call == nil ||
			ast.Unparen(call.Fun) != parent ||
			!isPointer(info.TypeOf(identifier)) &&
				pointerReceiverMethod(selection.Obj()) {
			break
		}
		method := selection.Obj().(*types.Func)
		kind, _ := rules.NameEnding(method, callArguments(call), info.TypeOf(parent.X))
		return calleeReboundUse(a.receiverSummary(method), kind == 0)
	case *ast.CallExpr:
		if argument := slices.Index(parent.Args, child); argument >= 0 {
			return calleeReboundUse(a.argumentSummary(info, parent, argument), true)
		}
	}
	return reboundEnded
}

// argumentSummary returns the summary of the parameter a statically
// resolved call passes an argument to.
func (a *parameterEffectAnalysis) argumentSummary(
	info *types.Info,
	call *ast.CallExpr,
	argument int,
) rules.ParameterEffectSummary {
	callee := typeutil.StaticCallee(info, call)
	parameter, valid := rules.StaticCallParameter(info, call, callee, argument)
	if !valid {
		return rules.ParameterEffectSummary{}
	}
	return a.summary(callee, parameter)
}

// calleeReboundUse returns what a call does with a value it is given:
// one whose summary is rebound may lose it, and one that borrows it and
// does not complete it only reads it.
func calleeReboundUse(summary rules.ParameterEffectSummary, incomplete bool) reboundUse {
	switch {
	case summary.Rebound:
		return reboundReplaced
	case incomplete && borrows(summary):
		return reboundRead
	}
	return reboundEnded
}

// onlyReadsThrough reports whether a pointer parameter is only
// dereferenced to read the value it points to, so the function never
// writes that value or lets another name write it.
func onlyReadsThrough(info *types.Info, body *ast.BlockStmt, parameter *types.Var) bool {
	if !isPointer(parameter.Type()) {
		return false
	}
	reads := true
	ast.PreorderStack(
		body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			if identifier, ok := node.(*ast.Ident);
				ok && info.Uses[identifier] == parameter {
				reads = reads && pointeeRead(info, identifier, stack)
			}
			return reads
		},
	)
	return reads
}

// markBorrowsThrough marks each final summary of a pointer parameter
// that is only read through when the function also only borrows the
// value it points to. Marking reads callee summaries, so like
// markRebounds it runs after every summary is final. It reads no other
// borrow mark, and a rebound summary ends its value on every path, so it
// never borrows whether or not it is marked yet: one pass suffices.
func (a *parameterEffectAnalysis) markBorrowsThrough() {
	// A withheld definition builds no summaries of its own.
	for _, definition := range a.ordered {
		for index, summary := range definition.summaries {
			if summary.OnlyReadsThrough {
				summary.OnlyBorrowsThrough = a.onlyBorrowsThrough(
					definition,
					definition.signature.Params().At(index),
				)
				definition.summaries[index] = summary
			}
		}
	}
}

// onlyBorrowsThrough reports whether every dereference of a pointer
// parameter that is only read through compares the value it points to,
// lends it to a call that borrows it, or calls a method on it that
// borrows it, so the function ends that value on no path. A dereference
// in a function literal may run at any later time and does not borrow.
// The walk stops descending at the first use that does not borrow.
func (a *parameterEffectAnalysis) onlyBorrowsThrough(
	definition *parameterEffectDefinition,
	parameter *types.Var,
) bool {
	info := definition.info
	borrowed := true
	ast.PreorderStack(
		definition.body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			// The walk still visits the later siblings of a node that
			// clears the mark, so a use only ever clears it.
			if literal, nested := node.(*ast.FuncLit); nested {
				if expressionUsesObjectForEffects(info, literal.Body, parameter) {
					borrowed = false
				}
				return false
			}
			if identifier, ok := node.(*ast.Ident);
				ok && info.Uses[identifier] == parameter {
				// Only reading through the parameter makes every use the
				// operand of a dereference.
				_, dereference, outer := unparenthesizedParent(identifier, stack)
				if a.identifierReboundUse(
					info,
					dereference.(*ast.StarExpr),
					outer,
				) !=
					reboundRead {
					borrowed = false
				}
			}
			return borrowed
		},
	)
	return borrowed
}

// pointeeRead reports whether one use of a pointer only reads the value it
// points to: as the operand of a dereference whose value is used, as a
// call argument, a comparison operand, the value of an assignment,
// declaration, return, send or composite element, a field selection
// through a pointer, or the receiver of a method that cannot take the
// dereferenced value's address.
func pointeeRead(info *types.Info, identifier *ast.Ident, stack []ast.Node) bool {
	_, star, outer := unparenthesizedParent(identifier, stack)
	dereference, _ := star.(*ast.StarExpr)
	if dereference == nil {
		return false
	}
	child, parent, _ := unparenthesizedParent(dereference, outer)
	switch parent := parent.(type) {
	case *ast.CallExpr:
		return slices.Contains(parent.Args, child)
	case *ast.BinaryExpr:
		return parent.Op == token.EQL || parent.Op == token.NEQ
	case *ast.AssignStmt:
		return slices.Contains(parent.Rhs, child)
	case *ast.ValueSpec:
		return slices.Contains(parent.Values, child)
	case *ast.ReturnStmt, *ast.CompositeLit:
		return true
	case *ast.SendStmt:
		return parent.Value == child
	case *ast.KeyValueExpr:
		return parent.Value == child
	case *ast.SelectorExpr:
		selection := info.Selections[parent]
		if selection.Kind() == types.FieldVal {
			return isPointer(info.TypeOf(dereference))
		}
		return isPointer(info.TypeOf(dereference)) ||
			!pointerReceiverMethod(selection.Obj())
	}
	return false
}

// sameVariable reports whether two expressions name one variable.
func sameVariable(info *types.Info, target ast.Expr, value ast.Expr) bool {
	identifier, named := ast.Unparen(target).(*ast.Ident)
	other, otherNamed := ast.Unparen(value).(*ast.Ident)
	return named && otherNamed && info.ObjectOf(identifier) == info.ObjectOf(other)
}

func pointerReceiverMethod(method types.Object) bool {
	return isPointer(method.(*types.Func).Signature().Recv().Type())
}

func isPointer(type_ types.Type) bool {
	_, pointer := type_.Underlying().(*types.Pointer)
	return pointer
}

func conventionalCloseMethod(function *types.Func, signature *types.Signature) bool {
	if function == nil ||
		function.Name() != "Close" ||
		signature == nil ||
		signature.Recv() == nil ||
		signature.Params() != nil && signature.Params().Len() != 0 ||
		signature.Results() == nil ||
		signature.Results().Len() != 1 {
		return false
	}
	errorType := types.Universe.Lookup("error").Type()
	return types.AssignableTo(signature.Results().At(0).Type(), errorType)
}

func sourceProvesNoOpClose(function *ast.FuncDecl, info *types.Info) bool {
	if function == nil ||
		function.Body == nil ||
		function.Recv == nil ||
		len(function.Recv.List) != 1 ||
		len(function.Recv.List[0].Names) != 1 ||
		info == nil ||
		len(function.Body.List) != 1 {
		return false
	}
	returned, _ := function.Body.List[0].(*ast.ReturnStmt)
	if returned == nil || len(returned.Results) != 1 {
		return false
	}
	receiver := info.ObjectOf(function.Recv.List[0].Names[0])
	return receiver != nil && receiverFieldExpression(info, returned.Results[0], receiver)
}

func receiverFieldExpression(info *types.Info, expression ast.Expr, receiver types.Object) bool {
	if info == nil || expression == nil || receiver == nil {
		return false
	}
	selector, _ := ast.Unparen(expression).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.FieldVal {
		return false
	}
	if identifier, direct := ast.Unparen(selector.X).(*ast.Ident); direct {
		return info.ObjectOf(identifier) == receiver
	}
	return receiverFieldExpression(info, selector.X, receiver)
}

func (a *parameterEffectAnalysis) buildAll() {
	for _, definition := range a.ordered {
		if a.ctx.Err() != nil {
			return
		}
		if definition == nil || definition.signature == nil || definition.withheld {
			continue
		}
		if definition.signature.Recv() != nil {
			a.buildReceiver(definition)
		}
		if definition.signature.Params() == nil {
			continue
		}
		for index := range definition.signature.Params().Len() {
			a.build(definition, index)
		}
	}
	a.markBorrowsThrough()
	a.markRebounds()
}

func (a *parameterEffectAnalysis) receiverSummary(
	function *types.Func,
) rules.ParameterEffectSummary {
	if a == nil || function == nil {
		return rules.ParameterEffectSummary{}
	}
	if definition := a.definitions[function]; definition != nil && !definition.withheld {
		return a.buildReceiver(definition)
	}
	return a.effects.ReceiverEffect(function)
}

func (a *parameterEffectAnalysis) buildReceiver(
	definition *parameterEffectDefinition,
) rules.ParameterEffectSummary {
	if definition == nil ||
		definition.signature == nil ||
		definition.signature.Recv() == nil ||
		a.ctx.Err() != nil {
		return rules.ParameterEffectSummary{}
	}
	if definition.receiverBuilt {
		a.readRebound(summaryFrame{definition: definition, index: -1})
		return definition.receiver
	}
	return a.solve(
		summaryFrame{definition: definition, index: -1},
		func() rules.ParameterEffectSummary {
			// A use off the allowlist may end the receiver under another
			// name, so the receiver is handed off: callers read an
			// unknown receiver summary as no effect at all. A summary
			// that ends the receiver itself on every path stays true
			// whatever other names it has, unless one of those uses may
			// rebind it first.
			receiver := definition.signature.Recv()
			summary := a.summarizeParameter(
				a.graphFor(definition),
				definition.info,
				receiver,
				true,
			)
			followed, rebinds := a.receiverUses(definition, receiver, false)
			if !followed && (rebinds || !summary.GuaranteesAny(receiverEndingEffects)) {
				return handOffSummary()
			}
			return summary
		},
	)
}

// copyResult returns the result of a receiver-copy call that is the copy,
// or -1. A method of this analysis is judged from its source, since its
// fact is recorded only after the summaries, unless no caller may read
// its facts, as for its receiver summary.
func (a *parameterEffectAnalysis) copyResult(info *types.Info, call *ast.CallExpr) int {
	callee := typeutil.StaticCallee(info, call)
	if callee == nil {
		return -1
	}
	if result, cached := a.receiverCopies[callee]; cached {
		return result
	}
	definition := a.definitions[callee]
	copyResult := -1
	for result := range callee.Signature().Results().Len() {
		var copied bool
		if definition != nil && !definition.withheld {
			copied = receiverCopyResult(
				&managedResultDefinition{
					function: callee,
					declaration: definition.function.(*ast.FuncDecl),
					signature: definition.signature,
					info: definition.info,
				},
				result,
			)
		} else {
			copied = a.effects.ReceiverCopyResult(callee, result)
		}
		if copied {
			copyResult = result
			break
		}
	}
	a.receiverCopies[callee] = copyResult
	return copyResult
}

// receiverCopyTaken reports whether something takes over the copy that a
// receiver-copy call returns, as resource-not-closed decides for its own
// obligations. stack holds the call's ancestors within the walked node.
func (a *parameterEffectAnalysis) receiverCopyTaken(
	info *types.Info,
	call *ast.CallExpr,
	stack []ast.Node,
) bool {
	path := append(slices.Clip(stack), call)
	return rules.ReceiverCopyTaken(
		info,
		call,
		rules.ReceiverCopyUses{
			Parent: func(node ast.Node) ast.Node {
				index := slices.Index(path, node)
				if index < 1 {
					return nil
				}
				return path[index - 1]
			},
			CopyResult: func(call *ast.CallExpr) int {
				return a.copyResult(info, call)
			},
			ParameterEffect: func(
				call *ast.CallExpr,
				argument int,
			) rules.ParameterEffectSummary {
				callee := typeutil.StaticCallee(info, call)
				parameter, valid := rules.StaticCallParameter(
					info,
					call,
					callee,
					argument,
				)
				if !valid {
					return rules.ParameterEffectSummary{}
				}
				return a.summary(callee, parameter)
			},
			ReceiverEffect: func(call *ast.CallExpr) rules.ParameterEffectSummary {
				return a.receiverSummary(typeutil.StaticCallee(info, call))
			},
		},
	)
}

// solve returns the summary of frame. Summaries that reach each other form
// a strongly connected component; each member of a cyclic one, with more
// than one member or a call to itself, is unknown, as without cycle
// handling, and every other summary is computed once its dependencies are
// final. The components do not depend on the order summaries are asked
// for, so neither do the results.
func (a *parameterEffectAnalysis) solve(
	frame summaryFrame,
	compute func() rules.ParameterEffectSummary,
) rules.ParameterEffectSummary {
	methodValue := a.methodValueRead
	a.methodValueRead = false
	if order, open := a.order[frame]; open {
		a.lows[a.current] = min(a.lows[a.current], order)
		a.selfLoops[frame] = a.selfLoops[frame] || frame == a.current
		a.called[frame] = a.called[frame] || !methodValue
		return rules.ParameterEffectSummary{}
	}
	index, outer := a.visits, a.current
	a.visits++
	a.order[frame], a.lows[frame] = index, index
	start := len(a.stack)
	a.stack = append(a.stack, frame)
	a.current = frame
	a.pending[frame] = compute()
	a.current = outer
	if a.lows[frame] != index {
		a.lows[outer] = min(a.lows[outer], a.lows[frame])
		a.called[frame] = a.called[frame] || !methodValue
		return rules.ParameterEffectSummary{}
	}
	members := a.stack[start:]
	// A cycle closed only through method values, such as a method that
	// schedules itself, is never entered by a call here, so its members
	// keep the values computed with each other unknown.
	cyclic := (len(members) > 1 || a.selfLoops[frame]) &&
		slices.ContainsFunc(
			members,
			func(member summaryFrame) bool {
				return a.called[member]
			},
		)
	for _, member := range members {
		summary := a.pending[member]
		// An unknown parameter summary would read as a hand-off, so a
		// parameter keeps the value computed from the unknown receivers.
		if cyclic && member.index < 0 {
			summary = rules.ParameterEffectSummary{}
		}
		a.keep(member, summary)
		delete(a.order, member)
		delete(a.lows, member)
		delete(a.pending, member)
		delete(a.selfLoops, member)
		delete(a.called, member)
	}
	a.stack = a.stack[:start]
	return a.cached(frame)
}

// keep caches a final summary where the effect facts read it.
func (a *parameterEffectAnalysis) keep(frame summaryFrame, summary rules.ParameterEffectSummary) {
	if frame.index < 0 {
		frame.definition.receiver, frame.definition.receiverBuilt = summary, true
		return
	}
	frame.definition.summaries[frame.index] = summary
}

// cached returns the final summary of frame.
func (a *parameterEffectAnalysis) cached(frame summaryFrame) rules.ParameterEffectSummary {
	if frame.index < 0 {
		return frame.definition.receiver
	}
	return frame.definition.summaries[frame.index]
}

// receiverEndingEffects are the effects that end a receiver itself.
const receiverEndingEffects = rules.ParameterEffectClose |
	rules.ParameterEffectTransactionComplete |
	rules.ParameterEffectCancelInvoke |
	rules.ParameterEffectRelease

// receiverUses reports whether every use of a receiver is one the summary
// follows, and whether any use may rebind it.
func (a *parameterEffectAnalysis) receiverUses(
	definition *parameterEffectDefinition,
	receiver types.Object,
	copied bool,
) (bool, bool) {
	info := definition.info
	followed, rebinds := true, false
	ast.PreorderStack(
		definition.body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			if identifier, ok := node.(*ast.Ident);
				ok && info.Uses[identifier] == receiver {
				followed = a.receiverUseFollowed(
					definition,
					identifier,
					stack,
					copied,
				) &&
					followed
				rebinds = rebinds || receiverUseRebinds(info, identifier, stack)
			}
			return true
		},
	)
	return followed, rebinds
}

// receiverUseRebinds reports whether a use may give the receiver variable
// another value where the receiver walk does not see it: as a range or
// increment target, or through a pointer-receiver method that takes its
// address implicitly. The walk already makes an assignment to the receiver
// or its explicit address ambiguous on any path before the end.
func receiverUseRebinds(info *types.Info, identifier *ast.Ident, stack []ast.Node) bool {
	child, parent, _ := unparenthesizedParent(identifier, stack)
	switch parent := parent.(type) {
	case *ast.RangeStmt:
		return child != parent.X
	case *ast.IncDecStmt:
		return true
	case *ast.SelectorExpr:
		selection := info.Selections[parent]
		return selection.Kind() == types.MethodVal &&
			!isPointer(info.TypeOf(identifier)) &&
			pointerReceiverMethod(selection.Obj())
	}
	return false
}

// receiverUseFollowed accepts a field read, a method call that cannot take
// the receiver's address, an argument of a statically resolved call, a
// comparison, a return, a send, a composite element, a range operand and
// a discard. It also accepts a switch tag or case, which is only compared,
// and a method value of a method that only borrows its receiver and that
// no rule treats as ending it, since calling it cannot end the receiver.
// A copy := *receiver is followed when every use of the copy is, where a
// copy may also lend its address to a method that borrows it; the walk
// then decides whether the copy borrows.
func (a *parameterEffectAnalysis) receiverUseFollowed(
	definition *parameterEffectDefinition,
	identifier *ast.Ident,
	stack []ast.Node,
	copied bool,
) bool {
	info := definition.info
	child, parent, outer := unparenthesizedParent(identifier, stack)
	switch parent := parent.(type) {
	case *ast.SelectorExpr:
		selection := info.Selections[parent]
		if selection.Kind() == types.FieldVal {
			return true
		}
		method := selection.Obj().(*types.Func)
		_, enclosing, _ := unparenthesizedParent(parent, outer)
		call, _ := enclosing.(*ast.CallExpr)
		called := call != nil && ast.Unparen(call.Fun) == parent
		// A method value may be called without its variadic arguments.
		arguments := method.Signature().Params().Len()
		if called {
			arguments = callArguments(call)
		} else if method.Signature().Variadic() {
			arguments--
		}
		if !isPointer(info.TypeOf(identifier)) && pointerReceiverMethod(method) {
			return copied &&
				methodBorrows(a, method, arguments, info.TypeOf(identifier))
		}
		return called || methodBorrows(a, method, arguments, info.TypeOf(identifier))
	case *ast.StarExpr:
		star, enclosing, _ := unparenthesizedParent(parent, outer)
		if selfRewrite(info, innermostStatement(stack), info.Uses[identifier]) {
			return true
		}
		// Reads through the pointer are followed as on a value receiver.
		switch reader := enclosing.(type) {
		case *ast.CallExpr:
			if lengthBuiltin(info, reader) {
				return true
			}
		case *ast.IndexExpr:
			return reader.X == star && pointerFree(info.TypeOf(reader))
		case *ast.UnaryExpr:
			return reader.Op == token.ARROW
		}
		locals, _ := valueCopy(info, enclosing, info.Uses[identifier])
		followed := locals != nil
		for _, local := range locals {
			uses, _ := a.receiverUses(definition, local, true)
			followed = followed && uses
		}
		return followed
	case *ast.CallExpr:
		return child == parent.Fun ||
			typeutil.StaticCallee(info, parent) != nil ||
			lengthBuiltin(info, parent)
	case *ast.IndexExpr:
		return child == parent.X && pointerFree(info.TypeOf(parent))
	case *ast.UnaryExpr:
		return parent.Op == token.ARROW
	case *ast.BinaryExpr:
		return parent.Op == token.EQL || parent.Op == token.NEQ
	case *ast.RangeStmt:
		return child == parent.X
	case *ast.SwitchStmt, *ast.CaseClause:
		return true
	case *ast.AssignStmt:
		// A bare receiver on the right always has its own target. A target
		// may take a copied value, which the walk then judges.
		index := slices.Index(parent.Rhs, child)
		if index < 0 {
			target := slices.Index(parent.Lhs, child)
			if target < 0 || len(parent.Lhs) != len(parent.Rhs) {
				return false
			}
			_, star := ast.Unparen(parent.Rhs[target]).(*ast.StarExpr)
			return star
		}
		blank, _ := parent.Lhs[index].(*ast.Ident)
		return blank != nil && blank.Name == "_"
	case *ast.ReturnStmt, *ast.SendStmt, *ast.CompositeLit, *ast.KeyValueExpr:
		return true
	}
	return false
}

// unparenthesizedParent returns the outermost parenthesized form of node,
// its first enclosing node that is not a parenthesis, and the stack above
// that enclosing node. A node with only parentheses above it, as a bare
// parenthesized operand go/cfg adds to a block, has a nil parent.
func unparenthesizedParent(node ast.Expr, stack []ast.Node) (ast.Expr, ast.Node, []ast.Node) {
	index := len(stack) - 1
	for {
		if index < 0 {
			return node, nil, nil
		}
		parenthesized, ok := stack[index].(*ast.ParenExpr)
		if !ok {
			return node, stack[index], stack[:index]
		}
		node = parenthesized
		index--
	}
}

func (a *parameterEffectAnalysis) summary(
	function *types.Func,
	index int,
) rules.ParameterEffectSummary {
	if a == nil || function == nil || index < 0 {
		return rules.ParameterEffectSummary{}
	}
	if definition := a.definitions[function]; definition != nil && !definition.withheld {
		return a.build(definition, index)
	}
	return a.effects.ParameterEffect(function, index)
}

func (a *parameterEffectAnalysis) build(
	definition *parameterEffectDefinition,
	index int,
) rules.ParameterEffectSummary {
	if definition == nil ||
		definition.signature == nil ||
		definition.signature.Params() == nil ||
		index < 0 ||
		index >= definition.signature.Params().Len() ||
		a.ctx.Err() != nil {
		return rules.ParameterEffectSummary{}
	}
	if summary, built := definition.summaries[index]; built {
		a.readRebound(summaryFrame{definition: definition, index: index})
		return summary
	}
	return a.solve(
		summaryFrame{definition: definition, index: index},
		func() rules.ParameterEffectSummary {
			// A rebound parameter may hold another value than the caller
			// passed when the function ends it, so the caller's value is
			// handed off: an unknown summary would read as a borrow to
			// some consumers.
			parameter := definition.signature.Params().At(index)
			summary := handOffSummary()
			if !a.rebound[parameter] {
				summary = a.summarizeParameter(
					a.graphFor(definition),
					definition.info,
					parameter,
					false,
				)
			}
			summary.OnlyReadsThrough = onlyReadsThrough(
				definition.info,
				definition.body,
				parameter,
			)
			return summary
		},
	)
}

func (a *parameterEffectAnalysis) graphFor(definition *parameterEffectDefinition) *cfg.CFG {
	if definition == nil || definition.body == nil || definition.info == nil {
		return nil
	}
	return a.noReturns.graphFor(definition.function, definition.body, definition.info)
}

type parameterEffectWork struct {
	block *cfg.Block
	offset int
	// uncertain marks a path past a call on the receiver whose summary is
	// unknown, which may have ended it.
	uncertain bool
	// fieldEnded marks a path past the end of a field of the value that
	// the function never assigns again.
	fieldEnded bool
	// copied marks a path of a copy's walk past the statement that makes
	// the copy. A named result exists from entry, so a naked return hands
	// the copy back only on such a path.
	copied bool
}

// summaryWalkSteps, when set by a test, receives the block count of each
// summarized graph and the steps its walk took.
var summaryWalkSteps func(blocks, steps int)

func (a *parameterEffectAnalysis) summarizeParameter(
	graph *cfg.CFG,
	info *types.Info,
	parameter *types.Var,
	receiver bool,
) rules.ParameterEffectSummary {
	if graph == nil || len(graph.Blocks) == 0 || info == nil || parameter == nil {
		return rules.ParameterEffectSummary{}
	}
	// Nested walks keep their own record of unknown calls.
	defer func(passed bool, fields []string) {
		a.passedUnknown, a.endedFields = passed, fields
	}(a.passedUnknown, a.endedFields)
	work := []parameterEffectWork{{block: graph.Blocks[0]}}
	seen := make(map[parameterEffectWork]bool)
	known := true
	openReturn := false
	terminal := false
	var kinds rules.ParameterEffectKind
	var guaranteedKinds rules.ParameterEffectKind
	// tainted holds the states past an unknown call, each of which must
	// lead to an end of the value; ends holds those that do and callers
	// the tainted states before each, which are tainted too. A tainted
	// return already proves nothing. Untainted walks leave them empty.
	var tainted, reached []parameterEffectWork
	var ends map[parameterEffectWork]bool
	var callers map[parameterEffectWork][]parameterEffectWork
	end := func(effect, guaranteed rules.ParameterEffectKind) {
		if !terminal {
			guaranteedKinds = guaranteed
		} else {
			guaranteedKinds = mergeGuaranteedKinds(guaranteedKinds, guaranteed)
		}
		terminal = true
		kinds |= effect
	}
	// assigned holds the field paths of the value that the function gives
	// a value, built at the first end of a field.
	var assigned map[string]bool
	// steps counts the work of the walk for summaryWalkSteps; any loop
	// added to the walk must count its steps too.
	steps := 0
	for len(work) > 0 {
		if a.ctx.Err() != nil {
			return rules.ParameterEffectSummary{}
		}
		current := work[len(work) - 1]
		work = work[:len(work) - 1]
		steps++
		if current.block == nil || !current.block.Live || seen[current] {
			continue
		}
		seen[current] = true
		state := current
		pathTerminated := false
		for _, node := range current.block.Nodes[current.offset:] {
			var effect, guaranteed, partial rules.ParameterEffectKind
			var ambiguous bool
			current.copied = current.copied || node == a.copying
			if returned, ok := node.(*ast.ReturnStmt);
				ok &&
					returned.Results == nil &&
					current.copied &&
					parameter.Kind() == types.ResultVar {
				effect, guaranteed = rules.ParameterEffectTransfer, rules.ParameterEffectTransfer
			} else if parameter == a.copyTarget &&
				!current.copied &&
				preCopyNeutral(info, node, parameter) {
				// The variable does not hold the copy yet, so returning or
				// replacing it does not touch the copied value.
			} else if loop := rangeOperandLoop(current.block, node);
				loop != nil && directEffectObject(info, loop.X) == parameter {
				effect, guaranteed, ambiguous = a.rangeElementEffect(
					graph,
					info,
					loop,
				)
			} else if locals, copied := valueCopy(info, node, parameter); copied {
				// A copy shares what the value holds, so the value is
				// borrowed only when every copy is a local borrow.
				outer, outerTarget := a.copying, a.copyTarget
				a.copying = node
				copyGraph := graph
				if graph == a.loopBody {
					copyGraph = a.aroundLoop
				}
				borrowed := locals != nil
				for _, local := range locals {
					a.copyTarget = local
					borrowed = borrowed &&
						borrows(
							a.summarizeParameter(
								copyGraph,
								info,
								local,
								true,
							),
						)
				}
				a.copying, a.copyTarget = outer, outerTarget
				if !borrowed {
					effect, guaranteed = rules.ParameterEffectTransfer, rules.ParameterEffectTransfer
				}
			} else {
				a.passedUnknown, a.endedFields = false, nil
				effect, guaranteed, partial, ambiguous = a.parameterNodeEffect(
					info,
					node,
					nil,
					parameter,
					receiver,
				)
				current.uncertain = current.uncertain || a.passedUnknown
				if a.endedFields != nil && assigned == nil {
					assigned = assignedFieldPaths(graph, info, parameter)
					steps += len(graph.Blocks)
				}
				for _, path := range a.endedFields {
					current.fieldEnded = current.fieldEnded || !assigned[path]
				}
			}
			kinds |= partial
			if ambiguous {
				known = false
				pathTerminated = true
				break
			}
			if effect != 0 {
				end(effect, guaranteed)
				pathTerminated = true
				break
			}
		}
		if !pathTerminated && current.fieldEnded && current.block.Return() != nil {
			// Ending a part of the value is not ending the value itself,
			// which may hold more, so a path that returns without its own
			// end hands the value off.
			end(rules.ParameterEffectTransfer, rules.ParameterEffectTransfer)
			pathTerminated = true
		}
		if current.uncertain {
			tainted = append(tainted, state)
			if ends == nil {
				ends, callers = make(
					map[parameterEffectWork]bool,
				), make(map[parameterEffectWork][]parameterEffectWork)
			}
			stops := !pathTerminated && a.endsProcess(info, current.block)
			if pathTerminated || stops {
				ends[state], reached = true, append(reached, state)
			}
			if stops {
				// The unknown call may have handed the value to code
				// that outlives a caller who does not stop, such as a
				// timer that runs a method value, so a stop only ends
				// the path as a possible hand-off.
				kinds |= rules.ParameterEffectTransfer
			}
		}
		if pathTerminated {
			continue
		}
		if current.block.Return() != nil {
			openReturn = true
			// A path that may have been ended by an unknown call and
			// returns without its own end proves nothing.
			known = known && !current.uncertain
			continue
		}
		for _, successor := range current.block.Succs {
			item := parameterEffectWork{
				block: successor,
				uncertain: current.uncertain,
				fieldEnded: current.fieldEnded,
				copied: current.copied,
			}
			work = append(work, item)
			if current.uncertain {
				callers[item] = append(callers[item], state)
			}
		}
	}
	// A path past an unknown call that never returns, such as a loop that
	// serves forever, proves nothing either.
	for len(reached) != 0 {
		state := reached[len(reached) - 1]
		reached = reached[:len(reached) - 1]
		for _, caller := range callers[state] {
			steps++
			if !ends[caller] {
				ends[caller], reached = true, append(reached, caller)
			}
		}
	}
	for _, state := range tainted {
		known = known && ends[state]
	}
	if summaryWalkSteps != nil {
		summaryWalkSteps(len(graph.Blocks), steps)
	}
	if !known {
		return rules.ParameterEffectSummary{}
	}
	return rules.ParameterEffectSummary{
		Known: true,
		Always: terminal && !openReturn,
		Kinds: kinds,
		GuaranteedKinds: func() rules.ParameterEffectKind {
			if openReturn {
				return 0
			}
			return guaranteedKinds
		}(),
	}
}

// endsProcess reports whether block ends in a call that stops the
// process: os.Exit, syscall.Exit, a log.Fatal function or *log.Logger
// method, or a function whose every path ends in one of them.
// runtime.Goexit, the testing stops and any panic, which a deferred call
// here or in a caller may recover, leave the value to code that still
// runs, and so does a wrapper that may return or that loops forever in
// its own body. A wrapper that contains any defer has no fact, because
// go/cfg treats a defer as a possible return.
func (a *parameterEffectAnalysis) endsProcess(info *types.Info, block *cfg.Block) bool {
	callee := staticCallee(info, terminalCall(block))
	return callee != nil && a.noReturns.processExit(callee)
}

// mergeGuaranteedKinds joins what two paths each guarantee. A path that
// guarantees any effect ends or hands off the value, so two paths that end
// it in different ways still guarantee at least a hand-off.
func mergeGuaranteedKinds(
	first rules.ParameterEffectKind,
	second rules.ParameterEffectKind,
) rules.ParameterEffectKind {
	merged := first & second
	if merged == 0 && first != 0 && second != 0 {
		return rules.ParameterEffectTransfer
	}
	return merged
}

// rangeOperandLoop returns the range statement whose operand is node.
// go/cfg adds only the operand, key and value of a range statement to the
// block before the loop, so the statement is found through that block's
// range-loop successor.
func rangeOperandLoop(block *cfg.Block, node ast.Node) *ast.RangeStmt {
	if loop := rangeLoopStatement(block); loop != nil && loop.X == node {
		return loop
	}
	return nil
}

// rangeElementEffect summarizes a range over a slice or array parameter by
// what the loop body does with each element. Every element is ended only
// when the parameter is never rebound, every body path ends the element, the body cannot leave the loop
// early and the element variable is never rebound; the element is
// summarized in receiver mode, which makes rebinding, taking its address
// and unknown method calls on it ambiguous. A body that never touches the
// element borrows it, and anything else is ambiguous. A copy of the element
// made in the body is walked in graph, the graph that holds the loop, so a
// return after the loop that hands back a variable holding the copy, such
// as a named result, hands the element off.
func (a *parameterEffectAnalysis) rangeElementEffect(
	graph *cfg.CFG,
	info *types.Info,
	loop *ast.RangeStmt,
) (rules.ParameterEffectKind, rules.ParameterEffectKind, bool) {
	parameter := directEffectObject(info, loop.X)
	switch info.TypeOf(loop.X).Underlying().(type) {
	case *types.Slice:
		// The body may write to the shared backing array the loop reads.
		if expressionUsesObjectForEffects(info, loop.Body, parameter) {
			return 0, 0, true
		}
	case *types.Array:
	default:
		return 0, 0, true
	}
	if a.rebound[parameter] {
		// The loop may range over another slice than the caller passed.
		return 0, 0, true
	}
	if loop.Value == nil {
		// Elements reached only through the index stay visible to the
		// walk of the loop body as index expressions on the parameter.
		return 0, 0, false
	}
	value, _ := loop.Value.(*ast.Ident)
	if value != nil && value.Name == "_" {
		return 0, 0, false
	}
	if loop.Tok != token.DEFINE {
		return 0, 0, true
	}
	element, _ := info.Defs[value].(*types.Var)
	body := a.noReturns.graphFor(loop, loop.Body, info)
	outerBody, outerAround := a.loopBody, a.aroundLoop
	a.loopBody, a.aroundLoop = body, graph
	summary := a.summarizeParameter(body, info, element, true)
	a.loopBody, a.aroundLoop = outerBody, outerAround
	if !summary.Known {
		return 0, 0, true
	}
	if summary.Kinds == 0 {
		return 0, 0, false
	}
	if !summary.Always || loopBodyExits(loop.Body) {
		return 0, 0, true
	}
	return summary.Kinds, summary.GuaranteedKinds, false
}

// preCopyNeutral reports whether node leaves alone a copy that variable
// receives only later on the path. A return ends the call before the copy
// is made, and an assignment that gives the variable a value by name and
// uses it nowhere else only replaces a value that is not the copy. An
// assignment that takes the variable's address or captures it, as in
// last, alias = client{}, &last, stays visible to the walk.
func preCopyNeutral(info *types.Info, node ast.Node, variable types.Object) bool {
	switch node := node.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.AssignStmt:
		for _, target := range node.Lhs {
			identifier, named := ast.Unparen(target).(*ast.Ident)
			if !(named && directEffectObject(info, identifier) == variable) &&
				expressionUsesObjectForEffects(info, target, variable) {
				return false
			}
		}
		for _, value := range node.Rhs {
			if expressionUsesObjectForEffects(info, value, variable) {
				return false
			}
		}
		return true
	}
	return false
}

// loopBodyExits reports whether a loop body may skip later iterations or
// the rest of its own iteration through a return or branch statement.
func loopBodyExits(body *ast.BlockStmt) bool {
	exits := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt, *ast.BranchStmt:
				exits = true
			}
			return !exits
		},
	)
	return exits
}

func (a *parameterEffectAnalysis) parameterNodeEffect(
	info *types.Info,
	node ast.Node,
	enclosing []ast.Node,
	parameter types.Object,
	receiver bool,
) (rules.ParameterEffectKind, rules.ParameterEffectKind, rules.ParameterEffectKind, bool) {
	if asynchronous, ok := node.(*ast.GoStmt);
		ok && expressionUsesObjectForEffects(info, asynchronous.Call, parameter) {
		return rules.ParameterEffectTransfer, rules.ParameterEffectTransfer, 0, false
	}
	var effect rules.ParameterEffectKind
	var guaranteed rules.ParameterEffectKind
	var partial rules.ParameterEffectKind
	ambiguous := false
	ast.PreorderStack(
		node,
		enclosing,
		func(current ast.Node, stack []ast.Node) bool {
			if effect != 0 || ambiguous {
				return false
			}
			if binary, ok := current.(*ast.BinaryExpr);
				ok &&
					(binary.Op == token.LAND || binary.Op == token.LOR) &&
					!rules.ShortCircuitNilGuard(info, binary, parameter) {
				// The right operand runs only on some paths, unless the
				// left one is the value's own nil guard, so what it ends
				// counts as a callee that ends the value on only some
				// paths does, but a possible hand-off still hands the
				// value off.
				within := append(slices.Clip(stack), binary)
				var leftPartial rules.ParameterEffectKind
				effect, guaranteed, leftPartial, ambiguous = a.parameterNodeEffect(
					info,
					binary.X,
					within,
					parameter,
					receiver,
				)
				partial |= leftPartial
				if effect != 0 || ambiguous {
					return false
				}
				right, _, rightPartial, rightAmbiguous := a.parameterNodeEffect(
					info,
					binary.Y,
					within,
					parameter,
					receiver,
				)
				partial |= right | rightPartial
				ambiguous = rightAmbiguous
				if right & rules.ParameterEffectTransfer != 0 {
					effect = rules.ParameterEffectTransfer
					guaranteed = effect
				}
				return false
			}
			if literal, nested := current.(*ast.FuncLit); nested {
				if expressionUsesObjectForEffects(info, literal.Body, parameter) {
					effect = rules.ParameterEffectTransfer
					guaranteed = effect
				}
				return false
			}
			switch current := current.(type) {
			case *ast.CallExpr:
				if directEffectObject(info, current.Fun) == parameter {
					effect = rules.ParameterEffectCancelInvoke
					guaranteed = effect
					return false
				}
				if completion, ends := directParameterCompletion(
					info,
					current,
					parameter,
				);
					completion != 0 {
					if !ends {
						// A value that is also rules.Closable may still be
						// closed after Release, so Release does not end
						// the path.
						partial |= completion
						return false
					}
					effect = completion
					guaranteed = effect
					return false
				}
				if path := fieldCompletion(info, current, parameter); path != "" {
					// The walk goes on to a later end of the value itself.
					a.endedFields = append(a.endedFields, path)
					return false
				}
				callee := typeutil.StaticCallee(info, current)
				receiverObject, receiverArgument := staticCallReceiverArgument(
					info,
					current,
				)
				// A promoted callee without a known summary, such as a
				// standard library method, is skipped, so it cannot turn
				// a borrow into an unknown summary.
				if receiverObject == parameter &&
					rules.PromotedMethodCall(info, current) &&
					!a.receiverSummary(callee).Known {
					receiverObject, receiverArgument = nil, -1
				}
				if receiverObject == parameter {
					if callee == nil {
						if receiver {
							ambiguous = true
							return false
						}
						return true
					}
					// A copy that nothing takes over only borrows the value
					// it shares, so only the call's arguments may end it.
					summary := rules.ParameterEffectSummary{Known: true}
					if a.copyResult(info, current) < 0 ||
						a.receiverCopyTaken(info, current, stack) {
						summary = a.receiverSummary(callee)
					}
					if !summary.Known {
						// The callee cannot rebind the value, so the walk
						// goes on to a later end, but a path that returns
						// without one proves nothing.
						a.passedUnknown = a.passedUnknown || receiver
						return true
					}
					if summary.Always {
						effect |= summary.Kinds
						guaranteed |= summary.GuaranteedKinds
					} else {
						// A callee that ends the value on only some paths
						// contributes its kinds without ending this path.
						partial |= summary.Kinds
					}
				}
				for index, argument := range current.Args {
					if ownedEffectObject(info, argument) != parameter {
						continue
					}
					if receiverObject == parameter &&
						receiverArgument == index {
						continue
					}
					if rules.FormattingBorrow(info, current, index) ||
						lengthBuiltin(info, current) {
						continue
					}
					if callee == nil {
						ambiguous = true
						return false
					}
					parameterIndex, valid := rules.StaticCallParameter(
						info,
						current,
						callee,
						index,
					)
					if !valid {
						ambiguous = true
						return false
					}
					summary := a.summary(callee, parameterIndex)
					if !summary.Known {
						// A caller reads a local helper whose summary is
						// unknown as taking the value, so the receiver
						// passed to one is handed off there. A helper that
						// is unknown because it reaches this receiver back,
						// as in a recursion, is in its cycle, which solve
						// leaves unknown. A callee without source, a copy
						// and a range element stay ambiguous.
						// summarizeParameter only walks variables.
						if parameter.(*types.Var).Kind() == types.RecvVar &&
							a.definitions[callee] != nil {
							effect = rules.ParameterEffectTransfer
							guaranteed = effect
							return false
						}
						ambiguous = true
						return false
					}
					if summary.Always {
						effect |= summary.Kinds
						guaranteed |= summary.GuaranteedKinds
					} else {
						// A callee that ends the value on only some paths
						// contributes its kinds without ending this path.
						partial |= summary.Kinds
					}
				}
			case *ast.ReturnStmt:
				for _, expression := range current.Results {
					if ownedEffectObject(info, expression) == parameter {
						effect = rules.ParameterEffectTransfer
						guaranteed = effect
						return false
					}
				}
			case *ast.SendStmt:
				if ownedEffectObject(info, current.Value) == parameter {
					effect = rules.ParameterEffectTransfer
					guaranteed = effect
					return false
				}
			case *ast.AssignStmt:
				if receiver {
					for _, target := range current.Lhs {
						if directEffectObject(info, target) == parameter &&
							current != a.copying {
							ambiguous = true
							return false
						}
					}
				}
				for index, expression := range current.Rhs {
					if ownedEffectObject(info, expression) != parameter {
						continue
					}
					if len(current.Rhs) != len(current.Lhs) {
						ambiguous = true
						return false
					}
					target := current.Lhs[index]
					identifier, named := ast.Unparen(target).(*ast.Ident)
					if named && identifier.Name == "_" {
						continue
					}
					object := directEffectObject(info, target)
					if object == parameter {
						continue
					}
					variable, local := object.(*types.Var)
					if local &&
						variable.Pkg() != nil &&
						variable.Parent() == variable.Pkg().Scope() {
						effect = rules.ParameterEffectTransfer
						guaranteed = effect
						return false
					}
					if !local {
						effect = rules.ParameterEffectTransfer
						guaranteed = effect
						return false
					}
					ambiguous = true
					return false
				}
			case *ast.SelectorExpr:
				if a.endingMethodValue(info, current, stack, parameter) {
					effect = rules.ParameterEffectTransfer
					guaranteed = effect
					return false
				}
			case *ast.ValueSpec:
				for index, value := range current.Values {
					// A single value may fill several names only as a call,
					// so the name at its index always exists.
					if ownedEffectObject(info, value) == parameter &&
						current.Names[index].Name != "_" {
						// The declared local may end the value under its
						// own name.
						ambiguous = true
						return false
					}
				}
			case *ast.CompositeLit:
				if compositeHoldsObject(info, current, parameter) {
					effect = rules.ParameterEffectTransfer
					guaranteed = effect
					return false
				}
			case *ast.IndexExpr:
				// A pointer-free element cannot be another resource.
				if directEffectObject(info, current.X) == parameter &&
					!pointerFree(info.TypeOf(current)) {
					ambiguous = true
					return false
				}
			case *ast.SliceExpr:
				if directEffectObject(info, current.X) == parameter {
					ambiguous = true
					return false
				}
			case *ast.UnaryExpr:
				if receiver &&
					current.Op == token.AND &&
					directEffectObject(info, current.X) == parameter {
					ambiguous = true
					return false
				}
			}
			return true
		},
	)
	return effect, guaranteed, partial, ambiguous
}

// fieldCompletion returns the path of the field of parameter whose value
// call ends, as fieldPath gives it, or "".
func fieldCompletion(info *types.Info, call *ast.CallExpr, parameter types.Object) string {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return ""
	}
	if completion, _ := directParameterCompletion(
		info,
		call,
		directEffectObject(info, selector.X),
	);
		completion == 0 {
		return ""
	}
	return fieldPath(info, selector.X, parameter)
}

// fieldPath returns the field indexes expression selects from parameter,
// as "0.1." for the second field of its first field, so value.primary.file
// and value.backup.file differ while a promoted field and its explicit path
// match. It returns "" when expression is no field of parameter.
func fieldPath(info *types.Info, expression ast.Expr, parameter types.Object) string {
	selector, _ := ast.Unparen(expression).(*ast.SelectorExpr)
	if selector == nil {
		return ""
	}
	prefix := ""
	if identifier, direct := ast.Unparen(selector.X).(*ast.Ident);
		!direct || info.ObjectOf(identifier) != parameter {
		if prefix = fieldPath(info, selector.X, parameter); prefix == "" {
			return ""
		}
	}
	// A qualified identifier, which has no selection, starts at a package
	// name and so never reaches here.
	for _, index := range info.Selections[selector].Index() {
		prefix += strconv.Itoa(index) + "."
	}
	return prefix
}

// assignedFieldPaths returns the paths of the fields of parameter that the
// function of graph assigns a value other than nil, as a Rotate that
// closes a file and keeps a new one in the same field does. A close of
// such a field hands nothing off, while a close that clears the field
// does.
func assignedFieldPaths(graph *cfg.CFG, info *types.Info, parameter types.Object) map[string]bool {
	assigned := make(map[string]bool)
	visit := func(current ast.Node) bool {
		assignment, ok := current.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for index, target := range assignment.Lhs {
			if len(assignment.Lhs) == len(assignment.Rhs) &&
				info.Types[assignment.Rhs[index]].IsNil() {
				continue
			}
			if path := fieldPath(info, target, parameter); path != "" {
				assigned[path] = true
			}
		}
		return true
	}
	for _, block := range graph.Blocks {
		for _, node := range block.Nodes {
			ast.Inspect(node, visit)
		}
	}
	return assigned
}

// endingMethodValue reports whether selector is a method value of
// parameter that may end it when called later, as in f := value.Close. A
// method that only borrows its receiver, and that no rule ends a value
// with whatever its body does, is not one. A method receiver is followed by its own allowlist,
// which keeps a close it still makes on every path.
func (a *parameterEffectAnalysis) endingMethodValue(
	info *types.Info,
	selector *ast.SelectorExpr,
	stack []ast.Node,
	parameter types.Object,
) bool {
	if variable, _ := parameter.(*types.Var); variable.Kind() == types.RecvVar {
		return false
	}
	selection := info.Selections[selector]
	if selection == nil ||
		selection.Kind() != types.MethodVal ||
		ownedEffectObject(info, selector.X) != parameter {
		return false
	}
	child, parent, _ := unparenthesizedParent(selector, stack)
	if call, _ := parent.(*ast.CallExpr); call != nil && call.Fun == child {
		return false
	}
	method := selection.Obj().(*types.Func)
	// A method value can be called with the fewest arguments it takes.
	arguments := method.Signature().Params().Len()
	if method.Signature().Variadic() {
		arguments--
	}
	return !methodBorrows(a, method, arguments, info.TypeOf(selector.X))
}

// valueCopy reports whether node copies the value parameter points to, as
// in copy := *parameter, var copy = *parameter or copy = *parameter, and
// returns every local variable that receives a copy. A copy into anything
// else, such as a field or a package variable, or a statement that also
// uses the parameter elsewhere, returns no locals.
func valueCopy(info *types.Info, node ast.Node, parameter types.Object) ([]*types.Var, bool) {
	var targets []ast.Expr
	var values []ast.Expr
	switch node := node.(type) {
	case *ast.AssignStmt:
		if node.Tok != token.DEFINE && node.Tok != token.ASSIGN {
			return nil, false
		}
		targets, values = node.Lhs, node.Rhs
	case *ast.ValueSpec:
		for _, name := range node.Names {
			targets = append(targets, name)
		}
		values = node.Values
	}
	var locals []*types.Var
	other := false
	for index, value := range values {
		star, _ := ast.Unparen(value).(*ast.StarExpr)
		if star == nil || directEffectObject(info, star.X) != parameter {
			other = other ||
				expressionUsesObjectForEffects(info, value, parameter) ||
				expressionUsesObjectForEffects(info, targets[index], parameter)
			continue
		}
		local, _ := directEffectObject(info, targets[index]).(*types.Var)
		if local == nil || local.Parent() == nil || local.Parent() == local.Pkg().Scope() {
			other = true
		}
		locals = append(locals, local)
	}
	if other && locals != nil {
		return nil, true
	}
	return locals, locals != nil
}

// compositeHoldsObject reports whether a composite literal holds object. The
// address of a field does not count when the field can hold nothing that
// reaches the value: it is pointer-free and has no Close method.
func compositeHoldsObject(info *types.Info, literal *ast.CompositeLit, object types.Object) bool {
	held := false
	ast.Inspect(
		literal,
		func(node ast.Node) bool {
			if held {
				return false
			}
			if address, ok := node.(*ast.UnaryExpr); ok && address.Op == token.AND {
				field, _ := ast.Unparen(address.X).(*ast.SelectorExpr)
				if field != nil &&
					directEffectObject(info, field.X) == object &&
					pointerFree(info.TypeOf(field)) {
					return false
				}
			}
			identifier, ok := node.(*ast.Ident)
			held = ok && info.Uses[identifier] == object
			return !held
		},
	)
	return held
}

// pointerFree reports whether a type is built only from basic values other
// than pointers held as integers, none of them with a Close method, so that
// nothing reachable through it can be another resource.
func pointerFree(type_ types.Type) bool {
	if hasCloseMethod(type_) {
		return false
	}
	switch type_ := type_.Underlying().(type) {
	case *types.Basic:
		return type_.Kind() != types.UnsafePointer && type_.Kind() != types.Uintptr
	case *types.Array:
		return pointerFree(type_.Elem())
	case *types.Struct:
		for field := range type_.Fields() {
			if !pointerFree(field.Type()) {
				return false
			}
		}
		return true
	}
	return false
}

// lengthBuiltin reports whether call is len or cap, which only read their
// argument.
func lengthBuiltin(info *types.Info, call *ast.CallExpr) bool {
	builtin, _ := info.Uses[identifierOf(call.Fun)].(*types.Builtin)
	return builtin != nil && (builtin.Name() == "len" || builtin.Name() == "cap")
}

// innermostStatement returns the closest statement enclosing a node.
func innermostStatement(stack []ast.Node) ast.Node {
	for index := len(stack) - 1; index >= 0; index-- {
		if _, statement := stack[index].(ast.Stmt); statement {
			return stack[index]
		}
	}
	return nil
}

func identifierOf(expression ast.Expr) *ast.Ident {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	return identifier
}

// selfRewrite reports whether node is *object = append(*object, ...) or
// *object = T{...} with no other mention of object, so object only gets a
// value built from itself or a fresh one.
func selfRewrite(info *types.Info, node ast.Node, object types.Object) bool {
	assignment, _ := node.(*ast.AssignStmt)
	if assignment == nil || assignment.Tok != token.ASSIGN || len(assignment.Lhs) != 1 {
		return false
	}
	if target, _ := ast.Unparen(assignment.Lhs[0]).(*ast.StarExpr);
		target == nil || directEffectObject(info, target.X) != object {
		return false
	}
	operands := assignment.Rhs
	switch value := ast.Unparen(assignment.Rhs[0]).(type) {
	case *ast.CallExpr:
		builtin, _ := info.Uses[identifierOf(value.Fun)].(*types.Builtin)
		if builtin == nil || builtin.Name() != "append" || len(value.Args) == 0 {
			return false
		}
		first, _ := ast.Unparen(value.Args[0]).(*ast.StarExpr)
		if first == nil || directEffectObject(info, first.X) != object {
			return false
		}
		operands = value.Args[1:]
	case *ast.CompositeLit:
	default:
		return false
	}
	return !slices.ContainsFunc(
		operands,
		func(operand ast.Expr) bool {
			return expressionUsesObjectForEffects(info, operand, object)
		},
	)
}

// borrows reports whether a summary proves that a value is only borrowed.
func borrows(summary rules.ParameterEffectSummary) bool {
	return summary.Known && summary.Kinds == 0
}

func staticCallReceiverObject(info *types.Info, call *ast.CallExpr) types.Object {
	object, _ := staticCallReceiverArgument(info, call)
	return object
}

// staticCallReceiverArgument returns the object a method call passes as
// its receiver, and for a method expression the receiver's argument index,
// or -1. A concrete method promoted from an embedded field maps to the
// embedding value, so the callee's receiver summary applies to that value.
func staticCallReceiverArgument(info *types.Info, call *ast.CallExpr) (types.Object, int) {
	if info == nil || call == nil {
		return nil, -1
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return nil, -1
	}
	selection := info.Selections[selector]
	if selection == nil ||
		len(selection.Index()) != 1 && !rules.PromotedSummaryReceiver(selection) {
		return nil, -1
	}
	switch selection.Kind() {
	case types.MethodVal:
		return ownedEffectObject(info, selector.X), -1
	case types.MethodExpr:
		if len(call.Args) != 0 {
			return ownedEffectObject(info, call.Args[0]), 0
		}
	}
	return nil, -1
}

// directParameterCompletion returns the effect a direct method call on
// parameter has whatever the method's body does, and whether it ends the
// value, as rules.NameEnding decides for the operand's type.
func directParameterCompletion(
	info *types.Info,
	call *ast.CallExpr,
	parameter types.Object,
) (rules.ParameterEffectKind, bool) {
	if info == nil || call == nil || len(call.Args) > 1 {
		return 0, false
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || ownedEffectObject(info, selector.X) != parameter {
		return 0, false
	}
	selection := info.Selections[selector]
	function, _ := selectionObjectForEffects(selection).(*types.Func)
	if function == nil {
		return 0, false
	}
	// pgx closes rows itself once Next returns false, so a helper that
	// iterates pgx.Rows takes over the obligation to finish them.
	if function.Name() == "Next" &&
		len(call.Args) == 0 &&
		function.Pkg() != nil &&
		function.Pkg().Path() == "github.com/jackc/pgx/v5" &&
		types.TypeString(parameter.Type(), nil) == "github.com/jackc/pgx/v5.Rows" {
		return rules.ParameterEffectTransfer, true
	}
	return rules.NameEnding(function, callArguments(call), info.TypeOf(selector.X))
}

// callArguments counts a call's arguments, where a spread variadic slice,
// as in Close(options...), may be empty.
func callArguments(call *ast.CallExpr) int {
	if call.Ellipsis.IsValid() {
		return len(call.Args) - 1
	}
	return len(call.Args)
}

// methodBorrows reports whether calling method with that many arguments
// only borrows its receiver, as rules.MethodBorrows decides.
func methodBorrows(
	a *parameterEffectAnalysis,
	method *types.Func,
	arguments int,
	receiver types.Type,
) bool {
	return rules.MethodBorrows(
		method,
		arguments,
		receiver,
		func() rules.ParameterEffectSummary {
			// The read is a method value only for the lookup it starts,
			// which may return a built or imported summary without
			// reaching solve.
			a.methodValueRead = true
			summary := a.receiverSummary(method)
			a.methodValueRead = false
			return summary
		},
	)
}

// hasCloseMethod reports whether type_ has a Close method in its method
// set, whatever its parameters, so a value of it may be a resource.
func hasCloseMethod(type_ types.Type) bool {
	object, _, _ := types.LookupFieldOrMethod(type_, true, nil, "Close")
	_, method := object.(*types.Func)
	return method
}

// ownedEffectObject returns the value an expression refers to for
// ownership: the identifier's object, or, for the embedded *sql.Tx of an
// *sqlx.Tx (tx.Tx) and the copy tx.Unsafe() returns, the object of tx,
// since both are the same transaction. Other expressions resolve as
// directEffectObject does.
func ownedEffectObject(info *types.Info, expression ast.Expr) types.Object {
	if object := rules.OwnedValueObject(info, expression); object != nil {
		return object
	}
	return directEffectObject(info, expression)
}

func directEffectObject(info *types.Info, expression ast.Expr) types.Object {
	if info == nil || expression == nil {
		return nil
	}
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		if object := info.Uses[expression]; object != nil {
			return object
		}
		return info.Defs[expression]
	case *ast.SelectorExpr:
		return info.ObjectOf(expression.Sel)
	default:
		return nil
	}
}

func selectionObjectForEffects(selection *types.Selection) types.Object {
	if selection == nil {
		return nil
	}
	return selection.Obj()
}

func expressionUsesObjectForEffects(info *types.Info, node ast.Node, object types.Object) bool {
	used := false
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			identifier, ok := current.(*ast.Ident)
			if ok && info.Uses[identifier] == object {
				used = true
				return false
			}
			return !used
		},
	)
	return used
}
