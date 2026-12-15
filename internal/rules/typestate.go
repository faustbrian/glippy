package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

const transitionDirective = "//glippy:transition"

type typestateRule struct{}

// NewTypestateRule constructs the typestate rule for phantom-state generic
// types and directive-marked per-state types.
func NewTypestateRule() Rule {
	return typestateRule{}
}

func (typestateRule) Metadata() Metadata {
	return Metadata{
		ID: "typestate",
		Summary: "reports reuse, discard, stray construction and pointers of typestate values",
		Documentation: "The typestate pattern encodes an object's state in its type, so a call that is wrong for the current state does not compile. In Go the state is a phantom type parameter, one that no field uses, of a generic struct such as Order[S any], and each transition is a function or method that takes the value in one state and returns it in another: func Pay(o Order[Pending], p Payment) (Order[Paid], error) and func Ship(o Order[Paid]) Order[Shipped]. Ship(pending) is then a compile error. Go has no moves, so four mistakes still compile, and this rule reports them. A value passed to a transition stays usable, so it can be read again or transitioned twice; any use of it on a path where every reaching state passed it to a transition is reported, except on the branch where the transition's error result is not nil, because a failed transition keeps the old state. A transition result that is discarded loses the new state. A composite literal of a state type, such as Order[Paid]{}, skips the transition; it is reported unless it is in a function of the type's package that is a transition, or that returns that state, alone or in a pointer, slice, array, map or channel, while no transition produces it, such as New returning Order[Pending]. A function literal takes the exemption of the declaration around it, and an empty literal returned beside a non-nil error is a placeholder, not a state. A pointer to a state value lets two holders see different states; taking the address of a state value, new of a state type, a parameter, result or local declared as a pointer to one, and storing such a pointer in a field are reported. Transitions are inferred: a function or method with a value input of a generic type T[A] and a result T[B], where A and B differ in a phantom parameter, is a transition when T has at least one. Separate per-state types, such as PendingOrder and PaidOrder, are covered by a //glippy:transition line in the doc comment of a same-package function or method; its input is a value receiver of a named type, else the first parameter that is a value of a named non-interface type, else a pointer receiver, and its non-error results of named types are the new states.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		ReadsImportSource: true,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"//glippy:transition is read from the package being analyzed; a directive-marked transition in another package is not known there, while inferred generic transitions are known in every package.",
			"Reuse is tracked for local variables and parameters only, as value-used-after-consume tracks them; a branch join of consumed and live states, an alias or an unknown helper stops tracking. Only an if condition comparing the transition's own error variable with nil restores the old state, and only when that transition is the if's init or an earlier statement of the same list; switch statements do not restore.",
			"A transition on the right of && or || in any expression, including an if or for condition, runs only on some paths, so it stops tracking a live value unless the left operand is the value's own nil guard, value == nil || or value != nil &&; a value already consumed stays consumed.",
			"Pointer fields declared in type declarations are not reported by themselves; the pointer is reported where it is taken or stored. Pointer receivers of the state type's own methods are not reported.",
			"Composite literals outside function bodies, such as package-level variables, are not checked.",
		},
		Examples: []Example{
			{
				Title: "Model each state as a type argument and each transition as a function",
				Incorrect: "type Order struct{ id string; paid, shipped bool }\n\nfunc (o *Order) Ship() error {\n\tif !o.paid { return errNotPaid }\n\to.shipped = true\n\treturn nil\n}",
				Correct: "type Pending struct{}\ntype Paid struct{}\ntype Shipped struct{}\n\ntype Order[S any] struct{ id string }\n\nfunc Pay(o Order[Pending], p Payment) (Order[Paid], error)\nfunc Ship(o Order[Paid]) Order[Shipped]",
			},
			{
				Title: "Use the value a transition returns, not its input",
				Incorrect: "paid, err := Pay(order, payment)\nif err != nil { return err }\nlog(order.ID())\nreturn Ship(paid)",
				Correct: "paid, err := Pay(order, payment)\nif err != nil { return err }\nlog(paid.ID())\nreturn Ship(paid)",
			},
		},
	}
}

func (typestateRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Body() == nil || ctx.Graph() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("typestate requires a complete control-flow context")
	}
	model := newTypestateModel(ctx)
	findings := make([]Finding, 0)
	add := func(node ast.Node, message string, related *ast.CallExpr) error {
		range_, err := ctx.Range(node)
		if err != nil {
			return err
		}
		finding := Finding{
			MessageKey: "typestate",
			Message: message,
			Range: range_,
			Help: "keep typestate values as values and move them only through their transitions",
		}
		if related != nil {
			relatedRange, relatedErr := ctx.Range(related)
			if relatedErr != nil {
				return relatedErr
			}
			finding.Related = []Related{
				{Range: relatedRange, Message: "transition here"},
			}
		}
		findings = append(findings, finding)
		return nil
	}
	objects, acquisitions, opened := consumableCandidates(ctx, model.stateType)
	analysis := runResourceUseAnalysis(
		ctx,
		objects,
		acquisitions,
		opened,
		&consumeSpec{
			consumes: model.consumes,
			observes: func(*ast.CallExpr, types.Object) bool {
				return false
			},
			restores: model.restores,
		},
	)
	if analysis.complete {
		for _, issue := range analysis.issues {
			message := fmt.Sprintf(
				"%q is used after a transition consumed it",
				issue.object.Name(),
			)
			if err := add(issue.use, message, issue.close); err != nil {
				return nil, err
			}
		}
	}
	for _, ignored := range collectIgnoredResults(ctx, model.requiresResult) {
		if err := add(
			ignored.call,
			"the new state this transition returns is discarded",
			nil,
		);
			err != nil {
			return nil, err
		}
	}
	for _, site := range model.misuses() {
		if err := add(site.node, site.message, nil); err != nil {
			return nil, err
		}
	}
	return findings, nil
}

type typestateTransition struct {
	// input is the consumed parameter index, or -1 for the receiver.
	input int
	results []int
}

type typestateDirectives struct {
	functions map[*types.Func]struct{}
	states map[*types.TypeName]struct{}
	produced map[*types.TypeName]struct{}
}

type typestateModel struct {
	ctx *ControlFlowContext
	directives typestateDirectives
	// errorBindings lists, per error variable, every assignment to it and
	// the inputs a transition in that assignment consumed.
	errorBindings map[types.Object][]typestateErrorBinding
	// dominators maps an if condition to the statements that run before it
	// on every path: its init and the earlier statements of its list.
	dominators map[ast.Expr]map[ast.Stmt]struct{}
	transitions map[*types.Func]typestateTransition
}

type typestateErrorBinding struct {
	position token.Pos
	statement ast.Stmt
	inputs []types.Object
}

func newTypestateModel(ctx *ControlFlowContext) *typestateModel {
	directives, _ := ctx.PackageSyntax().memoized(
		"typestate/directives",
		func() any {
			return collectTransitionDirectives(ctx.Info(), ctx.PackageSyntax())
		},
	).(typestateDirectives)
	model := &typestateModel{
		ctx: ctx,
		directives: directives,
		errorBindings: make(map[types.Object][]typestateErrorBinding),
		dominators: make(map[ast.Expr]map[ast.Stmt]struct{}),
		transitions: make(map[*types.Func]typestateTransition),
	}
	model.collectErrorBindings()
	return model
}

func collectTransitionDirectives(info *types.Info, syntax *PackageSyntax) typestateDirectives {
	result := typestateDirectives{
		functions: make(map[*types.Func]struct{}),
		states: make(map[*types.TypeName]struct{}),
		produced: make(map[*types.TypeName]struct{}),
	}
	for index := range syntax.Len() {
		for _, declaration := range syntax.At(index).Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function == nil || function.Doc == nil {
				continue
			}
			marked := false
			for _, comment := range function.Doc.List {
				marked = marked ||
					strings.TrimSpace(comment.Text) == transitionDirective
			}
			method, _ := info.Defs[function.Name].(*types.Func)
			if !marked || method == nil {
				continue
			}
			transition, valid := directiveTransition(method)
			if !valid {
				continue
			}
			result.functions[method] = struct{}{}
			signature := method.Signature()
			result.states[namedValue(
				transitionInput(signature, transition.input),
			).Obj()] = struct{}{}
			for _, index := range transition.results {
				state := namedValue(signature.Results().At(index).Type()).Obj()
				result.states[state] = struct{}{}
				result.produced[state] = struct{}{}
			}
		}
	}
	return result
}

// transitionInput returns the input's type, looking through a pointer
// receiver, which a value of the receiver type calls through its address.
func transitionInput(signature *types.Signature, input int) types.Type {
	if input >= 0 {
		return signature.Params().At(input).Type()
	}
	if pointer, ok := types.Unalias(signature.Recv().Type()).(*types.Pointer); ok {
		return pointer.Elem()
	}
	return signature.Recv().Type()
}

// namedValue returns the named type of a non-pointer value, or nil.
func namedValue(type_ types.Type) *types.Named {
	named, _ := types.Unalias(type_).(*types.Named)
	if named == nil || types.IsInterface(named) {
		return nil
	}
	return named
}

// directiveTransition takes as input a value receiver of a named type, else
// the first parameter that is a value of a named non-interface type, else a
// pointer receiver.
func directiveTransition(method *types.Func) (typestateTransition, bool) {
	signature := method.Signature()
	candidates := make([]int, 0, signature.Params().Len() + 2)
	pointerReceiver := false
	if signature.Recv() != nil {
		_, pointerReceiver = types.Unalias(signature.Recv().Type()).(*types.Pointer)
		if !pointerReceiver {
			candidates = append(candidates, -1)
		}
	}
	for index := range signature.Params().Len() {
		candidates = append(candidates, index)
	}
	if pointerReceiver {
		candidates = append(candidates, -1)
	}
	transition := typestateTransition{input: -2}
	for _, candidate := range candidates {
		if namedValue(transitionInput(signature, candidate)) != nil {
			transition.input = candidate
			break
		}
	}
	if transition.input == -2 {
		return typestateTransition{}, false
	}
	for index := range signature.Results().Len() {
		result := signature.Results().At(index).Type()
		if namedValue(result) != nil && !isErrorType(result) {
			transition.results = append(transition.results, index)
		}
	}
	return transition, len(transition.results) != 0
}

// genericTransition matches a value input T[A] and a result T[B] that differ
// in a phantom type parameter of T.
func genericTransition(method *types.Func) (typestateTransition, bool) {
	signature := method.Signature()
	inputs := make([]int, 0, signature.Params().Len() + 1)
	if signature.Recv() != nil {
		inputs = append(inputs, -1)
	}
	for index := range signature.Params().Len() {
		inputs = append(inputs, index)
	}
	for _, input := range inputs {
		named := namedValue(transitionInput(signature, input))
		if named == nil || named.TypeArgs().Len() == 0 {
			continue
		}
		transition := typestateTransition{input: input}
		for index := range signature.Results().Len() {
			result := namedValue(signature.Results().At(index).Type())
			if result != nil && phantomStateChange(named, result) {
				transition.results = append(transition.results, index)
			}
		}
		if len(transition.results) != 0 {
			return transition, true
		}
	}
	return typestateTransition{}, false
}

func phantomStateChange(from *types.Named, to *types.Named) bool {
	origin := from.Origin()
	if to.Origin() != origin || to.TypeArgs().Len() != from.TypeArgs().Len() {
		return false
	}
	structure, _ := origin.Underlying().(*types.Struct)
	if structure == nil {
		return false
	}
	for index := range from.TypeArgs().Len() {
		if !types.Identical(from.TypeArgs().At(index), to.TypeArgs().At(index)) &&
			phantomParameter(structure, origin.TypeParams().At(index)) {
			return true
		}
	}
	return false
}

// phantomParameter reports whether no field type of the struct mentions
// the parameter.
func phantomParameter(structure *types.Struct, parameter *types.TypeParam) bool {
	for index := range structure.NumFields() {
		if mentionsParameter(structure.Field(index).Type(), parameter, 0) {
			return false
		}
	}
	return true
}

func mentionsParameter(type_ types.Type, parameter *types.TypeParam, depth int) bool {
	if depth > 32 {
		return true
	}
	next := func(inner types.Type) bool {
		return mentionsParameter(inner, parameter, depth + 1)
	}
	switch type_ := types.Unalias(type_).(type) {
	case *types.TypeParam:
		return type_ == parameter
	case *types.Map:
		return next(type_.Key()) || next(type_.Elem())
	case interface {
		Elem() types.Type
	}:
		return next(type_.Elem())
	case *types.Named:
		for index := range type_.TypeArgs().Len() {
			if next(type_.TypeArgs().At(index)) {
				return true
			}
		}
	case *types.Struct:
		return !phantomParameter(type_, parameter)
	case *types.Interface:
		for index := range type_.NumExplicitMethods() {
			if next(type_.ExplicitMethod(index).Type()) {
				return true
			}
		}
		for index := range type_.NumEmbeddeds() {
			if next(type_.EmbeddedType(index)) {
				return true
			}
		}
	case *types.Union:
		for index := range type_.Len() {
			if next(type_.Term(index).Type()) {
				return true
			}
		}
	case *types.Signature:
		for _, tuple := range []*types.Tuple{type_.Params(), type_.Results()} {
			for index := range tuple.Len() {
				if next(tuple.At(index).Type()) {
					return true
				}
			}
		}
	}
	return false
}

func (m *typestateModel) transition(method *types.Func) (typestateTransition, bool) {
	if method == nil {
		return typestateTransition{}, false
	}
	method = method.Origin()
	if known, found := m.transitions[method]; found {
		return known, known.results != nil
	}
	transition, ok := genericTransition(method)
	if _, marked := m.directives.functions[method]; marked {
		transition, ok = directiveTransition(method)
	}
	if !ok {
		transition = typestateTransition{}
	}
	m.transitions[method] = transition
	return transition, ok
}

func (m *typestateModel) callTransition(call *ast.CallExpr) (typestateTransition, bool) {
	return m.transition(typeutil.StaticCallee(m.ctx.Info(), call))
}

// typestateOrigin lists the states that transitions of one generic type
// produce and the phantom parameter positions that carry the state.
type typestateOrigin struct {
	produced []*types.Named
	phantom []int
}

// stateOrigin returns the transitions' results of a generic origin type found
// among its methods and its package's functions, or nil when it has none.
func (m *typestateModel) stateOrigin(origin *types.Named) *typestateOrigin {
	found, _ := m.ctx.PackageSyntax().memoized(
		"typestate/origin/" + types.TypeString(origin, nil),
		func() any {
			functions := make([]*types.Func, 0, origin.NumMethods())
			for index := range origin.NumMethods() {
				functions = append(functions, origin.Method(index))
			}
			package_ := origin.Obj().Pkg()
			for _, name := range package_.Scope().Names() {
				if function, ok := package_.Scope().Lookup(name).(*types.Func); ok {
					functions = append(functions, function)
				}
			}
			var result *typestateOrigin
			for _, function := range functions {
				transition, ok := genericTransition(function)
				signature := function.Signature()
				if !ok ||
					namedValue(
						transitionInput(signature, transition.input),
					).Origin() !=
						origin {
					continue
				}
				if result == nil {
					result = &typestateOrigin{}
					structure, _ := origin.Underlying().(*types.Struct)
					for index := range origin.TypeParams().Len() {
						if phantomParameter(
							structure,
							origin.TypeParams().At(index),
						) {
							result.phantom = append(
								result.phantom,
								index,
							)
						}
					}
				}
				for _, index := range transition.results {
					result.produced = append(
						result.produced,
						namedValue(signature.Results().At(index).Type()),
					)
				}
			}
			return result
		},
	).(*typestateOrigin)
	return found
}

func (m *typestateModel) stateType(type_ types.Type) bool {
	named := namedValue(type_)
	if named == nil || named.Obj().Pkg() == nil {
		return false
	}
	if _, marked := m.directives.states[named.Origin().Obj()]; marked {
		return true
	}
	return named.TypeArgs().Len() != 0 && m.stateOrigin(named.Origin()) != nil
}

func (m *typestateModel) consumes(call *ast.CallExpr, object types.Object) bool {
	transition, ok := m.callTransition(call)
	if !ok {
		return false
	}
	if transition.input < 0 {
		selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		return selector != nil && directObject(m.ctx.Info(), selector.X) == object
	}
	return transition.input < len(call.Args) &&
		directObject(m.ctx.Info(), call.Args[transition.input]) == object
}

func (m *typestateModel) requiresResult(call *ast.CallExpr, index int) bool {
	transition, ok := m.callTransition(call)
	if !ok {
		return false
	}
	for _, result := range transition.results {
		if result == index {
			return true
		}
	}
	return false
}

// collectErrorBindings records every assignment to an error variable, with
// the local input when the assigned call is a transition whose last result
// is that error.
func (m *typestateModel) collectErrorBindings() {
	info := m.ctx.Info()
	bind := func(statement ast.Stmt, targets []ast.Expr, values []ast.Expr) {
		for index, target := range targets {
			errorObject := directObject(info, target)
			if errorObject == nil || !isErrorType(errorObject.Type()) {
				continue
			}
			binding := typestateErrorBinding{
				position: target.Pos(),
				statement: statement,
			}
			call, _ := ast.Unparen(values[0]).(*ast.CallExpr)
			transition, ok := typestateTransition{}, false
			if call != nil {
				transition, ok = m.callTransition(call)
			}
			if len(values) == 1 && ok && index == len(targets) - 1 {
				var input ast.Expr
				if transition.input < 0 {
					if selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr);
						selector != nil {
						input = selector.X
					}
				} else if transition.input < len(call.Args) {
					input = call.Args[transition.input]
				}
				if inputObject := directObject(info, input); inputObject != nil {
					binding.inputs = append(binding.inputs, inputObject)
				}
			}
			m.errorBindings[errorObject] = append(m.errorBindings[errorObject], binding)
		}
	}
	dominate := func(list []ast.Stmt) {
		for index, statement := range list {
			branch, ok := statement.(*ast.IfStmt)
			if !ok {
				continue
			}
			before := make(map[ast.Stmt]struct{}, index + 1)
			for _, earlier := range list[:index] {
				before[earlier] = struct{}{}
			}
			if branch.Init != nil {
				before[branch.Init] = struct{}{}
			}
			m.dominators[branch.Cond] = before
		}
	}
	ast.Inspect(
		m.ctx.Body(),
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.BlockStmt:
				dominate(node.List)
			case *ast.CaseClause:
				dominate(node.Body)
			case *ast.CommClause:
				dominate(node.Body)
			case *ast.AssignStmt:
				bind(node, node.Lhs, node.Rhs)
			case *ast.DeclStmt:
				for _, spec := range node.Decl.(*ast.GenDecl).Specs {
					value, ok := spec.(*ast.ValueSpec)
					if !ok || len(value.Values) == 0 {
						continue
					}
					targets := make([]ast.Expr, len(value.Names))
					for index, name := range value.Names {
						targets[index] = name
					}
					bind(node, targets, value.Values)
				}
			}
			return true
		},
	)
}

// restores reports the branch of an if statement where the error of the
// transition that last assigned the compared variable is not nil. That
// assignment must run before the condition on every path: the if's init or
// an earlier statement of the same list.
func (m *typestateModel) restores(cond ast.Expr, object types.Object, whenTrue bool) bool {
	comparison, _ := ast.Unparen(cond).(*ast.BinaryExpr)
	if comparison == nil ||
		(comparison.Op == token.NEQ) != whenTrue ||
		comparison.Op != token.NEQ && comparison.Op != token.EQL {
		return false
	}
	info := m.ctx.Info()
	errorSide := comparison.X
	if isNilIdentifier(info, errorSide) {
		errorSide = comparison.Y
	} else if !isNilIdentifier(info, comparison.Y) {
		return false
	}
	var latest *typestateErrorBinding
	bindings := m.errorBindings[directObject(info, errorSide)]
	for index := range bindings {
		if bindings[index].position < cond.Pos() &&
			(latest == nil || bindings[index].position > latest.position) {
			latest = &bindings[index]
		}
	}
	if latest == nil {
		return false
	}
	if _, dominates := m.dominators[cond][latest.statement]; !dominates {
		return false
	}
	for _, input := range latest.inputs {
		if input == object {
			return true
		}
	}
	return false
}
