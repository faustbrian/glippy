package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

type stringRuneTruncationRule struct{}

// NewStringRuneTruncationRule constructs the rule for strings truncated to a
// byte length, which can split a multi-byte UTF-8 sequence.
func NewStringRuneTruncationRule() Rule {
	return stringRuneTruncationRule{}
}

func (stringRuneTruncationRule) Metadata() Metadata {
	return Metadata{
		ID: "string-rune-truncation",
		Summary: "detects strings truncated to a byte length that can split a UTF-8 character",
		Documentation: "Slicing a string indexes bytes, not characters. Truncating a string to a maximum length with s[:n] after checking len(s) > n cuts at byte n, which can fall inside a multi-byte UTF-8 sequence and leave an invalid trailing byte sequence. The broken text then shows as replacement characters, fails validation in JSON, protocol, or database layers that require valid UTF-8, or is rejected by a carrier or partner API. Truncate at a rune boundary instead, for example by moving the cut back while !utf8.RuneStart(s[n]), or count runes when the limit is in characters.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetNursery},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBlockStmt, NodeCaseClause, NodeCommClause},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only truncations guarded by a direct len(s) comparison with the same bound are recognized: s[:n] or s[len(s)-n:] inside if len(s) > n, or after an if len(s) <= n that returns or branches, and s[:min(n, len(s))].",
			"The bound must be the same constant, variable, field path, or arithmetic over those in the guard and the slice; values that only hold ASCII, such as dates or hexadecimal digests, are still reported and need a reasoned suppression.",
			"A truncation whose if body or following statements use the unicode/utf8 package or strings.ToValidUTF8 is not reported, because it may repair the cut, and neither is one guarded by an if whose initializer assigns a strings or bytes index result or whose condition checks that s[n] is an ASCII byte.",
			"A truncation that is only compared, as an operand of == or !=, a switch tag with constant cases, or an argument of strings.EqualFold, HasPrefix, or HasSuffix, is not reported, because a split character only makes the comparison false; other uses that validate the cut afterwards are still reported.",
			"Package-level initializers are not checked.",
			"Scanning stops at the first assignment to the string, the bound, or a variable either is built from; a repair in an enclosing statement list after a nested block is not seen.",
			"No fix is offered because whether the limit counts bytes or characters is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Cut at a rune boundary",
				Incorrect: "if len(name) > maxName {\n\tname = name[:maxName]\n}",
				Correct: "if len(name) > maxName {\n\tcut := maxName\n\tfor cut > 0 && !utf8.RuneStart(name[cut]) {\n\t\tcut--\n\t}\n\tname = name[:cut]\n}",
			},
		},
	}
}

func (stringRuneTruncationRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("string-rune-truncation requires type information")
	}
	checker := runeTruncationChecker{info: ctx.Info()}
	var slices []*ast.SliceExpr
	switch value := node.(type) {
	case *ast.BlockStmt:
		slices = checker.guardedSlices(value.List)
	case *ast.CaseClause:
		for _, expression := range value.List {
			slices = append(slices, checker.minTruncations(expression)...)
		}
		slices = append(slices, checker.guardedSlices(value.Body)...)
	case *ast.CommClause:
		if value.Comm != nil {
			slices = append(slices, checker.minTruncations(value.Comm)...)
		}
		slices = append(slices, checker.guardedSlices(value.Body)...)
	default:
		return nil, fmt.Errorf("string-rune-truncation requires a statement list")
	}
	findings := make([]Finding, 0, len(slices))
	for _, slice := range slices {
		range_, err := ctx.Range(slice)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "string-rune-truncation",
				Message: fmt.Sprintf(
					"truncating string %s to a byte length can split a multi-byte UTF-8 character",
					types.ExprString(slice.X),
				),
				Range: range_,
				Help: "cut at a rune boundary, for example by moving the cut back while !utf8.RuneStart(s[n]), or count runes if the limit is in characters",
			},
		)
	}
	return findings, nil
}

type runeTruncationChecker struct {
	info *types.Info
}

// lengthGuard is one len(s) comparison with a bound.
type lengthGuard struct {
	value ast.Expr
	bound ast.Expr
	// frontSafe records that the condition also proves value[bound] is an
	// ASCII byte, so a front cut at bound is at a character boundary.
	frontSafe bool
}

// guardedSlices returns truncating slices that a length guard in the
// statement list proves are cutting a longer string.
func (c runeTruncationChecker) guardedSlices(statements []ast.Stmt) []*ast.SliceExpr {
	var slices []*ast.SliceExpr
	for index, statement := range statements {
		if found := c.minTruncations(statement);
			len(found) != 0 && !callsUTF8InList(c.info, statements[index:]) {
			slices = append(slices, found...)
		}
		conditional, _ := statement.(*ast.IfStmt)
		if conditional == nil || c.initDefinesIndex(conditional.Init) {
			continue
		}
		rest := statements[index + 1:]
		for _, guard := range c.longerGuards(conditional.Cond, true) {
			if callsUTF8(c.info, conditional.Body) || callsUTF8InList(c.info, rest) {
				continue
			}
			guard.frontSafe = c.checksASCIIAtBound(conditional.Cond, guard, true)
			slices = append(slices, c.truncations(conditional.Body.List, guard)...)
		}
		if !terminates(conditional.Body) || callsUTF8InList(c.info, rest) {
			continue
		}
		for _, guard := range c.longerGuards(conditional.Cond, false) {
			guard.frontSafe = c.checksASCIIAtBound(conditional.Cond, guard, false)
			slices = append(slices, c.truncations(rest, guard)...)
		}
	}
	return slices
}

// longerGuards returns the guards that hold when the condition has the given
// truth value and prove len(value) exceeds bound: conjuncts of a true
// condition, or disjuncts of a false one.
func (c runeTruncationChecker) longerGuards(condition ast.Expr, truth bool) []lengthGuard {
	condition = ast.Unparen(condition)
	binary, _ := condition.(*ast.BinaryExpr)
	if binary == nil {
		return nil
	}
	if (truth && binary.Op == token.LAND) || (!truth && binary.Op == token.LOR) {
		return append(c.longerGuards(binary.X, truth), c.longerGuards(binary.Y, truth)...)
	}
	operator := binary.Op
	left, right := binary.X, binary.Y
	if !truth {
		operator = negateComparison(operator)
	}
	// Normalize to len(value) > bound or len(value) >= bound.
	if value := c.lengthOperand(left);
		value != nil && (operator == token.GTR || operator == token.GEQ) {
		return []lengthGuard{{value: value, bound: right}}
	}
	if value := c.lengthOperand(right);
		value != nil && (operator == token.LSS || operator == token.LEQ) {
		return []lengthGuard{{value: value, bound: left}}
	}
	return nil
}

func negateComparison(operator token.Token) token.Token {
	switch operator {
	case token.GTR:
		return token.LEQ
	case token.GEQ:
		return token.LSS
	case token.LSS:
		return token.GEQ
	case token.LEQ:
		return token.GTR
	default:
		return token.ILLEGAL
	}
}

// lengthOperand returns s when the expression is len(s) for a non-constant
// string s that can be compared by identity.
func (c runeTruncationChecker) lengthOperand(expression ast.Expr) ast.Expr {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 1 || !isBuiltinCall(c.info, call, "len") {
		return nil
	}
	argument := ast.Unparen(call.Args[0])
	if !isRuntimeString(c.info, argument) || !sideEffectFreeAssignmentTarget(argument) {
		return nil
	}
	return argument
}

func isRuntimeString(info *types.Info, expression ast.Expr) bool {
	typeAndValue, found := info.Types[expression]
	if !found || typeAndValue.Value != nil || typeAndValue.Type == nil {
		return false
	}
	basic, _ := typeAndValue.Type.Underlying().(*types.Basic)
	return basic != nil && basic.Info() & types.IsString != 0
}

func isBuiltinCall(info *types.Info, call *ast.CallExpr, name string) bool {
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if identifier == nil {
		return false
	}
	builtin, _ := info.Uses[identifier].(*types.Builtin)
	return builtin != nil && builtin.Name() == name
}

// truncations returns the slices in the statements that cut guard.value to
// guard.bound bytes from the front or the back, outside nested function
// literals. Scanning stops after the first statement that assigns the string,
// the bound, or a variable either is built from, because the guard no longer
// describes them. Nested if statements that establish the same guard are
// skipped, because their own statement list reports those slices.
func (c runeTruncationChecker) truncations(
	statements []ast.Stmt,
	guard lengthGuard,
) []*ast.SliceExpr {
	if c.nonPositiveConstant(guard.bound) {
		return nil
	}
	roots := c.operandRoots(guard)
	skips := c.reestablished(statements, guard)
	skipped := func(node ast.Node) bool {
		for _, skip := range skips {
			if skip[0] <= node.Pos() && node.End() <= skip[1] {
				return true
			}
		}
		return false
	}
	var slices []*ast.SliceExpr
	for _, statement := range statements {
		limit := c.firstReassignmentEnd(statement, roots)
		compared := c.comparedOperands(statement)
		ast.Inspect(
			statement,
			func(child ast.Node) bool {
				if child == nil || child.Pos() >= limit || skipped(child) {
					return false
				}
				switch value := child.(type) {
				case *ast.FuncLit:
					return false
				case *ast.SliceExpr:
					if !compared[value] && c.isTruncation(value, guard) {
						slices = append(slices, value)
					}
				}
				return true
			},
		)
		if limit != noReassignment {
			break
		}
	}
	return slices
}

const noReassignment = token.Pos(1 << 62)

// reestablished returns source ranges, inside the statements, that a nested
// if statement guards with the same value and bound: the whole nested if for
// a longer guard, and the statements after a nested early-return guard.
func (c runeTruncationChecker) reestablished(
	statements []ast.Stmt,
	guard lengthGuard,
) [][2]token.Pos {
	var skips [][2]token.Pos
	matches := func(nested lengthGuard) bool {
		return c.sameOperand(nested.value, guard.value) &&
			c.sameOperand(nested.bound, guard.bound)
	}
	scan := func(list []ast.Stmt) {
		for index, statement := range list {
			conditional, _ := statement.(*ast.IfStmt)
			if conditional == nil {
				continue
			}
			for _, nested := range c.longerGuards(conditional.Cond, true) {
				if matches(nested) {
					skips = append(
						skips,
						[2]token.Pos{conditional.Pos(), conditional.End()},
					)
				}
			}
			if !terminates(conditional.Body) || index + 1 == len(list) {
				continue
			}
			for _, nested := range c.longerGuards(conditional.Cond, false) {
				if matches(nested) {
					skips = append(
						skips,
						[2]token.Pos{
							list[index + 1].Pos(),
							list[len(list) - 1].End(),
						},
					)
				}
			}
		}
	}
	scan(statements)
	for _, statement := range statements {
		ast.Inspect(
			statement,
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.FuncLit:
					return false
				case *ast.BlockStmt:
					scan(value.List)
				case *ast.CaseClause:
					scan(value.Body)
				case *ast.CommClause:
					scan(value.Body)
				}
				return true
			},
		)
	}
	return skips
}

// operandRoots returns the variables the guarded string and bound are built
// from.
func (c runeTruncationChecker) operandRoots(guard lengthGuard) map[types.Object]bool {
	roots := make(map[types.Object]bool)
	for _, expression := range []ast.Expr{guard.value, guard.bound} {
		ast.Inspect(
			expression,
			func(node ast.Node) bool {
				identifier, ok := node.(*ast.Ident)
				if !ok {
					return true
				}
				if variable, ok := c.info.ObjectOf(identifier).(*types.Var); ok {
					roots[variable] = true
				}
				return true
			},
		)
	}
	return roots
}

// firstReassignmentEnd returns the end of the first assignment or increment
// in the statement whose target uses one of the roots, or noReassignment
// when there is none.
func (c runeTruncationChecker) firstReassignmentEnd(
	statement ast.Stmt,
	roots map[types.Object]bool,
) token.Pos {
	touches := func(target ast.Expr) bool {
		found := false
		ast.Inspect(
			target,
			func(node ast.Node) bool {
				if identifier, ok := node.(*ast.Ident);
					ok && roots[c.info.ObjectOf(identifier)] {
					found = true
				}
				return !found
			},
		)
		return found
	}
	limit := noReassignment
	ast.Inspect(
		statement,
		func(child ast.Node) bool {
			if limit != noReassignment {
				return false
			}
			switch value := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.AssignStmt:
				for _, left := range value.Lhs {
					if touches(left) {
						limit = value.End()
						return false
					}
				}
			case *ast.IncDecStmt:
				if touches(value.X) {
					limit = value.End()
					return false
				}
			}
			return true
		},
	)
	return limit
}

// initDefinesIndex reports whether an if statement's initializer assigns the
// result of a strings or bytes index function, whose results are character
// boundaries.
func (c runeTruncationChecker) initDefinesIndex(statement ast.Stmt) bool {
	assignment, _ := statement.(*ast.AssignStmt)
	if assignment == nil {
		return false
	}
	for _, right := range assignment.Rhs {
		call, _ := ast.Unparen(right).(*ast.CallExpr)
		if call == nil {
			continue
		}
		selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if selector == nil {
			continue
		}
		function, _ := c.info.Uses[selector.Sel].(*types.Func)
		if function != nil &&
			function.Pkg() != nil &&
			(function.Pkg().Path() == "strings" || function.Pkg().Path() == "bytes") &&
			strings.Contains(function.Name(), "Index") {
			return true
		}
	}
	return false
}

// isTruncation reports whether the slice is value[:bound], value[0:bound], or
// value[len(value)-bound:].
func (c runeTruncationChecker) isTruncation(slice *ast.SliceExpr, guard lengthGuard) bool {
	if slice.Slice3 || !c.sameOperand(slice.X, guard.value) {
		return false
	}
	if slice.High != nil {
		return !guard.frontSafe &&
			(slice.Low == nil || c.isZero(slice.Low)) &&
			c.sameOperand(slice.High, guard.bound)
	}
	difference, _ := ast.Unparen(slice.Low).(*ast.BinaryExpr)
	return difference != nil &&
		difference.Op == token.SUB &&
		c.sameOperand(c.lengthOperand(difference.X), guard.value) &&
		c.sameOperand(difference.Y, guard.bound)
}

// minTruncations returns the min-bounded truncations in the statement,
// without entering nested blocks, which are checked as their own statement
// lists, or function literals.
func (c runeTruncationChecker) minTruncations(statement ast.Node) []*ast.SliceExpr {
	compared := c.comparedOperands(statement)
	var slices []*ast.SliceExpr
	ast.Inspect(
		statement,
		func(child ast.Node) bool {
			switch value := child.(type) {
			case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause, *ast.FuncLit:
				return false
			case *ast.SliceExpr:
				if !compared[value] && c.minTruncation(value) {
					slices = append(slices, value)
				}
			}
			return true
		},
	)
	return slices
}

// comparedOperands returns the slices in the statement that are only
// compared: operands of == or !=, or arguments of strings.EqualFold,
// HasPrefix, or HasSuffix. A cut inside a character makes such a comparison
// false, which is the right answer, so it is not a defect.
func (c runeTruncationChecker) comparedOperands(statement ast.Node) map[*ast.SliceExpr]bool {
	compared := make(map[*ast.SliceExpr]bool)
	mark := func(expression ast.Expr) {
		if slice, ok := ast.Unparen(expression).(*ast.SliceExpr); ok {
			compared[slice] = true
		}
	}
	ast.Inspect(
		statement,
		func(child ast.Node) bool {
			switch value := child.(type) {
			case *ast.BinaryExpr:
				if value.Op == token.EQL || value.Op == token.NEQ {
					mark(value.X)
					mark(value.Y)
				}
			case *ast.SwitchStmt:
				if value.Tag != nil && c.constantCases(value) {
					mark(value.Tag)
				}
			case *ast.CallExpr:
				selector, _ := ast.Unparen(value.Fun).(*ast.SelectorExpr)
				if selector == nil {
					return true
				}
				object := c.info.Uses[selector.Sel]
				for _, name := range
					[]string{"EqualFold", "HasPrefix", "HasSuffix"} {
					if exactPackageFunction(object, "strings", name) {
						for _, argument := range value.Args {
							mark(argument)
						}
					}
				}
			}
			return true
		},
	)
	return compared
}

// checksASCIIAtBound reports whether the condition, when it has the given
// truth value, proves value[bound] is an ASCII byte: a conjunct
// value[bound] == 'c' of a true condition, or a disjunct value[bound] != 'c'
// of a false one.
func (c runeTruncationChecker) checksASCIIAtBound(
	condition ast.Expr,
	guard lengthGuard,
	truth bool,
) bool {
	binary, _ := ast.Unparen(condition).(*ast.BinaryExpr)
	if binary == nil {
		return false
	}
	if (truth && binary.Op == token.LAND) || (!truth && binary.Op == token.LOR) {
		return c.checksASCIIAtBound(binary.X, guard, truth) ||
			c.checksASCIIAtBound(binary.Y, guard, truth)
	}
	if (truth && binary.Op != token.EQL) || (!truth && binary.Op != token.NEQ) {
		return false
	}
	for _, pair := range [][2]ast.Expr{{binary.X, binary.Y}, {binary.Y, binary.X}} {
		index, _ := ast.Unparen(pair[0]).(*ast.IndexExpr)
		value := c.info.Types[ast.Unparen(pair[1])].Value
		if index == nil || value == nil || value.Kind() != constant.Int {
			continue
		}
		byte_, exact := constant.Int64Val(value)
		if exact &&
			0 <= byte_ &&
			byte_ < 0x80 &&
			c.sameOperand(index.X, guard.value) &&
			c.sameOperand(index.Index, guard.bound) {
			return true
		}
	}
	return false
}

// constantCases reports whether every case of the switch lists only
// constants.
func (c runeTruncationChecker) constantCases(statement *ast.SwitchStmt) bool {
	for _, clause := range statement.Body.List {
		caseClause, _ := clause.(*ast.CaseClause)
		if caseClause == nil {
			return false
		}
		for _, expression := range caseClause.List {
			if c.info.Types[ast.Unparen(expression)].Value == nil {
				return false
			}
		}
	}
	return true
}

// minTruncation reports whether the slice is s[:min(n, len(s))] or
// s[:min(len(s), n)] for a string s.
func (c runeTruncationChecker) minTruncation(slice *ast.SliceExpr) bool {
	if slice.Slice3 || slice.High == nil || (slice.Low != nil && !c.isZero(slice.Low)) {
		return false
	}
	if !isRuntimeString(c.info, ast.Unparen(slice.X)) {
		return false
	}
	call, _ := ast.Unparen(slice.High).(*ast.CallExpr)
	if call == nil || len(call.Args) != 2 || !isBuiltinCall(c.info, call, "min") {
		return false
	}
	for index, argument := range call.Args {
		value := c.lengthOperand(argument)
		if value == nil || !c.sameOperand(value, slice.X) {
			continue
		}
		bound := call.Args[1 - index]
		return !c.nonPositiveConstant(bound) && c.lengthOperand(bound) == nil
	}
	return false
}

func (c runeTruncationChecker) isZero(expression ast.Expr) bool {
	value := c.info.Types[ast.Unparen(expression)].Value
	return value != nil && value.Kind() == constant.Int && constant.Sign(value) == 0
}

func (c runeTruncationChecker) nonPositiveConstant(expression ast.Expr) bool {
	value := c.info.Types[ast.Unparen(expression)].Value
	return value != nil && value.Kind() == constant.Int && constant.Sign(value) <= 0
}

// sameOperand reports whether two expressions denote the same value: the
// same variable or field path, equal constants, or the same side-effect-free
// arithmetic over those.
func (c runeTruncationChecker) sameOperand(first, second ast.Expr) bool {
	if first == nil || second == nil {
		return false
	}
	first, second = ast.Unparen(first), ast.Unparen(second)
	firstValue := c.info.Types[first].Value
	secondValue := c.info.Types[second].Value
	if firstValue != nil || secondValue != nil {
		return firstValue != nil &&
			secondValue != nil &&
			firstValue.Kind() == secondValue.Kind() &&
			constant.Compare(firstValue, token.EQL, secondValue)
	}
	switch left := first.(type) {
	case *ast.Ident, *ast.SelectorExpr:
		return sameSimpleExpression(c.info, first, second)
	case *ast.BinaryExpr:
		right, _ := second.(*ast.BinaryExpr)
		return right != nil &&
			left.Op == right.Op &&
			c.sameOperand(left.X, right.X) &&
			c.sameOperand(left.Y, right.Y)
	default:
		return false
	}
}

// terminates reports whether the block's last statement leaves it: a return,
// a branch, or a panic call.
func terminates(block *ast.BlockStmt) bool {
	if block == nil || len(block.List) == 0 {
		return false
	}
	switch last := block.List[len(block.List) - 1].(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		return last.Tok != token.FALLTHROUGH
	case *ast.ExprStmt:
		call, _ := last.X.(*ast.CallExpr)
		if call == nil {
			return false
		}
		identifier, _ := call.Fun.(*ast.Ident)
		return identifier != nil && identifier.Name == "panic"
	default:
		return false
	}
}

func callsUTF8InList(info *types.Info, statements []ast.Stmt) bool {
	for _, statement := range statements {
		if callsUTF8(info, statement) {
			return true
		}
	}
	return false
}

// callsUTF8 reports whether the node refers to the unicode/utf8 package or
// calls strings.ToValidUTF8, which suggests the code repairs the cut.
func callsUTF8(info *types.Info, node ast.Node) bool {
	found := false
	ast.Inspect(
		node,
		func(child ast.Node) bool {
			if found {
				return false
			}
			selector, _ := child.(*ast.SelectorExpr)
			if selector == nil {
				return true
			}
			object := info.Uses[selector.Sel]
			if object != nil &&
				object.Pkg() != nil &&
				(object.Pkg().Path() == "unicode/utf8" ||
					exactPackageFunction(object, "strings", "ToValidUTF8")) {
				found = true
			}
			return !found
		},
	)
	return found
}
