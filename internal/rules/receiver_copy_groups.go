package rules

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/cfg"
)

// receiverCopyGroups joins every variable bound to a receiver copy with the
// variable it was copied from. A receiver copy shares the resources of its
// receiver, so an original and its copies, including copies of copies,
// form one alias group, and closing any member releases them all.
type receiverCopyGroups struct {
	ctx *ControlFlowContext
	parents map[types.Object]types.Object
	members map[types.Object][]types.Object
	// failing holds the copies bound by a checked call that can fail with
	// a nil copy, so closing one may close nothing.
	failing map[types.Object]bool
	reported map[types.Object]bool
	// literals maps each local bound once to a function literal, and never
	// rebound or address-taken, to that literal, so calling the local runs
	// it.
	literals map[types.Object]*ast.FuncLit
	// closing memoizes whether running a literal closes a member, so a
	// literal called from many places is walked once.
	closing map[closingKey]bool
	// walked, when set by a test, is called each time a literal's body
	// is walked.
	walked func()
}

type closingKey struct {
	literal *ast.FuncLit
	member types.Object
	async bool
}

func newReceiverCopyGroups(
	ctx *ControlFlowContext,
	failures map[ast.Node]*copyFailure,
) *receiverCopyGroups {
	groups := &receiverCopyGroups{
		ctx: ctx,
		parents: make(map[types.Object]types.Object),
		members: make(map[types.Object][]types.Object),
		failing: make(map[types.Object]bool),
		reported: make(map[types.Object]bool),
		literals: make(map[types.Object]*ast.FuncLit),
		closing: make(map[closingKey]bool),
	}
	for node := range failures {
		acquisition, _ := localCallAcquisitionAtNode(node)
		for _, identifier := range acquisition.identifiers {
			groups.failing[ctx.Info().ObjectOf(identifier)] = true
		}
	}
	rebound := groups.reboundVariables()
	groups.bindLiterals(rebound)
	ast.Inspect(
		ctx.Body(),
		func(node ast.Node) bool {
			acquisition, _ := localCallAcquisitionAtNode(node)
			source := groups.copySource(acquisition.call)
			if source == nil || rebound[source] {
				return true
			}
			for index, identifier := range acquisition.identifiers {
				object := ctx.Info().ObjectOf(identifier)
				if object != nil &&
					!rebound[object] &&
					ctx.ReceiverCopyResult(acquisition.call, index) {
					root := groups.root(source)
					groups.parents[root] = root
					groups.parents[groups.root(object)] = root
				}
			}
			return true
		},
	)
	for object := range groups.parents {
		root := groups.root(object)
		groups.members[root] = append(groups.members[root], object)
	}
	return groups
}

// reboundVariables returns the variables whose value can change to one
// outside their group: a variable bound more than once by anything but a
// copy of itself, a range variable, and an address-taken variable. Such a
// variable joins no group, so closing one of its values never discharges
// another value's copy. The declaring body is searched, so a closure sees
// how its captured variables are bound.
func (g *receiverCopyGroups) reboundVariables() map[types.Object]bool {
	info := g.ctx.Info()
	bindings := make(map[types.Object]int)
	ast.Inspect(
		declaringBody(g.ctx),
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				call, _ := ast.Unparen(node.Rhs[0]).(*ast.CallExpr)
				for index, target := range node.Lhs {
					object := info.ObjectOf(plainIdentifier(target))
					selfCopy := len(node.Rhs) == 1 &&
						call != nil &&
						g.copySource(call) == object &&
						g.ctx.ReceiverCopyResult(call, index)
					if !selfCopy {
						bindings[object]++
					}
				}
			case *ast.ValueSpec:
				for _, name := range node.Names {
					bindings[info.ObjectOf(name)]++
				}
			case *ast.RangeStmt:
				bindings[directObject(info, node.Key)] += 2
				bindings[directObject(info, node.Value)] += 2
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					bindings[directObject(info, node.X)] += 2
				}
			}
			return true
		},
	)
	rebound := make(map[types.Object]bool)
	for object, count := range bindings {
		// A parameter, receiver or named result is bound once on entry.
		variable, _ := object.(*types.Var)
		if variable != nil &&
			(variable.Kind() == types.ParamVar ||
				variable.Kind() == types.RecvVar ||
				variable.Kind() == types.ResultVar) {
			count++
		}
		rebound[object] = count > 1
	}
	return rebound
}

// bindLiterals records the locals bound once to a function literal by :=
// or var and never rebound or address-taken.
func (g *receiverCopyGroups) bindLiterals(rebound map[types.Object]bool) {
	info := g.ctx.Info()
	bind := func(object types.Object, value ast.Expr) {
		literal, _ := ast.Unparen(value).(*ast.FuncLit)
		if literal != nil && !rebound[object] {
			g.literals[object] = literal
		}
	}
	ast.Inspect(
		declaringBody(g.ctx),
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				if len(node.Lhs) == len(node.Rhs) {
					for index, target := range node.Lhs {
						bind(directObject(info, target), node.Rhs[index])
					}
				}
			case *ast.ValueSpec:
				if len(node.Names) == len(node.Values) {
					for index, name := range node.Names {
						bind(info.ObjectOf(name), node.Values[index])
					}
				}
			}
			return true
		},
	)
}

// runs returns the function literals that run when the call runs: a
// literal or a local bound to one called directly, and one registered
// with an exact testing Cleanup, which runs before the test ends. A
// Cleanup registered by a goroutine may come after the test ends and
// never run, so an asynchronous call registers nothing.
func (g *receiverCopyGroups) runs(call *ast.CallExpr, async bool) []*ast.FuncLit {
	callees := []ast.Expr{call.Fun}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !async &&
		testingCleanupCall(g.ctx.Info(), call) &&
		testingContextType(g.ctx.Info().TypeOf(selector.X)) != "" {
		callees = append(callees, call.Args[0])
	}
	var literals []*ast.FuncLit
	for _, callee := range callees {
		switch callee := ast.Unparen(callee).(type) {
		case *ast.FuncLit:
			literals = append(literals, callee)
		case *ast.Ident:
			if literal := g.literals[g.ctx.Info().ObjectOf(callee)]; literal != nil {
				literals = append(literals, literal)
			}
		}
	}
	return literals
}

// closes reports whether running the node calls Close on the member,
// directly or inside a function literal that runs with it. At the top
// level, the node's own walk, the close must run on every path through
// its expressions, so not on the right of && or || unless behind the
// member's nil guard; inside a literal any path counts. Everything a go
// statement runs is asynchronous.
func (g *receiverCopyGroups) closes(
	node ast.Node,
	member types.Object,
	async bool,
	topLevel bool,
) bool {
	closed := false
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			switch current := current.(type) {
			case *ast.GoStmt:
				closed = closed || g.closes(current.Call, member, true, topLevel)
				return false
			case *ast.CallExpr:
				// A call in a short-circuit operand may not run.
				if topLevel &&
					ShortCircuitOperand(g.ctx.Info(), current, stack, member) {
					return false
				}
				closed = closed ||
					closeCallUsesObject(g.ctx.Info(), current, member)
				for _, literal := range g.runs(current, async) {
					closed = closed || g.literalCloses(literal, member, async)
				}
			case *ast.FuncLit:
				return false
			}
			return !closed
		},
	)
	return closed
}

// literalCloses reports whether running the literal closes the member,
// walking each literal once per member and mode.
func (g *receiverCopyGroups) literalCloses(
	literal *ast.FuncLit,
	member types.Object,
	async bool,
) bool {
	key := closingKey{literal: literal, member: member, async: async}
	closed, known := g.closing[key]
	if !known {
		if g.walked != nil {
			g.walked()
		}
		closed = g.closes(literal.Body, member, async, false)
		g.closing[key] = closed
	}
	return closed
}

// copySource returns the variable a call copies when one of its results is
// a receiver copy.
func (g *receiverCopyGroups) copySource(call *ast.CallExpr) types.Object {
	receiver, _ := staticReceiverArgument(g.ctx.Info(), call)
	if _, variable := receiver.(*types.Var); !variable {
		return nil
	}
	signature, _ := types.Unalias(g.ctx.Info().TypeOf(call.Fun)).(*types.Signature)
	for index := range signature.Results().Len() {
		if g.ctx.ReceiverCopyResult(call, index) {
			return receiver
		}
	}
	return nil
}

func (g *receiverCopyGroups) root(object types.Object) types.Object {
	for g.parents[object] != nil && g.parents[object] != object {
		object = g.parents[object]
	}
	return object
}

// others returns the members of the object's group other than itself.
func (g *receiverCopyGroups) others(object types.Object) []types.Object {
	var result []types.Object
	for _, member := range g.members[g.root(object)] {
		if member != object {
			result = append(result, member)
		}
	}
	return result
}

// extend completes the object's open effect at a node that closes another
// member, so the group is discharged when any member is closed.
func (g *receiverCopyGroups) extend(
	object types.Object,
	node ast.Node,
	effect obligationEffect,
) obligationEffect {
	if effect == obligationOpen && g.discharges(node, g.others(object)) {
		return obligationCompleted
	}
	return effect
}

// reportedBefore reports whether another member of the object's group
// has already been reported, so a group reports once. An object outside
// every group always reports.
func (g *receiverCopyGroups) reportedBefore(object types.Object) bool {
	_, grouped := g.parents[object]
	return grouped && g.reported[g.root(object)]
}

func (g *receiverCopyGroups) report(object types.Object) {
	g.reported[g.root(object)] = true
}

// discharges reports whether the node closes one of members: a Close
// call on it, also inside a function literal, or a local bound once to
// one, that is deferred, launched, called in place or registered with an
// exact testing Cleanup, or a call whose parameter or receiver summary
// guarantees closing it. Making another copy or handing a member off
// leaves the group open, as a copy of a value someone else owns stays an
// obligation, and a copy that may be nil after a failed call closes
// nothing.
func (g *receiverCopyGroups) discharges(node ast.Node, members []types.Object) bool {
	for _, member := range members {
		if g.failing[member] {
			continue
		}
		if g.closes(node, member, false, true) ||
			objectObligationEffect(
				g.ctx.Info(),
				node,
				member,
				nil,
				g.ctx.ReceiverEffect,
				g.ctx.ParameterEffect,
				ParameterEffectClose,
				g.ctx.ReturnAliasesArgument,
			) ==
				obligationCompleted {
			return true
		}
	}
	return false
}

// dischargedBefore reports whether every path from the function entry to
// the obligation start passes a node that closes another member, as a
// deferred Close of the original before a copy is taken.
func (g *receiverCopyGroups) dischargedBefore(object types.Object, start obligationStart) bool {
	others := g.others(object)
	if len(others) == 0 {
		return false
	}
	predecessors := make(map[*cfg.Block][]*cfg.Block)
	for _, block := range g.ctx.Graph().Blocks {
		for _, successor := range block.Succs {
			predecessors[successor] = append(predecessors[successor], block)
		}
	}
	covered := func(nodes []ast.Node) bool {
		for _, node := range nodes {
			if g.discharges(node, others) {
				return true
			}
		}
		return false
	}
	entry := g.ctx.Graph().Blocks[0]
	if covered(start.block.Nodes[:start.offset]) {
		return true
	}
	if start.block == entry {
		return false
	}
	work := append([]*cfg.Block(nil), predecessors[start.block]...)
	seen := make(map[*cfg.Block]bool)
	for len(work) > 0 {
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		if seen[block] {
			continue
		}
		seen[block] = true
		if covered(block.Nodes) {
			continue
		}
		if block == entry {
			return false
		}
		work = append(work, predecessors[block]...)
	}
	return true
}
