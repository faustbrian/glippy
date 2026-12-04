package rules

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	"github.com/faustbrian/glippy/internal/source"
)

// manualLoopFix is the one replacement a manual loop rule offers for a loop,
// together with the safety class its preconditions allow.
type manualLoopFix struct {
	name string
	safety FixSafety
	text string
}

// manualLoopSite is a matched loop with its validated source range and text.
type manualLoopSite struct {
	loop ast.Stmt
	range_ source.Range
	text string
}

func newManualLoopSite(ctx *TypesContext, loop ast.Stmt) (manualLoopSite, error) {
	range_, err := ctx.Range(loop)
	if err != nil {
		return manualLoopSite{}, err
	}
	// ctx.Range has validated the range against the source.
	text, _ := ctx.File().Slice(range_)
	return manualLoopSite{loop: loop, range_: range_, text: text}, nil
}

// source returns the exact source text of an expression inside the loop.
func (site manualLoopSite) source(expression ast.Expr) string {
	return site.text[expression.Pos() - site.loop.Pos():expression.End() - site.loop.Pos()]
}

// manualLoopFinding reports a whole loop statement and offers the fix, or a
// comment-withheld record when replacing the loop would discard a comment.
func manualLoopFinding(
	ctx *TypesContext,
	site manualLoopSite,
	ruleID string,
	message string,
	help string,
	fix *manualLoopFix,
) []Finding {
	finding := Finding{MessageKey: ruleID, Message: message, Range: site.range_, Help: help}
	switch {
	case fix == nil:
	case rangeContainsComment(ctx.File().Comments(), site.range_):
		finding.WithheldFixes = commentWithheldFix(
			fix.name,
			"replacing the loop would remove comments",
		)
	default:
		finding.Fixes = []Fix{
			{
				Name: fix.name,
				Safety: fix.safety,
				Edits: []Edit{{Range: site.range_, NewText: fix.text}},
			},
		}
	}
	return []Finding{finding}
}

// manualLoopLabeled reports whether the loop is the statement of a label.
// Replacing a labeled loop would leave the label on the new statement, where
// an unused label does not compile and a goto would change meaning.
func manualLoopLabeled(ctx *TypesContext, loop ast.Stmt) bool {
	labeled := ctx.memoized(
		"manual-loop-labeled-statements",
		func() any {
			statements := make(map[ast.Stmt]struct{})
			ast.Inspect(
				ctx.Syntax(),
				func(node ast.Node) bool {
					if statement, ok := node.(*ast.LabeledStmt); ok {
						statements[statement.Stmt] = struct{}{}
					}
					return true
				},
			)
			return statements
		},
	).(map[ast.Stmt]struct{})
	_, found := labeled[loop]
	return found
}

// manualLoopBuiltinVisible reports whether name resolves to the predeclared
// builtin at the position, so a fix that calls it compiles there.
func manualLoopBuiltinVisible(ctx *TypesContext, position token.Pos, name string) bool {
	_, object := ctx.Package().Scope().Innermost(position).LookupParent(name, position)
	_, builtin := object.(*types.Builtin)
	return builtin
}

// manualLoopBuiltinCall reports whether the expression calls the named
// predeclared builtin with the given number of arguments and no ellipsis.
func manualLoopBuiltinCall(
	info *types.Info,
	expression ast.Expr,
	name string,
	arguments int,
) (*ast.CallExpr, bool) {
	call, ok := ast.Unparen(expression).(*ast.CallExpr)
	if !ok || call.Ellipsis.IsValid() || len(call.Args) != arguments {
		return nil, false
	}
	function, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok {
		return nil, false
	}
	builtin, ok := info.Uses[function].(*types.Builtin)
	return call, ok && builtin.Name() == name
}

// manualLoopSingleAssignment returns the only statement of a loop body when it
// is a plain assignment of one value to one operand.
func manualLoopSingleAssignment(body *ast.BlockStmt) (ast.Expr, ast.Expr, bool) {
	if len(body.List) != 1 {
		return nil, nil, false
	}
	return manualLoopAssignment(body.List[0], token.ASSIGN)
}

func manualLoopAssignment(statement ast.Stmt, operator token.Token) (ast.Expr, ast.Expr, bool) {
	assignment, ok := statement.(*ast.AssignStmt)
	if !ok ||
		assignment.Tok != operator ||
		len(assignment.Lhs) != 1 ||
		len(assignment.Rhs) != 1 {
		return nil, nil, false
	}
	return ast.Unparen(assignment.Lhs[0]), ast.Unparen(assignment.Rhs[0]), true
}

// manualLoopIdentifier returns the expression as an identifier that denotes
// an object.
func manualLoopIdentifier(info *types.Info, expression ast.Expr) (*ast.Ident, types.Object, bool) {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	if !ok {
		return nil, nil, false
	}
	object := info.ObjectOf(identifier)
	return identifier, object, object != nil
}

// manualLoopIndex reports whether the expression indexes an operand with the
// given object and returns the indexed operand.
func manualLoopIndex(info *types.Info, expression ast.Expr, index types.Object) (ast.Expr, bool) {
	indexed, ok := ast.Unparen(expression).(*ast.IndexExpr)
	if !ok {
		return nil, false
	}
	_, object, ok := manualLoopIdentifier(info, indexed.Index)
	return indexed.X, ok && object == index
}

// manualLoopZero reports whether the expression is the integer literal zero,
// optionally signed, as Staticcheck's IntegerLiteral "0" pattern matches.
func manualLoopZero(info *types.Info, expression ast.Expr) bool {
	literal := ast.Unparen(expression)
	for {
		unary, ok := literal.(*ast.UnaryExpr)
		if !ok || (unary.Op != token.ADD && unary.Op != token.SUB) {
			break
		}
		literal = ast.Unparen(unary.X)
	}
	basic, ok := literal.(*ast.BasicLit)
	if !ok || basic.Kind != token.INT {
		return false
	}
	value := info.Types[expression].Value
	return value != nil && constant.Sign(value) == 0
}

// manualLoopRefersTo reports whether the expression mentions any of the
// objects.
func manualLoopRefersTo(info *types.Info, expression ast.Expr, objects ...types.Object) bool {
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			identifier, ok := node.(*ast.Ident)
			if !ok {
				return !found
			}
			object := info.ObjectOf(identifier)
			for _, candidate := range objects {
				if candidate != nil && object == candidate {
					found = true
				}
			}
			return !found
		},
	)
	return found
}

// manualLoopSameOperand reports whether two side-effect-free expressions
// denote the same operand: the same objects reached through the same
// selectors, indexes, literals and dereferences.
func manualLoopSameOperand(info *types.Info, first, second ast.Expr) bool {
	first = ast.Unparen(first)
	second = ast.Unparen(second)
	switch left := first.(type) {
	case *ast.Ident:
		right, ok := second.(*ast.Ident)
		return ok && info.ObjectOf(left) == info.ObjectOf(right)
	case *ast.BasicLit:
		right, ok := second.(*ast.BasicLit)
		return ok && left.Kind == right.Kind && left.Value == right.Value
	case *ast.SelectorExpr:
		right, ok := second.(*ast.SelectorExpr)
		return ok &&
			info.ObjectOf(left.Sel) == info.ObjectOf(right.Sel) &&
			manualLoopSameOperand(info, left.X, right.X)
	case *ast.IndexExpr:
		right, ok := second.(*ast.IndexExpr)
		return ok &&
			manualLoopSameOperand(info, left.X, right.X) &&
			manualLoopSameOperand(info, left.Index, right.Index)
	case *ast.StarExpr:
		right, ok := second.(*ast.StarExpr)
		return ok && manualLoopSameOperand(info, left.X, right.X)
	default:
		return false
	}
}

// manualLoopVariable reports whether the expression names a variable in
// scope, or a field reached from one without any pointer indirection. Two such
// expressions denote either the same storage or storage that does not
// overlap, and evaluating them cannot fail.
func manualLoopVariable(info *types.Info, expression ast.Expr) bool {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		_, variable := info.Uses[expression].(*types.Var)
		return variable
	case *ast.SelectorExpr:
		selection := info.Selections[expression]
		return selection != nil &&
			selection.Kind() == types.FieldVal &&
			!selection.Indirect() &&
			manualLoopVariable(info, expression.X)
	default:
		return false
	}
}
