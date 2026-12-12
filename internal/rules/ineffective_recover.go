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
		Summary: "detects recover calls in function literals that run in place or in a new goroutine",
		Documentation: "recover stops a panic only when a deferred function calls it directly. In a function literal that is invoked in place or started with go, recover always returns nil, whether it is called directly or deferred as defer recover(), because the literal is not deferred: called directly, recover is not called by a deferred function, and deferred, it runs before the panic is visible to it. go recover() runs in a new goroutine and never sees the panic. The panic keeps unwinding and crashes the program even though the code looks like it handles it. Effective Go states that recover is only useful inside deferred functions, and the specification makes the return value nil whenever recover was not called directly by a deferred function.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness, PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"A recover call or defer recover() in a named function or method is not reported, because the function may be deferred by name elsewhere, so defer recover() directly in main is not reported.",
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
		if started, ok := stack[call - 1].(*ast.GoStmt); ok && started.Call == stack[call] {
			return "go recover() never stops a panic because it runs in a new goroutine"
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

// ineffectiveRecoverLiteralMessage reports a recover call, or a deferred
// recover call, whose innermost enclosing function literal is invoked in
// place or started with go rather than deferred. Either way recover cannot
// see a panic: called directly it is not called by a deferred function, and
// deferred it runs too early in a function that is not itself deferred.
func ineffectiveRecoverLiteralMessage(stack []ast.Node, literal int) string {
	parent := literal - 1
	for parent >= 0 {
		paren, ok := stack[parent].(*ast.ParenExpr)
		if !ok || paren.X != stack[literal] {
			break
		}
		literal = parent
		parent--
	}
	if parent < 0 {
		return ""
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
