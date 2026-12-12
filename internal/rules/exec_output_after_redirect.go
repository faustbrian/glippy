package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

type execOutputAfterRedirectRule struct{}

// NewExecOutputAfterRedirectRule constructs the rule that reports
// Cmd.Output and Cmd.CombinedOutput on a command whose output is already
// redirected.
func NewExecOutputAfterRedirectRule() Rule {
	return execOutputAfterRedirectRule{}
}

func (execOutputAfterRedirectRule) Metadata() Metadata {
	return Metadata{
		ID: "exec-output-after-redirect",
		Summary: "detects Cmd.Output or CombinedOutput after Stdout or Stderr was set",
		Documentation: "Cmd.Output captures standard output itself and returns the error \"exec: Stdout already set\" without starting the command when Cmd.Stdout is not nil. Cmd.CombinedOutput does the same for Cmd.Stdout and also returns \"exec: Stderr already set\" when Cmd.Stderr is not nil. StdoutPipe and StderrPipe set those fields too. This rule reports Output after Stdout or StdoutPipe, and CombinedOutput after Stdout, Stderr or either pipe, on the same local Cmd variable when the redirect runs on every path to the call. A command returned by a same-package helper whose every return statement hands back a new command from exec.Command or exec.CommandContext unchanged counts as a new command. A *exec.Cmd parameter may point to the same command as another parameter, a field or a package variable, so its redirect holds only until a call or a write to a command through another name. Only values that are never nil count as a redirect: a nil assignment, or a value of interface type that may hold nil, does not.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"The command must be a local variable or parameter of type *exec.Cmd or exec.Cmd; commands held in fields, package variables or containers are not tracked.",
			"A redirect counts only when it runs on every path to the call: one set inside an if, switch, select or loop is forgotten after that statement, and one set in a loop body does not carry into the next iteration.",
			"A loop's condition and body are checked only for commands the loop never changes, since a later iteration may run after a reset; a call that fails on the first iteration of such a loop is not reported. A label that a goto names forgets every command, since a goto may reach it from before or after.",
			"A command is not tracked at all when the function names it other than as the receiver of a method call or field selection or as an assignment or declaration target, such as passing it to a call, copying it to an alias or using it as a range variable; when it is named inside a nested function literal or, for a function literal, declared outside it; when the address of its Stdout or Stderr field is taken; or when a *exec.Cmd variable is assigned anything but exec.Command, exec.CommandContext, the address of an exec.Cmd literal or a same-package helper that returns a new command from the first two unchanged, since it may then alias a command held in a field. A helper in another package, or one that changes the command or may return another command, is not followed.",
			"A *exec.Cmd parameter may point to the same command as another parameter, a receiver field or a package variable, so its redirect is forgotten at any call other than an os/exec function, a conversion or a builtin other than copy and clear, and at any write to a command, its Stdout or Stderr, or the address of either field, through a name other than the parameter or a local command the rule tracks. A redirect set through such another name is never carried to the parameter, because the two need not point to the same command.",
			"Assigning to or taking the address of the Stdout or Stderr field inside a branch or loop forgets that redirect after the statement.",
			"A value of interface type assigned to Stdout or Stderr may be nil and is not treated as a redirect.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Use the bytes Output returns",
				Incorrect: "command := exec.Command(\"git\", \"status\")\ncommand.Stdout = os.Stdout\noutput, err := command.Output()",
				Correct: "command := exec.Command(\"git\", \"status\")\noutput, err := command.Output()",
			},
		},
	}
}

// execRedirect records which output fields of a command are known to be set.
type execRedirect uint8

const (
	execRedirectStdout execRedirect = 1 << iota
	execRedirectStderr
)

type execRedirectState map[types.Object]execRedirect

func (state execRedirectState) clone() execRedirectState {
	result := make(execRedirectState, len(state))
	for object, redirect := range state {
		result[object] = redirect
	}
	return result
}

type execRedirectWalker struct {
	ctx *TypesContext
	escaped map[types.Object]bool
	// parameters holds the *exec.Cmd parameters of the walked function,
	// which may point to the same command as another name.
	parameters map[types.Object]bool
	gotoTargets map[string]bool
	findings []Finding
	failure error
}

func (execOutputAfterRedirectRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("exec-output-after-redirect requires type information")
	}
	var body *ast.BlockStmt
	switch function := node.(type) {
	case *ast.FuncDecl:
		body = function.Body
	case *ast.FuncLit:
		body = function.Body
	default:
		return nil, fmt.Errorf(
			"exec-output-after-redirect requires a function declaration or literal",
		)
	}
	if body == nil {
		return []Finding{}, nil
	}
	walker := &execRedirectWalker{
		ctx: ctx,
		escaped: execEscapedCommands(ctx.Info(), ctx.PackageSyntax(), node, body),
		parameters: execPointerParameters(ctx.Info(), node),
		gotoTargets: execGotoTargets(body),
		findings: make([]Finding, 0),
	}
	walker.statements(body.List, execRedirectState{})
	if walker.failure != nil {
		return nil, walker.failure
	}
	return walker.findings, nil
}

func (w *execRedirectWalker) statements(list []ast.Stmt, state execRedirectState) {
	for _, statement := range list {
		w.statement(statement, state)
	}
}

// statement checks one statement against state and updates state with the
// redirects that hold after it on every path.
func (w *execRedirectWalker) statement(statement ast.Stmt, state execRedirectState) {
	switch statement := statement.(type) {
	case nil:
		return
	case *ast.BlockStmt:
		w.statements(statement.List, state)
		return
	case *ast.LabeledStmt:
		if w.gotoTargets[statement.Label.Name] {
			// A goto can reach the label from anywhere in the function,
			// before or after it, so nothing is known there.
			clear(state)
		}
		w.statement(statement.Stmt, state)
		return
	case *ast.IfStmt:
		w.statement(statement.Init, state)
		w.check(statement.Cond, state)
		w.forgetParameters(statement.Cond, state)
		w.statements(statement.Body.List, state.clone())
		w.statement(statement.Else, state.clone())
	case *ast.ForStmt:
		w.statement(statement.Init, state)
		// The condition and body also run after the back edge, so drop
		// what any iteration may change before checking them.
		entry := state.clone()
		w.forget(statement, entry)
		w.check(statement.Cond, entry)
		w.statements(statement.Body.List, entry)
	case *ast.RangeStmt:
		w.check(statement.X, state)
		entry := state.clone()
		w.forget(statement, entry)
		w.statements(statement.Body.List, entry)
	case *ast.SwitchStmt:
		w.statement(statement.Init, state)
		w.check(statement.Tag, state)
		w.forgetParameters(statement.Tag, state)
		w.clauses(statement.Body, state)
	case *ast.TypeSwitchStmt:
		w.statement(statement.Init, state)
		w.check(statement.Assign, state)
		w.forgetParameters(statement.Assign, state)
		w.clauses(statement.Body, state)
	case *ast.SelectStmt:
		w.clauses(statement.Body, state)
	case *ast.GoStmt, *ast.DeferStmt:
	// The call runs later, so it is not checked against the current
	// state.
	default:
		w.check(statement, state)
	}
	w.forget(statement, state)
	w.record(statement, state)
}

func (w *execRedirectWalker) clauses(body *ast.BlockStmt, state execRedirectState) {
	for _, clause := range body.List {
		switch clause := clause.(type) {
		case *ast.CaseClause:
			w.statements(clause.Body, state.clone())
		case *ast.CommClause:
			branch := state.clone()
			w.statement(clause.Comm, branch)
			w.statements(clause.Body, branch)
		}
	}
}

// check reports Output and CombinedOutput calls in node, outside function
// literals, on commands whose output state already rejects them.
func (w *execRedirectWalker) check(node ast.Node, state execRedirectState) {
	if node == nil || len(state) == 0 {
		return
	}
	// A parameter that node may change through another name, before or
	// after the call, is not checked here.
	if len(w.parameters) != 0 {
		state = state.clone()
		w.forgetParameters(node, state)
	}
	info := w.ctx.Info()
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			if _, nested := current.(*ast.FuncLit); nested || w.failure != nil {
				return false
			}
			call, _ := current.(*ast.CallExpr)
			if call == nil {
				return true
			}
			object, method := execCmdMethod(info, call)
			redirect := state[object]
			var field string
			switch {
			case object == nil:
				return true
			case method == "Output" && redirect & execRedirectStdout != 0,
				method == "CombinedOutput" && redirect & execRedirectStdout != 0:
				field = "Stdout"
			case method == "CombinedOutput" && redirect & execRedirectStderr != 0:
				field = "Stderr"
			default:
				return true
			}
			range_, err := w.ctx.Range(call)
			if err != nil {
				w.failure = err
				return false
			}
			w.findings = append(
				w.findings,
				Finding{
					MessageKey: "output-after-redirect",
					Message: fmt.Sprintf(
						"Cmd.%s returns \"exec: %s already set\" because %s is already set on this command",
						method,
						field,
						field,
					),
					Range: range_,
					Help: fmt.Sprintf(
						"remove the %s redirect and use the bytes Cmd.%s returns, or keep the redirect and call Run",
						field,
						method,
					),
				},
			)
			return true
		},
	)
}

// forget drops the state of every tracked command that statement may change
// in a way record does not model, and the field bits it assigns.
func (w *execRedirectWalker) forget(statement ast.Stmt, state execRedirectState) {
	w.forgetParameters(statement, state)
	for object := range state {
		replaced, fields := execCommandChanges(w.ctx.Info(), statement, object)
		if replaced {
			delete(state, object)
			continue
		}
		state[object] &^= fields
	}
}

// record adds the redirects that statement makes on every path through it.
func (w *execRedirectWalker) record(statement ast.Stmt, state execRedirectState) {
	info := w.ctx.Info()
	defer func() {
		for object, escaped := range w.escaped {
			if escaped {
				delete(state, object)
			}
		}
	}()
	switch statement := statement.(type) {
	case *ast.AssignStmt:
		w.recordCalls(statement, state)
		if len(statement.Lhs) != len(statement.Rhs) ||
			statement.Tok != token.ASSIGN && statement.Tok != token.DEFINE {
			return
		}
		for index, target := range statement.Lhs {
			value := statement.Rhs[index]
			if object := execCommandVariable(info, target); object != nil {
				if redirect := execLiteralRedirect(info, value); redirect != 0 {
					state[object] = redirect
				}
				continue
			}
			selector, _ := ast.Unparen(target).(*ast.SelectorExpr)
			if selector == nil {
				continue
			}
			object := execCommandVariable(info, selector.X)
			redirect := execRedirectField(selector.Sel.Name)
			if object != nil && redirect != 0 && execRedirectValue(info, value) {
				state[object] |= redirect
			}
		}
	case *ast.DeclStmt:
		// A declaration statement always holds a GenDecl.
		for _, spec := range statement.Decl.(*ast.GenDecl).Specs {
			value, _ := spec.(*ast.ValueSpec)
			if value == nil || len(value.Names) != len(value.Values) {
				continue
			}
			for index, name := range value.Names {
				object := execCommandVariable(info, name)
				redirect := execLiteralRedirect(info, value.Values[index])
				if object != nil && redirect != 0 {
					state[object] = redirect
				}
			}
		}
	case *ast.ExprStmt:
		w.recordCalls(statement, state)
	}
}

// recordCalls records the StdoutPipe and StderrPipe calls in statement.
func (w *execRedirectWalker) recordCalls(statement ast.Stmt, state execRedirectState) {
	info := w.ctx.Info()
	for _, call := range directStatementCalls(statement) {
		object, method := execCmdMethod(info, call)
		if !execCommandObject(object) {
			continue
		}
		switch method {
		case "StdoutPipe":
			state[object] |= execRedirectStdout
		case "StderrPipe":
			state[object] |= execRedirectStderr
		}
	}
}

func execRedirectField(name string) execRedirect {
	switch name {
	case "Stdout":
		return execRedirectStdout
	case "Stderr":
		return execRedirectStderr
	}
	return 0
}

// execCommandVariable returns the local variable or parameter that
// expression names when it holds an exec.Cmd or *exec.Cmd.
func execCommandVariable(info *types.Info, expression ast.Expr) types.Object {
	object := directObject(info, expression)
	if !execCommandObject(object) {
		return nil
	}
	return object
}

// execCommandObject reports whether object is a local variable or parameter
// of type exec.Cmd or *exec.Cmd.
func execCommandObject(object types.Object) bool {
	variable, _ := object.(*types.Var)
	return variable != nil &&
		!variable.IsField() &&
		variable.Pkg() != nil &&
		variable.Parent() != variable.Pkg().Scope() &&
		execCommandType(variable.Type())
}

func execCommandType(type_ types.Type) bool {
	if pointer, ok := types.Unalias(type_).(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "os/exec" &&
		named.Obj().Name() == "Cmd"
}

// execRedirectValue reports whether value, assigned to an io.Writer field,
// is never nil: it has a concrete type, so the interface it becomes always
// holds a type.
func execRedirectValue(info *types.Info, value ast.Expr) bool {
	type_ := info.TypeOf(value)
	if basic, ok := type_.(*types.Basic); ok && basic.Kind() == types.UntypedNil {
		return false
	}
	return !types.IsInterface(type_)
}

// execLiteralRedirect returns the redirects set by an exec.Cmd composite
// literal, or by the address of one.
func execLiteralRedirect(info *types.Info, value ast.Expr) execRedirect {
	value = ast.Unparen(value)
	if unary, ok := value.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		value = ast.Unparen(unary.X)
	}
	literal, _ := value.(*ast.CompositeLit)
	if literal == nil || !execCommandType(info.TypeOf(literal)) {
		return 0
	}
	var redirect execRedirect
	// exec.Cmd has unexported fields, so a literal outside os/exec is
	// always keyed.
	for _, element := range literal.Elts {
		pair := element.(*ast.KeyValueExpr)
		key := pair.Key.(*ast.Ident)
		if execRedirectValue(info, pair.Value) {
			redirect |= execRedirectField(key.Name)
		}
	}
	return redirect
}

// execCommandChanges reports how node may change object in ways the walker
// does not follow. replaced is true for any use other than a method call or
// a field selection, since the command may then be replaced or changed
// elsewhere. fields holds the Stdout and Stderr fields that node assigns.
func execCommandChanges(
	info *types.Info,
	node ast.Node,
	object types.Object,
) (replaced bool, fields execRedirect) {
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			identifier, _ := current.(*ast.Ident)
			if replaced || identifier == nil || info.ObjectOf(identifier) != object {
				return !replaced
			}
			selector, _ := stack[len(stack) - 1].(*ast.SelectorExpr)
			if selector == nil || selector.X != identifier {
				replaced = true
				return false
			}
			// Taking a field's address escapes the command, so only an
			// assignment changes a tracked field here.
			if assignment, ok := stack[len(stack) - 2].(*ast.AssignStmt); ok {
				for _, target := range assignment.Lhs {
					if ast.Unparen(target) == selector {
						fields |= execRedirectField(selector.Sel.Name)
					}
				}
			}
			return false
		},
	)
	return replaced, fields
}

// execEscapedCommands returns the commands in body that an alias, a function
// literal or a call could change behind the walker's back:
//   - every command named anywhere except as the receiver of a method call or
//     field selection, or as an assignment or declaration target;
//   - every command named inside a nested function literal, or declared
//     outside function, which a sibling closure may change;
//   - every command whose Stdout or Stderr field has its address taken;
//   - every *exec.Cmd variable assigned anything but a new command, since it
//     may alias a command held elsewhere.
func execEscapedCommands(
	info *types.Info,
	syntax *PackageSyntax,
	function ast.Node,
	body *ast.BlockStmt,
) map[types.Object]bool {
	escaped := make(map[types.Object]bool)
	ast.PreorderStack(
		body,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			identifier, _ := current.(*ast.Ident)
			object := info.ObjectOf(identifier)
			if identifier == nil || !execCommandObject(object) {
				return true
			}
			outside := object.Pos() < function.Pos() || object.Pos() >= function.End()
			for _, ancestor := range stack {
				_, literal := ancestor.(*ast.FuncLit)
				outside = outside || literal
			}
			escaped[object] = escaped[object] ||
				outside ||
				execCommandEscapes(info, syntax, identifier, stack)
			return true
		},
	)
	return escaped
}

// execCommandEscapes reports whether the use of identifier, a command, at the
// top of stack lets something other than the walker change it.
func execCommandEscapes(
	info *types.Info,
	syntax *PackageSyntax,
	identifier *ast.Ident,
	stack []ast.Node,
) bool {
	switch parent := stack[len(stack) - 1].(type) {
	case *ast.SelectorExpr:
		// A local variable is never the selected name, so identifier is
		// the receiver of a method call or field selection.
		index := len(stack) - 2
		for {
			if _, paren := stack[index].(*ast.ParenExpr); !paren {
				break
			}
			index--
		}
		unary, _ := stack[index].(*ast.UnaryExpr)
		return unary != nil &&
			unary.Op == token.AND &&
			execRedirectField(parent.Sel.Name) != 0
	case *ast.AssignStmt:
		for index, target := range parent.Lhs {
			if target == identifier {
				return len(parent.Lhs) != len(parent.Rhs) ||
					!execNewCommand(info, syntax, identifier, parent.Rhs[index])
			}
		}
	case *ast.ValueSpec:
		for index, name := range parent.Names {
			if name == identifier {
				return len(parent.Values) != 0 &&
					(len(parent.Values) != len(parent.Names) ||
						!execNewCommand(
							info,
							syntax,
							identifier,
							parent.Values[index],
						))
			}
		}
	}
	return true
}

// execNewCommand reports whether value, assigned to identifier, cannot alias
// a command held elsewhere: identifier holds an exec.Cmd value, or value is
// a call to exec.Command, exec.CommandContext or a helper in syntax that
// returns one unchanged, or the address of an exec.Cmd literal.
func execNewCommand(
	info *types.Info,
	syntax *PackageSyntax,
	identifier *ast.Ident,
	value ast.Expr,
) bool {
	if _, pointer := types.Unalias(info.ObjectOf(identifier).Type()).(*types.Pointer);
		!pointer {
		return true
	}
	switch value := ast.Unparen(value).(type) {
	case *ast.UnaryExpr:
		_, literal := ast.Unparen(value.X).(*ast.CompositeLit)
		return value.Op == token.AND && literal
	case *ast.CallExpr:
		return execCommandConstructor(info, value) ||
			execHelperCommandCall(info, syntax, value)
	}
	return false
}

// execGotoTargets returns the labels that a goto in body names.
func execGotoTargets(body *ast.BlockStmt) map[string]bool {
	targets := make(map[string]bool)
	ast.Inspect(
		body,
		func(current ast.Node) bool {
			branch, _ := current.(*ast.BranchStmt)
			if branch != nil && branch.Tok == token.GOTO {
				targets[branch.Label.Name] = true
			}
			return true
		},
	)
	return targets
}

// execPointerParameters returns the *exec.Cmd parameters of function.
func execPointerParameters(info *types.Info, function ast.Node) map[types.Object]bool {
	var signature *ast.FuncType
	switch function := function.(type) {
	case *ast.FuncDecl:
		signature = function.Type
	case *ast.FuncLit:
		signature = function.Type
	}
	parameters := make(map[types.Object]bool)
	for _, field := range signature.Params.List {
		for _, name := range field.Names {
			object := info.Defs[name]
			if !execCommandObject(object) {
				continue
			}
			if _, pointer := types.Unalias(object.Type()).(*types.Pointer); pointer {
				parameters[object] = true
			}
		}
	}
	return parameters
}

// forgetParameters drops the state of every tracked *exec.Cmd parameter
// that node may change through another name. The caller may pass the same
// command as another parameter, or keep it in a field or package variable,
// so any call other than an os/exec function or a builtin that cannot
// write a command, and any write to a command through a name that may
// point to it, may reset its Stdout or Stderr.
func (w *execRedirectWalker) forgetParameters(node ast.Node, state execRedirectState) {
	for object := range state {
		if w.parameters[object] && w.mayChangeThroughAlias(node, object) {
			delete(state, object)
		}
	}
}

// mayChangeThroughAlias reports whether node, outside function literals,
// calls a function that may write a command or writes a command, or takes
// the address of its Stdout or Stderr, through a name other than parameter
// and the commands the walker proves are new.
func (w *execRedirectWalker) mayChangeThroughAlias(node ast.Node, parameter types.Object) bool {
	if node == nil {
		return false
	}
	info := w.ctx.Info()
	found := false
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			switch current := current.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				found = found || execCallMayWriteCommand(info, current)
			case *ast.AssignStmt:
				for _, target := range current.Lhs {
					found = found || w.aliasWrite(target, parameter)
				}
			case *ast.RangeStmt:
				found = found ||
					current.Tok == token.ASSIGN &&
						(w.aliasWrite(current.Key, parameter) ||
							w.aliasWrite(current.Value, parameter))
			case *ast.UnaryExpr:
				selector, _ := ast.Unparen(current.X).(*ast.SelectorExpr)
				found = found ||
					current.Op == token.AND &&
						selector != nil &&
						w.aliasFieldWrite(selector, parameter)
			}
			return !found
		},
	)
	return found
}

// execCallMayWriteCommand reports whether call may change a command the
// caller cannot see: it is not a conversion, a builtin other than copy and
// clear, or a function or method of os/exec, none of which resets another
// command's output fields.
func execCallMayWriteCommand(info *types.Info, call *ast.CallExpr) bool {
	if info.Types[call.Fun].IsType() {
		return false
	}
	if builtin, ok := info.Uses[execCalledName(call)].(*types.Builtin); ok {
		return builtin.Name() == "copy" || builtin.Name() == "clear"
	}
	function := typeutil.StaticCallee(info, call)
	return function == nil || function.Pkg() == nil || function.Pkg().Path() != "os/exec"
}

// execCalledName returns the identifier call names directly, if any.
func execCalledName(call *ast.CallExpr) *ast.Ident {
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	return identifier
}

// aliasWrite reports whether assigning to target may change the command
// parameter points to: target is a whole exec.Cmd value other than a
// command the walker proves is new, or the Stdout or Stderr field of such
// a command.
func (w *execRedirectWalker) aliasWrite(target ast.Expr, parameter types.Object) bool {
	if target == nil {
		return false
	}
	target = ast.Unparen(target)
	if selector, ok := target.(*ast.SelectorExpr);
		ok && w.aliasFieldWrite(selector, parameter) {
		return true
	}
	type_ := w.ctx.Info().TypeOf(target)
	if _, pointer := types.Unalias(type_).(*types.Pointer); pointer || !execCommandType(type_) {
		return false
	}
	return !w.ownCommand(target, parameter)
}

// aliasFieldWrite reports whether selector names the Stdout or Stderr field
// of a command that may be the one parameter points to.
func (w *execRedirectWalker) aliasFieldWrite(
	selector *ast.SelectorExpr,
	parameter types.Object,
) bool {
	return execRedirectField(selector.Sel.Name) != 0 &&
		execCommandType(w.ctx.Info().TypeOf(selector.X)) &&
		!w.ownCommand(selector.X, parameter)
}

// ownCommand reports whether expression names parameter itself or a
// command variable that cannot point to the command parameter holds: a
// local the walker tracks that does not escape, other than another
// parameter.
func (w *execRedirectWalker) ownCommand(expression ast.Expr, parameter types.Object) bool {
	object := directObject(w.ctx.Info(), expression)
	return object == parameter ||
		execCommandObject(object) && !w.escaped[object] && !w.parameters[object]
}
