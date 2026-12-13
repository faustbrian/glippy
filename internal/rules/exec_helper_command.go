package rules

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

// execHelpers finds the helpers whose calls build a new command: those
// declared in the analysed package, found through its syntax, and, where
// effect facts are loaded, those in other packages.
type execHelpers struct {
	syntax *PackageSyntax
	effects EffectFacts
}

// execHelpers returns the helpers the context's function can follow.
func (c *ControlFlowContext) execHelpers() execHelpers {
	return execHelpers{syntax: c.PackageSyntax(), effects: c.effects}
}

// execHelperCommandCall reports whether call statically invokes a function
// or method whose only result is a *exec.Cmd that every return statement
// builds with exec.Command or exec.CommandContext and hands back
// unchanged, so the caller holds a new command that nothing else
// references. A function in the analysed package is checked through its
// syntax; one in another package counts when the effect facts record it.
func execHelperCommandCall(info *types.Info, helpers execHelpers, call *ast.CallExpr) bool {
	function := typeutil.StaticCallee(info, call)
	if function == nil {
		return false
	}
	local, _ := helpers.syntax.memoized(
		"exec/helper-commands-v1",
		func() any {
			return execHelperCommands(info, helpers.syntax)
		},
	).(map[types.Object]bool)
	return local[function.Origin()] ||
		helpers.effects != nil && helpers.effects.NewExecCommandResult(function)
}

// execHelperCommands returns the functions and methods in syntax that
// return a new, unchanged command on every return statement.
func execHelperCommands(info *types.Info, syntax *PackageSyntax) map[types.Object]bool {
	helpers := make(map[types.Object]bool)
	for index := 0; index < syntax.Len(); index++ {
		for _, declaration := range syntax.At(index).Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function != nil && ExecNewCommandHelper(info, function) {
				helpers[info.Defs[function.Name]] = true
			}
		}
	}
	return helpers
}

// ExecNewCommandHelper reports whether function has one unnamed *exec.Cmd
// result and every return statement in its body builds a new command with
// exec.Command or exec.CommandContext and hands it back unchanged.
func ExecNewCommandHelper(info *types.Info, function *ast.FuncDecl) bool {
	return function.Body != nil &&
		execSingleCommandResult(info, function.Type) &&
		execReturnsNewCommand(info, function.Body)
}

// execSingleCommandResult reports whether function has exactly one unnamed
// result of type *exec.Cmd. A named result is left out, since a bare return
// may hand back whatever it holds.
func execSingleCommandResult(info *types.Info, function *ast.FuncType) bool {
	if function.Results == nil ||
		len(function.Results.List) != 1 ||
		len(function.Results.List[0].Names) != 0 {
		return false
	}
	pointer, _ := info.TypeOf(function.Results.List[0].Type).(*types.Pointer)
	return pointer != nil && execCommandType(pointer)
}

// execReturnsNewCommand reports whether every return statement in body,
// outside function literals, yields a call to exec.Command or
// exec.CommandContext, or a local variable of body that holds only such
// calls and is used for nothing but being returned.
func execReturnsNewCommand(info *types.Info, body *ast.BlockStmt) bool {
	fresh := true
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				if !fresh {
					return false
				}
				// The function has one unnamed result, so every return
				// statement holds exactly one value.
				result := node.Results[0]
				if execCommandConstructor(info, result) {
					return true
				}
				object := directObject(info, result)
				fresh = object != nil && execOnlyReturned(info, body, object)
			}
			return fresh
		},
	)
	return fresh
}

// execCommandConstructor reports whether expression calls exec.Command or
// exec.CommandContext.
func execCommandConstructor(info *types.Info, expression ast.Expr) bool {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil {
		return false
	}
	function := typeutil.StaticCallee(info, call)
	return function != nil &&
		function.Pkg() != nil &&
		function.Pkg().Path() == "os/exec" &&
		(function.Name() == "Command" || function.Name() == "CommandContext")
}

// execOnlyReturned reports whether body defines object with a call to
// exec.Command or exec.CommandContext and every other use of it assigns it
// such a call or returns it from the function itself. A variable defined
// elsewhere, or implicitly by a type switch guard, has no such definition.
func execOnlyReturned(info *types.Info, body *ast.BlockStmt, object types.Object) bool {
	only := true
	defined := false
	ast.PreorderStack(
		body,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			identifier, _ := node.(*ast.Ident)
			if !only || identifier == nil || info.ObjectOf(identifier) != object {
				return only
			}
			only = !execInFunctionLiteral(stack) &&
				execReturnedOrConstructed(info, identifier, stack[len(stack) - 1])
			defined = defined || info.Defs[identifier] == object
			return false
		},
	)
	return only && defined
}

// execReturnedOrConstructed reports whether identifier, under parent, is a
// return value or the target of a new command.
func execReturnedOrConstructed(info *types.Info, identifier *ast.Ident, parent ast.Node) bool {
	switch parent := parent.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.AssignStmt:
		for index, target := range parent.Lhs {
			if target == identifier {
				return len(parent.Lhs) == len(parent.Rhs) &&
					execCommandConstructor(info, parent.Rhs[index])
			}
		}
	case *ast.ValueSpec:
		for index, name := range parent.Names {
			if name == identifier {
				return len(parent.Names) == len(parent.Values) &&
					execCommandConstructor(info, parent.Values[index])
			}
		}
	}
	return false
}
