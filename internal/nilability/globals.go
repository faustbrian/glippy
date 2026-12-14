package nilability

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// maxGlobalRounds bounds how often the summaries are solved again with the
// states of package variables.
const maxGlobalRounds = 2

// solveWithGlobals computes the states of package variables and solves
// again, callees first, every component that reads a variable whose state
// is nil or non-nil or calls a function whose summary changed, so
// summaries carry the states of the variables they read. Solving can
// change what is stored into a variable, so when a summary changed the
// states are computed again, and the next round solves only the readers of
// variables whose state changed and their callers, for at most
// maxGlobalRounds rounds. A component with a function over a limit keeps
// its summaries.
func (p *Package) solveWithGlobals(components [][]*ssa.Function) {
	p.solveGlobals()
	readers := p.globalReaders
	for range maxGlobalRounds {
		changed := make(map[*ssa.Function]bool)
		for _, component := range components {
			if !p.needsSolving(component, readers, changed) {
				continue
			}
			before := make(map[*ssa.Function]Summary, len(component))
			for _, function := range component {
				before[function] = p.summaries[function]
			}
			p.solve(component)
			for _, function := range component {
				if !summariesEqual(before[function], p.summaries[function]) {
					changed[function] = true
				}
			}
		}
		if len(changed) == 0 {
			return
		}
		previous, previousElements := p.globals, p.globalElements
		p.solveGlobals()
		// The next round solves only readers of variables whose state
		// changed, and callers of functions whose summary changes then.
		readers = make(map[*ssa.Function]bool)
		for global, functions := range p.readersOf {
			if previous[global].State == p.globals[global].State &&
				previousElements[global].State == p.globalElements[global].State {
				continue
			}
			for _, function := range functions {
				readers[function] = true
			}
		}
		if len(readers) == 0 {
			return
		}
	}
}

// needsSolving reports whether a component reads a package variable
// whose state matters or calls a function whose summary changed in this
// round, including through a method value or method expression, and has no
// function over a limit.
func (p *Package) needsSolving(
	component []*ssa.Function,
	readers map[*ssa.Function]bool,
	changed map[*ssa.Function]bool,
) bool {
	needed := false
	for _, function := range component {
		if p.skipped[function] {
			return false
		}
		if readers[function] {
			needed = true
		}
		for _, callee := range p.localCallees(function) {
			if changed[callee] {
				needed = true
			}
		}
	}
	return needed
}

// globalResolver gives the state of a package variable, for a resolver that
// knows it.
type globalResolver interface {
	GlobalState(global *ssa.Global) (Value, bool)
}

// fieldDeclarer gives the state a project contract declares for a struct
// field, for a resolver that knows it.
type fieldDeclarer interface {
	DeclaredField(field *types.Var) (State, bool)
}

// DeclaredField returns the state a project contract declares for a
// struct field, and whether one is declared.
func (p *Package) DeclaredField(field *types.Var) (State, bool) {
	if p.config.DeclaredField == nil || field == nil {
		return Unknown, false
	}
	// The answers live as long as this solve, which reads one package's
	// fields many times.
	if answer, known := p.declaredFields[field]; known {
		return answer.state, answer.declared
	}
	state, declared := p.config.DeclaredField(field)
	if p.declaredFields == nil {
		p.declaredFields = make(map[*types.Var]declaredField)
	}
	p.declaredFields[field] = declaredField{state: state, declared: declared}
	return state, declared
}

// declaredField is one field's remembered declaration.
type declaredField struct {
	state State
	declared bool
}

// GlobalState returns the state a read of one of this package's variables
// gives, and reports whether it is known (divergence N29). The first solve
// treats package variables as Unknown; solveWithGlobals then solves again
// the components that read them.
func (p *Package) GlobalState(global *ssa.Global) (Value, bool) {
	if state, known := p.globals[global]; known {
		return state, true
	}
	// Another package's variable has the state its facts record when this
	// package does not write it: non-nil for an imported error sentinel,
	// may be nil for one its package never sets (DEVELOP-7150).
	if global.Pkg != p.pkg && p.config.DependencyGlobal != nil && !p.foreignWritten[global] {
		if variable, isVar := global.Object().(*types.Var); isVar {
			if state, known := p.config.DependencyGlobal(variable); known {
				return Value{State: state}, true
			}
		}
	}
	return Value{}, false
}

// writtenForeignGlobals finds the variables of other packages that this
// package stores into or uses other than by loading them.
func (p *Package) writtenForeignGlobals() map[*ssa.Global]bool {
	written := make(map[*ssa.Global]bool)
	var operands []*ssa.Value
	for _, function := range p.functions {
		for _, block := range function.Blocks {
			for _, instruction := range block.Instrs {
				if load, isLoad := instruction.(*ssa.UnOp);
					isLoad && load.Op == token.MUL {
					if _, isGlobal := load.X.(*ssa.Global); isGlobal {
						continue
					}
				}
				if _, debug := instruction.(*ssa.DebugRef); debug {
					continue
				}
				operands = instruction.Operands(operands[:0])
				for _, operand := range operands {
					if operand == nil {
						continue
					}
					if global, isGlobal := (*operand).(*ssa.Global);
						isGlobal && global.Pkg != p.pkg {
						written[global] = true
					}
				}
			}
		}
	}
	return written
}

// writtenElsewhere reports whether another loaded package writes one of
// this package's variables, by Config.WrittenElsewhere.
func (p *Package) writtenElsewhere(global *ssa.Global) bool {
	if p.config.WrittenElsewhere == nil {
		return false
	}
	variable, isVar := global.Object().(*types.Var)
	return isVar && p.config.WrittenElsewhere(variable)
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
	// Readers of a variable known before but not now were analyzed with
	// its old state, so their analyses are dropped too.
	for global, uses := range byGlobal {
		if _, knownBefore := p.globals[global]; knownBefore {
			for _, function := range uses.readers {
				delete(p.analyses, function)
			}
		}
	}
	p.globals = make(map[*ssa.Global]Value)
	p.usedGlobals = make(map[*ssa.Global]bool, len(byGlobal))
	for global := range byGlobal {
		p.usedGlobals[global] = true
	}
	for range maxGlobalPasses {
		next := make(map[*ssa.Global]Value)
		for global, uses := range byGlobal {
			element := derefType(global.Type())
			if _, isFunction := element.Underlying().(*types.Signature);
				isFunction ||
					global.Pkg != p.pkg ||
					uses.escaped ||
					!nilCapable(element) ||
					p.writtenElsewhere(global) {
				// A function variable is left Unknown, as NilAway leaves
				// function values: a hook such as `var now func() time.Time`
				// is often set by a test or another package.
				continue
			}
			// A build variant's nil may be another target's non-nil, but
			// this target's non-nil only ever suppresses reports.
			if state, known := p.globalState(uses.stores, initialized[global]);
				known &&
					(state.State == NonNil ||
						!p.variantGlobal(global, uses.stores)) {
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
			break
		}
	}
	previousElements := p.globalElements
	p.globalElements = p.solveGlobalElements()
	// A variable with an Unknown state reads like one without a state, so
	// only readers of nil or non-nil variables, or of variables whose
	// elements may be nil, need solving again.
	p.globalReaders = make(map[*ssa.Function]bool)
	p.readersOf = make(map[*ssa.Global][]*ssa.Function)
	for global, uses := range byGlobal {
		p.readersOf[global] = uses.readers
		state, known := p.globals[global]
		elements := p.globalElements[global]
		if known && state.State != Unknown || elements.Nilable() {
			for _, function := range uses.readers {
				p.globalReaders[function] = true
			}
		}
		if elements.State != previousElements[global].State {
			for _, function := range uses.readers {
				delete(p.analyses, function)
			}
		}
	}
}

// solveGlobalElements joins, for each collection variable of this
// package, the nilable values its functions store into its elements, as
// each function's own analysis judges them where stored. A value nil only
// through the storing function's parameters, as in a setter, depends on
// its callers and does not count.
func (p *Package) solveGlobalElements() map[*ssa.Global]Value {
	elements := make(map[*ssa.Global]Value)
	for _, function := range p.functions {
		analysis, isAnalyzed := p.Function(function).(*analyzed)
		if !isAnalyzed || analysis.flow.exceeded || p.variantFunction(function) {
			continue
		}
		flow := analysis.flow
		for root, writes := range flow.writes {
			load, isLoad := root.root.(*ssa.UnOp)
			if !isLoad || load.Op != token.MUL || root.fields != "" {
				continue
			}
			global, isGlobal := load.X.(*ssa.Global)
			if !isGlobal || global.Pkg != p.pkg || p.variantDeclared(global) {
				continue
			}
			for _, write := range writes {
				// A whole array copied into the variable is not followed
				// across functions; its elements are left out.
				if write.copied != nil {
					continue
				}
				state := flow.at(write.value, write.at)
				if state.State != MayNil {
					continue
				}
				if _, _, only := onlyParameterOrigins(state); only {
					continue
				}
				elements[global] = Join(elements[global], importedElements(state))
			}
		}
	}
	return elements
}

// variantGlobal reports whether a package variable's state may differ on
// another target, so it keeps only a non-nil state: it is declared in a
// build-variant or cgo file, or code in one stores into it, such as a
// Windows-only Reset or init (DEVELOP-7462).
func (p *Package) variantGlobal(global *ssa.Global, stores []*ssa.Store) bool {
	if p.variantDeclared(global) {
		return true
	}
	for _, store := range stores {
		if p.variantFunction(store.Parent()) {
			return true
		}
	}
	return false
}

// variantDeclared reports whether a package variable is declared in a
// build-variant or cgo file.
func (p *Package) variantDeclared(global *ssa.Global) bool {
	return p.variantPosition(global.Pos())
}

// variantFunction reports whether a function is written in a
// build-variant or cgo file, which places a function literal by its own
// position, also one in a variable initializer that the package
// initializer runs. The package initializer itself has no position.
func (p *Package) variantFunction(function *ssa.Function) bool {
	return p.variantPosition(function.Pos())
}

// variantPosition reports whether a position lies in a build-variant or
// cgo file.
func (p *Package) variantPosition(position token.Pos) bool {
	return p.config.BuildVariantFile != nil &&
		p.config.BuildVariantFile(p.pkg.Prog.Fset.File(position))
}

// importedElements returns a stored value as the elements of a package
// variable that other functions read: its origin kinds stay, so a map read
// or a discarded error keeps nil-flow's options for it, but nothing of the
// storing function's own does. Its parameters are not the reader's, and
// its positions may lie in another file, so parameter origins and bits are
// dropped and the other origins are marked as stored elsewhere, keeping
// their positions only to pair each with its discarded guard.
func importedElements(stored Value) Value {
	imported := Value{State: stored.State, kinds: stored.kinds &^ (1 << Parameter)}
	for _, origin := range stored.Origins {
		if origin.Kind == Parameter {
			continue
		}
		origin.Elsewhere = true
		imported.Origins = append(imported.Origins, origin)
	}
	return imported
}

// globalElementsResolver gives the deep state of a package variable's
// elements, for a resolver that knows it.
type globalElementsResolver interface {
	GlobalElements(global *ssa.Global) Value
}

// GlobalElements returns the deep state of one of this package's
// collection variables: MayNil when a function of the package stores a
// value that may be nil into its elements, and Unknown otherwise.
func (p *Package) GlobalElements(global *ssa.Global) Value {
	if state, found := p.globalElements[global]; found {
		return state
	}
	return Value{State: Unknown}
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
		// A nil literal that is nil-with-error only because it travels
		// beside a failing error stays nilable once stored: the store keeps
		// the nil whatever the caller does with the error.
		literal := stored.kinds & (1 << LiteralNil) != 0
		// Only a guard the rules before guard sets could have given, which
		// the storing function checks after the store, makes it Unknown; a
		// guard only the extended rules give keeps the nil.
		if _, _, onlyParameters := onlyParameterOrigins(stored);
			onlyParameters ||
				stored.State == NilWithError &&
					!literal &&
					singleUsualGuard(stored.Guards) {
			stored = Value{State: Unknown}
		} else if stored.State == NilWithError {
			stored = Value{State: MayNil}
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

// singleUsualGuard reports whether a guard set is one the rules before
// guard sets could have given: a single guard in its usual polarity that is
// not a bool result other than the last of its call, nor a bool Phi with
// such a result among its operands. Sets, inverted bools and other bool
// results exist only because of the extended rules.
func singleUsualGuard(guards guardSet) bool {
	if len(guards) != 1 || guards[0].inverted {
		return false
	}
	return usualBool(guards[0].value, make(map[ssa.Value]bool))
}

// usualBool reports whether a guard value is not a non-last bool result,
// looking through bool Phis.
func usualBool(value ssa.Value, seen map[ssa.Value]bool) bool {
	if seen[value] {
		return true
	}
	seen[value] = true
	switch typed := value.(type) {
	case *ssa.Extract:
		if !isBoolean(typed.Type()) {
			return true
		}
		tuple, isTuple := typed.Tuple.Type().(*types.Tuple)
		return !isTuple || typed.Index == tuple.Len() - 1
	case *ssa.Phi:
		for _, edge := range typed.Edges {
			if !usualBool(edge, seen) {
				return false
			}
		}
	}
	return true
}
