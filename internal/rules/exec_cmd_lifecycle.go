package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/types/typeutil"
)

type execStartNotWaitedRule struct{}

type execCmdReusedRule struct{}

// NewExecStartNotWaitedRule constructs the rule for os/exec commands
// started without a matching Wait.
func NewExecStartNotWaitedRule() Rule {
	return execStartNotWaitedRule{}
}

// NewExecCmdReusedRule constructs the rule for os/exec commands started a
// second time.
func NewExecCmdReusedRule() Rule {
	return execCmdReusedRule{}
}

func (execStartNotWaitedRule) Metadata() Metadata {
	return Metadata{
		ID: "exec-start-not-waited",
		Summary: "detects os/exec commands started but not waited for",
		Documentation: "After a successful Cmd.Start, the os/exec documentation requires Cmd.Wait to release the command's resources. Until Wait runs, the exited child stays a zombie in the process table and the pipes and copying goroutines that Start created stay open. This rule follows an exec.Cmd created in the function with exec.Command, exec.CommandContext, an exec.Cmd literal or a helper whose every return statement hands back a new command from exec.Command or exec.CommandContext unchanged, and reports its Start call when a normally returning path after a successful Start reaches neither Cmd.Wait, Cmd.Process.Wait nor Cmd.Process.Release. A Cmd that leaves the function, by being returned, stored, passed to a call, sent, captured by a function literal or having its Process handed on, belongs to its new owner and is not followed.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only a Cmd declared in the function and assigned only from exec.Command, exec.CommandContext, an exec.Cmd literal or such a helper is followed; one received as a parameter, taken from a range loop or held in a field or container is not.",
			"A helper counts only when it has one unnamed *exec.Cmd result and every return statement yields an exec.Command or exec.CommandContext call, or a local defined in the helper with such a call and used for nothing but being returned, and an earlier return of anything else rejects the helper; one that changes or hands on the command before returning it, returns it with an error, through a named result or from another helper, or may return another command, nil, a field, a package variable, a parameter or a type switch variable is not followed, so recursion is not followed either. A helper in another package counts only through the effect facts, which record helpers of selected local-source modules outside build-constrained, GOOS/GOARCH-suffixed and cgo files, so one in a downloaded dependency or a build-variant file is not followed.",
			"Any use of the Cmd other than calling its methods, reading its fields, reading through cmd.Process, or comparing it with nil counts as a hand-off, so the whole function is skipped.",
			"A path on which Start failed is recognized only through an err != nil or err == nil comparison of its unchanged error, or of the Start call itself.",
			"main.main is excluded, because the process exits when it returns.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Wait for a started command",
				Incorrect: "command := exec.Command(\"worker\")\nif err := command.Start(); err != nil { return err }\nreturn notify(command.Process.Pid)",
				Correct: "command := exec.Command(\"worker\")\nif err := command.Start(); err != nil { return err }\nif err := notify(command.Process.Pid); err != nil {\n\t_ = command.Process.Kill()\n\t_ = command.Wait()\n\treturn err\n}\nreturn command.Wait()",
			},
		},
	}
}

func (execCmdReusedRule) Metadata() Metadata {
	return Metadata{
		ID: "exec-cmd-reused",
		Summary: "detects an os/exec Cmd started twice",
		Documentation: "An exec.Cmd runs once. From Go 1.26, Cmd.Start returns \"exec: already started\" when it was called before on the same Cmd, even when the first call failed to create a process, and Run, Output and CombinedOutput all call Start; a second Output or CombinedOutput fails earlier, with \"exec: Stdout already set\", because the first one set Stdout. A retry loop or a second Run on the same Cmd therefore never runs the command again. This rule reports a Run, Start, Output or CombinedOutput call on a local Cmd variable that a path reaches after an earlier one of these calls on the same variable, with no assignment to the variable in between. A *exec.Cmd that is a parameter, or a local that may share its command with another name, may be overwritten through that name or by any code the function runs, so its earlier run counts only across statements made entirely of forms that cannot overwrite a command.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.26",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryCorrectness},
		TargetMatrix: TargetMatrixMerge{
			UnionSafe: "a reused Cmd fails on each target that reports it, and a fresh Cmd is correct on every target",
		},
		KnownLimitations: []string{
			"Only local variables and parameters are followed; a Cmd in a field, a container or a package variable is not.",
			"A variable whose address is taken or that a function literal assigns is skipped, because it may be replaced where the path does not show it.",
			"Each iteration of a range loop over Cmd values gets a new Cmd, so the range key and value variables reset the path, as does a var declaration of the variable.",
			"A *exec.Cmd parameter, or a local that is assigned anything but a new command or is used other than through its methods and fields, may share its command with another name, so its earlier run survives only statements made entirely of harmless forms: expressions that run no code, assignments to new variables or to targets that cannot hold an exec.Cmd in place, ranges over integers, strings, slices, arrays, pointers to arrays and maps, control flow, conversions, builtins other than append, copy, clear and close, the os/exec functions Command, CommandContext, LookPath, StdinPipe, StdoutPipe, StderrPipe, String and Environ, time.Sleep, and the starting calls on the variable itself. A command declared in an enclosing function counts as shared inside a function literal. Any other call, a send, receive or select, a go or defer statement, or a range over a function or channel forgets it, so a second run after such a statement is not reported.",
			"Before Go 1.26, Start allowed a retry after a call that created no process, so the rule applies only to Go 1.26 and later.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Create a new Cmd for each attempt",
				Incorrect: "command := exec.Command(\"deploy\")\nfor attempt := 0; attempt < 3; attempt++ {\n\tif err := command.Run(); err == nil { return nil }\n}\nreturn errFailed",
				Correct: "for attempt := 0; attempt < 3; attempt++ {\n\tif err := exec.Command(\"deploy\").Run(); err == nil { return nil }\n}\nreturn errFailed",
			},
		},
	}
}

var execStartingMethods = map[string]bool{
	"Run": true,
	"Start": true,
	"Output": true,
	"CombinedOutput": true,
}

func (execStartNotWaitedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil ||
		ctx.Body() == nil ||
		ctx.Graph() == nil ||
		ctx.Info() == nil ||
		ctx.Package() == nil {
		return nil, fmt.Errorf(
			"exec-start-not-waited requires a complete control-flow context",
		)
	}
	declaration, _ := ctx.Function().(*ast.FuncDecl)
	if declaration != nil &&
		declaration.Recv == nil &&
		declaration.Name.Name == "main" &&
		ctx.Package().Name() == "main" {
		return nil, nil
	}
	info := ctx.Info()
	body := ctx.Body()
	findings := make([]Finding, 0)
	for _, start := range execMethodNodes(ctx.Graph(), info, "Start") {
		if !execLocallyConstructed(info, ctx.execHelpers(), body, start.object) ||
			execCmdEscapes(info, body, start.object) ||
			execDeferredCompletion(info, body, start.object) {
			continue
		}
		// The node comes from the graph, so the start is always found.
		begin, _ := obligationStartAfter(ctx.Graph(), start.node)
		errorObject := acquisitionErrorObject(info, start.node)
		if acquisition, ok := localCallAcquisitionAtNode(start.node);
			!ok || acquisition.call != start.call {
			errorObject = nil
		}
		errorAssignments := objectAssignments(info, body, errorObject)
		if !obligationReachesOpenReturnWithEdgeDischarge(
			begin,
			func(node ast.Node) obligationEffect {
				if execNodeCompletes(info, node, start.object) {
					return obligationCompleted
				}
				if execNodeAssigns(info, node, start.object) {
					return obligationLost
				}
				return obligationOpen
			},
			func(from, to *cfg.Block) bool {
				return edgeConditionProves(
					from,
					to,
					func(atom ast.Expr, outcome bool) bool {
						return execStartCallFailed(
							info,
							atom,
							outcome,
							start.call,
						) ||
							errorObject != nil &&
								errorNonNilOutcome(
									info,
									atom,
									outcome,
								) ==
									errorObject &&
								!positionAssignedBetween(
									errorAssignments,
									start.node.End(),
									atom.Pos(),
								)
					},
				)
			},
		) {
			continue
		}
		range_, err := ctx.Range(start.call)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "start-not-waited",
				Message: fmt.Sprintf(
					"command %q is started but not waited for on every normally returning path",
					start.object.Name(),
				),
				Range: range_,
				Help: "call Wait on every path after a successful Start, or use Run",
			},
		)
	}
	return findings, nil
}

func (execCmdReusedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Body() == nil || ctx.Graph() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("exec-cmd-reused requires a complete control-flow context")
	}
	info := ctx.Info()
	body := ctx.Body()
	findings := make([]Finding, 0)
	reported := make(map[*ast.CallExpr]bool)
	for _, first := range execMethodNodes(ctx.Graph(), info, "") {
		if !execLocalVariable(first.object) ||
			execReassignedOutOfSight(info, body, first.object) ||
			execNodeAssigns(info, first.node, first.object) {
			continue
		}
		forms := execSharedCommandForms(
			info,
			// This rule does not require effect facts, so it follows only
			// same-package helpers whatever else the run selects.
			execHelpers{syntax: ctx.PackageSyntax()},
			ctx.Function(),
			body,
			first.object,
		)
		if forms != nil && !forms.node(first.node) {
			continue
		}
		second := execRestartAfter(ctx.Graph(), info, first, forms)
		if second.call == nil || reported[second.call] {
			continue
		}
		reported[second.call] = true
		range_, err := ctx.Range(second.call)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "cmd-reused",
				Message: fmt.Sprintf(
					"%s on command %q fails because the earlier %s on this path already used the Cmd",
					second.method,
					first.object.Name(),
					first.method,
				),
				Range: range_,
				Help: "create a new Cmd with exec.Command for each run",
			},
		)
	}
	return findings, nil
}

// execMethodCall is one call of a starting method on a Cmd variable and
// the control-flow node that holds it.
type execMethodCall struct {
	node ast.Node
	call *ast.CallExpr
	object types.Object
	method string
}

// execMethodNodes returns the calls of method, or of any starting method
// when method is empty, on a Cmd variable, in graph order. Calls inside
// function literals and in go or defer statements are left out.
func execMethodNodes(graph *cfg.CFG, info *types.Info, method string) []execMethodCall {
	result := make([]execMethodCall, 0)
	for _, block := range graph.Blocks {
		for _, node := range block.Nodes {
			switch node.(type) {
			case *ast.GoStmt, *ast.DeferStmt:
				continue
			}
			for _, call := range execStartingCalls(info, node) {
				if method == "" || call.method == method {
					call.node = node
					result = append(result, call)
				}
			}
		}
	}
	return result
}

// execStartingCalls returns the starting-method calls on Cmd variables in
// node, outside function literals.
func execStartingCalls(info *types.Info, node ast.Node) []execMethodCall {
	result := make([]execMethodCall, 0)
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			if _, nested := current.(*ast.FuncLit); nested {
				return false
			}
			call, _ := current.(*ast.CallExpr)
			if call == nil {
				return true
			}
			object, method := execCmdMethod(info, call)
			if object != nil && execStartingMethods[method] {
				result = append(
					result,
					execMethodCall{call: call, object: object, method: method},
				)
			}
			return true
		},
	)
	return result
}

// execRestartAfter returns the first starting-method call on the same
// variable that a path reaches after first, with no assignment to the
// variable in between. When forms is not nil, the command may be shared,
// and the path also stops at any node or range loop that forms does not
// prove harmless.
func execRestartAfter(
	graph *cfg.CFG,
	info *types.Info,
	first execMethodCall,
	forms *execHarmlessForms,
) execMethodCall {
	// The node comes from the graph, so the start is always found.
	begin, _ := obligationStartAfter(graph, first.node)
	work := []obligationWork{{block: begin.block, offset: begin.offset}}
	seen := make(map[obligationWork]bool)
	for len(work) > 0 {
		current := work[len(work) - 1]
		work = work[:len(work) - 1]
		if !current.block.Live ||
			seen[current] ||
			current.offset == 0 &&
				execRangeAssigns(info, current.block, first.object) ||
			current.offset == 0 &&
				forms != nil &&
				!execHarmlessRangeLoop(*forms, current.block) {
			continue
		}
		seen[current] = true
		stopped := false
		for _, node := range current.block.Nodes[current.offset:] {
			harmful := forms != nil && !forms.node(node)
			for _, call := range execStartingCalls(info, node) {
				if call.object == first.object && !harmful {
					return call
				}
			}
			if harmful || execNodeAssigns(info, node, first.object) {
				stopped = true
				break
			}
		}
		if stopped {
			continue
		}
		for _, successor := range current.block.Succs {
			work = append(work, obligationWork{block: successor})
		}
	}
	return execMethodCall{}
}

// execRangeAssigns reports whether block is the head of a range loop whose
// key or value is object, so each iteration holds a new value.
func execRangeAssigns(info *types.Info, block *cfg.Block, object types.Object) bool {
	if block.Kind != cfg.KindRangeLoop {
		return false
	}
	statement, _ := block.Stmt.(*ast.RangeStmt)
	return statement != nil &&
		(directObject(info, statement.Key) == object ||
			directObject(info, statement.Value) == object)
}

// execHarmlessRangeLoop reports whether block is not the head of a range
// loop, or heads one that forms proves harmless. The graph holds no node
// for the iteration itself, which may call a function or receive from a
// channel.
func execHarmlessRangeLoop(forms execHarmlessForms, block *cfg.Block) bool {
	statement, _ := block.Stmt.(*ast.RangeStmt)
	return block.Kind != cfg.KindRangeLoop || forms.rangeStatement(statement)
}

// execSharedCommandForms returns nil when no other name can reach the
// command object holds: object is declared in function and is an
// exec.Cmd value, or a *exec.Cmd local that is assigned only new commands
// and never escapes. Otherwise another name, another function literal or
// any code the function runs may overwrite the whole command, and the
// result proves harmless only the forms exec-output-after-redirect allows
// for a parameter, assignments to new variables or to targets that cannot
// store an exec.Cmd in place, time.Sleep, and the starting calls on
// object.
func execSharedCommandForms(
	info *types.Info,
	helpers execHelpers,
	function ast.Node,
	body *ast.BlockStmt,
	object types.Object,
) *execHarmlessForms {
	_, pointer := object.Type().Underlying().(*types.Pointer)
	// A local the function names but did not declare belongs to an
	// enclosing function, which declared it earlier in the file.
	if object.Pos() >= function.Pos() &&
		(!pointer ||
			execLocallyConstructed(info, helpers, body, object) &&
				!execCmdEscapes(info, body, object)) {
		return nil
	}
	return &execHarmlessForms{
		info: info,
		target: func(target ast.Expr) bool {
			// A definition creates storage that no command can live in
			// yet. The symbolic variable of a type switch has no type of
			// its own, and execHoldsCommand accepts it.
			identifier, _ := ast.Unparen(target).(*ast.Ident)
			return identifier != nil &&
				(identifier.Name == "_" || info.Defs[identifier] != nil) ||
				!execHoldsCommand(info.TypeOf(target))
		},
		exempt: func(call *ast.CallExpr) bool {
			called, method := execCmdMethod(info, call)
			return called == object && execStartingMethods[method] ||
				execSleepCall(info, call)
		},
	}
}

// execSleepCall reports whether call is time.Sleep, which takes only a
// Duration and blocks without running code of the caller or
// synchronizing with another goroutine.
func execSleepCall(info *types.Info, call *ast.CallExpr) bool {
	function := typeutil.StaticCallee(info, call)
	return function != nil &&
		function.Pkg() != nil &&
		function.Pkg().Path() == "time" &&
		function.Name() == "Sleep"
}

// execHoldsCommand reports whether a value of type_ may store an exec.Cmd
// in place, so writing it may overwrite a command: an exec.Cmd, a struct or
// array holding one, or a type parameter. A nil type holds nothing.
func execHoldsCommand(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	if _, parameter := types.Unalias(type_).(*types.TypeParam); parameter {
		return true
	}
	if _, pointer := types.Unalias(type_).(*types.Pointer);
		!pointer && namedReceiver(type_, "os/exec", "Cmd") {
		return true
	}
	switch type_ := type_.Underlying().(type) {
	case *types.Struct:
		for index := range type_.NumFields() {
			if execHoldsCommand(type_.Field(index).Type()) {
				return true
			}
		}
	case *types.Array:
		return execHoldsCommand(type_.Elem())
	}
	return false
}

// execLocalVariable reports whether object is a variable local to a
// function, including a parameter.
func execLocalVariable(object types.Object) bool {
	variable, _ := object.(*types.Var)
	return variable != nil &&
		!variable.IsField() &&
		variable.Pkg() != nil &&
		variable.Parent() != variable.Pkg().Scope()
}

// execReassignedOutOfSight reports whether object has its address taken or
// is assigned inside a function literal in body.
func execReassignedOutOfSight(info *types.Info, body *ast.BlockStmt, object types.Object) bool {
	found := false
	ast.PreorderStack(
		body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			if found {
				return false
			}
			switch node := node.(type) {
			case *ast.UnaryExpr:
				found = node.Op == token.AND && directObject(info, node.X) == object
			case *ast.AssignStmt:
				found = execInFunctionLiteral(stack) &&
					execNodeAssigns(info, node, object)
			}
			return !found
		},
	)
	return found
}

func execInFunctionLiteral(stack []ast.Node) bool {
	for _, node := range stack {
		if _, literal := node.(*ast.FuncLit); literal {
			return true
		}
	}
	return false
}

// execNodeAssigns reports whether node declares or assigns object,
// directly or through a pointer dereference, outside function literals.
func execNodeAssigns(info *types.Info, node ast.Node, object types.Object) bool {
	found := false
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			if _, nested := current.(*ast.FuncLit); nested {
				return false
			}
			if specification, ok := current.(*ast.ValueSpec); ok {
				for _, name := range specification.Names {
					found = found || info.Defs[name] == object
				}
				return !found
			}
			assignment, _ := current.(*ast.AssignStmt)
			if assignment == nil {
				return true
			}
			for _, target := range assignment.Lhs {
				if star, ok := ast.Unparen(target).(*ast.StarExpr); ok {
					target = star.X
				}
				if directObject(info, target) == object {
					found = true
				}
			}
			return !found
		},
	)
	return found
}

// execLocallyConstructed reports whether object is declared in body and
// every value assigned to it there is a new Cmd from exec.Command,
// exec.CommandContext, an exec.Cmd literal or a helper that
// returns one of the first two unchanged.
func execLocallyConstructed(
	info *types.Info,
	helpers execHelpers,
	body *ast.BlockStmt,
	object types.Object,
) bool {
	if object.Pos() < body.Pos() || object.Pos() >= body.End() {
		return false
	}
	constructed := true
	check := func(targets []ast.Expr, values []ast.Expr) {
		for index, target := range targets {
			if directObject(info, target) != object {
				continue
			}
			if len(values) == 0 {
				continue
			}
			if len(values) != len(targets) ||
				!execNewCmd(info, helpers, values[index]) {
				constructed = false
			}
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.RangeStmt:
				// A range key or value holds an existing element, not a new
				// Cmd.
				if directObject(info, node.Key) == object ||
					directObject(info, node.Value) == object {
					constructed = false
				}
			case *ast.AssignStmt:
				check(node.Lhs, node.Rhs)
			case *ast.ValueSpec:
				names := make([]ast.Expr, len(node.Names))
				for index, name := range node.Names {
					names[index] = name
				}
				check(names, node.Values)
			}
			return constructed
		},
	)
	return constructed
}

// execNewCmd reports whether expression builds a new Cmd, directly or
// through a helper that helpers finds.
func execNewCmd(info *types.Info, helpers execHelpers, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if unary, ok := expression.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		expression = ast.Unparen(unary.X)
	}
	if literal, ok := expression.(*ast.CompositeLit); ok {
		return namedReceiver(info.TypeOf(literal), "os/exec", "Cmd")
	}
	call, _ := expression.(*ast.CallExpr)
	if call == nil {
		return false
	}
	return execCommandConstructor(info, call) || execHelperCommandCall(info, helpers, call)
}

// execCalledFunction returns the package-level function or method that call
// invokes statically.
func execCalledFunction(info *types.Info, call *ast.CallExpr) *types.Func {
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		result, _ := info.Uses[function].(*types.Func)
		return result
	case *ast.SelectorExpr:
		result, _ := info.Uses[function.Sel].(*types.Func)
		return result
	}
	return nil
}

// execCmdEscapes reports whether body uses object in any way other than
// calling its methods, reading its fields, reading through its Process
// field, comparing it with nil or assigning it, or uses it inside a
// function literal.
func execCmdEscapes(info *types.Info, body *ast.BlockStmt, object types.Object) bool {
	escapes := false
	ast.PreorderStack(
		body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			if escapes {
				return false
			}
			identifier, _ := node.(*ast.Ident)
			if identifier == nil || info.Uses[identifier] != object {
				return true
			}
			escapes = execInFunctionLiteral(stack) ||
				!execBenignUse(info, identifier, stack)
			return false
		},
	)
	return escapes
}

func execBenignUse(info *types.Info, identifier *ast.Ident, stack []ast.Node) bool {
	parent := execParent(stack, 1)
	if assignment, ok := parent.(*ast.AssignStmt); ok {
		for _, target := range assignment.Lhs {
			if target == identifier {
				return true
			}
		}
		return false
	}
	if execNilComparison(info, parent, identifier) {
		return true
	}
	selector, _ := parent.(*ast.SelectorExpr)
	if selector == nil || selector.X != identifier {
		return false
	}
	// The receiver is a variable, so the selection is always recorded.
	if info.Selections[selector].Kind() == types.MethodVal {
		return execCalled(execParent(stack, 2), selector)
	}
	if selector.Sel.Name != "Process" {
		return true
	}
	grandparent := execParent(stack, 2)
	if execNilComparison(info, grandparent, selector) {
		return true
	}
	inner, _ := grandparent.(*ast.SelectorExpr)
	if inner == nil || inner.X != selector {
		return false
	}
	innerSelection := info.Selections[inner]
	return innerSelection != nil &&
		(innerSelection.Kind() != types.MethodVal ||
			execCalled(execParent(stack, 3), inner))
}

func execParent(stack []ast.Node, depth int) ast.Node {
	return stack[len(stack) - depth]
}

func execCalled(parent ast.Node, function ast.Expr) bool {
	call, _ := parent.(*ast.CallExpr)
	return call != nil && call.Fun == function
}

func execNilComparison(info *types.Info, parent ast.Node, operand ast.Expr) bool {
	binary, _ := parent.(*ast.BinaryExpr)
	return binary != nil &&
		(binary.Op == token.EQL || binary.Op == token.NEQ) &&
		(binary.X == operand && isNilIdentifierExpression(info, binary.Y) ||
			binary.Y == operand && isNilIdentifierExpression(info, binary.X))
}

// execDeferredCompletion reports whether body defers a Wait, Process.Wait
// or Process.Release on object outside function literals.
func execDeferredCompletion(info *types.Info, body *ast.BlockStmt, object types.Object) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested || found {
				return false
			}
			if deferred, ok := node.(*ast.DeferStmt); ok {
				found = execNodeCompletes(info, deferred, object)
			}
			return !found
		},
	)
	return found
}

// execNodeCompletes reports whether node calls cmd.Wait,
// cmd.Process.Wait or cmd.Process.Release on object outside function
// literals.
func execNodeCompletes(info *types.Info, node ast.Node, object types.Object) bool {
	found := false
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			if _, nested := current.(*ast.FuncLit); nested || found {
				return false
			}
			call, _ := current.(*ast.CallExpr)
			if call == nil {
				return true
			}
			if called, method := execCmdMethod(info, call);
				called == object && method == "Wait" {
				found = true
				return false
			}
			selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if selector == nil ||
				(selector.Sel.Name != "Wait" && selector.Sel.Name != "Release") {
				return true
			}
			process, _ := ast.Unparen(selector.X).(*ast.SelectorExpr)
			function := execCalledFunction(info, call)
			found = process != nil &&
				process.Sel.Name == "Process" &&
				directObject(info, process.X) == object &&
				function != nil &&
				function.Pkg() != nil &&
				function.Pkg().Path() == "os"
			return !found
		},
	)
	return found
}

// execStartCallFailed reports whether atom with outcome proves that the
// Start call itself returned a non-nil error, as in
// if command.Start() != nil.
func execStartCallFailed(info *types.Info, atom ast.Expr, outcome bool, start *ast.CallExpr) bool {
	binary, _ := atom.(*ast.BinaryExpr)
	if binary == nil ||
		!(binary.Op == token.NEQ && outcome || binary.Op == token.EQL && !outcome) {
		return false
	}
	return ast.Unparen(binary.X) == start && isNilIdentifierExpression(info, binary.Y) ||
		ast.Unparen(binary.Y) == start && isNilIdentifierExpression(info, binary.X)
}
