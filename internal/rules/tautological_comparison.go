package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type tautologicalComparisonRule struct{}

// NewTautologicalComparisonRule constructs the rule for comparisons whose
// result the operand's derived value range decides.
func NewTautologicalComparisonRule() Rule {
	return tautologicalComparisonRule{}
}

func (tautologicalComparisonRule) Metadata() Metadata {
	return Metadata{
		ID: "tautological-comparison",
		Summary: "detects comparisons that are always true or false because of the operand's derived value range",
		Documentation: "Some expressions can only produce a narrower range than their type allows: len, cap, and copy never return a negative number, a conversion from a smaller integer type keeps the source type's range, a bitwise AND with a non-negative constant mask stays between zero and the mask, and a remainder by a positive constant stays below the divisor. Comparing such an expression with a constant outside that range is always true or always false, which usually hides a dead branch or a wrong bound. A remainder by a named constant equal to one is always zero; a remainder by the literal 1 is left to modulo-by-one. This covers Staticcheck's SA4024 (comparing a builtin's result with an impossible value); impossible-comparison already reports comparisons decided by the operand's own type.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only comparisons between a constant and an expression built from len, cap, copy, integer conversions, bitwise AND with a constant mask, or remainder by a constant are evaluated; ranges are not tracked through variables or control flow.",
			"Comparisons decided by the operand's own integer type, such as an unsigned value below zero, are left to impossible-comparison; constants whose defining syntax depends on the target architecture, such as math.MaxInt, are not reported, and constants without available defining syntax, such as imported constants, are treated conservatively, except package math's sized limits from MaxInt8 to MaxUint64, which have one value on every target.",
			"No fix is offered because the intended bound is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Compare a length with a reachable bound",
				Incorrect: "if len(items) < 0 { return errEmpty }",
				Correct: "if len(items) == 0 { return errEmpty }",
			},
		},
	}
}

func (tautologicalComparisonRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("tautological-comparison requires type information")
	}
	comparison, ok := node.(*ast.BinaryExpr)
	if !ok {
		return nil, fmt.Errorf("tautological-comparison requires a binary expression")
	}
	switch comparison.Op {
	case token.LSS, token.LEQ, token.GTR, token.GEQ, token.EQL, token.NEQ:
	default:
		return nil, nil
	}
	// A constant whose value depends on the target architecture, such as
	// math.MaxInt, may not decide the comparison on other targets.
	if constantMayBeArchitectureSized(ctx, comparison) {
		return nil, nil
	}
	info := ctx.Info()
	operand, value, operator, found := normalizedIntegerConstantComparison(info, comparison)
	if !found || remainderByLiteralOne(info, operand) {
		return nil, nil
	}
	// impossible-comparison owns comparisons the operand's own type decides.
	minimum, maximum, typed := integerTypeExtremes(info.TypeOf(operand))
	if _, decided := extremeComparisonResult(operator, value, minimum, maximum);
		typed && decided {
		return nil, nil
	}
	bounds, derived := derivedRange(info, operand, 0)
	if !derived {
		return nil, nil
	}
	always, decided := rangeComparisonResult(operator, value, bounds)
	if !decided {
		return nil, nil
	}
	range_, err := ctx.Range(comparison)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "tautological-comparison",
			Message: fmt.Sprintf(
				"comparison is always %t because %s",
				always,
				bounds.reason,
			),
			Range: range_,
			Help: "compare with a bound the expression can reach, or remove the dead branch",
		},
	}, nil
}

// valueRange is an inclusive integer range; a nil bound is unbounded.
type valueRange struct {
	minimum constant.Value
	maximum constant.Value
	reason string
}

// derivedRange returns the range an expression's construction guarantees,
// and whether that range is narrower than its type for a reason this rule
// tracks.
func derivedRange(info *types.Info, expression ast.Expr, depth int) (valueRange, bool) {
	if depth > 8 {
		return valueRange{}, false
	}
	expression = ast.Unparen(expression)
	if info.Types[expression].Value != nil {
		return valueRange{}, false
	}
	switch value := expression.(type) {
	case *ast.CallExpr:
		if builtin, ok := info.Uses[calleeIdentifier(value.Fun)].(*types.Builtin); ok {
			switch builtin.Name() {
			case "len", "cap", "copy":
				return valueRange{
					minimum: constant.MakeInt64(0),
					reason: builtin.Name() + " never returns a negative number",
				}, true
			}
			return valueRange{}, false
		}
		conversion := info.Types[value.Fun]
		if !conversion.IsType() || len(value.Args) != 1 {
			return valueRange{}, false
		}
		source := value.Args[0]
		if inner, derived := derivedRange(info, source, depth + 1); derived {
			if rangeFits(inner, conversion.Type) {
				return inner, true
			}
			return valueRange{}, false
		}
		minimum, maximum, fixed := fixedIntegerExtremes(info.TypeOf(source))
		if !fixed {
			return valueRange{}, false
		}
		sourceRange := valueRange{
			minimum: minimum,
			maximum: maximum,
			reason: fmt.Sprintf(
				"converting %s to %s keeps it between %s and %s",
				info.TypeOf(source),
				info.TypeOf(expression),
				minimum,
				maximum,
			),
		}
		if !rangeFits(sourceRange, conversion.Type) ||
			sameExtremes(info.TypeOf(source), conversion.Type) {
			return valueRange{}, false
		}
		return sourceRange, true
	case *ast.BinaryExpr:
		mask := info.Types[value.Y].Value
		if mask == nil {
			mask = info.Types[value.X].Value
		}
		if mask == nil || mask.Kind() != constant.Int {
			return valueRange{}, false
		}
		switch value.Op {
		case token.AND:
			if constant.Sign(mask) < 0 {
				return valueRange{}, false
			}
			return valueRange{
				minimum: constant.MakeInt64(0),
				maximum: mask,
				reason: fmt.Sprintf(
					"a value masked with %s stays between 0 and %s",
					mask,
					mask,
				),
			}, true
		case token.REM:
			divisor := info.Types[value.Y].Value
			if divisor == nil ||
				divisor.Kind() != constant.Int ||
				constant.Sign(divisor) <= 0 {
				return valueRange{}, false
			}
			limit := constant.BinaryOp(divisor, token.SUB, constant.MakeInt64(1))
			minimum := constant.UnaryOp(token.SUB, limit, 0)
			if unsignedInteger(info.TypeOf(value.X)) {
				minimum = constant.MakeInt64(0)
			}
			reason := fmt.Sprintf(
				"a remainder by %s stays between %s and %s",
				divisor,
				minimum,
				limit,
			)
			if constant.Sign(limit) == 0 {
				reason = "a remainder by 1 is always 0"
			}
			return valueRange{minimum: minimum, maximum: limit, reason: reason}, true
		}
	}
	return valueRange{}, false
}

func calleeIdentifier(expression ast.Expr) *ast.Ident {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	return identifier
}

// fixedIntegerExtremes returns the extremes of a fixed-size integer type.
// Architecture-sized int, uint, and uintptr are not fixed.
func fixedIntegerExtremes(type_ types.Type) (constant.Value, constant.Value, bool) {
	basic, ok := types.Unalias(type_).Underlying().(*types.Basic)
	if !ok {
		return nil, nil, false
	}
	switch basic.Kind() {
	case types.Uint8,
		types.Uint16,
		types.Uint32,
		types.Uint64,
		types.Int8,
		types.Int16,
		types.Int32,
		types.Int64:
		minimum, maximum, found := integerTypeExtremes(type_)
		return minimum, maximum, found && maximum != nil
	}
	return nil, nil, false
}

func unsignedInteger(type_ types.Type) bool {
	basic, ok := types.Unalias(type_).Underlying().(*types.Basic)
	return ok && basic.Info() & types.IsUnsigned != 0
}

func sameExtremes(left, right types.Type) bool {
	leftMinimum, leftMaximum, leftFixed := fixedIntegerExtremes(left)
	rightMinimum, rightMaximum, rightFixed := fixedIntegerExtremes(right)
	return leftFixed &&
		rightFixed &&
		constant.Compare(leftMinimum, token.EQL, rightMinimum) &&
		constant.Compare(leftMaximum, token.EQL, rightMaximum)
}

// rangeFits reports whether every value in the range is representable in an
// integer type, so a conversion preserves it. A range without a maximum
// reaches the platform's largest int, which only int, uint, uintptr, int64,
// and uint64 can hold; architecture-sized types are otherwise assumed to be
// 32 bits wide.
func rangeFits(bounds valueRange, type_ types.Type) bool {
	basic, ok := types.Unalias(type_).Underlying().(*types.Basic)
	if !ok || basic.Info() & types.IsInteger == 0 || bounds.minimum == nil {
		return false
	}
	var minimum, maximum constant.Value
	switch basic.Kind() {
	case types.Int:
		minimum, maximum = constant.MakeInt64(-1 << 31), constant.MakeInt64(1 << 31 - 1)
	case types.Uint, types.Uintptr:
		minimum, maximum = constant.MakeInt64(0), constant.MakeInt64(1 << 32 - 1)
	default:
		var found bool
		minimum, maximum, found = fixedIntegerExtremes(type_)
		if !found {
			return false
		}
	}
	if constant.Compare(bounds.minimum, token.LSS, minimum) {
		return false
	}
	if bounds.maximum == nil {
		switch basic.Kind() {
		case types.Int, types.Uint, types.Uintptr, types.Int64, types.Uint64:
			return true
		}
		return false
	}
	return constant.Compare(bounds.maximum, token.LEQ, maximum)
}

// rangeComparisonResult reports whether comparing a value in the range with
// the constant always yields one result.
func rangeComparisonResult(
	operator token.Token,
	value constant.Value,
	bounds valueRange,
) (bool, bool) {
	below := func(limit constant.Value, op token.Token) bool {
		return limit != nil && constant.Compare(limit, op, value)
	}
	minimum, maximum := bounds.minimum, bounds.maximum
	switch operator {
	case token.LSS:
		if below(minimum, token.GEQ) {
			return false, true
		}
		if below(maximum, token.LSS) {
			return true, true
		}
	case token.LEQ:
		if below(minimum, token.GTR) {
			return false, true
		}
		if below(maximum, token.LEQ) {
			return true, true
		}
	case token.GTR:
		if below(maximum, token.LEQ) {
			return false, true
		}
		if below(minimum, token.GTR) {
			return true, true
		}
	case token.GEQ:
		if below(maximum, token.LSS) {
			return false, true
		}
		if below(minimum, token.GEQ) {
			return true, true
		}
	case token.EQL, token.NEQ:
		if below(minimum, token.GTR) || below(maximum, token.LSS) {
			return operator == token.NEQ, true
		}
		// A range of one value, such as x % 1, always equals that value.
		if below(minimum, token.EQL) && below(maximum, token.EQL) {
			return operator == token.EQL, true
		}
	}
	return false, false
}

// remainderByLiteralOne reports whether an expression is x % 1 with the
// literal 1 that modulo-by-one reports.
func remainderByLiteralOne(info *types.Info, expression ast.Expr) bool {
	remainder, isBinary := ast.Unparen(expression).(*ast.BinaryExpr)
	return isBinary && remainder.Op == token.REM && literalOne(info, remainder.Y)
}
