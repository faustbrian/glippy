package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type ineffectiveRecoverRule struct{}

// NewIneffectiveRecoverRule constructs the rule for recover calls that can
// never stop a panic.
func NewIneffectiveRecoverRule() Rule {
	return ineffectiveRecoverRule{}
}

func (ineffectiveRecoverRule) Metadata() Metadata {
	return Metadata{
		ID: "ineffective-recover",
		Summary: "detects recover calls that are not made directly by a deferred function",
		Documentation: "recover stops a panic only when a deferred function calls it directly. Called from a function literal that is invoked immediately or started with go, or deferred itself as defer recover(), it always returns nil, so the panic keeps unwinding and crashes the program even though the code looks like it handles it. Effective Go states that recover is only useful inside deferred functions, and the specification makes the return value nil whenever recover was not called directly by a deferred function.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"A recover call in a named function or method is not reported, because the function may be deferred by name elsewhere.",
			"A recover call in a function literal that is stored, passed as an argument, or returned is not reported, because the literal may be deferred later.",
			"No fix is offered because moving the recover call into the deferred function can change which panics are stopped.",
		},
		Examples: []Example{
			{
				Title: "Call recover directly in the deferred function",
				Incorrect: "defer func() { handle := func() { if r := recover(); r != nil { log.Print(r) } }; handle() }()",
				Correct: "defer func() { if r := recover(); r != nil { log.Print(r) } }()",
			},
		},
	}
}

func (ineffectiveRecoverRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("ineffective-recover requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("ineffective-recover requires a file")
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var stack []ast.Node
	var rangeErr error
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if rangeErr != nil {
				return false
			}
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			stack = append(stack, node)
			call, _ := node.(*ast.CallExpr)
			if call == nil || !recoverBuiltinCall(info, call) {
				return true
			}
			message := ineffectiveRecoverMessage(stack)
			if message == "" {
				return true
			}
			range_, err := ctx.Range(call)
			if err != nil {
				rangeErr = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "ineffective-recover",
					Message: message,
					Range: range_,
					Help: "call recover directly in the function that is deferred",
				},
			)
			return true
		},
	)
	if rangeErr != nil {
		return nil, rangeErr
	}
	return findings, nil
}

// ineffectiveRecoverMessage returns the report for the recover call at the
// top of the syntax stack, or an empty string when the call may run directly
// in a deferred function.
func ineffectiveRecoverMessage(stack []ast.Node) string {
	call := len(stack) - 1
	if call > 0 {
		if deferred, ok := stack[call - 1].(*ast.DeferStmt);
			ok && deferred.Call == stack[call] {
			return "defer recover() never stops a panic because recover is not called by a deferred function"
		}
	}
	for index := call - 1; index >= 0; index-- {
		switch stack[index].(type) {
		case *ast.FuncDecl:
			return ""
		case *ast.FuncLit:
			return ineffectiveRecoverLiteralMessage(stack, index)
		}
	}
	return ""
}

func ineffectiveRecoverLiteralMessage(stack []ast.Node, literal int) string {
	if literal < 1 {
		return ""
	}
	parent := literal - 1
	if paren, ok := stack[parent].(*ast.ParenExpr); ok && paren.X == stack[literal] {
		literal = parent
		parent--
		if parent < 0 {
			return ""
		}
	}
	invocation, _ := stack[parent].(*ast.CallExpr)
	if invocation == nil || invocation.Fun != stack[literal] {
		return ""
	}
	if parent > 0 {
		switch statement := stack[parent - 1].(type) {
		case *ast.DeferStmt:
			if statement.Call == invocation {
				return ""
			}
		case *ast.GoStmt:
			if statement.Call == invocation {
				return "recover in a function literal started with go never stops a panic because the literal is not deferred"
			}
		}
	}
	return "recover in an immediately invoked function literal never stops a panic because the literal is not deferred"
}

func recoverBuiltinCall(info *types.Info, call *ast.CallExpr) bool {
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if identifier == nil || len(call.Args) != 0 {
		return false
	}
	builtin, _ := info.Uses[identifier].(*types.Builtin)
	return builtin != nil && builtin.Name() == "recover"
}
