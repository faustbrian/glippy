package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

const (
	temporaryVariableSwapID = "temporary-variable-swap"
	temporaryVariableSwapFix = "use-tuple-assignment"
)

type temporaryVariableSwapRule struct{}

// NewTemporaryVariableSwapRule constructs the rule for swaps written through
// a temporary variable.
func NewTemporaryVariableSwapRule() Rule {
	return temporaryVariableSwapRule{}
}

func (temporaryVariableSwapRule) Metadata() Metadata {
	return Metadata{
		ID: temporaryVariableSwapID,
		Summary: "detects swaps written with a temporary variable",
		Documentation: "Go assigns all operands of a tuple assignment at once, so x, y = y, x swaps two values. The three-statement form tmp := y; y = x; x = tmp says the same thing with an extra name the reader has to track. The rule reports that sequence and, when the temporary is not used anywhere else, offers a fix that rewrites it as a tuple assignment. This is gocritic's valSwap.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBlockStmt, NodeCaseClause, NodeCommClause},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: temporaryVariableSwapFix,
				Description: "replace the three statements with a tuple assignment",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only three adjacent statements of exactly the form tmp := y; y = x; x = tmp are reported, where x and y are identifiers, field selectors, dereferences, or index expressions whose operands are identifiers or constants; operands containing calls or other expressions that could have side effects are not reported, which is narrower than gocritic.",
			"A swap whose second location is reached through the first, as in tmp := n; n = n.next; n.next = tmp or tmp := i; i = a[i]; a[i] = tmp, is not reported: the sequential form writes the second location through the new value of the first, which a tuple assignment does not.",
			"The fix is offered only when neither operand is reached through a pointer, because pointer aliasing can make one write move the other location; it is also offered only when the temporary is not used outside the three statements and no comment sits inside them.",
		},
		Examples: []Example{
			{
				Title: "Swap with a tuple assignment",
				Incorrect: "tmp := p.first\np.first = p.second\np.second = tmp",
				Correct: "p.first, p.second = p.second, p.first",
			},
		},
	}
}

func (temporaryVariableSwapRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	var statements []ast.Stmt
	switch current := node.(type) {
	case *ast.BlockStmt:
		statements = current.List
	case *ast.CaseClause:
		statements = current.Body
	case *ast.CommClause:
		statements = current.Body
	default:
		return nil, fmt.Errorf("%s requires a statement list", temporaryVariableSwapID)
	}
	if ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf("%s requires type information", temporaryVariableSwapID)
	}
	findings := make([]Finding, 0)
	for index := 0; index + 2 < len(statements); index++ {
		swap, found := temporarySwap(ctx.Info(), statements[index:index + 3])
		if !found {
			continue
		}
		finding, err := temporarySwapFinding(ctx, statements[index:index + 3], swap)
		if err != nil {
			return nil, err
		}
		findings = append(findings, finding)
		index += 2
	}
	return findings, nil
}

type temporarySwapOperands struct {
	temporary types.Object
	first ast.Expr
	second ast.Expr
}

// temporarySwap matches tmp := y; y = x; x = tmp and returns tmp, y and x.
func temporarySwap(info *types.Info, statements []ast.Stmt) (temporarySwapOperands, bool) {
	define, defined := swapAssignment(statements[0], token.DEFINE)
	middle, middleFound := swapAssignment(statements[1], token.ASSIGN)
	last, lastFound := swapAssignment(statements[2], token.ASSIGN)
	if !defined || !middleFound || !lastFound {
		return temporarySwapOperands{}, false
	}
	// A single-variable := always declares an identifier.
	temporary := info.Defs[define.Lhs[0].(*ast.Ident)]
	read, isRead := ast.Unparen(last.Rhs[0]).(*ast.Ident)
	if temporary == nil || !isRead || info.Uses[read] != temporary {
		return temporarySwapOperands{}, false
	}
	first := define.Rhs[0]
	second := middle.Rhs[0]
	if !sameSwapOperand(info, middle.Lhs[0], first) ||
		!sameSwapOperand(info, last.Lhs[0], second) ||
		sameSwapOperand(info, first, second) ||
		containsSwapOperand(info, second, first) {
		return temporarySwapOperands{}, false
	}
	return temporarySwapOperands{temporary: temporary, first: first, second: second}, true
}

func swapAssignment(statement ast.Stmt, operator token.Token) (*ast.AssignStmt, bool) {
	assignment, ok := statement.(*ast.AssignStmt)
	return assignment, ok &&
		assignment.Tok == operator &&
		len(assignment.Lhs) == 1 &&
		len(assignment.Rhs) == 1
}

// sameSwapOperand reports whether left and right are the same side-effect
// free storage location written the same way, such as p.first, *x or a[i].
func sameSwapOperand(info *types.Info, left, right ast.Expr) bool {
	left, right = ast.Unparen(left), ast.Unparen(right)
	switch leftNode := left.(type) {
	case *ast.Ident:
		rightNode, ok := right.(*ast.Ident)
		object := info.ObjectOf(leftNode)
		return ok &&
			object != nil &&
			leftNode.Name != "_" &&
			info.ObjectOf(rightNode) == object
	case *ast.SelectorExpr:
		rightNode, ok := right.(*ast.SelectorExpr)
		return ok &&
			leftNode.Sel.Name == rightNode.Sel.Name &&
			info.Selections[leftNode] != nil &&
			info.Selections[rightNode] != nil &&
			sameSwapOperand(info, leftNode.X, rightNode.X)
	case *ast.StarExpr:
		rightNode, ok := right.(*ast.StarExpr)
		return ok && sameSwapOperand(info, leftNode.X, rightNode.X)
	case *ast.IndexExpr:
		rightNode, ok := right.(*ast.IndexExpr)
		return ok &&
			sameSwapOperand(info, leftNode.X, rightNode.X) &&
			sameSwapIndex(info, leftNode.Index, rightNode.Index)
	}
	return false
}

// containsSwapOperand reports whether outer mentions inner, as n.next
// mentions n or a[i] mentions i. The sequential form then writes the
// second location through the new value of the first, while a tuple
// assignment evaluates both locations before it assigns either.
func containsSwapOperand(info *types.Info, outer, inner ast.Expr) bool {
	found := false
	ast.Inspect(
		outer,
		func(node ast.Node) bool {
			expression, isExpression := node.(ast.Expr)
			found = found || isExpression && sameSwapOperand(info, expression, inner)
			return !found
		},
	)
	return found
}

// sameSwapIndex reports whether two index expressions are the same constant
// or the same variable.
func sameSwapIndex(info *types.Info, left, right ast.Expr) bool {
	leftValue := info.Types[left].Value
	rightValue := info.Types[right].Value
	if leftValue != nil || rightValue != nil {
		return leftValue != nil &&
			rightValue != nil &&
			leftValue.ExactString() == rightValue.ExactString()
	}
	return sameSwapOperand(info, left, right)
}

func temporarySwapFinding(
	ctx *TypesContext,
	statements []ast.Stmt,
	swap temporarySwapOperands,
) (Finding, error) {
	range_, err := ctx.PositionRange(statements[0].Pos(), statements[2].End())
	if err != nil {
		return Finding{}, err
	}
	// Offsets within one file are linear in token positions.
	text := func(expression ast.Expr) string {
		start := range_.Start + int(expression.Pos() - statements[0].Pos())
		end := range_.Start + int(expression.End() - statements[0].Pos())
		return string(ctx.File().Bytes()[start:end])
	}
	first := text(swap.first)
	second := text(swap.second)
	replacement := first + ", " + second + " = " + second + ", " + first
	finding := Finding{
		MessageKey: temporaryVariableSwapID,
		Message: "swap through a temporary variable; write " + replacement,
		Range: range_,
		Help: "replace the three statements with " + replacement,
	}
	if rangeContainsComment(ctx.File().Comments(), range_) {
		finding.WithheldFixes = commentWithheldFix(
			temporaryVariableSwapFix,
			"replacing the statements would remove comments",
		)
		return finding, nil
	}
	if temporaryUsedElsewhere(ctx, swap.temporary, statements[2]) ||
		!directSwapOperand(ctx.Info(), swap.first) ||
		!directSwapOperand(ctx.Info(), swap.second) {
		return finding, nil
	}
	finding.Fixes = []Fix{
		{
			Name: temporaryVariableSwapFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: range_, NewText: replacement}},
		},
	}
	return finding, nil
}

// directSwapOperand reports whether the address of operand is computed
// without going through a pointer: no dereference, no field or index
// reached through a pointer, and no index into a slice held anywhere but a
// variable. Through a pointer, writing one operand can change where the
// other one is, as in tmp := a.next; a.next = b.next.v; b.next.v = tmp
// with a == b, and then the tuple assignment is not equivalent.
func directSwapOperand(info *types.Info, operand ast.Expr) bool {
	switch node := ast.Unparen(operand).(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return !info.Selections[node].Indirect() && directSwapOperand(info, node.X)
	case *ast.IndexExpr:
		switch info.TypeOf(node.X).Underlying().(type) {
		case *types.Pointer:
			return false
		case *types.Slice:
			_, isVariable := ast.Unparen(node.X).(*ast.Ident)
			return isVariable
		}
		return directSwapOperand(info, node.X)
	}
	return false
}

// temporaryUsedElsewhere reports whether the temporary is read anywhere
// other than the final statement of the swap.
func temporaryUsedElsewhere(ctx *TypesContext, temporary types.Object, last ast.Stmt) bool {
	uses := 0
	for identifier, object := range ctx.Info().Uses {
		if object == temporary &&
			(identifier.Pos() < last.Pos() || identifier.Pos() >= last.End()) {
			uses++
		}
	}
	return uses != 0
}
