package rules

import (
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
)

// guardText holds the diagnostic text of one redundant guard rule.
type guardText struct {
	id, message, help, fix, withheld string
}

// redundantGuardFinding reports the whole if statement. When fixable, it adds
// the fix that replaces the statement with the one statement it guards. The
// fix is withheld when a comment outside the retained statement would be
// lost, and not offered for the else branch of another if statement, where a
// plain statement cannot stand. Retained offsets are measured from the if
// statement's physical start, because both come from the same parsed file.
func redundantGuardFinding(
	ctx *TypesContext,
	statement *ast.IfStmt,
	retained ast.Stmt,
	fixable bool,
	text guardText,
) ([]Finding, error) {
	statementRange, err := ctx.Range(statement)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: text.id,
		Message: text.message,
		Range: statementRange,
		Help: text.help,
	}
	file := ctx.File()
	if !fixable || followsElse(file, statementRange.Start) {
		return []Finding{finding}, nil
	}
	physical := func(position token.Pos) int {
		return statementRange.Start + int(position - statement.Pos())
	}
	retainedRange := source.Range{
		Start: physical(retained.Pos()),
		End: physical(retained.End()),
	}
	if commentsOutsideRetainedRange(file.Comments(), statementRange, retainedRange) {
		finding.WithheldFixes = commentWithheldFix(text.fix, text.withheld)
		return []Finding{finding}, nil
	}
	replacement := dedentRetainedStatement(
		ctx,
		statementRange.Start,
		physical(withoutLabels(retained).Pos()),
		retainedRange,
	)
	finding.Fixes = []Fix{
		{
			Name: text.fix,
			Safety: FixSafe,
			Edits: []Edit{{Range: statementRange, NewText: replacement}},
		},
	}
	return []Finding{finding}, nil
}

// dedentRetainedStatement returns the retained statement's source with the
// indentation it gained inside the removed block taken off its later lines.
// The gained indentation is measured at anchor, the start of the statement
// below any labels, because gofmt outdents labels. Lines that start inside a
// raw string literal or a comment keep their bytes.
func dedentRetainedStatement(
	ctx *TypesContext,
	statementStart int,
	anchor int,
	retainedRange source.Range,
) string {
	text, _ := ctx.File().Slice(retainedRange)
	outer, outerOK := lineIndentation(ctx, statementStart)
	inner, innerOK := lineIndentation(ctx, anchor)
	if !outerOK || !innerOK || !strings.HasPrefix(inner, outer) || len(inner) == len(outer) {
		return text
	}
	extra := inner[len(outer):]
	tokens, _ := ctx.File().TokensInRange(retainedRange)
	var output strings.Builder
	offset := retainedRange.Start
	for index, line := range strings.SplitAfter(text, "\n") {
		next := offset + len(line)
		inside := func(item source.Token) bool {
			return item.Range.Start < offset && offset < item.Range.End
		}
		if index > 0 && !slices.ContainsFunc(tokens, inside) {
			line = strings.TrimPrefix(line, extra)
		}
		output.WriteString(line)
		offset = next
	}
	return output.String()
}

// followsElse reports whether the last significant token before offset is
// the else keyword, ignoring comments and inserted semicolons.
func followsElse(file *source.File, offset int) bool {
	tokens := file.Tokens()
	index := len(tokens) - 1
	for index >= 0 &&
		(tokens[index].Range.End > offset ||
			tokens[index].Kind == token.COMMENT ||
			tokens[index].Semicolon == source.SemicolonInserted) {
		index--
	}
	return index >= 0 && tokens[index].Kind == token.ELSE
}

// withoutLabels returns the statement inside any labels, as Staticcheck's pattern
// matcher sees it.
func withoutLabels(statement ast.Stmt) ast.Stmt {
	inner, _ := unlabeledStatement(statement)
	return inner
}

// commaOkMapGuard matches the `_, ok := m[key]; ok` header shared by the
// delete and map access guards and returns the map index expression and the
// ok variable.
func commaOkMapGuard(info *types.Info, statement *ast.IfStmt) (*ast.IndexExpr, types.Object) {
	initialization, ok := statement.Init.(*ast.AssignStmt)
	if !ok ||
		initialization.Tok != token.DEFINE ||
		len(initialization.Lhs) != 2 ||
		len(initialization.Rhs) != 1 {
		return nil, nil
	}
	blank, blankOK := initialization.Lhs[0].(*ast.Ident)
	found, foundOK := initialization.Lhs[1].(*ast.Ident)
	index, indexOK := ast.Unparen(initialization.Rhs[0]).(*ast.IndexExpr)
	condition, conditionOK := ast.Unparen(statement.Cond).(*ast.Ident)
	if !blankOK || blank.Name != "_" || !foundOK || !indexOK || !conditionOK {
		return nil, nil
	}
	object := info.ObjectOf(found)
	if object == nil || info.ObjectOf(condition) != object {
		return nil, nil
	}
	return index, object
}

// singleStatement returns the only statement of a block.
func singleStatement(block *ast.BlockStmt) ast.Stmt {
	if block == nil || len(block.List) != 1 {
		return nil
	}
	return block.List[0]
}

// isUniverseBuiltin reports whether the expression names the predeclared
// identifier name, not a shadowing declaration.
func isUniverseBuiltin(info *types.Info, expression ast.Expr, name string) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	return ok &&
		identifier.Name == name &&
		info.ObjectOf(identifier) == types.Universe.Lookup(name)
}

// guardMayHaveSideEffects follows Staticcheck's side-effect test without
// purity facts: every call, including conversions and len and cap, every
// receive, and every address-of operation may have side effects. Function
// literals are not entered because only calling them can have side effects.
func guardMayHaveSideEffects(expression ast.Expr) bool {
	effect := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				effect = true
			case *ast.UnaryExpr:
				effect = current.Op == token.ARROW || current.Op == token.AND
			}
			return !effect
		},
	)
	return effect
}

// referencesObject reports whether any identifier in the node denotes object.
func referencesObject(info *types.Info, node ast.Node, object types.Object) bool {
	found := false
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			if identifier, ok := current.(*ast.Ident);
				ok && info.ObjectOf(identifier) == object {
				found = true
			}
			return !found
		},
	)
	return found
}

var (
	guardSyntaxPosition = reflect.TypeFor[token.Pos]()
	guardSyntaxObject = reflect.TypeFor[*ast.Object]()
	guardSyntaxComments = reflect.TypeFor[*ast.CommentGroup]()
)

// sameGuardSyntax reports whether two syntax trees are the same after
// removing parentheses, ignoring positions and comments. Identifiers must
// have the same name and denote the same object, and a call's ellipsis must
// match.
func sameGuardSyntax(info *types.Info, left, right ast.Node) bool {
	if expression, ok := left.(ast.Expr); ok {
		left = ast.Unparen(expression)
	}
	if expression, ok := right.(ast.Expr); ok {
		right = ast.Unparen(expression)
	}
	leftValue := reflect.ValueOf(left)
	rightValue := reflect.ValueOf(right)
	if !leftValue.IsValid() ||
		!rightValue.IsValid() ||
		leftValue.IsNil() ||
		rightValue.IsNil() {
		return (!leftValue.IsValid() || leftValue.IsNil()) &&
			(!rightValue.IsValid() || rightValue.IsNil())
	}
	if leftValue.Type() != rightValue.Type() {
		return false
	}
	if leftIdentifier, ok := left.(*ast.Ident); ok {
		rightIdentifier := right.(*ast.Ident)
		return leftIdentifier.Name == rightIdentifier.Name &&
			info.ObjectOf(leftIdentifier) == info.ObjectOf(rightIdentifier)
	}
	if leftCall, ok := left.(*ast.CallExpr);
		ok && leftCall.Ellipsis.IsValid() != right.(*ast.CallExpr).Ellipsis.IsValid() {
		return false
	}
	leftValue = leftValue.Elem()
	rightValue = rightValue.Elem()
	for index := range leftValue.NumField() {
		if !sameGuardSyntaxField(info, leftValue.Field(index), rightValue.Field(index)) {
			return false
		}
	}
	return true
}

func sameGuardSyntaxField(info *types.Info, left, right reflect.Value) bool {
	switch left.Type() {
	case guardSyntaxPosition, guardSyntaxObject, guardSyntaxComments:
		return true
	}
	switch left.Kind() {
	case reflect.Slice:
		if left.Len() != right.Len() {
			return false
		}
		for index := range left.Len() {
			if !sameGuardSyntax(
				info,
				left.Index(index).Interface().(ast.Node),
				right.Index(index).Interface().(ast.Node),
			) {
				return false
			}
		}
		return true
	case reflect.Pointer, reflect.Interface:
		leftNode, _ := left.Interface().(ast.Node)
		rightNode, _ := right.Interface().(ast.Node)
		return sameGuardSyntax(info, leftNode, rightNode)
	default:
		return left.Interface() == right.Interface()
	}
}
