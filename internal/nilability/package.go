package nilability

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Default limits from the design note, to be adjusted by measurement.
const (
	DefaultMaxInstructions = 20000
	DefaultMaxPasses = 64
)

// Declared is what a project contract or library model declares for one
// function, already merged with contracts ahead of models. An index it does
// not name is left to the next source.
type Declared struct {
	Results map[int]Result
	// Params holds parameter entries by index, with -1 for the receiver.
	Params map[int]Param
	NoReturn bool
	// WritesNothing states that the function writes no memory its caller
	// can reach.
	WritesNothing bool
	ReturnsOnlyIf []Condition
	TrueOnlyIf []Condition
	NilErrorOnlyIf []Condition
	AssumesOnlyIf []Condition
	// Besides lists results not nil beside a named sentinel error.
	Besides []Beside
	// MayLeaveNil lists parameters whose pointee the call may leave nil.
	MayLeaveNil []int
}

// apply replaces the entries the declaration names in base.
func (d Declared) apply(base Summary) Summary {
	// A declared fill outranks an inferred may-leave-nil, which the
	// on-error list marks, as a wrapper whose contract says it never stores
	// null does; a declared may-leave-nil stays (DEVELOP-7796).
	inferred := base.MayLeaveNilOnError
	filled := func(param int) bool {
		if !slices.Contains(inferred, param) {
			return false
		}
		for _, condition := range slices.Concat(d.NilErrorOnlyIf, d.TrueOnlyIf) {
			if condition.Param == param && condition.Holds == ConditionPointeeNonNil {
				return true
			}
		}
		return false
	}
	summary := Summary{
		Results: append([]Result(nil), base.Results...),
		Receiver: base.Receiver,
		Params: append([]Param(nil), base.Params...),
		NoReturn: base.NoReturn || d.NoReturn,
		WritesNothing: d.WritesNothing,
		ReturnsOnlyIf: append(base.ReturnsOnlyIf, d.ReturnsOnlyIf...),
		TrueOnlyIf: append(base.TrueOnlyIf, d.TrueOnlyIf...),
		FalseOnlyIf: base.FalseOnlyIf,
		NilErrorOnlyIf: append(base.NilErrorOnlyIf, d.NilErrorOnlyIf...),
		AssumesOnlyIf: append(base.AssumesOnlyIf, d.AssumesOnlyIf...),
		Besides: mergeBesides(d.Besides, base.Besides),
		MayLeaveNil: mergeIndices(
			slices.DeleteFunc(slices.Clone(base.MayLeaveNil), filled),
			d.MayLeaveNil,
		),
		// A declared entry is never on-error, so a later declaration does not
		// take it for an inferred one.
		MayLeaveNilOnError: slices.DeleteFunc(
			slices.Clone(base.MayLeaveNilOnError),
			func(param int) bool {
				return filled(param) || slices.Contains(d.MayLeaveNil, param)
			},
		),
	}
	if base.Shapes != nil {
		summary.Shapes = append([]Shape(nil), base.Shapes...)
	}
	summary.FieldDemands = base.FieldDemands
	summary.FieldEffects = base.FieldEffects
	summary.CompleteEffects = base.CompleteEffects
	summary.ResultAliases = base.ResultAliases
	// A result no return reached stays so, which keeps a cycle through
	// the function a fixed point, unless the declaration names it.
	summary.unreached = base.unreached
	for index, result := range d.Results {
		if index >= 0 && index < len(summary.Results) {
			result.Reason = DeclaredByModel
			summary.Results[index] = result
			if bit, fits := guardBit(index); fits {
				summary.unreached &^= bit
			}
			// A declared result's fields are the declaration's business.
			if summary.Shapes != nil {
				summary.Shapes[index] = nil
			}
			summary.ResultAliases = slices.DeleteFunc(
				slices.Clone(summary.ResultAliases),
				func(alias ResultAlias) bool {
					return alias.Result == index
				},
			)
		}
	}
	for index, param := range d.Params {
		param.Reason = DeclaredByModel
		// A declaration says nothing about the parameter's elements, so
		// the inferred element demand stays.
		elements := Demands(0).With(SinkElements)
		switch {
		case index == -1:
			param.Demands |= summary.Receiver.Demands & elements
			summary.Receiver = param
		case index >= 0 && index < len(summary.Params):
			param.Demands |= summary.Params[index].Demands & elements
			summary.Params[index] = param
		}
	}
	return summary
}

// Config supplies what the engine does not infer from the package itself.
type Config struct {
	// Dependency returns the summary of a function outside the package, from
	// its package's facts. Nil means no dependency is summarized.
	Dependency func(*types.Func) (Summary, bool)
	// Declared returns what a project contract or library model declares
	// for a function. Nil means nothing is declared.
	Declared func(*types.Func) (Declared, bool)
	// DependencyGlobal returns the state a package variable of another
	// package has after that package's initialization, from its facts:
	// NonNil or MayNil, and whether one is known. Nil means no dependency
	// variable is known.
	DependencyGlobal func(*types.Var) (State, bool)
	// WrittenElsewhere reports whether another loaded package stores into
	// a variable of this package or takes its address, as main setting a
	// library's default. What this package stores then says nothing about
	// what its readers see, so the variable reads as Unknown here too, as
	// it does in the packages that read it (DEVELOP-7439). Nil means no
	// other package is known to write one.
	WrittenElsewhere func(*types.Var) bool
	// DeclaredField returns the state a project contract declares for a
	// struct field, MayNil for nilable and NonNil for non-nil, and whether
	// one is declared. Nil means no field is declared (DEVELOP-7093).
	DeclaredField func(*types.Var) (State, bool)
	// BuildVariant reports whether a function is defined in a
	// build-variant or cgo file, and whether its summary is withheld from
	// callers. Another target may build a sibling with a different
	// contract, so a variant exports no fact, and a withheld one leaves
	// callers only the convention its signature gives and what is
	// declared. Nil marks nothing.
	BuildVariant func(*types.Func) (variant bool, withheld bool)
	// BuildVariantFile reports whether a file is build-constrained,
	// GOOS/GOARCH-suffixed or cgo; nil is no file. A package variable
	// declared in one, or stored into by code in one, may have another
	// state on another target, so it keeps only a non-nil state. Nil
	// marks nothing.
	BuildVariantFile func(*token.File) bool
	// MaxInstructions and MaxPasses default to the design note's limits.
	MaxInstructions int
	MaxPasses int
}

// Statistics counts the functions the engine did not analyze.
type Statistics struct {
	// TooLarge counts functions over the instruction limit.
	TooLarge int
	// NotSettled counts functions in call-graph components that did not
	// settle within the pass limit.
	NotSettled int
}

// Package holds the solved summaries of one SSA package and the analyses
// of its functions, computed once and shared by every rule. It is not safe
// for concurrent use: Function caches analyses as it makes them.
type Package struct {
	config Config
	pkg *ssa.Package
	functions []*ssa.Function
	summaries map[*ssa.Function]Summary
	analyses map[*ssa.Function]*analyzed
	// skipped holds the functions over a limit, which are not analyzed.
	skipped map[*ssa.Function]bool
	statistics Statistics
	// sentinels holds the package's distinct sentinel errors, computed on
	// first use (DEVELOP-7123).
	sentinels map[*ssa.Global]bool
	// globals holds the state of each package variable of this package,
	// computed after the summaries are solved (see globals.go).
	globals map[*ssa.Global]Value
	// usedGlobals holds the package variables the package stores, loads or
	// otherwise uses.
	usedGlobals map[*ssa.Global]bool
	// declaredFields remembers what DeclaredField answered for each field.
	declaredFields map[*types.Var]declaredField
	// globalElements holds the deep state of each package variable of
	// this package that is a collection: the join of the nilable values
	// its functions store into its elements.
	globalElements map[*ssa.Global]Value
	// globalReaders holds the functions that read a package variable whose
	// state is nil or non-nil, and readersOf the readers of each variable.
	globalReaders map[*ssa.Function]bool
	readersOf map[*ssa.Global][]*ssa.Function
	// foreignWritten holds the variables of other packages this package
	// stores into or takes the address of, whose dependency facts it
	// does not trust.
	foreignWritten map[*ssa.Global]bool
}

// NewPackage solves the summaries of every function of pkg: the static call
// graph's strongly connected components are visited callees first, and
// each component is iterated from Bottom until no summary changes.
func NewPackage(pkg *ssa.Package, config Config) *Package {
	if config.MaxInstructions <= 0 {
		config.MaxInstructions = DefaultMaxInstructions
	}
	if config.MaxPasses <= 0 {
		config.MaxPasses = DefaultMaxPasses
	}
	p := &Package{
		config: config,
		pkg: pkg,
		functions: packageFunctions(pkg),
		summaries: make(map[*ssa.Function]Summary),
		analyses: make(map[*ssa.Function]*analyzed),
		skipped: make(map[*ssa.Function]bool),
	}
	p.foreignWritten = p.writtenForeignGlobals()
	components := p.components()
	for _, component := range components {
		p.solve(component)
	}
	p.solveWithGlobals(components)
	return p
}

// Statistics returns what the engine skipped.
func (p *Package) Statistics() Statistics {
	return p.statistics
}

// Function returns the analysis of one function of the package, under the
// solved summaries.
func (p *Package) Function(function *ssa.Function) Function {
	if origin := function.Origin(); origin != nil {
		function = origin
	}
	if result, found := p.analyses[function]; found {
		return result
	}
	if p.skipped[function] {
		// Every value of a function over a limit is Unknown.
		return &analyzed{flow: &flow{function: function, exceeded: true}}
	}
	result := analyze(function, p)
	p.analyses[function] = result
	return result
}

// Summary returns a function's summary after contract and model precedence,
// and reports whether one exists: a solved summary for a function of this
// package, a dependency fact, a declaration, or the convention for error-
// and ok-returning functions.
func (p *Package) Summary(function *types.Func) (Summary, bool) {
	if function == nil {
		return Summary{}, false
	}
	if origin := function.Origin(); origin != nil {
		function = origin
	}
	var base Summary
	found := false
	if _, withheld := p.variant(function); !withheld {
		if local := p.pkg.Prog.FuncValue(function);
			local != nil && local.Pkg == p.pkg && local.Blocks != nil {
			base, found = p.summaries[local]
		}
		if !found && p.config.Dependency != nil {
			base, found = p.config.Dependency(function)
		}
	}
	if !found {
		base, found = convention(function)
	}
	if p.config.Declared != nil {
		if declared, declares := p.config.Declared(function); declares {
			if !found {
				base = unknownSummary(function.Type().(*types.Signature))
			}
			return declared.apply(base), true
		}
	}
	return base, found
}

// Resolve implements Resolver for analyses within the package.
func (p *Package) Resolve(call *ssa.CallCommon) (Callee, bool) {
	if call.IsInvoke() {
		// A method of a build variant is not devirtualized: no reference
		// names it, so its use cannot be classified.
		if method := p.devirtualize(call); method != nil && !p.variantMethod(method) {
			callee, found := p.resolveFunction(method)
			// The call passes the interface value, not the concrete
			// receiver inside it, so the method's receiver entries do not
			// apply; and what a model or contract declares for the
			// interface method, such as a Fatal that never returns, still
			// holds.
			callee.Summary = withoutReceiver(callee.Summary)
			if p.config.Declared != nil {
				if declared, isDeclared := p.config.Declared(call.Method);
					isDeclared {
					if !found {
						callee.Summary = unknownSummary(call.Signature())
					}
					callee.Summary, found = declared.apply(callee.Summary), true
				}
			}
			return callee, found
		}
		summary, found := p.Summary(call.Method)
		return Callee{Summary: summary, Object: call.Method}, found
	}
	return p.resolveFunction(call.StaticCallee())
}

// devirtualize returns the method an interface call runs when the
// interface value is built from a concrete value at the call, through
// interface conversions, as `var v I = &A{}; v.m()` does.
func (p *Package) devirtualize(call *ssa.CallCommon) *ssa.Function {
	value := call.Value
	for {
		converted, isConversion := value.(*ssa.ChangeInterface)
		if !isConversion {
			break
		}
		value = converted.X
	}
	made, isMade := value.(*ssa.MakeInterface)
	if !isMade || p.pkg == nil {
		return nil
	}
	program := p.pkg.Prog
	selection := program.MethodSets.MethodSet(made.X.Type()).Lookup(
		call.Method.Pkg(),
		call.Method.Name(),
	)
	if selection == nil {
		return nil
	}
	return program.MethodValue(selection)
}

// withoutReceiver drops a summary's receiver entries: its demand, the
// receiver as a parameter results depend on, and its conditions.
func withoutReceiver(summary Summary) Summary {
	summary.Receiver = Param{}
	summary.FieldDemands = slices.DeleteFunc(
		slices.Clone(summary.FieldDemands),
		func(demand FieldDemand) bool {
			return demand.Param == -1
		},
	)
	summary.FieldEffects = slices.DeleteFunc(
		slices.Clone(summary.FieldEffects),
		func(effect FieldEffect) bool {
			return effect.Param == -1
		},
	)
	summary.ResultAliases = slices.DeleteFunc(
		slices.Clone(summary.ResultAliases),
		func(alias ResultAlias) bool {
			return alias.Param == -1
		},
	)
	notReceiver := func(param int) bool {
		return param == -1
	}
	summary.MayLeaveNil = slices.DeleteFunc(slices.Clone(summary.MayLeaveNil), notReceiver)
	summary.MayLeaveNilOnError = slices.DeleteFunc(
		slices.Clone(summary.MayLeaveNilOnError),
		notReceiver,
	)
	receiverBit, _ := paramBit(-1)
	summary.CompleteEffects &^= receiverBit
	results := make([]Result, len(summary.Results))
	for index, result := range summary.Results {
		if result.Params & receiverBit != 0 {
			result = Result{State: ResultUnknown}
		}
		results[index] = result
	}
	summary.Results = results
	// A field effect's value from the receiver is unknown too, as such a
	// result is (DEVELOP-7337). FieldEffects is a clone by now.
	for index, effect := range summary.FieldEffects {
		if effect.Result.Params & receiverBit != 0 {
			summary.FieldEffects[index].Result = Result{State: ResultUnknown}
		}
	}
	drop := func(conditions []Condition) []Condition {
		kept := make([]Condition, 0, len(conditions))
		for _, condition := range conditions {
			if condition.Param != -1 &&
				!(condition.Conditional && condition.WhenNonNil == -1) {
				kept = append(kept, condition)
			}
		}
		return kept
	}
	summary.ReturnsOnlyIf = drop(summary.ReturnsOnlyIf)
	summary.TrueOnlyIf = drop(summary.TrueOnlyIf)
	summary.FalseOnlyIf = drop(summary.FalseOnlyIf)
	summary.NilErrorOnlyIf = drop(summary.NilErrorOnlyIf)
	summary.AssumesOnlyIf = drop(summary.AssumesOnlyIf)
	summary.Shapes = nil
	return summary
}

// resolveFunction resolves a function value a call runs.
func (p *Package) resolveFunction(callee *ssa.Function) (Callee, bool) {
	if callee == nil {
		return Callee{}, false
	}
	if origin := callee.Origin(); origin != nil {
		callee = origin
	}
	object, _ := callee.Object().(*types.Func)
	if object == nil {
		// An anonymous function of this package.
		summary, found := p.summaries[callee]
		return Callee{Summary: summary}, found
	}
	summary, found := p.Summary(object)
	return Callee{Summary: summary, Object: object}, found
}

// variantMethod reports whether a devirtualized method is a build
// variant.
func (p *Package) variantMethod(method *ssa.Function) bool {
	// A method without an object is synthetic and cannot be classified.
	object, _ := method.Object().(*types.Func)
	if object == nil {
		return true
	}
	variant, _ := p.variant(object.Origin())
	return variant
}

// variant reports whether function is a build variant and whether its
// summary is withheld.
func (p *Package) variant(function *types.Func) (variant bool, withheld bool) {
	if p.config.BuildVariant == nil {
		return false, false
	}
	return p.config.BuildVariant(function)
}

// Export is one fact a package exports: the summary of an exported function
// or method, after contract and model precedence.
type Export struct {
	Object *types.Func
	Fact FunctionNilability
}

// Export lists the facts of the package's exported functions and methods,
// including methods with exported names on unexported types, since a value
// of such a type can escape. Other functions are only called from inside
// the package and need no fact.
func (p *Package) Export() ([]Export, error) {
	exports := make([]Export, 0)
	for _, function := range p.functions {
		object, isFunc := function.Object().(*types.Func)
		if !isFunc || !object.Exported() || function.Parent() != nil {
			continue
		}
		if variant, _ := p.variant(object); variant {
			continue
		}
		summary, _ := p.Summary(object)
		fact, err := NewFact(summary)
		if err != nil {
			return nil, fmt.Errorf("nilability fact of %s: %w", object.FullName(), err)
		}
		exports = append(exports, Export{Object: object, Fact: fact})
	}
	return exports, nil
}

// ExportedGlobalIdentities lists the identities of the package's exported
// variables, by the given naming, whether or not their state is known.
func (p *Package) ExportedGlobalIdentities(name func(*types.Var) (string, bool)) []string {
	identities := make([]string, 0)
	for _, member := range p.pkg.Members {
		global, isGlobal := member.(*ssa.Global)
		if !isGlobal {
			continue
		}
		variable, isVar := global.Object().(*types.Var)
		if !isVar || !variable.Exported() {
			continue
		}
		if identity, named := name(variable); named {
			identities = append(identities, identity)
		}
	}
	return identities
}

// ExportedGlobalStates returns the state of each of the package's exported
// variables that is NonNil or MayNil, as solveGlobals joins what the package
// stores into it, so dependent packages read it: an error sentinel is
// non-nil, and a variable the package never sets, or stores a value that
// may be nil into, may be nil (DEVELOP-7150). A variable set only outside
// initialization with values that are not nil is Unknown and left out.
func (p *Package) ExportedGlobalStates() map[*types.Var]State {
	states := make(map[*types.Var]State)
	for _, member := range p.pkg.Members {
		global, isGlobal := member.(*ssa.Global)
		if !isGlobal {
			continue
		}
		variable, isVar := global.Object().(*types.Var)
		if !isVar || !variable.Exported() {
			continue
		}
		state, solved := p.globals[global]
		if !solved && !p.usedGlobals[global] {
			// Nothing in the package touches it, so it keeps its zero
			// value unless another package sets it, as for p.globals.
			state = p.zeroGlobalState(global)
		}
		if state.State != NonNil && p.variantDeclared(global) {
			continue
		}
		switch state.State {
		case NonNil, MayNil:
			states[variable] = state.State
		}
	}
	return states
}

// zeroGlobalState is the state of a package variable the package never
// uses: MayNil for a nil-capable variable that is not a function, which is
// left Unknown as solveGlobals leaves it, and Unknown otherwise.
func (p *Package) zeroGlobalState(global *ssa.Global) Value {
	element := derefType(global.Type())
	if _, isFunction := element.Underlying().(*types.Signature);
		isFunction || !nilCapable(element) {
		return Value{State: Unknown}
	}
	return Value{State: MayNil}
}

// distinctSentinels returns the package variables that hold their own
// errors.New value, computed once.
func (p *Package) distinctSentinels() map[*ssa.Global]bool {
	if p.sentinels == nil {
		p.sentinels = distinctSentinels(p.pkg, p.functions)
	}
	return p.sentinels
}

// mergeIndices returns the sorted union of two index lists, as an
// interface method's declaration adds to the concrete method's.
func mergeIndices(left, right []int) []int {
	if len(left) == 0 {
		return right
	}
	if len(right) == 0 {
		return left
	}
	merged := slices.Concat(left, right)
	slices.Sort(merged)
	return slices.Compact(merged)
}
