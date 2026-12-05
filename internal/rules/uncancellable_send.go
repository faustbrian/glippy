package rules

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type uncancellableSendRule struct{}

// NewUncancellableSendRule constructs the restriction rule for channel sends
// that ignore the function's context.
func NewUncancellableSendRule() Rule {
	return uncancellableSendRule{}
}

func (uncancellableSendRule) Metadata() Metadata {
	return Metadata{
		ID: "uncancellable-send",
		Summary: "detects channel sends that cannot be canceled through the function's context",
		Documentation: "A function that takes a context.Context promises to stop when the context is canceled. A plain channel send, or a select whose only cases are sends, blocks until a receiver is ready, so if the receiver goes away the function never returns. This restriction rule asks for every such send to wait on cancellation too: send inside a select that also receives from ctx.Done(). Many sends cannot block in practice, because the caller buffers the channel or its receivers always drain it, so the rule is opt-in; abandoned-unbuffered-send reports the narrow form that leaks for certain.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only functions with a context.Context parameter are checked, and only their own statements; a function literal is checked against its own parameters, so a goroutine closure that only captures the context is not.",
			"A send on a local channel made in the same function with a non-zero buffer is not reported; a channel buffered by a caller is, because its capacity is not visible here.",
			"A select counts as cancellable when it has a default case or any receive case, not only a receive from ctx.Done().",
			"No fix is offered because the right cancellation path is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Send inside a select on cancellation",
				Incorrect: "func produce(ctx context.Context, out chan<- Item) {\n\tfor _, item := range items {\n\t\tout <- item\n\t}\n}",
				Correct: "func produce(ctx context.Context, out chan<- Item) error {\n\tfor _, item := range items {\n\t\tselect {\n\t\tcase out <- item:\n\t\tcase <-ctx.Done():\n\t\t\treturn ctx.Err()\n\t\t}\n\t}\n\treturn nil\n}",
			},
		},
	}
}

func (uncancellableSendRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	info, body, err := uncancellableFunction(ctx, node, "uncancellable-send")
	if err != nil || body == nil {
		return nil, err
	}
	bounded := uncancellableBoundedChannels(info, body)
	findings := make([]Finding, 0)
	var walkErr error
	report := func(at ast.Node) {
		if walkErr != nil {
			return
		}
		range_, err := ctx.Range(at)
		if err != nil {
			walkErr = err
			return
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "uncancellable-send",
				Message: "this send blocks until a receiver is ready and ignores the function's context, so it never returns if the receiver is gone",
				Range: range_,
				Help: "send inside a select that also waits on ctx.Done()",
			},
		)
	}
	var visit func(ast.Node) bool
	visit = func(node ast.Node) bool {
		if walkErr != nil {
			return false
		}
		switch value := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.SelectStmt:
			escapes := uncancellableSelectEscapes(value)
			for _, clause := range value.Body.List {
				communication := clause.(*ast.CommClause)
				if send, ok := communication.Comm.(*ast.SendStmt);
					ok &&
						!escapes &&
						!uncancellableBounded(info, bounded, send.Chan) {
					report(send)
					escapes = true
				}
				for _, statement := range communication.Body {
					ast.Inspect(statement, visit)
				}
			}
			return false
		case *ast.SendStmt:
			if !uncancellableBounded(info, bounded, value.Chan) {
				report(value)
			}
		}
		return true
	}
	ast.Inspect(body, visit)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// uncancellableSelectEscapes reports whether a select can leave without
// sending: it has a default case or a receive case.
func uncancellableSelectEscapes(statement *ast.SelectStmt) bool {
	for _, clause := range statement.Body.List {
		communication := clause.(*ast.CommClause)
		if communication.Comm == nil {
			return true
		}
		if _, send := communication.Comm.(*ast.SendStmt); !send {
			return true
		}
	}
	return false
}

// uncancellableBoundedChannels returns the local channels made in the body
// with a buffer that is not constant zero.
func uncancellableBoundedChannels(info *types.Info, body *ast.BlockStmt) map[*types.Var]bool {
	bounded := make(map[*types.Var]bool)
	record := func(name *ast.Ident, value ast.Expr) {
		call, ok := ast.Unparen(value).(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return
		}
		function, _ := ast.Unparen(call.Fun).(*ast.Ident)
		if function == nil || function.Name != "make" {
			return
		}
		if _, builtin := info.Uses[function].(*types.Builtin); !builtin {
			return
		}
		if tv, found := info.Types[call.Args[1]]; found && tv.Value != nil {
			if size, exact := constant.Int64Val(tv.Value); exact && size == 0 {
				return
			}
		}
		if variable, ok := info.Defs[name].(*types.Var); ok {
			bounded[variable] = true
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.AssignStmt:
				if value.Tok == token.DEFINE && len(value.Lhs) == len(value.Rhs) {
					for index, target := range value.Lhs {
						if name, ok := target.(*ast.Ident); ok {
							record(name, value.Rhs[index])
						}
					}
				}
			case *ast.ValueSpec:
				for index, name := range value.Names {
					if index < len(value.Values) {
						record(name, value.Values[index])
					}
				}
			}
			return true
		},
	)
	return bounded
}

func uncancellableBounded(info *types.Info, bounded map[*types.Var]bool, channel ast.Expr) bool {
	identifier, _ := ast.Unparen(channel).(*ast.Ident)
	if identifier == nil {
		return false
	}
	variable, _ := info.Uses[identifier].(*types.Var)
	return variable != nil && bounded[variable]
}
