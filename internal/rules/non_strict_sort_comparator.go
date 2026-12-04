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
			"A <= or >= comparison, or a negated < or >, is reported when one operand refers to the first index parameter and the other to the second, and it is a returned expression, the condition of an if whose body is return true, or an operand of && and || in either, outside nested calls and function literals. Comparisons against a threshold, as in partition comparators, and comparisons whose && chain also requires the operands to differ are not reported; less functions built from helpers or stored in variables are not followed.",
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
	findings := make([]Finding, 0)
	var leaves []nonStrictLeaf
	var walkErr error
	ast.Inspect(
		body,
		func(child ast.Node) bool {
			if walkErr != nil {
				return false
			}
			switch value := child.(type) {
			case *ast.FuncLit:
				return false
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
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

type nonStrictLeaf struct {
	expression ast.Expr
	operator token.Token
}

type comparatorChecker struct {
	info *types.Info
	first types.Object
	second types.Object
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

// nonStrictLeaves returns the <= and >= comparisons, and negated < and >
// comparisons, between the two compared elements that are the expression
// itself or operands of its && and || chains. A comparison whose && chain
// also requires the same operands to differ is strict after all.
func (c comparatorChecker) nonStrictLeaves(expression ast.Expr) []nonStrictLeaf {
	expression = ast.Unparen(expression)
	if negation, ok := expression.(*ast.UnaryExpr); ok && negation.Op == token.NOT {
		inner, _ := ast.Unparen(negation.X).(*ast.BinaryExpr)
		if inner == nil || !c.betweenElements(inner) {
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
		if c.betweenElements(binary) {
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
	comparison, _ := leaf.expression.(*ast.BinaryExpr)
	if comparison == nil {
		return false
	}
	left, right := types.ExprString(comparison.X), types.ExprString(comparison.Y)
	for _, conjunct := range conjuncts {
		other, _ := ast.Unparen(conjunct).(*ast.BinaryExpr)
		if other == nil || other == comparison {
			continue
		}
		switch other.Op {
		case token.NEQ, token.LSS, token.GTR:
		default:
			continue
		}
		otherLeft, otherRight := types.ExprString(other.X), types.ExprString(other.Y)
		if (otherLeft == left && otherRight == right) ||
			(otherLeft == right && otherRight == left) {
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
				switch c.info.Uses[identifier] {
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
