package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"

	"golang.org/x/tools/go/cfg"
)

const maxTrackedFunctionResources = 4096

type resourceUsedAfterCloseRule struct{}

type resourceUseState uint8

const (
	resourceUseUntracked resourceUseState = 1 << iota
	resourceUseOpen
	resourceUseClosed
	resourceUseUnknown
)

type resourceUseFlowState struct {
	values map[types.Object]resourceUseState
	// links pairs objects that hold the same resources on every reaching
	// path, such as a receiver and the copy a receiver-copy method returned.
	links map[types.Object]map[types.Object]struct{}
}

type resourceUseIssue struct {
	object types.Object
	call *ast.CallExpr
	use ast.Node
	close *ast.CallExpr
}

type resourceUseAnalysis struct {
	complete bool
	issues []resourceUseIssue
}

type resourceUseBuilder struct {
	ctx *ControlFlowContext
	objects []types.Object
	acquisitions map[ast.Node]map[types.Object]struct{}
	closeCalls map[types.Object][]*ast.CallExpr
	issues map[token.Pos]resourceUseIssue
	record bool
	consume *consumeSpec
	// copies maps each acquisition node to the receiver-copy results it
	// assigns and the tracked receivers they copy.
	copies map[ast.Node]map[types.Object]types.Object
	// copyCalls holds those receiver-copy calls, which leave the receiver
	// unchanged.
	copyCalls map[*ast.CallExpr]types.Object
	// aliases holds, for each object in a copy pair, every object it may
	// share resources with, so a related close may come from any of them.
	aliases map[types.Object][]types.Object
}

// consumeSpec turns the closed-resource state machine into a use-after-consume
// check. consumes reports a call that ends the value's life, and every later
// reference to the value is a use unless observes accepts the method call.
type consumeSpec struct {
	consumes func(*ast.CallExpr, types.Object) bool
	observes func(*ast.CallExpr, types.Object) bool
	// reopens, when set, reports a call that makes a consumed value usable
	// again, so tracking stops.
	reopens func(*ast.CallExpr, types.Object) bool
	// restores, when set, reports that the branch of cond taken when it
	// evaluates to whenTrue leaves object unconsumed, such as the error
	// branch of a call that fails without consuming its input.
	restores func(cond ast.Expr, object types.Object, whenTrue bool) bool
}

type resourceCallKind uint8

const (
	resourceCallClose resourceCallKind = iota
	// resourceCallMaybeClose is a close on the right of && or ||, which
	// runs only on some paths.
	resourceCallMaybeClose
	resourceCallOperation
	resourceCallUnknown
)

type resourceCallEffect struct {
	kind resourceCallKind
	call *ast.CallExpr
	// operation marks an unknown call of an operation-named method, which
	// is still an operation on a closed value.
	operation bool
}

var closedResourceOperationNames = map[string]struct{}{
	"Accept": {},
	"Chdir": {},
	"Chmod": {},
	"Chown": {},
	"Fd": {},
	"Flush": {},
	"Read": {},
	"ReadAt": {},
	"ReadByte": {},
	"ReadDir": {},
	"ReadFrom": {},
	"ReadRune": {},
	"Readdir": {},
	"Readdirnames": {},
	"Seek": {},
	"SetDeadline": {},
	"SetReadDeadline": {},
	"SetWriteDeadline": {},
	"Stat": {},
	"Sync": {},
	"Truncate": {},
	"Write": {},
	"WriteAt": {},
	"WriteByte": {},
	"WriteRune": {},
	"WriteString": {},
	"WriteTo": {},
}

// NewResourceUsedAfterCloseRule constructs the local closed-resource use rule.
func NewResourceUsedAfterCloseRule() Rule {
	return resourceUsedAfterCloseRule{}
}

func (resourceUsedAfterCloseRule) Metadata() Metadata {
	return Metadata{
		ID: "resource-used-after-close",
		Summary: "detects direct operations on definitely closed local resources",
		Documentation: "Calling an operational method after a resource has definitely been closed usually returns a closed-handle error, loses work, or panics. The rule follows locally acquired Close() error values through the shared control-flow graph, consumes proven parameter and receiver close effects, and reports only when every reaching state is closed.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetNursery},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety, CategorySuspicious},
		KnownLimitations: []string{
			"Taking the value's address, as in reopen(&value), makes its state unknown afterwards, since the callee may replace it through the pointer.",
			"The initial contract tracks direct local call results whose static type has Close() error and a curated set of I/O, file, deadline, synchronization, and accept operations.",
			"An exact selected-module Close() error method whose complete body only returns a field reached directly from its receiver is treated as a no-op closer. Returning nil or another expression, mutation, calls, additional statements, unavailable source, and package-variant disagreement retain ordinary tracking.",
			"An open/closed branch join, alias, escape, asynchronous close, unknown helper, reassignment, reinitializer, observer, or arbitrary method becomes unknown instead of producing a speculative finding.",
			"A local copy returned by a receiver-copy method, one whose body proves the copy holds exactly its receiver's resources, shares closed state with that receiver, so closing either one closes both, including copies of copies. The link holds only while both variables keep those values on every reaching path; reassignment, escape, or unknown state on either side ends it. A copy or receiver that the function writes through a field, index or dereference, increments, decrements, assigns from a range clause, takes the address of, or refers to from a closure stays independent, as does a copy of a receiver with no proven state; a discarded copy leaves its receiver unknown, and a copy that rebinds its own receiver starts open. A Close that consults a basic field the copy method sets, such as a handle or a closed flag, is not distinguished, so a copy whose Close releases only its own handle can be misread as closing its receiver.",
			"A CFG node containing multiple tracked calls becomes unknown because AST preorder does not by itself prove Go evaluation order for every nested call shape.",
			"A statically resolved helper parameter or direct method receiver with a proven close effect establishes closed state; every other helper use becomes unknown because ownership borrowing does not prove resource state preservation.",
			"Receiver effects require a direct method selection; dynamic dispatch and promoted methods on an outer receiver remain unknown.",
			"A Close, or a call whose parameter or receiver summary closes the resource, on the right of && or || in any expression, including an if or for condition, as in _ = flag && f.Close() == nil, runs only on some paths, so it makes an open resource unknown and a later operation is not reported, even in an if body that runs only after the Close, unless the left operand is the resource's own nil guard, value == nil || or value != nil &&. A resource already closed stays closed, and such a Close is never named as the related close.",
			"Deferred close calls do not close the resource at registration time and therefore do not affect later statements in the same function. A deferred call likewise runs a method value passed straight to it only at return, so passing a reopening method value to it leaves the value closed until then, while a call nested in the deferred call's arguments runs at the defer statement and may reopen it. Such a nested call, or an immediately invoked function literal there, is judged at the defer statement as an immediate call is, so one given the address of the resource, a literal that refers to it, or a helper given the resource with no proven effect becomes unknown.",
			"The rule remains in nursery because a conventional Close method does not standardize every concrete resource's post-close behavior, and intentional closed-state contract tests are indistinguishable from defective uses without stronger semantic evidence.",
		},
		Examples: []Example{
			{
				Title: "Do not read a file after closing it",
				Incorrect: "file, err := os.Open(path)\nif err != nil { return err }\nfile.Close()\n_, err = file.Read(buffer)",
				Correct: "file, err := os.Open(path)\nif err != nil { return err }\n_, err = file.Read(buffer)\nfile.Close()",
			},
		},
	}
}

func (resourceUsedAfterCloseRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Body() == nil || ctx.Graph() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"resource-used-after-close requires a complete control-flow context",
		)
	}
	analysis := resourceUseAnalysisFor(ctx)
	if analysis == nil || !analysis.complete {
		return nil, nil
	}
	findings := make([]Finding, 0, len(analysis.issues))
	for _, issue := range analysis.issues {
		range_, err := ctx.Range(issue.call)
		if err != nil {
			return nil, err
		}
		method := resourceMethodName(ctx.Info(), issue.call, issue.object)
		finding := Finding{
			MessageKey: "resource-used-after-close",
			Message: fmt.Sprintf(
				"resource %q is used by %s after it is closed",
				issue.object.Name(),
				method,
			),
			Range: range_,
			Help: "move the operation before Close or reacquire the resource",
		}
		if issue.close != nil {
			closeRange, rangeErr := ctx.Range(issue.close)
			if rangeErr != nil {
				return nil, rangeErr
			}
			finding.Related = []Related{
				{Range: closeRange, Message: "resource closed here"},
			}
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

func resourceUseAnalysisFor(ctx *ControlFlowContext) *resourceUseAnalysis {
	if ctx.shared == nil {
		return buildResourceUseAnalysis(ctx)
	}
	ctx.shared.resourceUseOnce.Do(
		func() {
			ctx.shared.resourceUse = buildResourceUseAnalysis(ctx)
		},
	)
	return ctx.shared.resourceUse
}

func buildResourceUseAnalysis(ctx *ControlFlowContext) *resourceUseAnalysis {
	objects, acquisitions := collectResourceUseCandidates(
		ctx.Info(),
		ctx.Body(),
		ctx.ReturnAliasesArgument,
		ctx.NoOpCloser,
	)
	return runResourceUseAnalysis(ctx, objects, acquisitions, nil, nil)
}

// runResourceUseAnalysis propagates open and closed states for objects. An
// object in opened starts open, every other object starts untracked until one
// of its acquisitions; consume selects use-after-consume reporting.
func runResourceUseAnalysis(
	ctx *ControlFlowContext,
	objects []types.Object,
	acquisitions map[ast.Node]map[types.Object]struct{},
	opened map[types.Object]struct{},
	consume *consumeSpec,
) *resourceUseAnalysis {
	if len(objects) == 0 {
		return &resourceUseAnalysis{complete: true, issues: []resourceUseIssue{}}
	}
	if len(objects) > maxTrackedFunctionResources {
		return &resourceUseAnalysis{}
	}
	builder := &resourceUseBuilder{
		ctx: ctx,
		objects: objects,
		acquisitions: acquisitions,
		closeCalls: collectResourceCloseCalls(ctx, objects, consume),
		issues: make(map[token.Pos]resourceUseIssue),
		consume: consume,
	}
	if consume == nil {
		builder.collectReceiverCopies()
	}
	initial := resourceUseFlowState{
		values: make(map[types.Object]resourceUseState, len(objects)),
		links: make(map[types.Object]map[types.Object]struct{}),
	}
	for _, object := range objects {
		initial.values[object] = resourceUseUntracked
		if _, open := opened[object]; open {
			initial.values[object] = resourceUseOpen
		}
	}
	changeBound := len(ctx.Graph().Blocks) * (len(objects) * 8 + 4)
	if changeBound <= 0 || changeBound > maxStateTransitionChanges {
		changeBound = maxStateTransitionChanges
	}
	model := stateTransitionModel[resourceUseFlowState]{
		Initial: initial,
		Clone: cloneResourceUseFlowState,
		Merge: mergeResourceUseFlowState,
		Transfer: builder.transfer,
		MaxChanges: changeBound,
	}
	if consume != nil && consume.restores != nil {
		model.Edge = builder.restore
	}
	snapshot, complete := runStateTransitions(ctx.Graph(), model)
	if !complete {
		return &resourceUseAnalysis{}
	}
	builder.record = true
	for _, block := range ctx.Graph().Blocks {
		if block == nil ||
			!block.Live ||
			block.Index < 0 ||
			int(block.Index) >= len(snapshot.entries) ||
			!snapshot.present[block.Index] {
			continue
		}
		state := cloneResourceUseFlowState(snapshot.entries[block.Index])
		for _, node := range block.Nodes {
			builder.transfer(state, node)
		}
	}
	issues := make([]resourceUseIssue, 0, len(builder.issues))
	for _, issue := range builder.issues {
		issues = append(issues, issue)
	}
	sort.Slice(
		issues,
		func(left, right int) bool {
			return issues[left].use.Pos() < issues[right].use.Pos()
		},
	)
	return &resourceUseAnalysis{complete: true, issues: issues}
}

func collectResourceUseCandidates(
	info *types.Info,
	body *ast.BlockStmt,
	returnsAlias func(*ast.CallExpr, int, int) bool,
	noOpCloser func(types.Type) bool,
) ([]types.Object, map[ast.Node]map[types.Object]struct{}) {
	objects := make([]types.Object, 0)
	seen := make(map[types.Object]struct{})
	acquisitions := make(map[ast.Node]map[types.Object]struct{})
	for _, candidate := range
		localCloserCandidates(info, nil, body, returnsAlias, nil, noOpCloser, false) {
		if _, found := seen[candidate.object]; !found {
			seen[candidate.object] = struct{}{}
			objects = append(objects, candidate.object)
		}
		set := acquisitions[candidate.acquisition]
		if set == nil {
			set = make(map[types.Object]struct{})
			acquisitions[candidate.acquisition] = set
		}
		set[candidate.object] = struct{}{}
	}
	sort.Slice(
		objects,
		func(left, right int) bool {
			return objects[left].Pos() < objects[right].Pos()
		},
	)
	return objects, acquisitions
}

func cloneResourceUseFlowState(state resourceUseFlowState) resourceUseFlowState {
	result := resourceUseFlowState{
		values: make(map[types.Object]resourceUseState, len(state.values)),
		links: make(map[types.Object]map[types.Object]struct{}, len(state.links)),
	}
	for object, value := range state.values {
		result.values[object] = value
	}
	for object, partners := range state.links {
		for partner := range partners {
			linkResourceUse(result, object, partner)
		}
	}
	return result
}

// mergeResourceUseFlowState joins the possible states of each object and
// keeps only the links that hold on both paths.
func mergeResourceUseFlowState(existing *resourceUseFlowState, incoming resourceUseFlowState) bool {
	changed := false
	for object, incomingValue := range incoming.values {
		value := existing.values[object]
		merged := value | incomingValue
		if merged != value {
			existing.values[object] = merged
			changed = true
		}
	}
	for object, partners := range existing.links {
		for partner := range partners {
			if _, kept := incoming.links[object][partner]; !kept {
				delete(partners, partner)
				changed = true
			}
		}
	}
	return changed
}

func linkResourceUse(state resourceUseFlowState, object types.Object, partner types.Object) {
	partners := state.links[object]
	if partners == nil {
		partners = make(map[types.Object]struct{})
		state.links[object] = partners
	}
	partners[partner] = struct{}{}
}

func unlinkResourceUse(state resourceUseFlowState, object types.Object) {
	for partner := range state.links[object] {
		delete(state.links[partner], object)
	}
	delete(state.links, object)
}

// collectReceiverCopies records acquisitions that assign a tracked object a
// receiver-copy result of a call on another tracked object. Such a copy
// shares every resource its receiver holds, so closing either one closes
// both. A pinned copy or receiver stays independent.
func (b *resourceUseBuilder) collectReceiverCopies() {
	tracked := make(map[types.Object]struct{}, len(b.objects))
	for _, object := range b.objects {
		tracked[object] = struct{}{}
	}
	pinned := pinnedResourceObjects(b.ctx.Info(), b.ctx.Body())
	b.copies = make(map[ast.Node]map[types.Object]types.Object)
	b.copyCalls = make(map[*ast.CallExpr]types.Object)
	b.aliases = make(map[types.Object][]types.Object)
	for node, objects := range b.acquisitions {
		acquisition, _ := localCallAcquisitionAtNode(node)
		receiver, _ := staticReceiverArgument(b.ctx.Info(), acquisition.call)
		_, found := tracked[receiver]
		// A receiver the same assignment rebinds no longer holds what
		// the copy shares.
		if _, rebound := objects[receiver]; !found || rebound || pinned[receiver] {
			continue
		}
		for index, identifier := range acquisition.identifiers {
			object := b.ctx.Info().ObjectOf(identifier)
			if _, acquired := objects[object];
				!acquired ||
					pinned[object] ||
					!b.ctx.ReceiverCopyResult(acquisition.call, index) {
				continue
			}
			b.joinAliases(object, receiver)
			if b.copies[node] == nil {
				b.copies[node] = make(map[types.Object]types.Object)
			}
			b.copies[node][object] = receiver
			b.copyCalls[acquisition.call] = receiver
		}
	}
}

// joinAliases merges the alias groups of left and right.
func (b *resourceUseBuilder) joinAliases(left types.Object, right types.Object) {
	group := make([]types.Object, 0, 2)
	seen := make(map[types.Object]struct{})
	for _, object := range []types.Object{left, right} {
		members, found := b.aliases[object]
		if !found {
			members = []types.Object{object}
		}
		for _, member := range members {
			if _, duplicate := seen[member]; !duplicate {
				seen[member] = struct{}{}
				group = append(group, member)
			}
		}
	}
	for _, member := range group {
		b.aliases[member] = group
	}
}

// pinnedResourceObjects returns the variables of body whose value may
// change outside the tracked flow: a write through a field, index or
// dereference rooted at the variable, an increment or decrement, a range
// assignment, an address taken of it, or a closure that refers to it.
func pinnedResourceObjects(info *types.Info, body *ast.BlockStmt) map[types.Object]bool {
	pinned := make(map[types.Object]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					if _, plain := ast.Unparen(target).(*ast.Ident); !plain {
						pinned[expressionRootObject(info, target)] = true
					}
				}
			case *ast.IncDecStmt:
				pinned[expressionRootObject(info, node.X)] = true
			case *ast.RangeStmt:
				// A range clause rebinds even a plain variable on each
				// iteration without an assignment the flow sees.
				pinned[expressionRootObject(info, node.Key)] = true
				pinned[expressionRootObject(info, node.Value)] = true
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					pinned[expressionRootObject(info, node.X)] = true
				}
			case *ast.FuncLit:
				ast.Inspect(
					node.Body,
					func(inner ast.Node) bool {
						if identifier, ok := inner.(*ast.Ident); ok {
							pinned[info.Uses[identifier]] = true
						}
						return true
					},
				)
			}
			return true
		},
	)
	return pinned
}

func (b *resourceUseBuilder) transfer(state resourceUseFlowState, node ast.Node) bool {
	closed := make([]types.Object, 0)
	for _, object := range b.objects {
		if b.acquires(node, object) {
			unlinkResourceUse(state, object)
			state.values[object] = resourceUseOpen
			continue
		}
		if b.transferObject(state, node, object) {
			closed = append(closed, object)
		}
		if state.values[object] == resourceUseUnknown {
			unlinkResourceUse(state, object)
		}
	}
	for _, object := range closed {
		for partner := range state.links[object] {
			state.values[partner] = closeResourceUseState(state.values[partner])
		}
	}
	for copied, receiver := range b.copies[node] {
		value := state.values[receiver]
		// A copy of a receiver with no proven state stays open, as any
		// other acquisition does.
		if value & (resourceUseUntracked | resourceUseUnknown) != 0 {
			continue
		}
		state.values[copied] = value
		for partner := range state.links[receiver] {
			linkResourceUse(state, copied, partner)
			linkResourceUse(state, partner, copied)
		}
		linkResourceUse(state, copied, receiver)
		linkResourceUse(state, receiver, copied)
	}
	return true
}

// transferObject applies node to object and reports whether node closes it;
// a close that leaves the state unknown also unlinks the object.
func (b *resourceUseBuilder) transferObject(
	state resourceUseFlowState,
	node ast.Node,
	object types.Object,
) bool {
	value := state.values[object]
	if b.consume != nil && value == resourceUseClosed {
		if use := b.consumedUse(node, object); use != nil {
			b.addIssue(
				resourceUseIssue{
					object: object,
					use: use,
					close: b.unambiguousClose(object, use.Pos()),
				},
			)
		}
	}
	effects := b.callEffects(node, object)
	if len(effects) > 1 {
		state.values[object] = resourceUseUnknown
		return false
	}
	closes := false
	if len(effects) == 1 {
		effect := effects[0]
		if effect.operation && value == resourceUseClosed {
			effect.kind = resourceCallOperation
		}
		switch effect.kind {
		case resourceCallClose:
			value = closeResourceUseState(value)
			closes = true
		case resourceCallOperation:
			if value == resourceUseClosed {
				b.addIssue(
					resourceUseIssue{
						object: object,
						call: effect.call,
						use: effect.call,
						close: b.unambiguousClose(
							object,
							effect.call.Pos(),
						),
					},
				)
			}
		case resourceCallMaybeClose:
			if value != resourceUseClosed {
				value = resourceUseUnknown
			}
		case resourceCallUnknown:
			value = resourceUseUnknown
		}
	}
	if _, ok := node.(*ast.DeferStmt); ok {
		// The deferred call runs only at return, but Go evaluates its
		// arguments here, so a call nested in them is judged here as an
		// immediate call is.
		for _, call := range callsInLockNode(node) {
			if b.handsOff(call, object) {
				value = resourceUseUnknown
			}
		}
		state.values[object] = value
		return closes
	}
	if asynchronous, ok := node.(*ast.GoStmt);
		ok &&
			asynchronous.Call != nil &&
			expressionUsesObject(b.ctx.Info(), asynchronous.Call, object) {
		state.values[object] = resourceUseUnknown
		return false
	}
	if b.handsOff(node, object) {
		value = resourceUseUnknown
	}
	if assignmentReplacesObject(b.ctx.Info(), node, object, b.ctx.ReturnAliasesArgument) {
		value = resourceUseUnknown
	}
	state.values[object] = value
	return closes
}

// handsOff reports whether node hands object to code that may change its
// state: it transfers or loses the value's obligation, as a function
// literal that refers to it or a callee given its address may, or passes a
// method value that may reopen it.
func (b *resourceUseBuilder) handsOff(node ast.Node, object types.Object) bool {
	effect := objectObligationEffect(
		b.ctx.Info(),
		node,
		object,
		nil,
		b.ctx.ReceiverEffect,
		b.ctx.ParameterEffect,
		ParameterEffectClose | ParameterEffectTransfer,
		nil,
	)
	return effect == obligationTransferred ||
		effect == obligationLost ||
		b.passesReopeningMethodValue(node, object)
}

// passesReopeningMethodValue reports whether node passes a method value of
// object to a call that may call it later, where a direct call of the
// method could make a closed value usable again: any method other than a
// closed-resource operation, or, for a consume check, one its policy says
// reopens the value. Other method values keep the value's state.
func (b *resourceUseBuilder) passesReopeningMethodValue(node ast.Node, object types.Object) bool {
	info := b.ctx.Info()
	for _, call := range callsInLockNode(node) {
		for _, argument := range call.Args {
			if !methodValueUsesObject(info, argument, object) {
				continue
			}
			selector := ast.Unparen(argument).(*ast.SelectorExpr)
			if b.consume == nil {
				_, operational := closedResourceOperationNames[selector.Sel.Name]
				if !operational {
					return true
				}
				continue
			}
			if b.consume.reopens != nil &&
				b.consume.reopens(&ast.CallExpr{Fun: selector}, object) {
				return true
			}
		}
	}
	return false
}

// restore reopens consumed objects on the branch of a two-way condition that
// the consume policy says leaves them unconsumed.
func (b *resourceUseBuilder) restore(
	state resourceUseFlowState,
	from *cfg.Block,
	to *cfg.Block,
) bool {
	if len(from.Nodes) == 0 || len(from.Succs) != 2 {
		return true
	}
	cond, _ := from.Nodes[len(from.Nodes) - 1].(ast.Expr)
	if cond == nil {
		return true
	}
	for _, object := range b.objects {
		if state.values[object] == resourceUseClosed &&
			b.consume.restores(cond, object, to == from.Succs[0]) {
			state.values[object] = resourceUseOpen
		}
	}
	return true
}

func (b *resourceUseBuilder) acquires(node ast.Node, object types.Object) bool {
	_, found := b.acquisitions[node][object]
	return found
}

func (b *resourceUseBuilder) callEffects(node ast.Node, object types.Object) []resourceCallEffect {
	result := make([]resourceCallEffect, 0, 1)
	for _, call := range callsInLockNode(node) {
		if b.copyCalls[call] == object {
			continue
		}
		if b.consume != nil && b.consume.consumes(call, object) ||
			b.consume == nil && closeCallUsesObject(b.ctx.Info(), call, object) {
			result = append(result, b.closeEffect(node, call, object))
			continue
		}
		if receiver, _ := staticReceiverArgument(b.ctx.Info(), call); receiver == object {
			summary := b.ctx.ReceiverEffect(call)
			switch {
			case summary.GuaranteesAny(ParameterEffectClose):
				result = append(result, b.closeEffect(node, call, object))
				continue
			case summary.GuaranteesAny(ParameterEffectTransfer):
				// A method that hands its receiver to an opaque helper,
				// as Write may, still operates on it.
				_, operational := closedResourceOperationNames[resourceMethodName(
					b.ctx.Info(),
					call,
					object,
				)]
				result = append(
					result,
					resourceCallEffect{
						kind: resourceCallUnknown,
						call: call,
						operation: operational && b.consume == nil,
					},
				)
				continue
			}
		}
		if method := resourceMethodName(b.ctx.Info(), call, object); method != "" {
			if b.consume != nil {
				if b.consume.reopens != nil && b.consume.reopens(call, object) {
					result = append(
						result,
						resourceCallEffect{
							kind: resourceCallUnknown,
							call: call,
						},
					)
				}
				continue
			}
			if _, operational := closedResourceOperationNames[method]; operational {
				result = append(
					result,
					resourceCallEffect{kind: resourceCallOperation, call: call},
				)
			} else if statefulResourceMethod(method) {
				result = append(
					result,
					resourceCallEffect{kind: resourceCallUnknown, call: call},
				)
			}
			continue
		}
		for index, argument := range call.Args {
			if directObject(b.ctx.Info(), argument) != object {
				continue
			}
			summary := b.ctx.ParameterEffect(call, index)
			if summary.GuaranteesAny(ParameterEffectClose) {
				result = append(result, b.closeEffect(node, call, object))
			} else {
				result = append(
					result,
					resourceCallEffect{kind: resourceCallUnknown, call: call},
				)
			}
		}
	}
	return result
}

// closeEffect returns the effect of a call in node that closes object; a
// close on the right of && or || may not run.
func (b *resourceUseBuilder) closeEffect(
	node ast.Node,
	call *ast.CallExpr,
	object types.Object,
) resourceCallEffect {
	if shortCircuitCall(b.ctx.Info(), node, call, object) {
		return resourceCallEffect{kind: resourceCallMaybeClose, call: call}
	}
	return resourceCallEffect{kind: resourceCallClose, call: call}
}

func statefulResourceMethod(method string) bool {
	return method != "Close"
}

func closeResourceUseState(state resourceUseState) resourceUseState {
	if state & resourceUseUntracked != 0 {
		return resourceUseUnknown
	}
	return resourceUseClosed
}

func resourceMethodName(info *types.Info, call *ast.CallExpr, object types.Object) string {
	if info == nil || call == nil || object == nil {
		return ""
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || directObject(info, selector.X) != object {
		return ""
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return ""
	}
	return selector.Sel.Name
}

func collectResourceCloseCalls(
	ctx *ControlFlowContext,
	objects []types.Object,
	consume *consumeSpec,
) map[types.Object][]*ast.CallExpr {
	result := make(map[types.Object][]*ast.CallExpr, len(objects))
	root := ctx.Function()
	ast.PreorderStack(
		root,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			if literal, nested := node.(*ast.FuncLit); nested && literal != root {
				return false
			}
			call, _ := node.(*ast.CallExpr)
			if call == nil || deferredOrAsynchronousCall(call, stack) {
				return true
			}
			for _, object := range objects {
				closes := closeCallUsesObject(ctx.Info(), call, object)
				if consume != nil {
					closes = consume.consumes(call, object)
				}
				// A close on the right of && or || may not run, so
				// it is never the close a use follows.
				if (closes ||
					receiverGuaranteesResourceClose(ctx, call, object) ||
					helperGuaranteesResourceClose(ctx, call, object)) &&
					!ShortCircuitOperand(ctx.Info(), call, stack, object) {
					result[object] = append(result[object], call)
				}
			}
			return true
		},
	)
	return result
}

func deferredOrAsynchronousCall(call *ast.CallExpr, stack []ast.Node) bool {
	if len(stack) == 0 {
		return false
	}
	switch parent := stack[len(stack) - 1].(type) {
	case *ast.DeferStmt:
		return parent.Call == call
	case *ast.GoStmt:
		return parent.Call == call
	default:
		return false
	}
}

func receiverGuaranteesResourceClose(
	ctx *ControlFlowContext,
	call *ast.CallExpr,
	object types.Object,
) bool {
	receiver, _ := staticReceiverArgument(ctx.Info(), call)
	return receiver == object && ctx.ReceiverEffect(call).GuaranteesAny(ParameterEffectClose)
}

func helperGuaranteesResourceClose(
	ctx *ControlFlowContext,
	call *ast.CallExpr,
	object types.Object,
) bool {
	for index, argument := range call.Args {
		if directObject(ctx.Info(), argument) == object &&
			ctx.ParameterEffect(call, index).GuaranteesAny(ParameterEffectClose) {
			return true
		}
	}
	return false
}

func (b *resourceUseBuilder) unambiguousClose(object types.Object, before token.Pos) *ast.CallExpr {
	group, found := b.aliases[object]
	if !found {
		group = []types.Object{object}
	}
	var result *ast.CallExpr
	for _, member := range group {
		for _, call := range b.closeCalls[member] {
			if call.Pos() >= before {
				break
			}
			if result != nil {
				return nil
			}
			result = call
		}
	}
	return result
}

func (b *resourceUseBuilder) addIssue(issue resourceUseIssue) {
	if !b.record || issue.use == nil || !issue.use.Pos().IsValid() {
		return
	}
	if _, found := b.issues[issue.use.Pos()]; !found {
		b.issues[issue.use.Pos()] = issue
	}
}
