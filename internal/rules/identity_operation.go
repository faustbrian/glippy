package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

const (
	identityOperationID = "identity-operation"
	removeIdentityOperationFix = "remove-identity-operation"
)

type identityOperationRule struct{}

// NewIdentityOperationRule constructs the rule for arithmetic and bitwise
// operations with a literal operand that leaves the other operand unchanged.
func NewIdentityOperationRule() Rule {
	return identityOperationRule{}
}

func (identityOperationRule) Metadata() Metadata {
	return Metadata{
		ID: identityOperationID,
		Summary: "detects operations such as x + 0 or x * 1 that leave their operand unchanged",
		Documentation: "An operation whose literal operand is the identity of the operator, such as x + 0, x - 0, x * 1, x / 1, 0 | x, x << 0, or x & 0xff on a uint8, evaluates to its other operand, so it only makes the reader check that nothing happens. It is sometimes written on purpose to line up a series, such as base + 0, base + 1, base + 2, or to keep one step of a shift pattern, which is why this is a restriction rule. Clippy reports the same operations as identity_op. The rule reports integer operands for every operator and floating-point operands for - 0, * 1, 1 *, and / 1, which IEEE 754 defines to return the operand exactly; x + 0 on a float is not reported, because it turns a negative zero into a positive one.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: removeIdentityOperationFix,
				Description: "replace the operation with its other operand",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only an operand written without identifiers, such as 0, 1, 0xff, or -1, counts as the identity; a named constant that happens to be zero or one is not reported, because its value is a separate decision that may change.",
			"x | 0 and x ^ 0 with the zero on the right are left to ineffective-bitwise-operation, which reports them as a likely wrong mask; a zero on the left is reported here.",
			"x & mask is reported only when the mask has every bit of a sized integer type set, or is -1 on a signed type; int, uint, and uintptr masks other than -1 depend on the platform's word size and are not reported.",
			"Complex operands, strings, and type parameters are not reported, and neither is an operation whose operands are both constant.",
			"The fix is withheld when the operation contains a comment, which it would delete.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Use the operand directly",
				Incorrect: "offset := base + 0",
				Correct: "offset := base",
			},
		},
	}
}

func (identityOperationRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	operation, ok := node.(*ast.BinaryExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a binary expression and type information",
			identityOperationID,
		)
	}
	kept := identityOperand(ctx, operation)
	if kept == nil {
		return nil, nil
	}
	whole, err := ctx.Range(operation)
	if err != nil {
		return nil, err
	}
	operand, err := ctx.Range(kept)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: identityOperationID,
		Message: "this operation leaves its operand unchanged",
		Range: whole,
		Help: "use the operand itself",
	}
	if !rangeContainsComment(ctx.File().Comments(), whole) {
		text := ctx.File().Bytes()
		finding.Fixes = []Fix{
			{
				Name: removeIdentityOperationFix,
				Safety: FixSafe,
				Edits: []Edit{
					{
						Range: whole,
						NewText: string(text[operand.Start:operand.End]),
					},
				},
			},
		}
	}
	return []Finding{finding}, nil
}

// identityOperand returns the operand an identity operation evaluates to, or
// nil when the operation is not one.
func identityOperand(ctx *TypesContext, operation *ast.BinaryExpr) ast.Expr {
	info := ctx.Info()
	if info.Types[operation].Value != nil {
		return nil
	}
	basic, ok := info.TypeOf(operation).Underlying().(*types.Basic)
	if !ok {
		return nil
	}
	integer := basic.Info() & types.IsInteger != 0
	float := basic.Info() & types.IsFloat != 0
	right := identityValue(ctx, operation.Y)
	left := identityValue(ctx, operation.X)
	switch operation.Op {
	case token.ADD:
		if integer && right.zero() {
			return operation.X
		}
		if integer && left.zero() {
			return operation.Y
		}
	case token.SUB:
		if (integer || float) && right.zero() {
			return operation.X
		}
	case token.MUL:
		if (integer || float) && right.one() {
			return operation.X
		}
		if (integer || float) && left.one() {
			return operation.Y
		}
	case token.QUO:
		if (integer || float) && right.one() {
			return operation.X
		}
	case token.OR, token.XOR:
		if integer && left.zero() && !right.zero() {
			return operation.Y
		}
	case token.SHL, token.SHR:
		if integer && right.zero() {
			return operation.X
		}
	case token.AND:
		if integer && right.allOnes(basic) {
			return operation.X
		}
		if integer && left.allOnes(basic) {
			return operation.Y
		}
	}
	return nil
}

// identityConstant is the value of an operand written as a literal constant,
// or nil for any other operand.
type identityConstant struct {
	value constant.Value
}

func identityValue(ctx *TypesContext, operand ast.Expr) identityConstant {
	if !literalConstant(ctx, operand) {
		return identityConstant{}
	}
	return identityConstant{value: constant.ToInt(ctx.Info().Types[operand].Value)}
}

func (operand identityConstant) equals(value int64) bool {
	return operand.value != nil &&
		operand.value.Kind() == constant.Int &&
		constant.Compare(operand.value, token.EQL, constant.MakeInt64(value))
}

func (operand identityConstant) zero() bool {
	return operand.equals(0)
}

func (operand identityConstant) one() bool {
	return operand.equals(1)
}

// allOnes reports whether the operand has every bit of the integer type set:
// -1 for a signed type, and the maximum value for a sized unsigned type.
func (operand identityConstant) allOnes(basic *types.Basic) bool {
	if basic.Info() & types.IsUnsigned == 0 {
		return operand.equals(-1)
	}
	bits := map[types.BasicKind]uint{
		types.Uint8: 8,
		types.Uint16: 16,
		types.Uint32: 32,
		types.Uint64: 64,
	}[basic.Kind()]
	if bits == 0 || operand.value == nil || operand.value.Kind() != constant.Int {
		return false
	}
	maximum := constant.Shift(constant.MakeInt64(1), token.SHL, bits)
	maximum = constant.BinaryOp(maximum, token.SUB, constant.MakeInt64(1))
	return constant.Compare(operand.value, token.EQL, maximum)
}
