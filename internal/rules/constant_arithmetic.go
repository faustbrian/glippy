package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ast/astutil"
)

type ineffectiveBitwiseOperationRule struct{}

type literalDivisionTruncatesToZeroRule struct{}

type constantNegativeZeroRule struct{}

// NewIneffectiveBitwiseOperationRule constructs the rule for x & 0, x | 0 and
// x ^ 0, which do not depend on or do not change x.
func NewIneffectiveBitwiseOperationRule() Rule {
	return ineffectiveBitwiseOperationRule{}
}

// NewLiteralDivisionTruncatesToZeroRule constructs the rule for divisions of
// integer literals, such as 2 / 3, that truncate to zero.
func NewLiteralDivisionTruncatesToZeroRule() Rule {
	return literalDivisionTruncatesToZeroRule{}
}

// NewConstantNegativeZeroRule constructs the rule for constants such as -0.0
// that try to express a negative zero.
func NewConstantNegativeZeroRule() Rule {
	return constantNegativeZeroRule{}
}

func (ineffectiveBitwiseOperationRule) Metadata() Metadata {
	return Metadata{
		ID: "ineffective-bitwise-operation",
		Summary: "detects bitwise AND, OR and XOR with zero",
		Documentation: "x & 0 is always 0, and x | 0 and x ^ 0 are always x, so the operation does nothing useful. It usually means the wrong mask was written, or that a flag constant declared as iota has the value 0 where 1 << iota was meant. Staticcheck reports the same mistake as SA4016. bad-bit-mask reports a masked value compared with a constant whose outcome is fixed, such as x & 0 == 0; that comparison is left to it, so this rule does not report its x & 0 a second time. identical-operands reports an operation whose two operands are the same, such as 0 & 0, and that case is left to it as well.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a zero on the right is reported: an integer literal such as 0 or 0x0, or a constant of the same package declared alone as name = iota. A zero on the left, other named constants, and zero-valued expressions are not reported, as in Staticcheck.",
			"Shifts such as x << 0 are not reported, as in Staticcheck, because they are often one step of a pattern such as x << 0 | x << 8 | x << 16.",
			"A type parameter counts as an integer only when every term of its constraint, including terms of embedded constraints, is an integer type. Staticcheck intersects the terms, so it also reports a constraint such as interface{ ~int | ~string; ~int }, which this rule does not.",
			"An x & 0 that bad-bit-mask reports through its comparison with a constant, and an operation with identical operands that identical-operands reports, such as 0 & 0, are left to those rules. When the other rule is turned off, suppressed, or not enabled, as when this rule is enabled on its own under the default or recommended profile, they are not reported.",
			"No fix is offered: the operation is usually a wrong mask or flag value, and removing it would hide that.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Declare flags as powers of two",
				Incorrect: "const (\n\tRead Flag = iota\n\tWrite\n)\n\nmode := flags & Read",
				Correct: "const (\n\tRead Flag = 1 << iota\n\tWrite\n)\n\nmode := flags & Read",
			},
		},
	}
}

func (ineffectiveBitwiseOperationRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	operation, ok := node.(*ast.BinaryExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"ineffective-bitwise-operation requires a binary expression and type information",
		)
	}
	if operation.Op != token.AND && operation.Op != token.OR && operation.Op != token.XOR ||
		!integerTypeSet(ctx.Info().TypeOf(operation)) {
		return nil, nil
	}
	iotaConstant := false
	if identifier, ok := operation.Y.(*ast.Ident); ok {
		if !zeroIotaConstant(ctx, identifier) {
			return nil, nil
		}
		iotaConstant = true
	} else if value, ok := integerLiteralValue(ctx.Info(), operation.Y);
		!ok || constant.Sign(value) != 0 {
		return nil, nil
	}
	deferred, err := reportedByBadBitMask(ctx, operation)
	if err != nil || deferred {
		return nil, err
	}
	identical, err := identicalOperandsRule{}.RunTypes(ctx, operation)
	if err != nil || len(identical) != 0 {
		return nil, err
	}
	range_, err := ctx.Range(operation)
	if err != nil {
		return nil, err
	}
	whole, err := expressionSource(ctx, operation)
	if err != nil {
		return nil, err
	}
	result := "0"
	if operation.Op != token.AND {
		result, err = expressionSource(ctx, operation.X)
		if err != nil {
			return nil, err
		}
	}
	help := "remove the operation, or use the mask that was meant"
	if iotaConstant {
		name := operation.Y.(*ast.Ident).Name
		help = fmt.Sprintf(
			"%s is declared as iota and is 0; declare it as 1 << iota if it is a flag",
			name,
		)
	}
	return []Finding{
		{
			MessageKey: "ineffective-bitwise-operation",
			Message: fmt.Sprintf("%s always equals %s", whole, result),
			Range: range_,
			Help: help,
		},
	}, nil
}

// zeroIotaConstant reports whether an identifier names a constant of the
// current package with the value 0 that is declared alone as name = iota,
// the declarations Staticcheck's SA4016 treats as a zero flag.
func zeroIotaConstant(ctx *TypesContext, identifier *ast.Ident) bool {
	object, ok := ctx.Info().ObjectOf(identifier).(*types.Const)
	if !ok || object.Pkg() != ctx.Package() || constant.Sign(object.Val()) != 0 {
		return false
	}
	file := fileContaining(ctx, object.Pos())
	if file == nil {
		return false
	}
	path, _ := astutil.PathEnclosingInterval(file, object.Pos(), object.Pos())
	if len(path) < 2 {
		return false
	}
	specification, ok := path[1].(*ast.ValueSpec)
	if !ok || len(specification.Names) != 1 || len(specification.Values) != 1 {
		return false
	}
	value, ok := specification.Values[0].(*ast.Ident)
	if !ok {
		return false
	}
	predeclared, ok := ctx.Info().ObjectOf(value).(*types.Const)
	return ok && predeclared.Pkg() == nil && predeclared.Name() == "iota"
}

// fileContaining returns the package file whose range holds the position.
func fileContaining(ctx *TypesContext, position token.Pos) *ast.File {
	files := []*ast.File{ctx.Syntax()}
	if syntax := ctx.PackageSyntax(); syntax != nil {
		for index := range syntax.Len() {
			files = append(files, syntax.At(index))
		}
	}
	for _, file := range files {
		if file != nil && file.FileStart <= position && position <= file.FileEnd {
			return file
		}
	}
	return nil
}

// reportedByBadBitMask reports whether the operation is the masked side of a
// comparison with a constant that bad-bit-mask reports.
func reportedByBadBitMask(ctx *TypesContext, operation *ast.BinaryExpr) (bool, error) {
	if ctx.Info().Types[operation].Value != nil {
		return false, nil
	}
	comparison, ok := enclosingExpression(ctx, operation).(*ast.BinaryExpr)
	if !ok {
		return false, nil
	}
	findings, err := badBitMaskRule{}.RunTypes(ctx, comparison)
	return len(findings) != 0, err
}

// enclosingExpression returns the node that directly holds the expression,
// looking through parentheses.
func enclosingExpression(ctx *TypesContext, expression ast.Expr) ast.Node {
	path, _ := astutil.PathEnclosingInterval(ctx.Syntax(), expression.Pos(), expression.End())
	// The path ends at the file, so the loop always returns.
	for index := 1; ; index++ {
		if _, ok := path[index].(*ast.ParenExpr); !ok {
			return path[index]
		}
	}
}

// integerLiteralValue returns the value of an integer literal, optionally
// signed and parenthesized, as Staticcheck's IntegerLiteral pattern matches.
func integerLiteralValue(info *types.Info, expression ast.Expr) (constant.Value, bool) {
	expression = ast.Unparen(expression)
	switch literal := expression.(type) {
	case *ast.BasicLit:
		if literal.Kind != token.INT {
			return nil, false
		}
	case *ast.UnaryExpr:
		if literal.Op != token.ADD && literal.Op != token.SUB {
			return nil, false
		}
		if _, ok := integerLiteralValue(info, literal.X); !ok {
			return nil, false
		}
	default:
		return nil, false
	}
	value := info.Types[expression].Value
	return value, value != nil
}

func (literalDivisionTruncatesToZeroRule) Metadata() Metadata {
	return Metadata{
		ID: "literal-division-truncates-to-zero",
		Summary: "detects divisions of integer literals that truncate to zero",
		Documentation: "Dividing two integer literals is integer division, even where the result becomes a float, so 2 / 3 is 0 in _ = 2 / 3, const c float64 = 2 / 3, and math.Pow(x, 1/2). A fraction was almost certainly meant; writing one operand as a float literal, such as 2.0 / 3, keeps it. Staticcheck reports the same mistake as SA4025. integer-division-before-conversion reports an integer division converted to a float, such as float64(2 / 3), at the conversion; that case is left to it, so this rule does not report the division a second time.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Both operands must be integer literals, optionally signed or parenthesized. Divisions involving named constants are not reported, as in Staticcheck, and nor are divisions that truncate to a nonzero value, such as 4 / 3.",
			"A division that integer-division-before-conversion reports, such as float64(2 / 3), is left to that rule. When that rule is turned off, suppressed, or not enabled, as when this rule is enabled on its own under the default or recommended profile, the division is not reported.",
			"No fix is offered, because the intended value is not known.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Write a float literal",
				Incorrect: "root := math.Pow(x, 1/2)",
				Correct: "root := math.Pow(x, 1.0/2)",
			},
		},
	}
}

func (literalDivisionTruncatesToZeroRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	division, ok := node.(*ast.BinaryExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"literal-division-truncates-to-zero requires a binary expression and type information",
		)
	}
	if division.Op != token.QUO {
		return nil, nil
	}
	if _, ok := integerLiteralValue(ctx.Info(), division.X); !ok {
		return nil, nil
	}
	if _, ok := integerLiteralValue(ctx.Info(), division.Y); !ok {
		return nil, nil
	}
	if value := ctx.Info().Types[division].Value;
		value == nil || constant.Sign(constant.ToInt(value)) != 0 {
		return nil, nil
	}
	if conversion, ok := enclosingExpression(ctx, division).(*ast.CallExpr); ok {
		findings, err := integerDivisionBeforeConversionRule{}.RunTypes(ctx, conversion)
		if err != nil || len(findings) != 0 {
			return nil, err
		}
	}
	range_, err := ctx.Range(division)
	if err != nil {
		return nil, err
	}
	text, err := expressionSource(ctx, division)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "literal-division-truncates-to-zero",
			Message: fmt.Sprintf("the integer division %s results in zero", text),
			Range: range_,
			Help: "write one operand as a float literal, such as 2.0 / 3, if a fraction was meant",
		},
	}, nil
}

func (constantNegativeZeroRule) Metadata() Metadata {
	return Metadata{
		ID: "constant-negative-zero",
		Summary: "detects constants such as -0.0 that try to express negative zero",
		Documentation: "Floating-point zero has a sign, but Go constants are exact and have no negative zero, so -0.0, float64(-0), and -float64(0) are all positive zero at run time. Use math.Copysign(0, -1) to get a negative zero, or write 0 if a sign was not intended. Staticcheck reports the same mistake as SA4026.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeUnaryExpr, NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only Staticcheck's spellings are reported: -0.0, -float32(0) and -float64(0) with 0 or 0.0, and float32(-0) and float64(-0), with any parentheses. Other spellings of zero, such as -0. or -0e0, and negated named constants are not reported.",
			"The conversion must name the predeclared float32 or float64 type, so a local type that shadows either name is not reported.",
			"No fix is offered: math.Copysign changes the value to a negative zero, which may not be what the code needs.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Use math.Copysign",
				Incorrect: "lower := -0.0",
				Correct: "lower := math.Copysign(0, -1)",
			},
		},
	}
}

func (constantNegativeZeroRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("constant-negative-zero requires type information")
	}
	var message string
	switch expression := node.(type) {
	case *ast.UnaryExpr:
		if expression.Op != token.SUB {
			return nil, nil
		}
		if zeroLiteral(expression.X, token.FLOAT) {
			message = "in Go, the floating-point literal -0.0 is the same as 0.0, it does not produce a negative zero"
			break
		}
		conversion, ok := ast.Unparen(expression.X).(*ast.CallExpr)
		if !ok {
			return nil, nil
		}
		name, argument, ok := floatConversionArgument(ctx.Info(), conversion)
		if !ok || !zeroLiteral(argument, token.INT) && !zeroLiteral(argument, token.FLOAT) {
			return nil, nil
		}
		text, err := expressionSource(ctx, expression)
		if err != nil {
			return nil, err
		}
		literal := ast.Unparen(argument).(*ast.BasicLit).Value
		message = fmt.Sprintf(
			"in Go, the floating-point expression %s is the same as %s(%s), it does not produce a negative zero",
			text,
			name,
			literal,
		)
	case *ast.CallExpr:
		name, argument, ok := floatConversionArgument(ctx.Info(), expression)
		if !ok {
			return nil, nil
		}
		negated, ok := ast.Unparen(argument).(*ast.UnaryExpr)
		if !ok || negated.Op != token.SUB || !zeroLiteral(negated.X, token.INT) {
			return nil, nil
		}
		text, err := expressionSource(ctx, expression)
		if err != nil {
			return nil, err
		}
		message = fmt.Sprintf(
			"in Go, the floating-point expression %s is the same as %s(0), it does not produce a negative zero",
			text,
			name,
		)
	default:
		return nil, fmt.Errorf("constant-negative-zero requires a unary or call expression")
	}
	range_, err := ctx.Range(node)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "constant-negative-zero",
			Message: message,
			Range: range_,
			Help: "use math.Copysign(0, -1) for a negative zero, or write 0",
		},
	}, nil
}

// zeroLiteral reports whether an expression, looking through parentheses, is
// the literal 0 for an integer or 0.0 for a float, the only spellings
// Staticcheck's SA4026 matches.
func zeroLiteral(expression ast.Expr, kind token.Token) bool {
	literal, ok := ast.Unparen(expression).(*ast.BasicLit)
	if !ok || literal.Kind != kind {
		return false
	}
	if kind == token.INT {
		return literal.Value == "0"
	}
	return literal.Value == "0.0"
}

// floatConversionArgument returns the type name and argument of a conversion
// to the predeclared float32 or float64 type.
func floatConversionArgument(info *types.Info, call *ast.CallExpr) (string, ast.Expr, bool) {
	identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok || len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return "", nil, false
	}
	object := info.Uses[identifier]
	if object == nil ||
		object != types.Universe.Lookup("float32") &&
			object != types.Universe.Lookup("float64") {
		return "", nil, false
	}
	return identifier.Name, call.Args[0], true
}
