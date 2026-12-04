package rules

import (
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
)

// redundantGuardFix builds the fix that replaces a whole if statement with the
// one statement it guards. The fix is withheld when a comment outside the
// retained statement would be lost, and it is not offered when the if
// statement is the else branch of another if statement, where a plain
// statement cannot stand. Retained offsets are measured from the if
// statement's physical start, because both come from the same parsed file.
func redundantGuardFix(
	ctx *TypesContext,
	statement *ast.IfStmt,
	retained ast.Stmt,
	finding *Finding,
	name string,
	message string,
) {
	file := ctx.File()
	if followsElse(file, finding.Range.Start) {
		return
	}
	physical := func(position token.Pos) int {
		return finding.Range.Start + int(position - statement.Pos())
	}
	retainedRange := source.Range{
		Start: physical(retained.Pos()),
		End: physical(retained.End()),
	}
	if commentsOutsideRetainedRange(file.Comments(), finding.Range, retainedRange) {
		finding.WithheldFixes = commentWithheldFix(name, message)
		return
	}
	replacement := dedentRetainedStatement(
		file,
		finding.Range.Start,
		physical(unlabeledStatement(retained).Pos()),
		retainedRange,
	)
	finding.Fixes = []Fix{
		{
			Name: name,
			Safety: FixSafe,
			Edits: []Edit{{Range: finding.Range, NewText: replacement}},
		},
	}
}

// dedentRetainedStatement returns the retained statement's source with the
// indentation it gained inside the removed block taken off its later lines.
// The gained indentation is measured at anchor, the start of the statement
// below any labels, because gofmt outdents labels. Lines that start inside a
// raw string literal or a comment keep their bytes.
func dedentRetainedStatement(
	file *source.File,
	statementStart int,
	anchor int,
	retainedRange source.Range,
) string {
	content := file.Bytes()
	text := string(content[retainedRange.Start:retainedRange.End])
	outer, outerOK := lineIndentation(content, statementStart)
	inner, innerOK := lineIndentation(content, anchor)
	if !outerOK || !innerOK || !strings.HasPrefix(inner, outer) || len(inner) == len(outer) {
		return text
	}
	extra := inner[len(outer):]
	tokens, _ := file.TokensInRange(retainedRange)
	var output strings.Builder
	offset := retainedRange.Start
	for index, line := range strings.SplitAfter(text, "\n") {
		next := offset + len(line)
		if index > 0 && !insideMultilineToken(tokens, offset) {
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

// lineIndentation returns the whitespace that precedes offset on its line,
// and false when anything other than spaces and tabs precedes it.
func lineIndentation(content []byte, offset int) (string, bool) {
	start := offset
	for start > 0 && content[start - 1] != '\n' {
		start--
	}
	prefix := string(content[start:offset])
	return prefix, strings.Trim(prefix, " \t") == ""
}

func insideMultilineToken(tokens []source.Token, offset int) bool {
	for _, item := range tokens {
		if item.Range.Start < offset && offset < item.Range.End {
			return true
		}
	}
	return false
}

// unlabeledStatement removes any labels from a statement, as Staticcheck's
// pattern matcher does.
func unlabeledStatement(statement ast.Stmt) ast.Stmt {
	for {
		labeled, ok := statement.(*ast.LabeledStmt)
		if !ok {
			return statement
		}
		statement = labeled.Stmt
	}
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

// elseIsEmpty reports whether the if statement has no else branch or an empty
// else block, which Staticcheck's patterns treat alike.
func elseIsEmpty(statement *ast.IfStmt) bool {
	block, ok := statement.Else.(*ast.BlockStmt)
	return statement.Else == nil || ok && len(block.List) == 0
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
// purity facts: every call other than len and cap, every receive, and every
// address-of operation may have side effects. Function literals are not
// entered because only calling them can have side effects.
func guardMayHaveSideEffects(info *types.Info, expression ast.Expr) bool {
	effect := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				if !isUniverseBuiltin(info, current.Fun, "len") &&
					!isUniverseBuiltin(info, current.Fun, "cap") {
					effect = true
				}
			case *ast.UnaryExpr:
				if current.Op == token.ARROW || current.Op == token.AND {
					effect = true
				}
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
