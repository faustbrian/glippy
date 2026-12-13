package analysis

import (
	"go/ast"
	"go/types"
	"slices"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/types/typeutil"
)

// httpResponseParameterNodeEffect classifies what one graph node does to the
// body of a *http.Response parameter: Body.Close and a helper that closes
// or takes over the body on every path end it, reads of Body, fields and
// the Cookies, Location and ProtoAtLeast methods borrow it, and other uses
// of Body, other methods such as Write, and passing the response where the
// parameter is not a *http.Response make the summary unknown. The general
// summary and parameterUsesFollowed handle every other use.
func (a *parameterEffectAnalysis) httpResponseParameterNodeEffect(
	info *types.Info,
	node ast.Node,
	parameter types.Object,
) (rules.ParameterEffectKind, bool) {
	var effect rules.ParameterEffectKind
	ambiguous := false
	ast.PreorderStack(
		node,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			if _, nested := current.(*ast.FuncLit); nested || effect != 0 || ambiguous {
				return false
			}
			identifier, ok := current.(*ast.Ident)
			if !ok || info.Uses[identifier] != parameter {
				return true
			}
			switch parent := httpResponseAncestor(stack, 1).(type) {
			case *ast.SelectorExpr:
				effect, ambiguous = a.httpResponseSelectorEffect(
					info,
					parent,
					stack[:len(stack) - 1],
				)
			case *ast.CallExpr:
				index := slices.Index(parent.Args, ast.Expr(identifier))
				_, _, response := rules.HTTPResponseParameter(info, parent, index)
				ambiguous = !response &&
					!rules.FormattingBorrow(info, parent, index)
			}
			return false
		},
	)
	return effect, ambiguous
}

// httpResponseSelectorEffect classifies a field or method selected on the
// parameter, given the selector's ancestors.
func (a *parameterEffectAnalysis) httpResponseSelectorEffect(
	info *types.Info,
	selector *ast.SelectorExpr,
	stack []ast.Node,
) (rules.ParameterEffectKind, bool) {
	if info.Selections[selector].Kind() == types.MethodVal {
		switch selector.Sel.Name {
		case "Cookies", "Location", "ProtoAtLeast":
			return 0, false
		}
		return 0, true
	}
	if selector.Sel.Name != "Body" {
		return 0, false
	}
	switch parent := httpResponseAncestor(stack, 1).(type) {
	case *ast.SelectorExpr:
		// A method of the body: Close ends it, and any other, such as
		// Read, borrows it.
		call, _ := httpResponseAncestor(stack, 2).(*ast.CallExpr)
		if call == nil || call.Fun != parent {
			return 0, true
		}
		if parent.Sel.Name == "Close" && len(call.Args) == 0 {
			return rules.ParameterEffectClose, false
		}
		return 0, false
	case *ast.CallExpr:
		index := slices.Index(parent.Args, ast.Expr(selector))
		switch {
		case rules.FormattingBorrow(info, parent, index),
			rules.IOReaderArgument(info, parent) == index:
			return 0, false
		case rules.HTTPRequestBodySink(info, parent, index):
			return rules.ParameterEffectTransfer, false
		}
		callee := typeutil.StaticCallee(info, parent)
		parameter, valid := rules.StaticCallParameter(info, parent, callee, index)
		if !valid {
			return 0, true
		}
		signature := callee.Signature()
		if signature.Variadic() && parameter == signature.Params().Len() - 1 {
			// A summary does not follow variadic elements.
			return 0, true
		}
		summary := a.summary(callee, parameter)
		switch {
		case summary.GuaranteesAny(rules.ParameterEffectClose):
			return rules.ParameterEffectClose, false
		case summary.GuaranteesAny(rules.ParameterEffectTransfer):
			return rules.ParameterEffectTransfer, false
		}
		// An unknown helper may close or keep even an io.Reader.
		return 0, !summary.Known || summary.Kinds != 0
	}
	return 0, true
}

// httpResponseAncestor returns the ancestor depth levels above the end of
// stack, or nil when the stack is shorter, as for a switch tag that is a
// graph node itself.
func httpResponseAncestor(stack []ast.Node, depth int) ast.Node {
	if len(stack) < depth {
		return nil
	}
	return stack[len(stack) - depth]
}
