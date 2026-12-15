package rules

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/cfg"
)

type obligationEffect uint8

const (
	obligationOpen obligationEffect = iota
	obligationCompleted
	obligationTransferred
	obligationLost
)

type obligationStart struct {
	block *cfg.Block
	offset int
}

type obligationWork struct {
	block *cfg.Block
	offset int
}

func obligationStartAt(block *cfg.Block) obligationStart {
	return obligationStart{block: block}
}

func obligationStartAfter(graph *cfg.CFG, node ast.Node) (obligationStart, bool) {
	if graph == nil || node == nil {
		return obligationStart{}, false
	}
	for _, block := range graph.Blocks {
		for index, candidate := range block.Nodes {
			if candidate == node {
				return obligationStart{block: block, offset: index + 1}, true
			}
		}
	}
	return obligationStart{}, false
}

func obligationReachesOpenReturn(
	start obligationStart,
	classify func(ast.Node) obligationEffect,
) bool {
	return obligationReachesOpenReturnWithEdgeDischarge(start, classify, nil)
}

func obligationReachesOpenReturnWithEdgeDischarge(
	start obligationStart,
	classify func(ast.Node) obligationEffect,
	discharged func(*cfg.Block, *cfg.Block) bool,
) bool {
	return obligationReachesLeak(start, classify, discharged, true)
}

// obligationReachesLeak reports whether the obligation is lost, or, when
// returnsLeak is set, reaches a return open. A release already deferred
// before the acquisition covers every return but not a loss, such as an
// overwrite.
func obligationReachesLeak(
	start obligationStart,
	classify func(ast.Node) obligationEffect,
	discharged func(*cfg.Block, *cfg.Block) bool,
	returnsLeak bool,
) bool {
	if start.block == nil || classify == nil {
		return false
	}
	work := []obligationWork{{block: start.block, offset: start.offset}}
	seen := make(map[obligationWork]bool)
	summaries := make(map[obligationWork]obligationEffect)
	for len(work) > 0 {
		current := work[len(work) - 1]
		work = work[:len(work) - 1]
		if current.block == nil || !current.block.Live || seen[current] {
			continue
		}
		seen[current] = true
		effect, found := summaries[current]
		if !found {
			effect = summarizeObligationNodes(
				current.block.Nodes,
				current.offset,
				classify,
			)
			summaries[current] = effect
		}
		switch effect {
		case obligationCompleted, obligationTransferred:
			continue
		case obligationLost:
			return true
		}
		if returnsLeak && current.block.Return() != nil {
			return true
		}
		for _, successor := range current.block.Succs {
			if discharged != nil && discharged(current.block, successor) {
				continue
			}
			work = append(work, obligationWork{block: successor})
		}
	}
	return false
}

func summarizeObligationNodes(
	nodes []ast.Node,
	offset int,
	classify func(ast.Node) obligationEffect,
) obligationEffect {
	if offset < 0 {
		offset = 0
	}
	if offset > len(nodes) {
		offset = len(nodes)
	}
	for _, node := range nodes[offset:] {
		if effect := classify(node); effect != obligationOpen {
			return effect
		}
	}
	return obligationOpen
}

func objectObligationEffect(
	info *types.Info,
	node ast.Node,
	object types.Object,
	complete func(*ast.CallExpr) bool,
	receiverEffect func(*ast.CallExpr) ParameterEffectSummary,
	parameterEffect func(*ast.CallExpr, int) ParameterEffectSummary,
	acceptedEffects ParameterEffectKind,
	returnsAlias func(*ast.CallExpr, int, int) bool,
) obligationEffect {
	return guardedObjectObligationEffect(
		info,
		node,
		object,
		func(binary *ast.BinaryExpr) bool {
			return ShortCircuitNilGuard(info, binary, object)
		},
		complete,
		receiverEffect,
		parameterEffect,
		acceptedEffects,
		returnsAlias,
	)
}

// guardedObjectObligationEffect is objectObligationEffect with the nil
// guards that let a short-circuit right operand run whenever the
// obligation is live: guarded reports whether an && or || operator's left
// operand is one.
func guardedObjectObligationEffect(
	info *types.Info,
	node ast.Node,
	object types.Object,
	guarded func(*ast.BinaryExpr) bool,
	complete func(*ast.CallExpr) bool,
	receiverEffect func(*ast.CallExpr) ParameterEffectSummary,
	parameterEffect func(*ast.CallExpr, int) ParameterEffectSummary,
	acceptedEffects ParameterEffectKind,
	returnsAlias func(*ast.CallExpr, int, int) bool,
) obligationEffect {
	effect := obligationOpen
	assignment, _ := node.(*ast.AssignStmt)
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			if effect != obligationOpen {
				return false
			}
			if literal, nested := current.(*ast.FuncLit); nested {
				if expressionUsesObject(info, literal.Body, object) {
					effect = obligationTransferred
				}
				return false
			}
			switch current := current.(type) {
			case *ast.CallExpr:
				conditional := shortCircuitOperandUnless(current, stack, guarded)
				if complete != nil && !conditional && complete(current) {
					effect = obligationCompleted
					return false
				}
				receiverObject, receiverArgument := summaryReceiverArgument(
					info,
					current,
					receiverEffect,
				)
				if receiverObject == object && receiverEffect != nil {
					summary := receiverEffect(current)
					if summary.GuaranteesAny(acceptedEffects) {
						effect = guaranteedCallEffect(
							conditional,
							summary,
							acceptedEffects,
						)
						if effect != obligationOpen {
							return false
						}
					}
				}
				for index, argument := range current.Args {
					// A callee given the value's address may end it.
					if addressOfObject(info, argument, object) &&
						!FormattingBorrow(info, current, index) {
						effect = obligationTransferred
						return false
					}
					if OwnedValueObject(info, argument) == object {
						if FormattingBorrow(info, current, index) ||
							sqlxTransactionBorrow(
								info,
								current,
								index,
								object,
							) {
							continue
						}
						if receiverEffect != nil &&
							receiverObject == object &&
							receiverArgument == index {
							continue
						}
						aliasReturned := assignmentReturnsObjectAlias(
							info,
							assignment,
							object,
							current,
							index,
							returnsAlias,
						)
						if parameterEffect != nil {
							summary := parameterEffect(current, index)
							if summary.Known {
								if summary.GuaranteesAny(
									acceptedEffects &
										^ParameterEffectTransfer,
								) {
									effect = guaranteedCallEffect(
										conditional,
										summary,
										acceptedEffects,
									)
									if effect !=
										obligationOpen {
										return false
									}
									continue
								}
								if aliasReturned {
									continue
								}
								if summary.GuaranteesAny(
									acceptedEffects,
								) {
									effect = guaranteedCallEffect(
										conditional,
										summary,
										acceptedEffects,
									)
									if effect !=
										obligationOpen {
										return false
									}
								}
								continue
							}
						}
						if aliasReturned {
							continue
						}
						effect = obligationTransferred
						return false
					}
					if methodValueUsesObject(info, argument, object) &&
						!methodValueBorrows(
							info,
							argument,
							receiverEffect,
						) {
						effect = obligationTransferred
						return false
					}
				}
			case *ast.ReturnStmt:
				for _, expression := range current.Results {
					if OwnedValueObject(info, expression) == object ||
						addressOfObject(info, expression, object) {
						effect = obligationTransferred
						return false
					}
				}
			case *ast.SendStmt:
				if OwnedValueObject(info, current.Value) == object ||
					addressOfObject(info, current.Value, object) {
					effect = obligationTransferred
					return false
				}
			case *ast.AssignStmt:
				for index, expression := range current.Rhs {
					// A pointer to the value lets it be ended through
					// the pointer.
					if addressOfObject(info, expression, object) {
						effect = obligationTransferred
						return false
					}
					if OwnedValueObject(info, expression) != object &&
						!methodValueUsesObject(info, expression, object) {
						continue
					}
					if len(current.Rhs) != len(current.Lhs) {
						effect = obligationTransferred
						return false
					}
					target := current.Lhs[index]
					identifier, blank := target.(*ast.Ident)
					if blank && identifier.Name == "_" {
						continue
					}
					if directObject(info, target) != object {
						effect = obligationTransferred
						return false
					}
				}
			case *ast.CompositeLit:
				for _, element := range current.Elts {
					if expressionUsesObject(info, element, object) {
						effect = obligationTransferred
						return false
					}
				}
			}
			return true
		},
	)
	if effect != obligationOpen {
		return effect
	}
	if assignment == nil {
		return obligationOpen
	}
	for _, target := range assignment.Lhs {
		if directObject(info, target) == object {
			if !assignmentReplacesObject(info, assignment, object, returnsAlias) {
				return obligationOpen
			}
			return obligationLost
		}
	}
	return obligationOpen
}

// ShortCircuitOperand reports whether the node lies in the right operand
// of && or || within the stack of nodes enclosing it, outermost first, so
// it runs only when the left operand does not decide the result. go/cfg
// does not split these operators: an if or for condition, a plain
// expression, an assignment's right-hand side, a return or a call argument
// keeps them in one node.
// An operator whose left operand is the object's own nil guard runs its
// right operand whenever the object holds a value, so it counts as
// running it.
func ShortCircuitOperand(
	info *types.Info,
	node ast.Node,
	stack []ast.Node,
	object types.Object,
) bool {
	return shortCircuitOperandUnless(
		node,
		stack,
		func(binary *ast.BinaryExpr) bool {
			return ShortCircuitNilGuard(info, binary, object)
		},
	)
}

// shortCircuitOperandUnless reports whether the node lies in the right
// operand of && or || within the stack, outermost first, of an operator
// whose left operand guarded does not accept.
func shortCircuitOperandUnless(
	node ast.Node,
	stack []ast.Node,
	guarded func(*ast.BinaryExpr) bool,
) bool {
	for _, ancestor := range stack {
		binary, ok := ancestor.(*ast.BinaryExpr)
		if ok &&
			(binary.Op == token.LAND || binary.Op == token.LOR) &&
			node.Pos() >= binary.Y.Pos() &&
			!guarded(binary) {
			return true
		}
	}
	return false
}

// shortCircuitCall reports whether call, found within root, lies in a
// short-circuit right operand for object, as ShortCircuitOperand decides.
func shortCircuitCall(
	info *types.Info,
	root ast.Node,
	call *ast.CallExpr,
	object types.Object,
) bool {
	conditional := false
	ast.PreorderStack(
		root,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			if current == call {
				conditional = ShortCircuitOperand(info, call, stack, object)
			}
			return current.Pos() <= call.Pos() && call.End() <= current.End()
		},
	)
	return conditional
}

// ShortCircuitNilGuard reports whether the operator's left operand is
// exactly object == nil for || or object != nil for &&, so its right
// operand runs whenever the object is not nil.
func ShortCircuitNilGuard(info *types.Info, binary *ast.BinaryExpr, object types.Object) bool {
	comparison, _ := ast.Unparen(binary.X).(*ast.BinaryExpr)
	if comparison == nil {
		return false
	}
	guard := token.NEQ
	if binary.Op == token.LOR {
		guard = token.EQL
	}
	identifier, _ := ast.Unparen(comparison.X).(*ast.Ident)
	return comparison.Op == guard &&
		identifier != nil &&
		info.ObjectOf(identifier) == object &&
		info.Types[comparison.Y].IsNil()
}

// guaranteedCallEffect returns the effect of a call whose summary
// guarantees an accepted effect. A call in a short-circuit operand may not
// run, so it ends nothing, but one whose callee may hand the value off is
// read as a hand-off, as any unknown use is, so the walk never reports a
// value another owner may hold.
func guaranteedCallEffect(
	conditional bool,
	summary ParameterEffectSummary,
	accepted ParameterEffectKind,
) obligationEffect {
	if !conditional {
		return obligationCompleted
	}
	if summary.Kinds & accepted & ParameterEffectTransfer != 0 {
		return obligationTransferred
	}
	return obligationOpen
}

// methodValueBorrows reports whether a method value of a tracked value,
// passed to a call that may call it later, only borrows the value: a call
// of it with the fewest arguments the method value takes must borrow the
// value as MethodBorrows decides, as receiver summaries do. Without
// receiver summaries every method value hands the value off.
func methodValueBorrows(
	info *types.Info,
	methodValue ast.Expr,
	receiverEffect func(*ast.CallExpr) ParameterEffectSummary,
) bool {
	if receiverEffect == nil {
		return false
	}
	selector := ast.Unparen(methodValue).(*ast.SelectorExpr)
	method := info.Selections[selector].Obj().(*types.Func)
	arguments := method.Signature().Params().Len()
	if method.Signature().Variadic() {
		arguments--
	}
	return MethodBorrows(
		method,
		arguments,
		info.TypeOf(selector.X),
		func() ParameterEffectSummary {
			// A call of the method value with no arguments has the
			// method's receiver summary.
			return receiverEffect(&ast.CallExpr{Fun: selector})
		},
	)
}

// staticReceiverArgument returns the object a call of a method declared on
// its operand's own type passes as the receiver, and for a method
// expression the receiver's argument index, or -1.
func staticReceiverArgument(info *types.Info, call *ast.CallExpr) (types.Object, int) {
	return receiverArgument(info, call, false)
}

// summaryReceiverArgument is staticReceiverArgument that also maps a
// concrete method promoted from an embedded field to the embedding value,
// so the callee's receiver summary applies to that value. A promoted call
// whose callee has no known receiver summary, such as a standard library
// method, stays unmapped, so its arguments are read as before.
func summaryReceiverArgument(
	info *types.Info,
	call *ast.CallExpr,
	receiverEffect func(*ast.CallExpr) ParameterEffectSummary,
) (types.Object, int) {
	object, argument := receiverArgument(info, call, true)
	if object != nil &&
		PromotedMethodCall(info, call) &&
		(receiverEffect == nil || !receiverEffect(call).Known) {
		return nil, -1
	}
	return object, argument
}

// PromotedMethodCall reports whether a call that passes a receiver selects
// a method promoted from an embedded field.
func PromotedMethodCall(info *types.Info, call *ast.CallExpr) bool {
	selector := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	return len(info.Selections[selector].Index()) > 1
}

func receiverArgument(info *types.Info, call *ast.CallExpr, promoted bool) (types.Object, int) {
	if info == nil || call == nil {
		return nil, -1
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return nil, -1
	}
	selection := info.Selections[selector]
	if selection == nil ||
		len(selection.Index()) != 1 && (!promoted || !PromotedSummaryReceiver(selection)) {
		return nil, -1
	}
	switch selection.Kind() {
	case types.MethodVal:
		return directObject(info, selector.X), -1
	case types.MethodExpr:
		if len(call.Args) != 0 {
			return directObject(info, call.Args[0]), 0
		}
	}
	return nil, -1
}

// endingMethodNames are the methods that end a value for an obligation.
var endingMethodNames = [...]string{"Close", "Release", "Commit", "Rollback"}

// PromotedSummaryReceiver reports whether the receiver summary of a
// concrete method promoted from an embedded field applies to the operand.
// Every step before the method is an embedded field of the operand, held
// by pointer or by value, so a callee that ends its receiver ends what the
// operand embeds. That ends the operand only when each of its ending
// methods is reached through the same field too: an operand that declares
// its own Close, or gets it from another field, stays open. A method of an
// embedded interface has no static callee and stays unmapped.
func PromotedSummaryReceiver(selection *types.Selection) bool {
	method, function := selection.Obj().(*types.Func)
	if !function || types.IsInterface(method.Signature().Recv().Type()) {
		return false
	}
	path := selection.Index()[:len(selection.Index()) - 1]
	for _, name := range endingMethodNames {
		object, index, _ := types.LookupFieldOrMethod(selection.Recv(), true, nil, name)
		if _, ending := object.(*types.Func);
			ending &&
				(len(index) <= len(path) ||
					!slices.Equal(index[:len(path)], path)) {
			return false
		}
	}
	return true
}

func assignmentReturnsFinalObjectAlias(
	info *types.Info,
	assignment *ast.AssignStmt,
	object types.Object,
	returnsAlias func(*ast.CallExpr, int, int) bool,
) bool {
	if info == nil || assignment == nil || object == nil || returnsAlias == nil {
		return false
	}
	target := -1
	for index, expression := range assignment.Lhs {
		if directObject(info, expression) == object {
			target = index
		}
	}
	if target < 0 {
		return false
	}
	var call *ast.CallExpr
	result := 0
	if len(assignment.Rhs) == 1 {
		call, _ = ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
		if call == nil || callResultCount(info, call) != len(assignment.Lhs) {
			return false
		}
		result = target
	} else {
		if len(assignment.Rhs) != len(assignment.Lhs) {
			return false
		}
		call, _ = ast.Unparen(assignment.Rhs[target]).(*ast.CallExpr)
		if call == nil || callResultCount(info, call) != 1 {
			return false
		}
	}
	for argument, expression := range call.Args {
		if directObject(info, expression) == object &&
			returnsAlias(call, result, argument) {
			return true
		}
	}
	return false
}

func assignmentReplacesObject(
	info *types.Info,
	node ast.Node,
	object types.Object,
	returnsAlias func(*ast.CallExpr, int, int) bool,
) bool {
	assignment, _ := node.(*ast.AssignStmt)
	if info == nil || assignment == nil || object == nil {
		return false
	}
	target := -1
	for index, expression := range assignment.Lhs {
		if directObject(info, expression) == object {
			target = index
		}
	}
	if target < 0 {
		return false
	}
	if len(assignment.Rhs) == len(assignment.Lhs) &&
		OwnedValueObject(info, assignment.Rhs[target]) == object {
		return false
	}
	return !assignmentReturnsFinalObjectAlias(info, assignment, object, returnsAlias)
}

func assignmentReturnsObjectAlias(
	info *types.Info,
	assignment *ast.AssignStmt,
	object types.Object,
	call *ast.CallExpr,
	argument int,
	returnsAlias func(*ast.CallExpr, int, int) bool,
) bool {
	if info == nil ||
		assignment == nil ||
		object == nil ||
		call == nil ||
		returnsAlias == nil ||
		argument < 0 ||
		argument >= len(call.Args) ||
		OwnedValueObject(info, call.Args[argument]) != object {
		return false
	}
	aliasesObject, aliasesOther := assignmentCallAliasTargets(
		info,
		assignment,
		object,
		call,
		argument,
		returnsAlias,
	)
	return aliasesObject && !aliasesOther
}

func assignmentCallAliasTargets(
	info *types.Info,
	assignment *ast.AssignStmt,
	object types.Object,
	call *ast.CallExpr,
	argument int,
	returnsAlias func(*ast.CallExpr, int, int) bool,
) (bool, bool) {
	if info == nil || assignment == nil || object == nil || call == nil || returnsAlias == nil {
		return false, false
	}
	classify := func(target ast.Expr) (bool, bool) {
		identifier, blank := ast.Unparen(target).(*ast.Ident)
		if blank && identifier.Name == "_" {
			return false, false
		}
		if directObject(info, target) == object {
			return true, false
		}
		return false, true
	}
	aliasesObject := false
	aliasesOther := false
	if len(assignment.Rhs) == 1 && ast.Unparen(assignment.Rhs[0]) == call {
		if callResultCount(info, call) != len(assignment.Lhs) {
			return false, false
		}
		for result, target := range assignment.Lhs {
			if !returnsAlias(call, result, argument) {
				continue
			}
			objectTarget, otherTarget := classify(target)
			aliasesObject = aliasesObject || objectTarget
			aliasesOther = aliasesOther || otherTarget
		}
		return aliasesObject, aliasesOther
	}
	if len(assignment.Rhs) != len(assignment.Lhs) || callResultCount(info, call) != 1 {
		return false, false
	}
	for result, expression := range assignment.Rhs {
		if ast.Unparen(expression) != call || !returnsAlias(call, 0, argument) {
			continue
		}
		objectTarget, otherTarget := classify(assignment.Lhs[result])
		aliasesObject = aliasesObject || objectTarget
		aliasesOther = aliasesOther || otherTarget
	}
	return aliasesObject, aliasesOther
}

func returningNonNilErrorGuard(info *types.Info, guard *ast.IfStmt, errorObject types.Object) bool {
	if guard == nil ||
		guard.Init != nil ||
		guard.Else != nil ||
		guard.Body == nil ||
		len(guard.Body.List) == 0 {
		return false
	}
	if _, returns := guard.Body.List[len(guard.Body.List) - 1].(*ast.ReturnStmt); !returns {
		return false
	}
	comparison, _ := ast.Unparen(guard.Cond).(*ast.BinaryExpr)
	if comparison == nil || comparison.Op != token.NEQ {
		return false
	}
	nilObject := types.Universe.Lookup("nil")
	return directObject(info, comparison.X) == errorObject &&
		directObject(info, comparison.Y) == nilObject ||
		directObject(info, comparison.Y) == errorObject &&
			directObject(info, comparison.X) == nilObject
}

// addressOfObject reports whether an expression takes the address of the
// variable object, as &span does.
func addressOfObject(info *types.Info, expression ast.Expr, object types.Object) bool {
	unary, ok := ast.Unparen(expression).(*ast.UnaryExpr)
	return ok && unary.Op == token.AND && directObject(info, unary.X) == object
}
