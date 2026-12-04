package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type nonStrictSortComparatorRule struct{}

// NewNonStrictSortComparatorRule constructs the rule for sort less functions
// that compare with <= or >=.
func NewNonStrictSortComparatorRule() Rule {
	return nonStrictSortComparatorRule{}
}

func (nonStrictSortComparatorRule) Metadata() Metadata {
	return Metadata{
		ID: "non-strict-sort-comparator",
		Summary: "detects sort less functions that compare with <= or >=",
		Documentation: "A less function must be a strict weak ordering: less(a, a) is false. Returning a <= or >= comparison makes equal elements less than each other, so sort.Slice and sort.Sort may order equal elements unpredictably, sort.SliceStable no longer keeps them in their original order, and sort.SliceIsSorted can disagree with the sort. Rust's sort functions panic on such comparators since Rust 1.81. Use < or >, and break ties with a further key if needed.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr, NodeFuncDecl},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only function literals passed directly to sort.Slice, sort.SliceStable, or sort.SliceIsSorted, and Less methods with the sort.Interface signature on types that also have Len and Swap, are checked.",
			"A <= or >= comparison, or a negated < or >, is reported when one operand refers to the first index parameter and the other to the second, or one operand refers to both and the other is the constant 0, and it is a returned expression, the condition of an if whose body is return true, or an operand of && and || in either, outside nested calls and function literals. Locals initialized from one parameter and never reassigned count as that parameter. Comparisons against a threshold, as in partition comparators, comparisons whose && chain also requires the operands to differ, and comparisons after an if in the same statement list that returns anything but true when the same operands are equal are not reported; a three-way comparison is not matched against a != of the elements it compares, so strings.Compare(a, b) <= 0 && a != b is still reported; less functions built from helpers or stored in variables are not followed.",
			"No fix is offered because the tie-breaking order is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Use a strict comparison",
				Incorrect: "sort.Slice(items, func(i, j int) bool { return items[i].Rank <= items[j].Rank })",
				Correct: "sort.Slice(items, func(i, j int) bool { return items[i].Rank < items[j].Rank })",
			},
		},
	}
}

func (nonStrictSortComparatorRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("non-strict-sort-comparator requires type information")
	}
	var body *ast.BlockStmt
	var parameters *ast.FieldList
	switch value := node.(type) {
	case *ast.CallExpr:
		function := directStandardFunction(ctx.Info(), value.Fun, "sort")
		if function == nil || len(value.Args) != 2 {
			return nil, nil
		}
		switch function.Name() {
		case "Slice", "SliceStable", "SliceIsSorted":
		default:
			return nil, nil
		}
		literal, _ := ast.Unparen(value.Args[1]).(*ast.FuncLit)
		if literal == nil {
			return nil, nil
		}
		body, parameters = literal.Body, literal.Type.Params
	case *ast.FuncDecl:
		if !isSortInterfaceLess(ctx.Info(), value) {
			return nil, nil
		}
		body, parameters = value.Body, value.Type.Params
	default:
		return nil, fmt.Errorf(
			"non-strict-sort-comparator requires a call or function declaration",
		)
	}
	if body == nil {
		return nil, nil
	}
	checker := comparatorChecker{info: ctx.Info()}
	if !checker.bindParameters(parameters) {
		return nil, nil
	}
	checker.bindAliases(body)
	findings := make([]Finding, 0)
	var leaves []nonStrictLeaf
	var guards []equalityGuard
	ast.Inspect(
		body,
		func(child ast.Node) bool {
			switch value := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.BlockStmt:
				guards = append(
					guards,
					equalityGuards(ctx.Info(), value.List, value.End())...,
				)
			case *ast.CaseClause:
				guards = append(
					guards,
					equalityGuards(ctx.Info(), value.Body, value.End())...,
				)
			case *ast.CommClause:
				guards = append(
					guards,
					equalityGuards(ctx.Info(), value.Body, value.End())...,
				)
			case *ast.ReturnStmt:
				if len(value.Results) == 1 {
					leaves = append(
						leaves,
						checker.nonStrictLeaves(value.Results[0])...,
					)
				}
			case *ast.IfStmt:
				// if a <= b { return true } returns the comparison too.
				if returnsTrue(ctx.Info(), value.Body) {
					leaves = append(
						leaves,
						checker.nonStrictLeaves(value.Cond)...,
					)
				}
			}
			return true
		},
	)
	for _, leaf := range leaves {
		if leaf.guarded(guards) {
			continue
		}
		range_, err := ctx.Range(leaf.expression)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "non-strict-sort-comparator",
				Message: fmt.Sprintf(
					"less function returns a %s comparison, so equal elements are less than each other",
					leaf.operator,
				),
				Range: range_,
				Help: fmt.Sprintf(
					"use %s and break ties with another key if needed",
					strictOperator(leaf.operator),
				),
			},
		)
	}
	return findings, nil
}

type nonStrictLeaf struct {
	expression ast.Expr
	operator token.Token
}

// comparison returns the leaf's comparison, unwrapping a negation.
func (l nonStrictLeaf) comparison() *ast.BinaryExpr {
	expression := l.expression
	if negation, ok := expression.(*ast.UnaryExpr); ok {
		expression = ast.Unparen(negation.X)
	}
	comparison, _ := expression.(*ast.BinaryExpr)
	return comparison
}

// guarded reports whether the leaf follows an if that returns when the same
// operands are equal, so equal elements never reach it.
func (l nonStrictLeaf) guarded(guards []equalityGuard) bool {
	for _, guard := range guards {
		if l.expression.Pos() >= guard.from &&
			l.expression.Pos() < guard.to &&
			sameOperands(l.comparison(), guard.comparison) {
			return true
		}
	}
	return false
}

// equalityGuard is an if a == b whose body ends in a return of anything but
// the constant true, covering the rest of its statement list.
type equalityGuard struct {
	comparison *ast.BinaryExpr
	from token.Pos
	to token.Pos
}

func equalityGuards(info *types.Info, list []ast.Stmt, end token.Pos) []equalityGuard {
	var guards []equalityGuard
	for _, statement := range list {
		branch, _ := statement.(*ast.IfStmt)
		if branch == nil || branch.Else != nil || len(branch.Body.List) == 0 {
			continue
		}
		condition, _ := ast.Unparen(branch.Cond).(*ast.BinaryExpr)
		last, _ := branch.Body.List[len(branch.Body.List) - 1].(*ast.ReturnStmt)
		if condition != nil &&
			condition.Op == token.EQL &&
			last != nil &&
			!returnsTrue(info, &ast.BlockStmt{List: []ast.Stmt{last}}) {
			guards = append(
				guards,
				equalityGuard{comparison: condition, from: branch.End(), to: end},
			)
		}
	}
	return guards
}

func sameOperands(left, right *ast.BinaryExpr) bool {
	leftX, leftY := types.ExprString(left.X), types.ExprString(left.Y)
	rightX, rightY := types.ExprString(right.X), types.ExprString(right.Y)
	return (leftX == rightX && leftY == rightY) || (leftX == rightY && leftY == rightX)
}

type comparatorChecker struct {
	info *types.Info
	first types.Object
	second types.Object
	// aliases maps locals copied from one parameter to that parameter.
	aliases map[types.Object]types.Object
}

// bindParameters records the comparator's two index parameters.
func (c *comparatorChecker) bindParameters(parameters *ast.FieldList) bool {
	var objects []types.Object
	if parameters != nil {
		for _, field := range parameters.List {
			for _, name := range field.Names {
				objects = append(objects, c.info.Defs[name])
			}
		}
	}
	if len(objects) != 2 || objects[0] == nil || objects[1] == nil {
		return false
	}
	c.first, c.second = objects[0], objects[1]
	return true
}

// bindAliases records never-reassigned locals initialized from exactly one
// index parameter, as in a := items[i], as aliases of that parameter.
func (c *comparatorChecker) bindAliases(body *ast.BlockStmt) {
	reassigned := make(map[types.Object]bool)
	mark := func(expression ast.Expr) {
		if identifier, ok := ast.Unparen(expression).(*ast.Ident); ok {
			reassigned[c.info.Uses[identifier]] = true
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.AssignStmt:
				for _, target := range value.Lhs {
					mark(target)
				}
			case *ast.IncDecStmt:
				mark(value.X)
			case *ast.UnaryExpr:
				if value.Op == token.AND {
					mark(value.X)
				}
			case *ast.RangeStmt:
				mark(value.Key)
				mark(value.Value)
			}
			return true
		},
	)
	c.aliases = make(map[types.Object]types.Object)
	bind := func(names []ast.Expr, values []ast.Expr) {
		if len(names) != len(values) {
			return
		}
		for index, name := range names {
			identifier, _ := name.(*ast.Ident)
			if identifier == nil {
				continue
			}
			object := c.info.Defs[identifier]
			if object == nil || reassigned[object] {
				continue
			}
			switch first, second := c.references(values[index]); {
			case first && !second:
				c.aliases[object] = c.first
			case second && !first:
				c.aliases[object] = c.second
			}
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.AssignStmt:
				if value.Tok == token.DEFINE {
					bind(value.Lhs, value.Rhs)
				}
			case *ast.ValueSpec:
				names := make([]ast.Expr, len(value.Names))
				for index, name := range value.Names {
					names[index] = name
				}
				bind(names, value.Values)
			}
			return true
		},
	)
}

// nonStrictLeaves returns the <= and >= comparisons, and negated < and >
// comparisons, between the two compared elements that are the expression
// itself or operands of its && and || chains. A comparison whose && chain
// also requires the same operands to differ is strict after all.
func (c comparatorChecker) nonStrictLeaves(expression ast.Expr) []nonStrictLeaf {
	expression = ast.Unparen(expression)
	if negation, ok := expression.(*ast.UnaryExpr); ok && negation.Op == token.NOT {
		inner, _ := ast.Unparen(negation.X).(*ast.BinaryExpr)
		if inner == nil || !c.ordersElements(inner) {
			return nil
		}
		switch inner.Op {
		case token.GTR:
			return []nonStrictLeaf{{expression: negation, operator: token.LEQ}}
		case token.LSS:
			return []nonStrictLeaf{{expression: negation, operator: token.GEQ}}
		}
		return nil
	}
	binary, _ := expression.(*ast.BinaryExpr)
	if binary == nil {
		return nil
	}
	switch binary.Op {
	case token.LOR:
		return append(c.nonStrictLeaves(binary.X), c.nonStrictLeaves(binary.Y)...)
	case token.LAND:
		conjuncts := andOperands(binary)
		var leaves []nonStrictLeaf
		for _, conjunct := range conjuncts {
			for _, leaf := range c.nonStrictLeaves(conjunct) {
				if !c.requiresDifference(leaf, conjuncts) {
					leaves = append(leaves, leaf)
				}
			}
		}
		return leaves
	case token.LEQ, token.GEQ:
		if c.ordersElements(binary) {
			return []nonStrictLeaf{{expression: binary, operator: binary.Op}}
		}
	}
	return nil
}

func andOperands(expression ast.Expr) []ast.Expr {
	binary, _ := ast.Unparen(expression).(*ast.BinaryExpr)
	if binary == nil || binary.Op != token.LAND {
		return []ast.Expr{expression}
	}
	return append(andOperands(binary.X), andOperands(binary.Y)...)
}

// requiresDifference reports whether another conjunct compares the leaf's
// operands with !=, <, or >, which excludes equal elements.
func (c comparatorChecker) requiresDifference(leaf nonStrictLeaf, conjuncts []ast.Expr) bool {
	comparison := leaf.comparison()
	for _, conjunct := range conjuncts {
		other, _ := ast.Unparen(conjunct).(*ast.BinaryExpr)
		if other == nil || other == comparison {
			continue
		}
		switch other.Op {
		case token.NEQ, token.LSS, token.GTR:
			if sameOperands(comparison, other) {
				return true
			}
		}
	}
	return false
}

// ordersElements reports whether the comparison orders the two elements,
// directly or through a three-way result compared with 0.
func (c comparatorChecker) ordersElements(comparison *ast.BinaryExpr) bool {
	return c.betweenElements(comparison) || c.comparesThreeWay(comparison)
}

// comparesThreeWay reports whether one operand refers to both index
// parameters and the other is the constant 0, as in
// strings.Compare(a, b) <= 0 or x[i]-x[j] <= 0.
func (c comparatorChecker) comparesThreeWay(comparison *ast.BinaryExpr) bool {
	for _, operands := range
		[][2]ast.Expr{{comparison.X, comparison.Y}, {comparison.Y, comparison.X}} {
		first, second := c.references(operands[0])
		value := c.info.Types[operands[1]].Value
		if first &&
			second &&
			value != nil &&
			(value.Kind() == constant.Int || value.Kind() == constant.Float) &&
			constant.Sign(value) == 0 {
			return true
		}
	}
	return false
}

// betweenElements reports whether one operand of the comparison refers to
// the first index parameter but not the second, and the other operand to the
// second but not the first, so the comparison orders the two elements rather
// than testing one against a threshold.
func (c comparatorChecker) betweenElements(comparison *ast.BinaryExpr) bool {
	leftFirst, leftSecond := c.references(comparison.X)
	rightFirst, rightSecond := c.references(comparison.Y)
	return (leftFirst && !leftSecond && rightSecond && !rightFirst) ||
		(leftSecond && !leftFirst && rightFirst && !rightSecond)
}

func (c comparatorChecker) references(expression ast.Expr) (bool, bool) {
	first, second := false, false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident); ok {
				object := c.info.Uses[identifier]
				if alias, ok := c.aliases[object]; ok {
					object = alias
				}
				switch object {
				case c.first:
					first = true
				case c.second:
					second = true
				}
			}
			return true
		},
	)
	return first, second
}

// returnsTrue reports whether the block is exactly return true.
func returnsTrue(info *types.Info, block *ast.BlockStmt) bool {
	if block == nil || len(block.List) != 1 {
		return false
	}
	statement, _ := block.List[0].(*ast.ReturnStmt)
	if statement == nil || len(statement.Results) != 1 {
		return false
	}
	value := info.Types[ast.Unparen(statement.Results[0])].Value
	return value != nil && value.Kind() == constant.Bool && constant.BoolVal(value)
}

func strictOperator(operator token.Token) string {
	if operator == token.LEQ {
		return "<"
	}
	return ">"
}

// isSortInterfaceLess reports whether the declaration is a Less(int, int)
// bool method of a type that also has Len and Swap methods.
func isSortInterfaceLess(info *types.Info, declaration *ast.FuncDecl) bool {
	if declaration.Recv == nil || declaration.Name.Name != "Less" {
		return false
	}
	function, _ := info.Defs[declaration.Name].(*types.Func)
	if function == nil {
		return false
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil ||
		signature.Params().Len() != 2 ||
		signature.Results().Len() != 1 ||
		!types.Identical(signature.Params().At(0).Type(), types.Typ[types.Int]) ||
		!types.Identical(signature.Params().At(1).Type(), types.Typ[types.Int]) ||
		!types.Identical(
			signature.Results().At(0).Type().Underlying(),
			types.Typ[types.Bool],
		) {
		return false
	}
	receiver := signature.Recv().Type()
	for _, name := range []string{"Len", "Swap"} {
		object, _, _ := types.LookupFieldOrMethod(receiver, true, function.Pkg(), name)
		if _, method := object.(*types.Func); !method {
			return false
		}
	}
	return true
}
