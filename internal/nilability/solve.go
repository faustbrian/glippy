package nilability

import (
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// packageFunctions lists the functions of a package with bodies: its
// package-level functions, the methods of its named types, and every
// function literal within them, in a deterministic order.
func packageFunctions(pkg *ssa.Package) []*ssa.Function {
	functions := make([]*ssa.Function, 0)
	seen := make(map[*ssa.Function]bool)
	var add func(*ssa.Function)
	add = func(function *ssa.Function) {
		if function == nil ||
			seen[function] ||
			function.Pkg != pkg ||
			function.Blocks == nil {
			return
		}
		seen[function] = true
		functions = append(functions, function)
		for _, anonymous := range function.AnonFuncs {
			add(anonymous)
		}
	}
	names := make([]string, 0, len(pkg.Members))
	for name := range pkg.Members {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		switch member := pkg.Members[name].(type) {
		case *ssa.Function:
			add(member)
		case *ssa.Type:
			named, isNamed := member.Type().(*types.Named)
			if !isNamed {
				continue
			}
			for method := range named.Methods() {
				add(pkg.Prog.FuncValue(method))
			}
		}
	}
	return functions
}

// components returns the strongly connected components of the package's
// static call graph in reverse topological order, callees first, by
// Tarjan's algorithm.
func (p *Package) components() [][]*ssa.Function {
	index := make(map[*ssa.Function]int, len(p.functions))
	low := make(map[*ssa.Function]int, len(p.functions))
	onStack := make(map[*ssa.Function]bool, len(p.functions))
	stack := make([]*ssa.Function, 0)
	components := make([][]*ssa.Function, 0)
	next := 0
	var visit func(*ssa.Function)
	visit = func(function *ssa.Function) {
		index[function], low[function] = next, next
		next++
		stack = append(stack, function)
		onStack[function] = true
		for _, callee := range p.localCallees(function) {
			if _, visited := index[callee]; !visited {
				visit(callee)
				low[function] = min(low[function], low[callee])
			} else if onStack[callee] {
				low[function] = min(low[function], index[callee])
			}
		}
		if low[function] != index[function] {
			return
		}
		component := make([]*ssa.Function, 0)
		for {
			top := stack[len(stack) - 1]
			stack = stack[:len(stack) - 1]
			onStack[top] = false
			component = append(component, top)
			if top == function {
				break
			}
		}
		components = append(components, component)
	}
	for _, function := range p.functions {
		if _, visited := index[function]; !visited {
			visit(function)
		}
	}
	return components
}

// localCallees lists the package functions a function calls statically,
// including methods reached through method expressions and bound method
// values, and the function literals it creates.
func (p *Package) localCallees(function *ssa.Function) []*ssa.Function {
	callees := make([]*ssa.Function, 0)
	add := func(callee *ssa.Function) {
		if callee == nil {
			return
		}
		if origin := callee.Origin(); origin != nil {
			callee = origin
		}
		if callee.Synthetic != "" {
			if object, isFunc := callee.Object().(*types.Func); isFunc {
				callee = p.pkg.Prog.FuncValue(object.Origin())
			}
		}
		if callee != nil &&
			callee.Pkg == p.pkg &&
			callee.Blocks != nil &&
			!slices.Contains(callees, callee) {
			callees = append(callees, callee)
		}
	}
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			switch instruction := instruction.(type) {
			case ssa.CallInstruction:
				common := instruction.Common()
				if common.IsInvoke() {
					add(p.devirtualize(common))
				} else {
					add(common.StaticCallee())
				}
			case *ssa.MakeClosure:
				if callee, isFunction := instruction.Fn.(*ssa.Function);
					isFunction {
					add(callee)
				}
			}
		}
	}
	return callees
}

// solve iterates one component from Bottom until no summary changes. Each
// round recomputes every member from the previous round's summaries, and
// each new summary is joined with the previous one, so summaries only rise
// and the result does not depend on the order of the component's members. A function over the instruction limit is not analyzed,
// and neither is a component that has not settled within the pass limit. A
// single function that does not call itself needs only one pass, since all
// its callees are already solved.
func (p *Package) solve(component []*ssa.Function) {
	for _, function := range component {
		p.summaries[function] = bottomSummary(function)
	}
	for _, function := range component {
		if instructionCount(function) > p.config.MaxInstructions {
			p.statistics.TooLarge++
			p.giveUp([]*ssa.Function{function})
		}
	}
	for pass := 0; ; pass++ {
		if pass == p.config.MaxPasses {
			for _, function := range component {
				if !p.skipped[function] {
					p.statistics.NotSettled++
				}
			}
			p.giveUp(component)
			return
		}
		// Every member is recomputed from the previous round's summaries,
		// and the round's results are written only after all of them, so
		// no member sees another's update within a round and the order of
		// the component's members cannot change the outcome.
		changed := false
		nexts := make(map[*ssa.Function]Summary, len(component))
		exceeded := make([]*ssa.Function, 0)
		for _, function := range component {
			if p.skipped[function] {
				continue
			}
			result := analyze(function, p)
			if result.flow.exceeded {
				exceeded = append(exceeded, function)
				continue
			}
			nexts[function] = joinSummaries(p.summaries[function], summarize(result))
			p.analyses[function] = result
		}
		for function, next := range nexts {
			if !summariesEqual(next, p.summaries[function]) {
				p.summaries[function] = next
				changed = true
			}
		}
		if len(exceeded) > 0 {
			p.statistics.NotSettled += len(exceeded)
			p.giveUp(exceeded)
			changed = true
		}
		single := len(component) == 1 &&
			!slices.Contains(p.localCallees(component[0]), component[0])
		if !changed || single {
			break
		}
	}
	// Reason codes are picked only now, so analyses of a recursive
	// component, which read its members' summaries, are redone lazily under
	// the final ones; a single function that does not call itself read
	// only summaries that were already final.
	recursive := len(component) > 1 ||
		slices.Contains(p.localCallees(component[0]), component[0])
	for _, function := range component {
		if !p.skipped[function] {
			p.summaries[function] = pickReasons(neverReturning(p.summaries[function]))
		}
		if recursive {
			delete(p.analyses, function)
		}
	}
}

// neverReturning makes a settled summary's results and field effects
// that no normal return reached NonNil: the function never returns
// normally. Only once its component has settled: while it solves, a
// result still at Bottom may be one whose returns pass through a member
// that has not returned yet, and NonNil there would rise above what a
// later round finds, as a passthrough checked for nil before its return
// reads it (DEVELOP-7446). The results it changes stay marked unreached,
// so a return of one still contributes nothing and the summary stays a
// fixed point.
func neverReturning(summary Summary) Summary {
	summary.Results = slices.Clone(summary.Results)
	for index, result := range summary.Results {
		if result.State != ResultBottom {
			continue
		}
		summary.Results[index] = Result{State: ResultNonNil}
		if bit, fits := guardBit(index); fits {
			summary.unreached |= bit
		}
	}
	summary.FieldEffects = slices.Clone(summary.FieldEffects)
	for index, effect := range summary.FieldEffects {
		if effect.Result.State == ResultBottom {
			summary.FieldEffects[index].Result = Result{State: ResultNonNil}
		}
	}
	return summary
}

// giveUp makes functions Unknown with no demands, recording why.
func (p *Package) giveUp(functions []*ssa.Function) {
	for _, function := range functions {
		summary := unknownSummary(function.Signature)
		for index := range summary.Results {
			summary.Results[index].Reason = ExceedsLimit
		}
		p.summaries[function] = summary
		p.skipped[function] = true
		delete(p.analyses, function)
	}
}

// instructionCount counts a function's instructions for the size limit,
// leaving out debug references, so the limit does not depend on whether
// the SSA was built in debug mode.
func instructionCount(function *ssa.Function) int {
	count := 0
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			if _, debug := instruction.(*ssa.DebugRef); !debug {
				count++
			}
		}
	}
	return count
}
