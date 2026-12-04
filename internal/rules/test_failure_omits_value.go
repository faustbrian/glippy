package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type testFailureOmitsValueRule struct{}

// NewTestFailureOmitsValueRule constructs the rule for test failures that
// hide an unexpected non-empty value.
func NewTestFailureOmitsValueRule() Rule {
	return testFailureOmitsValueRule{}
}

func (testFailureOmitsValueRule) Metadata() Metadata {
	return Metadata{
		ID: "test-failure-omits-value",
		Summary: "detects test failures for unexpected non-empty values that do not show the value",
		Documentation: "A test that fails because a slice, map, or string is unexpectedly non-empty usually needs the unexpected contents to diagnose the failure. Reporting only a fixed message forces a rerun with extra logging. Including the value in the failure message, for example with %v, shows what was left over.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeIfStmt},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Only a direct len comparison that proves the value non-empty guards the failure: not equal to zero, greater than zero, or at least one, written either way round.",
			"Channels and arrays are excluded because formatting them cannot show queued elements or adds nothing beyond a constant length. A type parameter qualifies when every type in its constraint is a slice, map, or string.",
			"The checked value must be built from identifiers, field selections, dereferences, and index expressions without calls. A branch shows the value when it uses that value, a value containing it, or a part of it, such as tc, tc.got, or tc.got[i] for tc.got; a sibling field such as tc.name does not count, while any method call on a containing value does.",
			"Only direct Error, Errorf, Fatal, and Fatalf calls from the standard testing package are recognized; assertion libraries and custom helpers are not.",
			"A value that must stay out of test output, such as a secret, is a deliberate exception and should carry a reasoned suppression.",
			"No fix is offered because choosing the message and the formatting verb is a readability decision.",
		},
		Examples: []Example{
			{
				Title: "Show the leftover items",
				Incorrect: "if len(items) != 0 { t.Fatal(\"unexpected items\") }",
				Correct: "if len(items) != 0 { t.Fatalf(\"unexpected items: %v\", items) }",
			},
		},
	}
}

func (testFailureOmitsValueRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.IfStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"test-failure-omits-value requires an if statement and type information",
		)
	}
	info := ctx.Info()
	checked := nonEmptyLengthOperand(info, statement.Cond)
	if checked == nil {
		return nil, nil
	}
	if !printableCollection(info.TypeOf(checked)) {
		return nil, nil
	}
	root, path, ok := valuePath(info, checked)
	if !ok || branchShowsValue(info, statement.Body, root, path) {
		return nil, nil
	}
	failure := firstTestingFailureCall(info, statement.Body)
	if failure == nil {
		return nil, nil
	}
	range_, err := ctx.Range(failure)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "test-failure-omits-value",
			Message: "test failure for an unexpected non-empty value does not show the value",
			Range: range_,
			Help: "include the value in the failure message, for example with %v",
		},
	}, nil
}

// nonEmptyLengthOperand returns the operand of a built-in len call when the
// condition is true exactly when that operand is non-empty.
func nonEmptyLengthOperand(info *types.Info, condition ast.Expr) ast.Expr {
	comparison, _ := ast.Unparen(condition).(*ast.BinaryExpr)
	if comparison == nil {
		return nil
	}
	if operand := builtinLenOperand(info, comparison.X); operand != nil {
		if lengthComparisonProvesNonEmpty(comparison.Op, constantInt(info, comparison.Y)) {
			return operand
		}
		return nil
	}
	if operand := builtinLenOperand(info, comparison.Y); operand != nil {
		if lengthComparisonProvesNonEmpty(
			mirroredComparison(comparison.Op),
			constantInt(info, comparison.X),
		) {
			return operand
		}
	}
	return nil
}

func builtinLenOperand(info *types.Info, expression ast.Expr) ast.Expr {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return nil
	}
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if identifier == nil || info.Uses[identifier] != types.Universe.Lookup("len") {
		return nil
	}
	return call.Args[0]
}

// constantInt reports the exact integer value of a constant expression. It
// returns -1 when the expression is not a representable integer constant.
func constantInt(info *types.Info, expression ast.Expr) int64 {
	value := info.Types[expression].Value
	if value == nil || value.Kind() != constant.Int {
		return -1
	}
	exact, ok := constant.Int64Val(value)
	if !ok || exact < 0 {
		return -1
	}
	return exact
}

func lengthComparisonProvesNonEmpty(operator token.Token, bound int64) bool {
	switch {
	case operator == token.NEQ && bound == 0:
		return true
	case operator == token.GTR && bound == 0:
		return true
	case operator == token.GEQ && bound == 1:
		return true
	default:
		return false
	}
}

func mirroredComparison(operator token.Token) token.Token {
	switch operator {
	case token.LSS:
		return token.GTR
	case token.LEQ:
		return token.GEQ
	case token.GTR:
		return token.LSS
	case token.GEQ:
		return token.LEQ
	default:
		return operator
	}
}

// printableCollection reports whether formatting a value of this type shows
// the elements that make it non-empty.
func printableCollection(type_ types.Type) bool {
	if parameter, ok := types.Unalias(type_).(*types.TypeParam); ok {
		return printableTypeParameter(parameter)
	}
	switch type_.Underlying().(type) {
	case *types.Slice, *types.Map:
		return true
	case *types.Basic:
		return types.Identical(type_.Underlying(), types.Typ[types.String])
	default:
		return false
	}
}

// printableTypeParameter reports whether every type in a type parameter's
// constraint is a slice, map, or string, as in S ~[]E.
func printableTypeParameter(parameter *types.TypeParam) bool {
	constraint, _ := parameter.Constraint().Underlying().(*types.Interface)
	if constraint == nil || constraint.NumEmbeddeds() == 0 {
		return false
	}
	for index := range constraint.NumEmbeddeds() {
		embedded := constraint.EmbeddedType(index)
		union, ok := embedded.(*types.Union)
		if !ok {
			if !printableCollection(embedded) {
				return false
			}
			continue
		}
		for term := range union.Len() {
			if !printableCollection(union.Term(term).Type()) {
				return false
			}
		}
	}
	return true
}

// valuePath returns the variable at the root of an expression built only from
// identifiers, field selections, dereferences, and index expressions, plus the
// selected fields in order. A nil step stands for an indexed element.
func valuePath(info *types.Info, expression ast.Expr) (types.Object, []types.Object, bool) {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident:
		variable, _ := info.ObjectOf(value).(*types.Var)
		if variable == nil {
			return nil, nil, false
		}
		return variable, nil, true
	case *ast.SelectorExpr:
		selection := info.Selections[value]
		if selection == nil || selection.Kind() != types.FieldVal {
			return nil, nil, false
		}
		root, path, ok := valuePath(info, value.X)
		if !ok {
			return nil, nil, false
		}
		return root, append(path, selectedFields(selection)...), true
	case *ast.StarExpr:
		return valuePath(info, value.X)
	case *ast.IndexExpr:
		if !callFree(value.Index) {
			return nil, nil, false
		}
		root, path, ok := valuePath(info, value.X)
		if !ok {
			return nil, nil, false
		}
		return root, append(path, nil), true
	default:
		return nil, nil, false
	}
}

// selectedFields returns every field a selection passes through, including
// the embedded fields of a promoted field, so got.items through an embedded
// inner struct and got.inner share their first step.
func selectedFields(selection *types.Selection) []types.Object {
	fields := make([]types.Object, 0, len(selection.Index()))
	current := selection.Recv()
	for _, index := range selection.Index() {
		if pointer, ok := current.Underlying().(*types.Pointer); ok {
			current = pointer.Elem()
		}
		field := current.Underlying().(*types.Struct).Field(index)
		fields = append(fields, field)
		current = field.Type()
	}
	return fields
}

// branchShowsValue reports whether the branch uses the checked value, a value
// that contains it, or a part of it.
func branchShowsValue(
	info *types.Info,
	body *ast.BlockStmt,
	root types.Object,
	path []types.Object,
) bool {
	shown := false
	ast.Inspect(
		body,
		func(current ast.Node) bool {
			if shown {
				return false
			}
			expression, _ := current.(ast.Expr)
			if expression == nil {
				return true
			}
			usedRoot, usedPath, ok := valuePath(info, expression)
			if !ok || usedRoot != root {
				return true
			}
			shown = pathsOverlap(path, usedPath)
			return false
		},
	)
	return shown
}

func pathsOverlap(left, right []types.Object) bool {
	shorter := min(len(left), len(right))
	for index := range shorter {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func callFree(expression ast.Expr) bool {
	free := true
	ast.Inspect(
		expression,
		func(current ast.Node) bool {
			if _, call := current.(*ast.CallExpr); call {
				free = false
			}
			return free
		},
	)
	return free
}

// firstTestingFailureCall returns the first direct Error, Errorf, Fatal, or
// Fatalf call from the testing package among the branch's statements.
func firstTestingFailureCall(info *types.Info, body *ast.BlockStmt) *ast.CallExpr {
	for _, statement := range body.List {
		expression, _ := statement.(*ast.ExprStmt)
		if expression == nil {
			continue
		}
		call, _ := ast.Unparen(expression.X).(*ast.CallExpr)
		if call != nil && isTestingFailureCall(info, call) {
			return call
		}
	}
	return nil
}

func isTestingFailureCall(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return false
	}
	function, _ := selection.Obj().(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "testing" {
		return false
	}
	switch function.Name() {
	case "Error", "Errorf", "Fatal", "Fatalf":
		return true
	default:
		return false
	}
}
