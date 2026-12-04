package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	"github.com/faustbrian/glippy/internal/source"
)

type manualTrimRule struct{}

const useUnconditionalTrimFix = "use-unconditional-trim"

// NewManualTrimRule constructs the rule for if statements that trim a
// prefix or suffix, or replace a substring, only after checking for it.
func NewManualTrimRule() Rule {
	return manualTrimRule{}
}

func (manualTrimRule) Metadata() Metadata {
	return Metadata{
		ID: "manual-trim",
		Summary: "detects prefix and suffix trimming written as a check followed by slicing",
		Documentation: "An if statement that checks strings.HasPrefix and then slices the prefix off by hand, such as if strings.HasPrefix(s, p) { s = s[len(p):] }, is exactly s = strings.TrimPrefix(s, p): TrimPrefix returns its argument unchanged when the prefix is absent. The same holds for HasSuffix with s[:len(s)-len(p)] and TrimSuffix, for the bytes package, and for strings.Contains guarding strings.Replace. The unconditional call is shorter and avoids off-by-one slicing mistakes. This is Staticcheck's S1017.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeIfStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: useUnconditionalTrimFix,
				Description: "replace the if statement with an unconditional TrimPrefix, TrimSuffix, or Replace assignment",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only an if statement without an init statement or else branch, that is not itself an else branch, and whose body is exactly one = assignment to the checked operand is reported.",
			"Operands must be the same variables, constants, field selections, index expressions, or literals in the check and the body; calls and other expressions are not compared.",
			"A slice offset written as an integer literal is accepted only when the strings prefix or suffix is a string literal of that length.",
			"A HasPrefix or HasSuffix check guarding a TrimPrefix or TrimSuffix call is not reported; the modernize rule's stringscutprefix analyzer reports that form and suggests strings.CutPrefix or CutSuffix instead, so it is reported only when modernize is enabled.",
			"The fixed statement always assigns, so a fix is offered only when the target is a local variable or parameter that no function literal uses from outside and whose address is never taken; fields, slice and map elements, package variables, and shared locals are reported without a fix, because the unconditional write could add a map key or race with a concurrent reader.",
			"bytes.Contains guarding bytes.Replace is reported without a fix, because bytes.Replace always returns a copy and the unconditional call would stop the slice from sharing its original backing array.",
			"strings.Contains guarding strings.Replace is reported without a fix when the replacement or count argument is not a constant or variable, because the unconditional call would evaluate it when the check fails.",
			"A diagnostic has no automatic fix when replacing the if statement would discard a comment.",
		},
		Examples: []Example{
			{
				Title: "Trim a prefix unconditionally",
				Incorrect: "if strings.HasPrefix(name, prefix) {\n\tname = name[len(prefix):]\n}",
				Correct: "name = strings.TrimPrefix(name, prefix)",
			},
		},
	}
}

func (manualTrimRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.IfStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("manual-trim requires an if statement and type information")
	}
	info := ctx.Info()
	if statement.Init != nil ||
		statement.Else != nil ||
		len(statement.Body.List) != 1 ||
		manualTrimElseBranches(ctx)[statement] {
		return nil, nil
	}
	guard, qualifier := packageSelectorCall(info, statement.Cond, "strings", "bytes")
	if guard == nil || len(guard.Args) != 2 {
		return nil, nil
	}
	assignment, _ := statement.Body.List[0].(*ast.AssignStmt)
	if assignment == nil ||
		assignment.Tok != token.ASSIGN ||
		len(assignment.Lhs) != 1 ||
		len(assignment.Rhs) != 1 ||
		!manualTrimSameOperand(info, guard.Args[0], assignment.Lhs[0]) {
		return nil, nil
	}
	match, ok := manualTrimMatchBody(info, qualifier, guard, assignment.Rhs[0])
	if !ok {
		return nil, nil
	}
	statementRange, err := ctx.Range(statement)
	if err != nil {
		return nil, err
	}
	conditionRange := nestedRange(
		statementRange,
		statement,
		statement.Cond.Pos(),
		statement.Cond.End(),
	)
	finding := Finding{
		MessageKey: "manual-trim",
		Message: "replace this if statement with an unconditional " + match.function,
		Range: conditionRange,
		Help: match.function + " returns its argument unchanged when the check fails",
	}
	if !match.fixable || !manualTrimUnsharedLocal(ctx, assignment.Lhs[0]) {
		return []Finding{finding}, nil
	}
	return manualTrimFix(ctx, statement, statementRange, assignment, guard, match, finding), nil
}

type manualTrimMatch struct {
	function string
	// keepsAssignment is true when the body's assignment is kept verbatim
	// as the replacement, and false when the call is built from the
	// check's arguments.
	keepsAssignment bool
	fixable bool
}

// manualTrimMatchBody reports how the assignment's right-hand side matches
// the check: a slice that removes the checked prefix or suffix, or a
// Replace call of the checked substring.
func manualTrimMatchBody(
	info *types.Info,
	qualifier packageQualifier,
	guard *ast.CallExpr,
	value ast.Expr,
) (manualTrimMatch, bool) {
	qualified := qualifier.ident.Name + "."
	switch value := ast.Unparen(value).(type) {
	case *ast.SliceExpr:
		if value.Slice3 || !manualTrimSameOperand(info, value.X, guard.Args[0]) {
			return manualTrimMatch{}, false
		}
		literalOffsets := qualifier.path == "strings"
		switch qualifier.function {
		case "HasPrefix":
			if value.High != nil ||
				!manualTrimOffset(info, value.Low, guard.Args[1], literalOffsets) {
				return manualTrimMatch{}, false
			}
			return manualTrimMatch{
				function: qualified + "TrimPrefix",
				fixable: true,
			}, true
		case "HasSuffix":
			if !manualTrimSuffixBounds(info, value, guard, literalOffsets) {
				return manualTrimMatch{}, false
			}
			return manualTrimMatch{
				function: qualified + "TrimSuffix",
				fixable: true,
			}, true
		}
	case *ast.CallExpr:
		call, replace := packageSelectorCall(info, value, qualifier.path)
		if qualifier.function != "Contains" ||
			call == nil ||
			replace.function != "Replace" ||
			len(call.Args) != 4 ||
			!manualTrimSameOperand(info, call.Args[0], guard.Args[0]) ||
			!manualTrimSameOperand(info, call.Args[1], guard.Args[1]) {
			return manualTrimMatch{}, false
		}
		fixable := qualifier.path == "strings" &&
			manualTrimEvaluationFree(info, call.Args[2]) &&
			manualTrimEvaluationFree(info, call.Args[3])
		return manualTrimMatch{
			function: qualified + "Replace",
			keepsAssignment: true,
			fixable: fixable,
		}, true
	}
	return manualTrimMatch{}, false
}

// manualTrimSuffixBounds reports whether the slice is s[:len(s)-n] or
// s[0:len(s)-n] with n the length of the checked suffix.
func manualTrimSuffixBounds(
	info *types.Info,
	slice *ast.SliceExpr,
	guard *ast.CallExpr,
	literalOffsets bool,
) bool {
	if slice.Low != nil {
		value := info.Types[slice.Low].Value
		if value == nil || value.Kind() != constant.Int || !constantEquals(value, 0) {
			return false
		}
	}
	high, _ := ast.Unparen(slice.High).(*ast.BinaryExpr)
	return high != nil &&
		high.Op == token.SUB &&
		manualTrimLengthOf(info, high.X, guard.Args[0]) &&
		manualTrimOffset(info, high.Y, guard.Args[1], literalOffsets)
}

// manualTrimOffset reports whether the offset is len(affix), or an integer
// literal equal to the length of a string literal affix.
func manualTrimOffset(info *types.Info, offset, affix ast.Expr, literalOffsets bool) bool {
	offset = ast.Unparen(offset)
	if manualTrimLengthOf(info, offset, affix) {
		return true
	}
	literal, _ := offset.(*ast.BasicLit)
	affixLiteral, _ := ast.Unparen(affix).(*ast.BasicLit)
	if !literalOffsets || literal == nil || affixLiteral == nil {
		return false
	}
	length := info.Types[literal].Value
	text := info.Types[affixLiteral].Value
	return length != nil &&
		length.Kind() == constant.Int &&
		text != nil &&
		text.Kind() == constant.String &&
		constantEquals(length, int64(len(constant.StringVal(text))))
}

// manualTrimLengthOf reports whether the expression is a call of the
// builtin len on the operand.
func manualTrimLengthOf(info *types.Info, expression, operand ast.Expr) bool {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 1 {
		return false
	}
	function, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if function == nil {
		return false
	}
	builtin, _ := info.Uses[function].(*types.Builtin)
	return builtin != nil &&
		builtin.Name() == "len" &&
		manualTrimSameOperand(info, call.Args[0], operand)
}

// manualTrimSameOperand reports whether two expressions denote the same
// value without calls: the same variable or constant, the same field
// selection or index expression of such operands, or equal literals.
func manualTrimSameOperand(info *types.Info, first, second ast.Expr) bool {
	first = ast.Unparen(first)
	second = ast.Unparen(second)
	switch left := first.(type) {
	case *ast.Ident:
		right, _ := second.(*ast.Ident)
		return right != nil && info.ObjectOf(left) == info.ObjectOf(right)
	case *ast.SelectorExpr:
		right, _ := second.(*ast.SelectorExpr)
		return right != nil &&
			info.ObjectOf(left.Sel) == info.ObjectOf(right.Sel) &&
			manualTrimSameOperand(info, left.X, right.X)
	case *ast.IndexExpr:
		right, _ := second.(*ast.IndexExpr)
		return right != nil &&
			manualTrimSameOperand(info, left.X, right.X) &&
			manualTrimSameOperand(info, left.Index, right.Index)
	case *ast.BasicLit:
		right, _ := second.(*ast.BasicLit)
		return right != nil && left.Kind == right.Kind && left.Value == right.Value
	default:
		return false
	}
}

// manualTrimEvaluationFree reports whether evaluating the expression can
// neither panic nor have side effects: a constant, a variable, or a
// package-qualified variable.
func manualTrimEvaluationFree(info *types.Info, expression ast.Expr) bool {
	if info.Types[expression].Value != nil {
		return true
	}
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		qualifier, _ := expression.X.(*ast.Ident)
		if qualifier == nil {
			return false
		}
		_, packageName := info.ObjectOf(qualifier).(*types.PkgName)
		return packageName
	default:
		return false
	}
}

// manualTrimUnsharedLocal reports whether the assignment target is a
// local variable or parameter that only its own function reads, so writing
// its unchanged value back cannot be observed.
func manualTrimUnsharedLocal(ctx *TypesContext, target ast.Expr) bool {
	identifier, _ := ast.Unparen(target).(*ast.Ident)
	if identifier == nil {
		return false
	}
	variable, _ := ctx.Info().Uses[identifier].(*types.Var)
	return variable != nil &&
		variable.Parent() != variable.Pkg().Scope() &&
		!manualTrimSharedVariables(ctx)[variable]
}

// manualTrimSharedVariables returns the variables of the file that a
// function literal uses from outside, whose address is taken, or whose
// method is selected, since another goroutine may then read them.
func manualTrimSharedVariables(ctx *TypesContext) map[*types.Var]bool {
	return ctx.memoized(
		"manual-trim-shared-variables",
		func() any {
			return collectManualTrimSharedVariables(ctx.Info(), ctx.Syntax())
		},
	).(map[*types.Var]bool)
}

func collectManualTrimSharedVariables(info *types.Info, file *ast.File) map[*types.Var]bool {
	shared := make(map[*types.Var]bool)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			var operand ast.Expr
			switch node := node.(type) {
			case *ast.FuncLit:
				markManualTrimCapturedVariables(info, node, shared)
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					operand = node.X
				}
			case *ast.SelectorExpr:
				if selection := info.Selections[node];
					selection != nil && selection.Kind() != types.FieldVal {
					operand = node.X
				}
			}
			identifier, _ := ast.Unparen(operand).(*ast.Ident)
			if variable, ok := info.Uses[identifier].(*types.Var); ok {
				shared[variable] = true
			}
			return true
		},
	)
	return shared
}

// markManualTrimCapturedVariables marks the variables that the function
// literal uses but that are declared outside it.
func markManualTrimCapturedVariables(
	info *types.Info,
	literal *ast.FuncLit,
	shared map[*types.Var]bool,
) {
	ast.Inspect(
		literal.Body,
		func(node ast.Node) bool {
			identifier, _ := node.(*ast.Ident)
			variable, ok := info.Uses[identifier].(*types.Var)
			if ok &&
				(variable.Pos() < literal.Pos() ||
					variable.Pos() >= literal.End()) {
				shared[variable] = true
			}
			return true
		},
	)
}

// manualTrimElseBranches returns the if statements of the file that are
// the else branch of another if statement.
func manualTrimElseBranches(ctx *TypesContext) map[*ast.IfStmt]bool {
	return ctx.memoized(
		"manual-trim-else-branches",
		func() any {
			branches := make(map[*ast.IfStmt]bool)
			ast.Inspect(
				ctx.Syntax(),
				func(node ast.Node) bool {
					if statement, ok := node.(*ast.IfStmt); ok {
						if branch, ok := statement.Else.(*ast.IfStmt); ok {
							branches[branch] = true
						}
					}
					return true
				},
			)
			return branches
		},
	).(map[*ast.IfStmt]bool)
}

func manualTrimFix(
	ctx *TypesContext,
	statement *ast.IfStmt,
	statementRange source.Range,
	assignment *ast.AssignStmt,
	guard *ast.CallExpr,
	match manualTrimMatch,
	finding Finding,
) []Finding {
	slice := func(node ast.Node) (source.Range, string) {
		range_ := nestedRange(statementRange, statement, node.Pos(), node.End())
		text, _ := ctx.File().Slice(range_)
		return range_, text
	}
	retained := source.Range{Start: statementRange.Start, End: statementRange.Start}
	var replacement string
	if match.keepsAssignment {
		retained, replacement = slice(assignment)
	} else {
		_, target := slice(assignment.Lhs[0])
		_, operand := slice(guard.Args[0])
		_, affix := slice(guard.Args[1])
		replacement = target + " = " + match.function + "(" + operand + ", " + affix + ")"
	}
	if commentsOutsideRetainedRange(ctx.File().Comments(), statementRange, retained) {
		finding.WithheldFixes = commentWithheldFix(
			useUnconditionalTrimFix,
			"replacing the if statement would remove comments",
		)
		return []Finding{finding}
	}
	finding.Fixes = []Fix{
		{
			Name: useUnconditionalTrimFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: statementRange, NewText: replacement}},
		},
	}
	return []Finding{finding}
}
