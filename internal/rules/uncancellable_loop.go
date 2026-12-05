package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type uncancellableLoopRule struct{}

// NewUncancellableLoopRule constructs the rule for endless blocking loops
// that ignore the function's context.
func NewUncancellableLoopRule() Rule {
	return uncancellableLoopRule{}
}

func (uncancellableLoopRule) Metadata() Metadata {
	return Metadata{
		ID: "uncancellable-loop",
		Summary: "detects endless blocking loops that ignore the function's context",
		Documentation: "A function that takes a context.Context promises to stop when the context is canceled. An endless for loop that blocks on each iteration, receiving from a channel, sending, selecting or sleeping, but never looks at any context keeps running after cancellation, holds its goroutine and resources until the process exits, and makes shutdown wait for a timeout. Check ctx.Done() in a select or ctx.Err() on each iteration, or pass the context to the blocking call.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only for loops without a condition, in functions with a context.Context parameter, are checked; range loops, such as ranging over a channel until it is closed, and loops with a condition are not.",
			"A loop counts as context-aware when its body uses any value of type context.Context, including passing one to a call that may ignore it.",
			"A loop counts as blocking when its body, outside nested function literals, receives from or sends on a channel outside a select with a default case, has a select without a default case, or calls time.Sleep; other blocking calls, such as network reads, are not recognized.",
			"No fix is offered because the right cancellation check is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Stop the loop on cancellation",
				Incorrect: "func poll(ctx context.Context, jobs <-chan Job) {\n\tfor {\n\t\thandle(<-jobs)\n\t}\n}",
				Correct: "func poll(ctx context.Context, jobs <-chan Job) {\n\tfor {\n\t\tselect {\n\t\tcase job := <-jobs:\n\t\t\thandle(job)\n\t\tcase <-ctx.Done():\n\t\t\treturn\n\t\t}\n\t}\n}",
			},
		},
	}
}

func (uncancellableLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	info, body, err := uncancellableFunction(ctx, node, "uncancellable-loop")
	if err != nil || body == nil {
		return nil, err
	}
	findings := make([]Finding, 0)
	var walkErr error
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if walkErr != nil {
				return false
			}
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ForStmt:
				if value.Cond != nil ||
					!uncancellableBlocks(info, value.Body) ||
					uncancellableUsesContext(info, value) {
					return true
				}
				keyword := &ast.Ident{NamePos: value.For, Name: "for"}
				range_, err := ctx.Range(keyword)
				if err != nil {
					walkErr = err
					return false
				}
				findings = append(
					findings,
					Finding{
						MessageKey: "uncancellable-loop",
						Message: "this endless loop blocks on every iteration but never checks a context, so it keeps running after the function's context is canceled",
						Range: range_,
						Help: "check ctx.Done() in a select or ctx.Err() on each iteration",
					},
				)
			}
			return true
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// uncancellableFunction returns the body of a function declaration or
// literal that has a context.Context parameter.
func uncancellableFunction(
	ctx *TypesContext,
	node ast.Node,
	rule string,
) (*types.Info, *ast.BlockStmt, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, nil, fmt.Errorf("%s requires type information", rule)
	}
	var signature *ast.FuncType
	var body *ast.BlockStmt
	switch value := node.(type) {
	case *ast.FuncDecl:
		signature, body = value.Type, value.Body
	case *ast.FuncLit:
		signature, body = value.Type, value.Body
	default:
		return nil, nil, fmt.Errorf("%s requires a function", rule)
	}
	if body == nil || signature.Params == nil {
		return nil, nil, nil
	}
	info := ctx.Info()
	for _, field := range signature.Params.List {
		if uncancellableContext(info.TypeOf(field.Type)) {
			return info, body, nil
		}
	}
	return nil, nil, nil
}

func uncancellableContext(type_ types.Type) bool {
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "context" &&
		named.Obj().Name() == "Context"
}

// uncancellableBlocks reports whether a loop body can block: it sends or
// receives outside a select with a default case, has a select without one,
// or calls time.Sleep, outside nested function literals.
func uncancellableBlocks(info *types.Info, body *ast.BlockStmt) bool {
	blocks := false
	var visit func(ast.Node) bool
	visit = func(node ast.Node) bool {
		if blocks {
			return false
		}
		switch value := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.SelectStmt:
			if !uncancellableSelectDefault(value) {
				blocks = true
				return false
			}
			// A select with a default never waits; only its case bodies can.
			for _, clause := range value.Body.List {
				for _, statement := range clause.(*ast.CommClause).Body {
					ast.Inspect(statement, visit)
				}
			}
			return false
		case *ast.SendStmt:
			blocks = true
		case *ast.UnaryExpr:
			blocks = value.Op == token.ARROW
		case *ast.CallExpr:
			if selector, ok := ast.Unparen(value.Fun).(*ast.SelectorExpr); ok {
				function, _ := info.Uses[selector.Sel].(*types.Func)
				blocks = function != nil &&
					function.Pkg() != nil &&
					function.Pkg().Path() == "time" &&
					function.Name() == "Sleep"
			}
		}
		return !blocks
	}
	ast.Inspect(body, visit)
	return blocks
}

func uncancellableSelectDefault(statement *ast.SelectStmt) bool {
	for _, clause := range statement.Body.List {
		if clause.(*ast.CommClause).Comm == nil {
			return true
		}
	}
	return false
}

// uncancellableUsesContext reports whether a loop uses any context value.
func uncancellableUsesContext(info *types.Info, loop *ast.ForStmt) bool {
	uses := false
	ast.Inspect(
		loop,
		func(node ast.Node) bool {
			if uses {
				return false
			}
			if expression, ok := node.(ast.Expr);
				ok && uncancellableContext(info.TypeOf(expression)) {
				uses = true
			}
			return !uses
		},
	)
	return uses
}
