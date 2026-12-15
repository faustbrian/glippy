package analysis

import (
	"context"
	"go/ast"
	"go/token"
	"go/types"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"
)

const maxManagedResultBuildDepth = 4096

type managedResultDefinition struct {
	function *types.Func
	declaration *ast.FuncDecl
	signature *types.Signature
	info *types.Info
}

type managedResultAnalysis struct {
	ctx context.Context
	definitions []managedResultDefinition
	definitionsByFunction map[*types.Func]*managedResultDefinition
	effects *nativeEffectFacts
	noReturns *noReturnAnalysis
	returnStates *returnStateAnalysis
	summaries map[*types.Func]map[int]struct{}
	// receiverCopies holds the method results that return a copy of the
	// receiver sharing its resources. They are not cleanup-managed: a
	// copy needs no cleanup of its own because it owns nothing new.
	receiverCopies map[*types.Func]map[int]struct{}
	summariesBuilt map[*types.Func]bool
	summariesStarted map[*types.Func]bool
	buildDepth int
}

func newManagedResultAnalysis(
	ctx context.Context,
	packages_ []*packages.Package,
	effects *nativeEffectFacts,
	noReturns *noReturnAnalysis,
	returnStates *returnStateAnalysis,
) *managedResultAnalysis {
	if returnStates == nil {
		// Named results read its recover handlers (DEVELOP-7523).
		panic("managed result analysis requires a return-state analysis")
	}
	analysis := &managedResultAnalysis{
		ctx: ctx,
		definitions: make([]managedResultDefinition, 0),
		definitionsByFunction: make(map[*types.Func]*managedResultDefinition),
		effects: effects,
		noReturns: noReturns,
		returnStates: returnStates,
		summaries: make(map[*types.Func]map[int]struct{}),
		receiverCopies: make(map[*types.Func]map[int]struct{}),
		summariesBuilt: make(map[*types.Func]bool),
		summariesStarted: make(map[*types.Func]bool),
	}
	for _, pkg := range packages_ {
		if ctx == nil || ctx.Err() != nil {
			break
		}
		if pkg == nil || pkg.TypesInfo == nil || pkg.IllTyped {
			continue
		}
		for _, file := range pkg.Syntax {
			if ctx.Err() != nil {
				break
			}
			for _, declaration := range file.Decls {
				if ctx.Err() != nil {
					break
				}
				function, ok := declaration.(*ast.FuncDecl)
				if !ok || function.Body == nil {
					continue
				}
				object, _ := pkg.TypesInfo.Defs[function.Name].(*types.Func)
				if object == nil {
					continue
				}
				signature, _ := object.Type().(*types.Signature)
				if signature == nil || signature.Results() == nil {
					continue
				}
				analysis.definitions = append(
					analysis.definitions,
					managedResultDefinition{
						function: object,
						declaration: function,
						signature: signature,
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

func (a *managedResultAnalysis) buildAll() {
	if a == nil || a.ctx == nil {
		return
	}
	for index := range a.definitions {
		if a.ctx.Err() != nil {
			return
		}
		definition := &a.definitions[index]
		a.buildDefinition(definition)
		for result := range definition.signature.Results().Len() {
			if receiverCopyResult(definition, result) {
				if a.receiverCopies[definition.function] == nil {
					a.receiverCopies[definition.function] = make(
						map[int]struct{},
					)
				}
				a.receiverCopies[definition.function][result] = struct{}{}
			}
		}
	}
}

func (a *managedResultAnalysis) buildDefinition(
	definition *managedResultDefinition,
) map[int]struct{} {
	if a == nil ||
		definition == nil ||
		definition.function == nil ||
		a.ctx == nil ||
		a.ctx.Err() != nil ||
		a.buildDepth >= maxManagedResultBuildDepth {
		return nil
	}
	if a.summariesBuilt[definition.function] {
		return a.summaries[definition.function]
	}
	if a.noReturns != nil && a.noReturns.noReturn(definition.function) {
		a.summariesBuilt[definition.function] = true
		return nil
	}
	if a.summariesStarted[definition.function] {
		return nil
	}
	a.summariesStarted[definition.function] = true
	a.buildDepth++
	defer func() {
		a.buildDepth--
		delete(a.summariesStarted, definition.function)
	}()
	summaries := a.summarizeDefinition(definition)
	if len(summaries) != 0 {
		a.summaries[definition.function] = summaries
	}
	a.summariesBuilt[definition.function] = true
	return summaries
}

func (a *managedResultAnalysis) summarizeDefinition(
	definition *managedResultDefinition,
) map[int]struct{} {
	if definition == nil ||
		definition.declaration == nil ||
		definition.declaration.Body == nil ||
		definition.signature == nil ||
		definition.info == nil ||
		definition.function == nil ||
		functionHasDeferredNoReturn(
			definition.declaration.Body,
			func(call *ast.CallExpr, depth int) bool {
				return resultFactCallMayReturn(
					call,
					definition.info,
					a.effects,
					a.noReturns,
					depth,
				)
			},
		) {
		return nil
	}
	graph := a.graphFor(definition.declaration, definition.declaration.Body, definition.info)
	summaries := make(map[int]struct{})
	for result := range definition.signature.Results().Len() {
		// A closure or an address may write a named result after a return.
		if a.namedResultMayChange(
			definition.declaration.Body,
			definition.signature.Results().At(result),
			definition.info,
		) {
			continue
		}
		object, found := stableReturnedLocalObject(
			graph,
			definition.declaration.Body,
			definition.info,
			result,
			definition.signature.Results().Len(),
		)
		if found &&
			!localObjectIsReassigned(
				definition.declaration.Body,
				definition.info,
				object,
			) &&
			!a.localObjectIsAliasedOrEscaped(
				definition.declaration.Body,
				definition.info,
				object,
			) &&
			a.cleanupRegisteredBeforeEveryReturn(
				graph,
				definition.declaration.Body,
				definition.info,
				object,
				result,
			) {
			summaries[result] = struct{}{}
			continue
		}
		if a.delegatedResultIsManaged(
			definition.declaration.Body,
			definition.signature,
			definition.info,
			result,
		) {
			summaries[result] = struct{}{}
		}
	}
	return summaries
}

// namedResultMayChange reports whether code may write the named result
// after a return set it, counting a deferred named recover handler as
// the return states do (DEVELOP-7523), except a local or factory result
// that only may hold one: an unmanaged result is reported, so the safe
// direction here keeps it managed (DEVELOP-7526).
func (a *managedResultAnalysis) namedResultMayChange(
	body *ast.BlockStmt,
	result *types.Var,
	info *types.Info,
) bool {
	return namedResultMayChangeUnderRecover(
		body,
		result,
		info,
		a.returnStates.hasCertainRecoverHandler,
	)
}

func (a *managedResultAnalysis) delegatedResultIsManaged(
	body *ast.BlockStmt,
	signature *types.Signature,
	info *types.Info,
	result int,
) bool {
	if body == nil || signature == nil || signature.Results() == nil || info == nil {
		return false
	}
	results := signature.Results()
	if result < 0 || result >= results.Len() {
		return false
	}
	returns := explicitFunctionReturns(body)
	if len(returns) == 0 {
		return false
	}
	for _, returned := range returns {
		if returned == nil || len(returned.Results) == 0 {
			return false
		}
		expression := ast.Expr(nil)
		calleeResult := 0
		calleeResults := 1
		switch {
		case len(returned.Results) == results.Len():
			expression = returned.Results[result]
		case len(returned.Results) == 1:
			expression = returned.Results[0]
			calleeResult = result
			calleeResults = results.Len()
		default:
			return false
		}
		if !a.delegatedExpressionIsManaged(
			expression,
			calleeResult,
			calleeResults,
			results.At(result).Type(),
			info,
		) {
			return false
		}
	}
	return true
}

func (a *managedResultAnalysis) delegatedExpressionIsManaged(
	expression ast.Expr,
	result int,
	wantResults int,
	wantType types.Type,
	info *types.Info,
) bool {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || info == nil || result < 0 || wantResults <= 0 || wantType == nil {
		return false
	}
	function := typeutil.StaticCallee(info, call)
	if function == nil {
		return false
	}
	signature, _ := types.Unalias(function.Type()).(*types.Signature)
	if signature == nil ||
		signature.Results() == nil ||
		signature.Results().Len() != wantResults ||
		result >= signature.Results().Len() ||
		!types.Identical(signature.Results().At(result).Type(), wantType) {
		return false
	}
	if definition := a.definitionsByFunction[function]; definition != nil {
		_, managed := a.buildDefinition(definition)[result]
		return managed
	}
	return a.effects != nil && a.effects.CleanupManagedResult(function, result)
}

// receiverCopyResult reports whether every return of result is nil or the
// address of one local copy of the receiver, made by peer := receiver or
// peer := *receiver, whose only other change assigns a parameter or a
// literal to a direct basic-typed field. Such a copy holds exactly the
// receiver's resources, so the caller owns nothing new to close. The
// receiver may otherwise only be compared with nil.
func receiverCopyResult(definition *managedResultDefinition, result int) bool {
	declaration, info := definition.declaration, definition.info
	if declaration.Recv == nil || len(declaration.Recv.List[0].Names) != 1 {
		return false
	}
	receiver := info.Defs[declaration.Recv.List[0].Names[0]]
	var peer types.Object
	for _, returned := range explicitFunctionReturns(declaration.Body) {
		if len(returned.Results) != definition.signature.Results().Len() {
			return false
		}
		if isNilExpression(returned.Results[result], info) {
			continue
		}
		address, _ := ast.Unparen(returned.Results[result]).(*ast.UnaryExpr)
		if address == nil || address.Op != token.AND {
			return false
		}
		identifier, _ := ast.Unparen(address.X).(*ast.Ident)
		if identifier == nil || peer != nil && info.Uses[identifier] != peer {
			return false
		}
		peer = info.Uses[identifier]
	}
	return receiver != nil &&
		peer != nil &&
		receiverCopyUsesAreSafe(declaration, info, definition.signature, receiver, peer)
}

func receiverCopyUsesAreSafe(
	declaration *ast.FuncDecl,
	info *types.Info,
	signature *types.Signature,
	receiver types.Object,
	peer types.Object,
) bool {
	safe := true
	sourced := false
	ast.PreorderStack(
		declaration.Body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			identifier, _ := node.(*ast.Ident)
			if !safe || identifier == nil {
				return safe
			}
			object := info.ObjectOf(identifier)
			switch {
			case object == receiver:
				var source bool
				safe, source = receiverUseIsSafe(info, identifier, stack, peer)
				sourced = sourced || source
			case object == peer && info.Defs[identifier] == peer:
			// The receiver's use as the copy source checks the definition.
			case object == peer:
				safe = peerUseIsSafe(
					declaration.Body,
					info,
					signature,
					identifier,
					stack,
				)
			}
			return safe
		},
	)
	return safe && sourced
}

// receiverUseIsSafe accepts a receiver compared with nil and the source of
// the single peer := receiver or peer := *receiver copy, and reports whether
// the use is that copy source.
func receiverUseIsSafe(
	info *types.Info,
	identifier *ast.Ident,
	stack []ast.Node,
	peer types.Object,
) (safe bool, copySource bool) {
	parent := stack[len(stack) - 1]
	if comparison, ok := parent.(*ast.BinaryExpr); ok {
		other := comparison.X
		if other == identifier {
			other = comparison.Y
		}
		return (comparison.Op == token.EQL || comparison.Op == token.NEQ) &&
			isNilExpression(other, info), false
	}
	source := ast.Node(identifier)
	if star, ok := parent.(*ast.StarExpr); ok {
		source, parent = star, stack[len(stack) - 2]
	}
	assignment, _ := parent.(*ast.AssignStmt)
	if assignment == nil ||
		assignment.Tok != token.DEFINE ||
		len(assignment.Lhs) != 1 ||
		len(assignment.Rhs) != 1 ||
		assignment.Rhs[0] != source {
		return false, false
	}
	target, _ := assignment.Lhs[0].(*ast.Ident)
	return info.Defs[target] == peer, info.Defs[target] == peer
}

// peerUseIsSafe accepts &peer returned by the method itself and a
// peer.field = value assignment of a never-reassigned parameter or a literal
// to a direct basic-typed field other than uintptr or unsafe.Pointer, which
// cannot replace or reach a resource the receiver shares. An integer field
// may still hold a handle.
func peerUseIsSafe(
	body *ast.BlockStmt,
	info *types.Info,
	signature *types.Signature,
	identifier *ast.Ident,
	stack []ast.Node,
) bool {
	parent := stack[len(stack) - 1]
	if address, ok := parent.(*ast.UnaryExpr); ok {
		_, returned := stack[len(stack) - 2].(*ast.ReturnStmt)
		// A return inside a closure hands the copy to its caller.
		return address.Op == token.AND && returned && enclosingFunctionLiteral(stack) == nil
	}
	selector, _ := parent.(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	assignment, _ := stack[len(stack) - 2].(*ast.AssignStmt)
	selection := info.Selections[selector]
	if assignment == nil ||
		assignment.Tok != token.ASSIGN ||
		len(assignment.Lhs) != 1 ||
		assignment.Lhs[0] != selector ||
		selection == nil ||
		selection.Kind() != types.FieldVal ||
		len(selection.Index()) != 1 {
		return false
	}
	basic, _ := selection.Type().Underlying().(*types.Basic)
	if basic == nil || basic.Kind() == types.Uintptr || basic.Kind() == types.UnsafePointer {
		return false
	}
	switch value := ast.Unparen(assignment.Rhs[0]).(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		parameter, _ := info.Uses[value].(*types.Var)
		for index := range signature.Params().Len() {
			if signature.Params().At(index) == parameter {
				return !localObjectIsReassigned(body, info, parameter)
			}
		}
	}
	return false
}

func stableReturnedLocalObject(
	graph *cfg.CFG,
	body *ast.BlockStmt,
	info *types.Info,
	result int,
	resultCount int,
) (types.Object, bool) {
	if graph == nil || body == nil || info == nil || result < 0 || result >= resultCount {
		return nil, false
	}
	var returnedObject types.Object
	foundReturn := false
	for _, block := range graph.Blocks {
		if block == nil || !block.Live {
			continue
		}
		returned := block.Return()
		if returned == nil {
			continue
		}
		if len(returned.Results) != resultCount {
			return nil, false
		}
		if isNilExpression(returned.Results[result], info) {
			continue
		}
		object := directEffectObject(info, returned.Results[result])
		if object == nil || returnedObject != nil && returnedObject != object {
			return nil, false
		}
		returnedObject = object
		foundReturn = true
	}
	if !foundReturn ||
		returnedObject == nil ||
		!objectDefinedInBody(body, info, returnedObject) {
		return nil, false
	}
	_, local := returnedObject.(*types.Var)
	return returnedObject, local
}

func objectDefinedInBody(body *ast.BlockStmt, info *types.Info, object types.Object) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if found {
				return false
			}
			if literal, nested := node.(*ast.FuncLit); nested && literal != nil {
				return false
			}
			identifier, ok := node.(*ast.Ident)
			if ok && info.Defs[identifier] == object {
				found = true
				return false
			}
			return true
		},
	)
	return found
}

func localObjectIsReassigned(body *ast.BlockStmt, info *types.Info, object types.Object) bool {
	reassigned := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if reassigned {
				return false
			}
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					identifier, _ := ast.Unparen(target).(*ast.Ident)
					if identifier != nil && info.Uses[identifier] == object {
						reassigned = true
						return false
					}
				}
			case *ast.IncDecStmt:
				if directEffectObject(info, node.X) == object {
					reassigned = true
					return false
				}
			case *ast.RangeStmt:
				if directEffectObject(info, node.Key) == object ||
					directEffectObject(info, node.Value) == object {
					reassigned = true
					return false
				}
			}
			return true
		},
	)
	return reassigned
}

func (a *managedResultAnalysis) localObjectIsAliasedOrEscaped(
	body *ast.BlockStmt,
	info *types.Info,
	object types.Object,
) bool {
	if body == nil || info == nil || object == nil {
		return true
	}
	cleanupCallbacks := a.cleanupCallbacksForObject(body, info, object)
	unstable := false
	ast.PreorderStack(
		body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			if unstable {
				return false
			}
			switch node := node.(type) {
			case *ast.FuncLit:
				if expressionUsesObjectForEffects(info, node.Body, object) &&
					!cleanupCallbacks[node] {
					unstable = true
					return false
				}
			case *ast.AssignStmt:
				for index, value := range node.Rhs {
					if directEffectObject(info, value) == object &&
						!correspondingAssignmentTargetIsBlank(node, index) {
						unstable = true
						return false
					}
				}
			case *ast.ValueSpec:
				for index, value := range node.Values {
					if directEffectObject(info, value) == object &&
						(index >= len(node.Names) ||
							node.Names[index].Name != "_") {
						unstable = true
						return false
					}
				}
			case *ast.UnaryExpr:
				if node.Op == token.AND &&
					directEffectObject(info, node.X) == object {
					unstable = true
					return false
				}
			case *ast.SendStmt:
				if directEffectObject(info, node.Value) == object {
					unstable = true
					return false
				}
			case *ast.CompositeLit:
				if compositeLiteralUsesDirectObject(info, node, object) {
					unstable = true
					return false
				}
			case *ast.CallExpr:
				callback := enclosingFunctionLiteral(stack)
				for argument, expression := range node.Args {
					if directEffectObject(info, expression) != object {
						continue
					}
					if cleanupCallbacks[callback] &&
						(a.callArgumentEndsValue(
							info,
							node,
							object,
							argument,
							false,
						) ||
							a.callReceiverEndsValue(
								info,
								node,
								object,
								false,
							)) {
						continue
					}
					unstable = true
					return false
				}
			case *ast.SelectorExpr:
				if directEffectObject(info, node.X) == object &&
					!selectorIsDirectlyCalled(node, stack) {
					unstable = true
					return false
				}
			}
			return true
		},
	)
	return unstable
}

func (a *managedResultAnalysis) cleanupCallbacksForObject(
	body *ast.BlockStmt,
	info *types.Info,
	object types.Object,
) map[*ast.FuncLit]bool {
	result := make(map[*ast.FuncLit]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			call, _ := node.(*ast.CallExpr)
			if call == nil {
				return true
			}
			callback := testingCleanupCallback(info, call)
			if callback != nil && a.callbackGuaranteesClose(info, callback, object) {
				result[callback] = true
			}
			return true
		},
	)
	return result
}

func correspondingAssignmentTargetIsBlank(assignment *ast.AssignStmt, value int) bool {
	if assignment == nil ||
		len(assignment.Lhs) != len(assignment.Rhs) ||
		value < 0 ||
		value >= len(assignment.Lhs) {
		return false
	}
	identifier, _ := ast.Unparen(assignment.Lhs[value]).(*ast.Ident)
	return identifier != nil && identifier.Name == "_"
}

func compositeLiteralUsesDirectObject(
	info *types.Info,
	literal *ast.CompositeLit,
	object types.Object,
) bool {
	if literal == nil {
		return false
	}
	for _, element := range literal.Elts {
		keyed, _ := element.(*ast.KeyValueExpr)
		if keyed != nil {
			if directEffectObject(info, keyed.Key) == object ||
				directEffectObject(info, keyed.Value) == object {
				return true
			}
			continue
		}
		expression, _ := element.(ast.Expr)
		if directEffectObject(info, expression) == object {
			return true
		}
	}
	return false
}

func enclosingFunctionLiteral(stack []ast.Node) *ast.FuncLit {
	for index := len(stack) - 1; index >= 0; index-- {
		if literal, ok := stack[index].(*ast.FuncLit); ok {
			return literal
		}
	}
	return nil
}

func selectorIsDirectlyCalled(selector *ast.SelectorExpr, stack []ast.Node) bool {
	if selector == nil || len(stack) == 0 {
		return false
	}
	call, _ := stack[len(stack) - 1].(*ast.CallExpr)
	return call != nil && ast.Unparen(call.Fun) == selector
}

type cleanupManagedWork struct {
	block *cfg.Block
	managed bool
}

// cleanupRegisteredBeforeEveryReturn reports whether every normal return
// either returns nil for result or follows a cleanup registration for
// object. A path on which a guard proves object nil needs no cleanup, since
// object is never reassigned and a nil value holds nothing to close.
func (a *managedResultAnalysis) cleanupRegisteredBeforeEveryReturn(
	graph *cfg.CFG,
	body *ast.BlockStmt,
	info *types.Info,
	object types.Object,
	result int,
) bool {
	if graph == nil || len(graph.Blocks) == 0 || info == nil || object == nil {
		return false
	}
	errorObject := a.nilOnErrorObject(body, info, object)
	work := []cleanupManagedWork{{block: graph.Blocks[0]}}
	seen := make(map[cleanupManagedWork]bool)
	foundReturn := false
	for len(work) != 0 {
		if a.ctx.Err() != nil {
			return false
		}
		current := work[len(work) - 1]
		work = work[:len(work) - 1]
		if current.block == nil || !current.block.Live || seen[current] {
			continue
		}
		seen[current] = true
		managed := current.managed
		for _, node := range current.block.Nodes {
			if !managed && a.nodeRegistersCleanup(info, node, object) {
				managed = true
			}
		}
		if returned := current.block.Return(); returned != nil {
			foundReturn = true
			if !managed && !isNilExpression(returned.Results[result], info) {
				return false
			}
			continue
		}
		for _, successor := range current.block.Succs {
			work = append(
				work,
				cleanupManagedWork{
					block: successor,
					managed: managed ||
						edgeProvesNil(
							info,
							current.block,
							successor,
							object,
							errorObject,
						),
				},
			)
		}
	}
	return foundReturn
}

// edgeProvesNil reports whether the edge from one block to the next proves
// object nil, either by comparing object with nil or by comparing with nil
// an error that is non-nil only when object is nil.
func edgeProvesNil(
	info *types.Info,
	from *cfg.Block,
	to *cfg.Block,
	object types.Object,
	errorObject types.Object,
) bool {
	if state, proven := rules.ExactObjectNilStateOnEdge(info, from, to, object); proven {
		return state == rules.NilStateNil
	}
	state, proven := rules.ExactObjectNilStateOnEdge(info, from, to, errorObject)
	return proven && state == rules.NilStateNonNil
}

// nilOnErrorObject returns the error defined beside object by one
// value, err := call(...) statement when call's facts prove the value nil
// whenever the error is non-nil, and no assignment, closure or address
// can change the error, so a non-nil error proves object nil.
func (a *managedResultAnalysis) nilOnErrorObject(
	body *ast.BlockStmt,
	info *types.Info,
	object types.Object,
) types.Object {
	var found types.Object
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if assignment, ok := node.(*ast.AssignStmt); ok && found == nil {
				found = a.definedNilOnError(info, assignment, object)
			}
			return found == nil
		},
	)
	errorVariable, _ := found.(*types.Var)
	if errorVariable == nil ||
		localObjectIsReassigned(body, info, found) ||
		a.namedResultMayChange(body, errorVariable, info) {
		return nil
	}
	return found
}

func (a *managedResultAnalysis) definedNilOnError(
	info *types.Info,
	assignment *ast.AssignStmt,
	object types.Object,
) types.Object {
	if assignment.Tok != token.DEFINE || len(assignment.Rhs) != 1 {
		return nil
	}
	call, _ := ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
	if call == nil {
		return nil
	}
	function := typeutil.StaticCallee(info, call)
	if function == nil {
		return nil
	}
	value := -1
	for index, target := range assignment.Lhs {
		identifier, _ := target.(*ast.Ident)
		if info.Defs[identifier] == object {
			value = index
		}
	}
	if value < 0 {
		return nil
	}
	for index, target := range assignment.Lhs {
		identifier, _ := target.(*ast.Ident)
		errorObject := info.Defs[identifier]
		if index == value || errorObject == nil || !isBuiltinError(errorObject.Type()) {
			continue
		}
		if a.returnStates.returnState(function, value, index).WhenErrorNonNil ==
			rules.NilStateNil {
			return errorObject
		}
	}
	return nil
}

func (a *managedResultAnalysis) nodeRegistersCleanup(
	info *types.Info,
	node ast.Node,
	object types.Object,
) bool {
	registered := false
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, _ []ast.Node) bool {
			if registered {
				return false
			}
			if _, asynchronous := current.(*ast.GoStmt); asynchronous {
				return false
			}
			if _, nested := current.(*ast.FuncLit); nested {
				return false
			}
			call, ok := current.(*ast.CallExpr)
			if !ok {
				return true
			}
			callback := testingCleanupCallback(info, call)
			if callback != nil && a.callbackGuaranteesClose(info, callback, object) {
				registered = true
				return false
			}
			return true
		},
	)
	return registered
}

func testingCleanupCallback(info *types.Info, call *ast.CallExpr) *ast.FuncLit {
	if info == nil || call == nil || len(call.Args) != 1 {
		return nil
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return nil
	}
	selection := info.Selections[selector]
	if selection == nil {
		return nil
	}
	function, _ := selection.Obj().(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "testing" ||
		function.Name() != "Cleanup" {
		return nil
	}
	if !testingCleanupReceiverType(info.TypeOf(selector.X)) {
		return nil
	}
	callback, _ := ast.Unparen(call.Args[0]).(*ast.FuncLit)
	return callback
}

func testingCleanupReceiverType(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	type_ = types.Unalias(type_)
	pointerReceiver := false
	if pointer, ok := type_.(*types.Pointer); ok {
		pointerReceiver = true
		type_ = types.Unalias(pointer.Elem())
	}
	named, _ := type_.(*types.Named)
	if named == nil ||
		named.Obj() == nil ||
		named.Obj().Pkg() == nil ||
		named.Obj().Pkg().Path() != "testing" {
		return false
	}
	if !pointerReceiver {
		return named.Obj().Name() == "TB"
	}
	switch named.Obj().Name() {
	case "T", "B", "F":
		return true
	default:
		return false
	}
}

// callbackGuaranteesClose reports whether the callback closes or hands
// off the value on every normally returning path on which the value may
// be non-nil. Edges a nil comparison of the value proves nil are pruned,
// while a close under any other condition leaves its other path open
// (DEVELOP-7561).
func (a *managedResultAnalysis) callbackGuaranteesClose(
	info *types.Info,
	callback *ast.FuncLit,
	object types.Object,
) bool {
	if callback == nil || callback.Body == nil {
		return false
	}
	graph := cfg.New(callback.Body, a.callMayReturn(info))
	if graph == nil || len(graph.Blocks) == 0 {
		return false
	}
	work := []*cfg.Block{graph.Blocks[0]}
	seen := make(map[*cfg.Block]bool)
	closedPath := false
	for len(work) != 0 {
		if a.ctx.Err() != nil {
			return false
		}
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		if block == nil || !block.Live || seen[block] {
			continue
		}
		seen[block] = true
		closed := false
		for _, node := range block.Nodes {
			if a.nodeClosesObject(info, node, object) {
				closed = true
				closedPath = true
				break
			}
		}
		if closed {
			continue
		}
		if block.Return() != nil {
			return false
		}
		for _, successor := range block.Succs {
			// A path that exists only while the value is nil holds nothing
			// to close, as in if value != nil { value.Close() }.
			if !edgeProvesNil(info, block, successor, object, nil) {
				work = append(work, successor)
			}
		}
	}
	return closedPath
}

func (a *managedResultAnalysis) nodeClosesObject(
	info *types.Info,
	node ast.Node,
	object types.Object,
) bool {
	closed := false
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			if closed {
				return false
			}
			if _, asynchronous := current.(*ast.GoStmt); asynchronous {
				return false
			}
			if _, nested := current.(*ast.FuncLit); nested {
				return false
			}
			call, ok := current.(*ast.CallExpr)
			if !ok {
				return true
			}
			// A call in a short-circuit operand may not run.
			conditional := rules.ShortCircuitOperand(info, call, stack, object)
			if completion, _ := directParameterCompletion(info, call, object);
				completion == rules.ParameterEffectClose && !conditional {
				closed = true
				return false
			}
			if a.callReceiverEndsValue(info, call, object, conditional) {
				closed = true
				return false
			}
			callee := typeutil.StaticCallee(info, call)
			if callee == nil {
				return true
			}
			for argument, expression := range call.Args {
				if directEffectObject(info, expression) != object {
					continue
				}
				if a.callArgumentEndsValue(
					info,
					call,
					object,
					argument,
					conditional,
				) {
					closed = true
					return false
				}
			}
			return true
		},
	)
	return closed
}

// cleanupEndingEffects are the effects through which a cleanup callback
// manages a value: closing it or handing it to code that may close it.
// Managed results only hide resource-not-closed reports, so a hand-off
// counts too.
const cleanupEndingEffects = rules.ParameterEffectClose | rules.ParameterEffectTransfer

// cleanupEnds reports whether a cleanup callback's call manages the value
// it passes: a hand-off of a value the callee rebinds before using it may
// end another value. A conditional call, one in a short-circuit operand,
// may not run, so it manages the value only when its callee may hand the
// value off, which is read as managing it, as any hand-off is.
func cleanupEnds(summary rules.ParameterEffectSummary, conditional bool) bool {
	return summary.GuaranteesAny(cleanupEndingEffects) &&
		!summary.Rebound &&
		(!conditional || summary.Kinds & rules.ParameterEffectTransfer != 0)
}

func (a *managedResultAnalysis) callReceiverEndsValue(
	info *types.Info,
	call *ast.CallExpr,
	object types.Object,
	conditional bool,
) bool {
	if info == nil || call == nil || object == nil || a.effects == nil {
		return false
	}
	callee := typeutil.StaticCallee(info, call)
	return callee != nil &&
		staticCallReceiverObject(info, call) == object &&
		cleanupEnds(a.effects.ReceiverEffect(callee), conditional)
}

func (a *managedResultAnalysis) callArgumentEndsValue(
	info *types.Info,
	call *ast.CallExpr,
	object types.Object,
	argument int,
	conditional bool,
) bool {
	if info == nil ||
		call == nil ||
		object == nil ||
		argument < 0 ||
		argument >= len(call.Args) ||
		directEffectObject(info, call.Args[argument]) != object {
		return false
	}
	callee := typeutil.StaticCallee(info, call)
	if callee == nil {
		return false
	}
	parameter, valid := rules.StaticCallParameter(info, call, callee, argument)
	return valid &&
		a.effects != nil &&
		cleanupEnds(a.effects.ParameterEffect(callee, parameter), conditional)
}

func (a *managedResultAnalysis) callMayReturn(info *types.Info) func(*ast.CallExpr) bool {
	if a.noReturns != nil {
		return a.noReturns.mayReturn(info)
	}
	return func(*ast.CallExpr) bool {
		return true
	}
}

func (a *managedResultAnalysis) graphFor(
	function ast.Node,
	body *ast.BlockStmt,
	info *types.Info,
) *cfg.CFG {
	if a.noReturns != nil {
		return a.noReturns.graphFor(function, body, info)
	}
	return cfg.New(body, a.callMayReturn(info))
}
