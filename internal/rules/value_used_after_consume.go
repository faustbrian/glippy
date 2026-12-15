package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"sort"
	"strings"

	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/types/typeutil"
)

const consumingMethodsOption = "consuming-methods"

type valueUsedAfterConsumeRule struct{}

// closedStateFields are the bool receiver fields whose assignment to true
// marks a same-package method as ending its receiver's life.
var closedStateFields = map[string]struct{}{
	"closed": {},
	"completed": {},
	"committed": {},
	"disposed": {},
	"finished": {},
	"released": {},
	"shutdown": {},
	"stopped": {},
	"submitted": {},
}

// valuesValidAfterClose lists methods documented to work after Close: a
// multipart writer keeps its boundary. Name() string and Err() error methods
// are accepted on every type, because a closed file keeps its name and an
// iterator reports its error after Close.
var valuesValidAfterClose = map[string]struct{}{
	"mime/multipart.Writer.Boundary": {},
	"mime/multipart.Writer.FormDataContentType": {},
}

// NewValueUsedAfterConsumeRule constructs the general use-after-consume rule.
func NewValueUsedAfterConsumeRule() Rule {
	return valueUsedAfterConsumeRule{}
}

func (valueUsedAfterConsumeRule) Metadata() Metadata {
	none := StringsOption(nil)
	includeTests := BooleanOption(false)
	return Metadata{
		ID: "value-used-after-consume",
		Summary: "reports any use of a local value after a call consumed it",
		Documentation: "Rust rejects a value used after it moved, or a resource used after it was dropped; Go accepts both. The rule treats a call as consuming a local variable or parameter when it calls the value's io.Closer Close method, a method listed in consuming-methods, a same-package method whose body sets a closed, released, committed or similar bool field of its receiver to true in a top-level statement, a method whose receiver the effect facts prove closed, or a helper whose parameter the effect facts or a closes contract prove closed. Any later reference to the value on a path where every reaching state is consumed is reported: a method call, a field read, passing it on, returning it or storing it. Comparing it with nil, a repeated consuming call, reassignment and putting it in a sync.Pool are not uses, and a Reset call, which compress writers and similar types document for reuse, stops tracking. A method value passed to a call is judged as a direct call of that method, since the callee may call it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		Options: []OptionMetadata{
			{
				Name: "include-tests",
				Summary: "report uses in files whose base name ends in _test.go, which often check closed-state behavior on purpose",
				Kind: OptionBoolean,
				Default: &includeTests,
			},
			{
				Name: consumingMethodsOption,
				Summary: "methods that consume their receiver, written import/path.Type.Method, such as example.com/orders.Order.Submit",
				Kind: OptionStrings,
				Default: &none,
			},
		},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"Only local variables and parameters are tracked; fields, package variables and values reached through a pointer are not.",
			"A branch join of consumed and live states, an alias, an escape, a goroutine capture, an unknown helper or a reassignment stops tracking instead of guessing.",
			"Closed-state inference reads same-package method bodies only. A method in another package consumes its receiver only through consuming-methods or a proven receiver close effect.",
			"Deferred consuming calls run at return and do not consume the value at the defer statement. A Reset method value passed straight to a deferred call likewise runs only at return, so a use before the return is still reported. A call nested in a deferred call's arguments, or an immediately invoked function literal there, runs at the defer statement and is judged there as an immediate call is.",
			"An immediately invoked function literal that is not on the right of && or || and assigns the variable in a plain assignment before any other reference to it, on every path that returns, reads only the new value when its statement references the variable nowhere else except as the target of a plain = or := assignment. This holds in place, in a deferred or go call's arguments and for a deferred or go literal itself, whose goroutine reads its own write unless another goroutine races with it. Any other reference in the statement, including an argument of the literal's call or one in a call after it, keeps the literal a use, because Go does not order every such read against the call. A literal that reads the variable first, assigns it on only some paths, or assigns it only through a nested literal or a call is still a use. So is a literal that assigns the variable in a select case, which the control-flow graph places before the select as if every case ran, or that defers any call outside a nested literal, since a recovered panic returns without the assignment. A call in the literal before its assignment that reads the consumed value through a closure, pointer or method value made earlier is not seen.",
			"Inside a literal's body only a plain assignment replaces the variable; a nested literal never does, even one invoked in place. A replacing literal nested inside an invoked literal that does not itself replace the variable is therefore reported as a use, and so is a read after a nested deferred call whose argument literal replaces the variable at the defer statement.",
			"A consuming call on the right of && or || in any expression, including an if or for condition, as in _ = flag && value.Close() == nil, runs only on some paths, so it stops tracking a live value unless the left operand is the value's own nil guard, value == nil || or value != nil &&; a value already consumed stays consumed.",
			"Close on a resource is often tolerant of later use, so the rule is opt-in. Name() string and Err() error methods, and a multipart writer's boundary, stay valid after Close and are not reported. Test files, which check closed-state errors on purpose, are skipped unless include-tests is set. It overlaps resource-used-after-close, which reports only a curated set of I/O operations.",
		},
		Examples: []Example{
			{
				Title: "Do not use a value after the call that consumes it",
				Incorrect: "batch := writer.NewBatch()\nbatch.Add(item)\nif err := batch.Submit(); err != nil { return err }\nbatch.Add(next)",
				Correct: "batch := writer.NewBatch()\nbatch.Add(item)\nbatch.Add(next)\nreturn batch.Submit()",
			},
		},
	}
}

func (valueUsedAfterConsumeRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Body() == nil || ctx.Graph() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"value-used-after-consume requires a complete control-flow context",
		)
	}
	if include, _ := ctx.BooleanOption("include-tests");
		!include && isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	consumer := newValueConsumer(ctx)
	spec := &consumeSpec{
		consumes: consumer.consumes,
		observes: consumer.observes,
		reopens: consumer.reopens,
	}
	objects, acquisitions, opened := consumableCandidates(ctx, consumer.consumable)
	analysis := runResourceUseAnalysis(ctx, objects, acquisitions, opened, spec)
	if !analysis.complete {
		return nil, nil
	}
	findings := make([]Finding, 0, len(analysis.issues))
	for _, issue := range analysis.issues {
		finding, err := consumeFinding(ctx, issue)
		if err != nil {
			return nil, err
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

func consumeFinding(ctx *ControlFlowContext, issue resourceUseIssue) (Finding, error) {
	range_, err := ctx.Range(issue.use)
	if err != nil {
		return Finding{}, err
	}
	finding := Finding{
		MessageKey: "value-used-after-consume",
		Message: fmt.Sprintf("%q is used after a call consumed it", issue.object.Name()),
		Range: range_,
		Help: "use the value before the consuming call, or use what that call returned",
	}
	if issue.close != nil {
		consumeRange, rangeErr := ctx.Range(issue.close)
		if rangeErr != nil {
			return Finding{}, rangeErr
		}
		finding.Related = []Related{{Range: consumeRange, Message: "consumed here"}}
	}
	return finding, nil
}

type valueConsumer struct {
	ctx *ControlFlowContext
	configured map[string]struct{}
	inferred map[*types.Func]struct{}
	consumableTypes map[types.Type]bool
}

func newValueConsumer(ctx *ControlFlowContext) *valueConsumer {
	configured := make(map[string]struct{})
	methods, _ := ctx.StringsOption(consumingMethodsOption)
	for _, method := range methods {
		configured[method] = struct{}{}
	}
	return &valueConsumer{
		ctx: ctx,
		configured: configured,
		inferred: closedStateMethods(ctx),
		consumableTypes: make(map[types.Type]bool),
	}
}

// closedStateMethods finds the package's pointer-receiver methods that set a
// closed-state bool field of their receiver to true.
func closedStateMethods(ctx *ControlFlowContext) map[*types.Func]struct{} {
	build := func() any {
		return collectClosedStateMethods(ctx.Info(), ctx.PackageSyntax())
	}
	result, _ := ctx.PackageSyntax().memoized(
		"value-used-after-consume/closed-state",
		build,
	).(map[*types.Func]struct{})
	return result
}

func collectClosedStateMethods(info *types.Info, syntax *PackageSyntax) map[*types.Func]struct{} {
	result := make(map[*types.Func]struct{})
	for index := range syntax.Len() {
		for _, declaration := range syntax.At(index).Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function == nil ||
				function.Body == nil ||
				function.Recv == nil ||
				len(function.Recv.List) != 1 ||
				len(function.Recv.List[0].Names) != 1 {
				continue
			}
			if _, pointer := function.Recv.List[0].Type.(*ast.StarExpr); !pointer {
				continue
			}
			receiver := info.Defs[function.Recv.List[0].Names[0]]
			method, _ := info.Defs[function.Name].(*types.Func)
			if receiver != nil &&
				method != nil &&
				setsClosedState(info, function.Body, receiver) {
				result[method] = struct{}{}
			}
		}
	}
	return result
}

// setsClosedState reports a top-level body statement that assigns true to
// a closed-state field of the receiver, with no earlier statement that can
// return. An assignment nested in a branch marks only some calls, such as an
// iterator's Next on its last call, and an earlier return, such as a
// validation error, leaves the value usable. A guard that returns when the
// same field is already set is the exception.
func setsClosedState(info *types.Info, body *ast.BlockStmt, receiver types.Object) bool {
	closedField := func(expression ast.Expr) (*types.Var, bool) {
		selector, _ := ast.Unparen(expression).(*ast.SelectorExpr)
		if selector == nil || directObject(info, selector.X) != receiver {
			return nil, false
		}
		field, _ := info.ObjectOf(selector.Sel).(*types.Var)
		_, closed := closedStateFields[strings.TrimPrefix(
			strings.ToLower(selector.Sel.Name),
			"is",
		)]
		return field, field != nil && closed
	}
	earlier := make([]ast.Stmt, 0, len(body.List))
	for _, statement := range body.List {
		assignment, _ := statement.(*ast.AssignStmt)
		if assignment != nil &&
			assignment.Tok == token.ASSIGN &&
			len(assignment.Lhs) == len(assignment.Rhs) {
			for index, target := range assignment.Lhs {
				value, _ := ast.Unparen(assignment.Rhs[index]).(*ast.Ident)
				field, closed := closedField(target)
				if closed &&
					value != nil &&
					info.Uses[value] == types.Universe.Lookup("true") {
					return !returnsBefore(info, earlier, field)
				}
			}
		}
		earlier = append(earlier, statement)
	}
	return false
}

// returnsBefore reports an earlier statement that can return, other than an
// if statement whose condition reads the closed-state field itself.
func returnsBefore(info *types.Info, statements []ast.Stmt, field *types.Var) bool {
	for _, statement := range statements {
		if guard, ok := statement.(*ast.IfStmt);
			ok && guard.Init == nil && guard.Else == nil {
			readsField := false
			ast.Inspect(
				guard.Cond,
				func(node ast.Node) bool {
					identifier, _ := node.(*ast.Ident)
					readsField = readsField ||
						identifier != nil && info.Uses[identifier] == field
					return !readsField
				},
			)
			if readsField {
				continue
			}
		}
		returns := false
		ast.Inspect(
			statement,
			func(node ast.Node) bool {
				if _, nested := node.(*ast.FuncLit); nested {
					return false
				}
				_, found := node.(*ast.ReturnStmt)
				returns = returns || found
				return !returns
			},
		)
		if returns {
			return true
		}
	}
	return false
}

// methodSymbol names a method import/path.Type.Method by its receiver's
// named type, or returns "" for a method without one.
func methodSymbol(method *types.Func) string {
	signature, _ := method.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return ""
	}
	receiver := types.Unalias(signature.Recv().Type())
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = types.Unalias(pointer.Elem())
	}
	named, _ := receiver.(*types.Named)
	if named == nil || named.Obj().Pkg() == nil {
		return ""
	}
	return named.Obj().Pkg().Path() + "." + named.Obj().Name() + "." + method.Name()
}

func (c *valueConsumer) consumingMethod(method *types.Func, receiver types.Type) bool {
	if method == nil {
		return false
	}
	method = method.Origin()
	if _, found := c.configured[methodSymbol(method)]; found {
		return true
	}
	if _, found := c.inferred[method]; found {
		return true
	}
	signature, _ := method.Type().(*types.Signature)
	return method.Name() == "Close" &&
		signature != nil &&
		signature.Params().Len() == 0 &&
		signature.Results().Len() == 1 &&
		isErrorType(signature.Results().At(0).Type()) &&
		!c.ctx.NoOpCloser(receiver)
}

func (c *valueConsumer) consumable(type_ types.Type) bool {
	if known, found := c.consumableTypes[type_]; found {
		return known
	}
	result := c.hasConsumingMethod(type_)
	c.consumableTypes[type_] = result
	return result
}

func (c *valueConsumer) hasConsumingMethod(type_ types.Type) bool {
	methods := types.NewMethodSet(type_)
	if _, pointer := type_.Underlying().(*types.Pointer);
		!pointer && !types.IsInterface(type_) {
		methods = types.NewMethodSet(types.NewPointer(type_))
	}
	for index := range methods.Len() {
		method, _ := methods.At(index).Obj().(*types.Func)
		if c.consumingMethod(method, type_) {
			return true
		}
	}
	return false
}

func (c *valueConsumer) selectedMethod(call *ast.CallExpr, object types.Object) *types.Func {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || directObject(c.ctx.Info(), selector.X) != object {
		return nil
	}
	selection := c.ctx.Info().Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return nil
	}
	method, _ := selection.Obj().(*types.Func)
	return method
}

func (c *valueConsumer) consumes(call *ast.CallExpr, object types.Object) bool {
	return c.consumingMethod(c.selectedMethod(call, object), object.Type())
}

// observes reports a call that may reference a consumed object without
// using it: a repeated consuming call, a Reset that reuses it, a pool Put, or
// an accessor that stays valid after Close.
func (c *valueConsumer) observes(call *ast.CallExpr, object types.Object) bool {
	if c.consumes(call, object) ||
		c.reopens(call, object) ||
		receiverGuaranteesResourceClose(c.ctx, call, object) ||
		helperGuaranteesResourceClose(c.ctx, call, object) {
		return true
	}
	if function := typeutil.StaticCallee(c.ctx.Info(), call);
		function != nil && function.FullName() == "(*sync.Pool).Put" {
		return true
	}
	method := c.selectedMethod(call, object)
	if method == nil {
		return false
	}
	_, valid := valuesValidAfterClose[methodSymbol(method.Origin())]
	signature := method.Signature()
	if signature.Params().Len() == 0 && signature.Results().Len() == 1 {
		result := signature.Results().At(0).Type()
		valid = valid ||
			method.Name() == "Name" &&
				types.Identical(result, types.Typ[types.String]) ||
			method.Name() == "Err" && isErrorType(result)
	}
	return valid
}

// reopens reports a Reset method call, which compress and other standard
// library writers document as the way to reuse a closed value.
func (c *valueConsumer) reopens(call *ast.CallExpr, object types.Object) bool {
	method := c.selectedMethod(call, object)
	return method != nil && method.Name() == "Reset"
}

// consumableCandidates returns the consumable locals declared in the
// function body, each acquired by its declaring statement, and its
// consumable parameters, which start open.
func consumableCandidates(
	ctx *ControlFlowContext,
	consumable func(types.Type) bool,
) ([]types.Object, map[ast.Node]map[types.Object]struct{}, map[types.Object]struct{}) {
	info := ctx.Info()
	objects := make([]types.Object, 0)
	acquisitions := make(map[ast.Node]map[types.Object]struct{})
	opened := make(map[types.Object]struct{})
	add := func(node ast.Node, identifier *ast.Ident) {
		object, _ := info.Defs[identifier].(*types.Var)
		if object == nil || identifier.Name == "_" || !consumable(object.Type()) {
			return
		}
		objects = append(objects, object)
		if node == nil {
			opened[object] = struct{}{}
			return
		}
		if acquisitions[node] == nil {
			acquisitions[node] = make(map[types.Object]struct{})
		}
		acquisitions[node][object] = struct{}{}
	}
	var parameters *ast.FieldList
	switch function := ctx.Function().(type) {
	case *ast.FuncDecl:
		parameters = function.Type.Params
	case *ast.FuncLit:
		parameters = function.Type.Params
	}
	if parameters != nil {
		for _, field := range parameters.List {
			for _, name := range field.Names {
				add(nil, name)
			}
		}
	}
	ast.Inspect(
		ctx.Body(),
		func(node ast.Node) bool {
			switch statement := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.AssignStmt:
				if statement.Tok == token.DEFINE {
					for _, target := range statement.Lhs {
						if identifier, ok := target.(*ast.Ident); ok {
							add(statement, identifier)
						}
					}
				}
			case *ast.ValueSpec:
				// The control-flow graph holds each var spec as its own node.
				for _, name := range statement.Names {
					add(statement, name)
				}
			}
			return true
		},
	)
	sort.Slice(
		objects,
		func(left, right int) bool {
			return objects[left].Pos() < objects[right].Pos()
		},
	)
	return objects, acquisitions, opened
}

// consumedUse returns the first reference to object in one CFG node that
// counts as a use of a consumed value.
func (b *resourceUseBuilder) consumedUse(node ast.Node, object types.Object) ast.Node {
	if b.invokedReplacement(node, object) != nil {
		return nil
	}
	var use ast.Node
	info := b.ctx.Info()
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			identifier, _ := current.(*ast.Ident)
			if use != nil ||
				identifier == nil ||
				info.Uses[identifier] != object ||
				len(stack) == 0 {
				return use == nil
			}
			child := ast.Node(identifier)
			depth := len(stack) - 1
			for depth > 0 {
				if _, paren := stack[depth].(*ast.ParenExpr); !paren {
					break
				}
				child = stack[depth]
				depth--
			}
			switch parent := stack[depth].(type) {
			case *ast.AssignStmt:
				for _, target := range parent.Lhs {
					if target == child {
						return false
					}
				}
			case *ast.BinaryExpr:
				if (parent.Op == token.EQL || parent.Op == token.NEQ) &&
					(isNilIdentifier(info, parent.X) ||
						isNilIdentifier(info, parent.Y)) {
					return false
				}
			case *ast.CallExpr:
				if b.consume.observes(parent, object) {
					return false
				}
			case *ast.SelectorExpr:
				if b.observesSelection(parent, stack[:depth], object) {
					return false
				}
			}
			use = identifier
			return false
		},
	)
	return use
}

// observesSelection reports whether selector, the innermost expression
// below stack, is a method call on object, or an argument of a call, that
// the consume policy accepts. The callee may call a method value it
// receives, so an argument is judged as a direct call of the selection,
// which the policy accepts only for a method.
func (b *resourceUseBuilder) observesSelection(
	selector *ast.SelectorExpr,
	stack []ast.Node,
	object types.Object,
) bool {
	var expression ast.Expr = selector
	for index := len(stack) - 1; index >= 0; index-- {
		switch parent := stack[index].(type) {
		case *ast.ParenExpr:
			expression = parent
			continue
		case *ast.CallExpr:
			if parent.Fun == expression {
				return b.consume.observes(parent, object)
			}
			return b.consume.observes(&ast.CallExpr{Fun: selector}, object)
		}
		return false
	}
	return false
}

// invokedReplacement returns the first immediately invoked function
// literal call in node, outside any other literal and the right operand
// of && or ||, whose literal assigns object before reading it on every
// path that returns, when node references object nowhere else except as
// a plain assignment target. The literal then reads only the new value.
// Any other reference, even an argument of the call, is rejected, because
// Go leaves unspecified when an operand is read relative to the call, and
// a call, receive or logical operation that ends before it, or a literal
// passed to such a call, reads the consumed value.
func (b *resourceUseBuilder) invokedReplacement(node ast.Node, object types.Object) *ast.CallExpr {
	info := b.ctx.Info()
	var replacement *ast.CallExpr
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			if replacement != nil {
				return false
			}
			switch current := current.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				literal, invoked := ast.Unparen(current.Fun).(*ast.FuncLit)
				if invoked &&
					!shortCircuited(current, stack) &&
					!referencedOutside(info, node, current, object) &&
					b.literalReplacesBeforeRead(literal, object) {
					replacement = current
				}
			}
			return true
		},
	)
	return replacement
}

// shortCircuited reports whether node, below stack, lies in the right
// operand of && or ||, which may not run.
func shortCircuited(node ast.Node, stack []ast.Node) bool {
	for index, ancestor := range stack {
		binary, logical := ancestor.(*ast.BinaryExpr)
		child := node
		if index + 1 < len(stack) {
			child = stack[index + 1]
		}
		if logical &&
			(binary.Op == token.LAND || binary.Op == token.LOR) &&
			binary.Y == child {
			return true
		}
	}
	return false
}

// referencedOutside reports whether node references object in call's
// arguments, or outside call other than as a plain target of an
// assignment, which only stores the call's result.
func referencedOutside(
	info *types.Info,
	node ast.Node,
	call *ast.CallExpr,
	object types.Object,
) bool {
	found := false
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			if found {
				return false
			}
			if current == call {
				found = slices.ContainsFunc(
					call.Args,
					func(argument ast.Expr) bool {
						return expressionUsesObject(info, argument, object)
					},
				)
				return false
			}
			identifier, ok := current.(*ast.Ident)
			if !ok || info.Uses[identifier] != object {
				return true
			}
			assignment, assigned := ast.Node(nil), false
			if len(stack) > 0 {
				assignment = stack[len(stack) - 1]
			}
			if statement, ok := assignment.(*ast.AssignStmt);
				ok &&
					(statement.Tok == token.ASSIGN ||
						statement.Tok == token.DEFINE) {
				assigned = slices.Contains(statement.Lhs, ast.Expr(identifier))
			}
			found = !assigned
			return false
		},
	)
	return found
}

// literalReplacesBeforeRead reports whether every path through literal
// that returns assigns object in a plain assignment that reads it nowhere
// else before any other reference to it, including one in a nested
// literal. A nested literal never replaces object, even one invoked in
// place, and a body that mayReturnUnassigned rejects never does.
func (b *resourceUseBuilder) literalReplacesBeforeRead(
	literal *ast.FuncLit,
	object types.Object,
) bool {
	info := b.ctx.Info()
	if mayReturnUnassigned(info, literal.Body, object) {
		return false
	}
	graph := cfg.New(literal.Body, b.ctx.CallMayReturn)
	work := []*cfg.Block{graph.Blocks[0]}
	seen := make(map[*cfg.Block]bool)
	for len(work) > 0 {
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		if seen[block] {
			continue
		}
		seen[block] = true
		replaced := false
		for _, node := range block.Nodes {
			if assignmentOnlyReplaces(info, node, object) {
				replaced = true
				break
			}
			if expressionUsesObject(info, node, object) {
				return false
			}
		}
		if replaced {
			continue
		}
		// go/cfg ends every path that returns with a return statement,
		// adding one at the end of the body, so only a path that ends in
		// a call that does not return, or blocks forever, has none.
		if block.Return() != nil {
			return false
		}
		work = append(work, block.Succs...)
	}
	return true
}

// mayReturnUnassigned reports whether body, outside nested literals,
// defers a call, which may recover a panic so that the literal returns on
// a path the graph ends without an assignment, or assigns object in a
// select case, which go/cfg places in the block before the select as if
// every case ran.
func mayReturnUnassigned(info *types.Info, body *ast.BlockStmt, object types.Object) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.DeferStmt:
				found = true
			case *ast.CommClause:
				assignment, _ := node.Comm.(*ast.AssignStmt)
				found = found ||
					assignment != nil &&
						slices.ContainsFunc(
							assignment.Lhs,
							func(target ast.Expr) bool {
								return directObject(info, target) ==
									object
							},
						)
			}
			return !found
		},
	)
	return found
}

// assignmentOnlyReplaces reports whether node is a plain assignment with
// object as one of its targets and no other reference to object.
func assignmentOnlyReplaces(info *types.Info, node ast.Node, object types.Object) bool {
	assignment, _ := node.(*ast.AssignStmt)
	if assignment == nil || assignment.Tok != token.ASSIGN {
		return false
	}
	references := 0
	ast.Inspect(
		assignment,
		func(current ast.Node) bool {
			if identifier, ok := current.(*ast.Ident);
				ok && info.Uses[identifier] == object {
				references++
			}
			return true
		},
	)
	for _, target := range assignment.Lhs {
		if identifier, ok := ast.Unparen(target).(*ast.Ident);
			ok && info.Uses[identifier] == object {
			return references == 1
		}
	}
	return false
}
