package nilability

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// globalResolver gives the state of a package variable, for a resolver that
// knows it.
type globalResolver interface {
	GlobalState(global *ssa.Global) (Value, bool)
}

// GlobalState returns the state a read of one of this package's variables
// gives, and reports whether it is known (divergence N29). It is known only
// after the summaries are solved, so summaries treat package variables as
// Unknown and only the analyses rules read see their states.
func (p *Package) GlobalState(global *ssa.Global) (Value, bool) {
	state, known := p.globals[global]
	return state, known
}

// solveGlobals computes the state of each package variable of a
// nil-capable type: the join of every value the package stores into it,
// taken at the store under the solved summaries, and nil when nothing the
// package's initialization runs stores into it, since it then starts as
// its zero value. A variable whose address is used other than to load or
// store it directly is not known, since it can be written through that
// address. SSA keeps no referrers for package variables, so every
// instruction of the package is scanned. Analyses made while solving are
// dropped for the functions that read a known variable, so they are made
// again with its state.
func (p *Package) solveGlobals() {
	type uses struct {
		stores []*ssa.Store
		readers []*ssa.Function
		escaped bool
	}
	byGlobal := make(map[*ssa.Global]*uses)
	use := func(global *ssa.Global) *uses {
		if byGlobal[global] == nil {
			byGlobal[global] = &uses{}
		}
		return byGlobal[global]
	}
	var operands []*ssa.Value
	for _, function := range p.functions {
		for _, block := range function.Blocks {
			for _, instruction := range block.Instrs {
				switch instruction := instruction.(type) {
				case *ssa.Store:
					if global, isGlobal := instruction.Addr.(*ssa.Global);
						isGlobal {
						use(global).stores = append(
							use(global).stores,
							instruction,
						)
						if stored, isGlobal := instruction.Val.(*ssa.Global);
							isGlobal {
							use(stored).escaped = true
						}
						continue
					}
				case *ssa.UnOp:
					if global, isGlobal := instruction.X.(*ssa.Global);
						isGlobal && instruction.Op == token.MUL {
						use(global).readers = append(
							use(global).readers,
							function,
						)
						continue
					}
				case *ssa.DebugRef:
					continue
				}
				operands = instruction.Operands(operands[:0])
				for _, operand := range operands {
					if operand == nil {
						continue
					}
					if global, isGlobal := (*operand).(*ssa.Global); isGlobal {
						use(global).escaped = true
					}
				}
			}
		}
	}
	initialized := p.initializedGlobals()
	// A variable initialized from another one needs that one's state, so
	// the states are computed again until they settle: each pass drops the
	// analyses of the functions that read a variable whose state changed.
	p.globals = make(map[*ssa.Global]Value)
	for range maxGlobalPasses {
		next := make(map[*ssa.Global]Value)
		for global, uses := range byGlobal {
			element := derefType(global.Type())
			if _, isFunction := element.Underlying().(*types.Signature);
				isFunction ||
					global.Pkg != p.pkg ||
					uses.escaped ||
					!nilCapable(element) {
				// A function variable is left Unknown, as NilAway leaves
				// function values: a hook such as `var now func() time.Time`
				// is often set by a test or another package.
				continue
			}
			if state, known := p.globalState(uses.stores, initialized[global]); known {
				next[global] = state
			}
		}
		changed := false
		for global, uses := range byGlobal {
			if next[global].State == p.globals[global].State {
				continue
			}
			changed = true
			for _, function := range uses.readers {
				delete(p.analyses, function)
			}
		}
		p.globals = next
		if !changed {
			return
		}
	}
}

// maxGlobalPasses bounds how often package variable states are computed
// again. A state only moves from Unknown, while what it reads is not yet
// known, to a settled state, so a chain of variables initialized from one
// another settles within its length; a longer chain stays Unknown.
const maxGlobalPasses = 4

// globalState joins what the package stores into a variable. Its zero
// value counts as nil only when the package never stores into it; a
// variable that is stored outside initialization, such as one set in main,
// is assumed to be set before it is read, so its zero value counts as
// Unknown. A stored value whose only nil origins are the storing
// function's parameters, as in a setter, depends on its callers and counts
// as Unknown, and so does a value guarded by an error, which the storing
// function checks after the store.
func (p *Package) globalState(stores []*ssa.Store, initialized bool) (Value, bool) {
	state := Value{}
	switch {
	case len(stores) == 0:
		state = Value{State: MayNil}
	case !initialized:
		state = Value{State: Unknown}
	}
	for _, store := range stores {
		function := store.Parent()
		if p.skipped[function] {
			return Value{}, false
		}
		stored := p.Function(function).At(store.Val, store)
		if _, _, onlyParameters := onlyParameterOrigins(stored);
			onlyParameters || stored.State == NilWithError {
			stored = Value{State: Unknown}
		}
		state = Join(state, Value{State: stored.State})
	}
	if state.State == Bottom {
		// Initialization stores into it, and nothing else does.
		state.State = NonNil
	}
	return state, true
}

// initializedGlobals lists the package variables that the package's
// initialization stores into: the generated init function, which runs the
// variable initializers, and every function of the package it reaches
// through static calls, which includes the init functions.
func (p *Package) initializedGlobals() map[*ssa.Global]bool {
	initialized := make(map[*ssa.Global]bool)
	start := p.pkg.Func("init")
	if start == nil {
		return initialized
	}
	seen := map[*ssa.Function]bool{start: true}
	pending := []*ssa.Function{start}
	for len(pending) > 0 {
		function := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		for _, block := range function.Blocks {
			for _, instruction := range block.Instrs {
				switch instruction := instruction.(type) {
				case *ssa.Store:
					if global, isGlobal := instruction.Addr.(*ssa.Global);
						isGlobal {
						initialized[global] = true
					}
				case ssa.CallInstruction:
					callee := instruction.Common().StaticCallee()
					if callee != nil && callee.Pkg == p.pkg && !seen[callee] {
						seen[callee] = true
						pending = append(pending, callee)
					}
				}
			}
		}
	}
	return initialized
}
