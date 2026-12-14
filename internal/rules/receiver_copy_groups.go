package rules

import (
	"go/ast"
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
}

func newReceiverCopyGroups(ctx *ControlFlowContext) *receiverCopyGroups {
	groups := &receiverCopyGroups{
		ctx: ctx,
		parents: make(map[types.Object]types.Object),
		members: make(map[types.Object][]types.Object),
	}
	ast.Inspect(
		ctx.Body(),
		func(node ast.Node) bool {
			acquisition, _ := localCallAcquisitionAtNode(node)
			source := groups.copySource(acquisition.call)
			if source == nil {
				return true
			}
			for index, identifier := range acquisition.identifiers {
				object := ctx.Info().ObjectOf(identifier)
				if object != nil &&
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

// discharges reports whether the node closes one of members: a Close
// call on it, also inside a function literal such as a deferred one, or a
// call whose parameter or receiver summary guarantees closing it. Making
// another copy or handing a member off leaves the group open, as a copy of
// a value someone else owns stays an obligation.
func (g *receiverCopyGroups) discharges(node ast.Node, members []types.Object) bool {
	for _, member := range members {
		closed := false
		ast.Inspect(
			node,
			func(current ast.Node) bool {
				call, _ := current.(*ast.CallExpr)
				closed = closed ||
					call != nil &&
						closeCallUsesObject(g.ctx.Info(), call, member)
				return !closed
			},
		)
		if closed ||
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
