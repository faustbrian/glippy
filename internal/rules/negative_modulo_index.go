package rules

import (
	"fmt"
	"go/constant"
	"go/ast"
	"go/token"
	"go/types"
	stdbits "math/bits"
)

type negativeModuloIndexRule struct{}

// NewNegativeModuloIndexRule constructs the rule for x % n used as an index
// where x can be negative.
func NewNegativeModuloIndexRule() Rule {
	return negativeModuloIndexRule{}
}

func (negativeModuloIndexRule) Metadata() Metadata {
	return Metadata{
		ID: "negative-modulo-index",
		Summary: "detects x % n used as an index or slice bound where the signed x is not known to be non-negative",
		Documentation: "Go's remainder keeps the sign of the dividend, so -7 % 3 is -1, and items[x%len(items)] panics with a negative index when x is negative. Offsets, differences and counters are typical sources. The rule reports an index or slice bound that is x % n where x has a signed integer type and is not known to be non-negative: a non-negative constant, a len or cap result, a conversion from an unsigned type narrower on every platform, or of an unsigned value shifted right or masked into range, a range loop index, a variable only ever set to such values or incremented, or a variable that the function compares before the index. Most reports in practice are values kept non-negative by invariants the function cannot show, so the rule is opt-in. A conversion of a same-size or wider unsigned value, which wraps to negative for half its inputs, is left to wrapped-unsigned-modulo-index. Use ((x % n) + n) % n or an unsigned type.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"The dividend is followed only through plain local variables, within one top-level function, in source order.",
			"Any comparison of the variable earlier in the function counts as a non-negativity check, whether or not it is one.",
			"A dividend that is a sum, product, field or call result is reported unless it is a len or cap call, even when the program keeps it non-negative through struct invariants or validation elsewhere.",
			"A conversion of an unsigned value counts as non-negative only when the operand, after a constant right shift or mask, cannot reach the sign bit on both 32-bit and 64-bit platforms, so int(uint32(x)) and int(wide>>1) are reported.",
			"No fix is offered, because the intended range for negative values is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Keep the bucket index non-negative",
				Incorrect: "bucket := buckets[hash%len(buckets)]",
				Correct: "bucket := buckets[uint(hash)%uint(len(buckets))]",
			},
		},
	}
}

func (negativeModuloIndexRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("negative-modulo-index requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("negative-modulo-index requires a file")
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Body == nil {
			continue
		}
		facts := collectFunctionFacts(info, function.Body)
		remainders := moduloIndexes(info, function.Body)
		for _, remainder := range remainders {
			if !signedInteger(info.TypeOf(remainder.X)) ||
				wrappedUnsigned(info, facts, remainder.X, remainder.Pos()) ||
				nonNegative(
					info,
					facts,
					remainder.X,
					remainder.Pos(),
					map[types.Object]bool{},
				) {
				continue
			}
			range_, err := ctx.Range(remainder)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "negative-modulo-index",
					Message: fmt.Sprintf(
						"%s is negative when %s is negative, which makes the index panic",
						types.ExprString(remainder),
						types.ExprString(remainder.X),
					),
					Range: range_,
					Help: "use ((x % n) + n) % n, or compute the index in an unsigned type",
				},
			)
		}
	}
	return findings, nil
}

// moduloIndexes returns the remainders in body used directly as an index
// of a non-map value or as a slice bound.
func moduloIndexes(info *types.Info, body *ast.BlockStmt) []*ast.BinaryExpr {
	var remainders []*ast.BinaryExpr
	collect := func(expression ast.Expr) {
		if remainder, _ := ast.Unparen(expression).(*ast.BinaryExpr);
			remainder != nil && remainder.Op == token.REM {
			remainders = append(remainders, remainder)
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.IndexExpr:
				if indexable(info.TypeOf(node.X)) {
					collect(node.Index)
				}
			case *ast.SliceExpr:
				for _, bound := range []ast.Expr{node.Low, node.High, node.Max} {
					if bound != nil {
						collect(bound)
					}
				}
			}
			return true
		},
	)
	return remainders
}

// indexable reports whether indexing a value of type_ panics on a negative
// index, which excludes maps.
func indexable(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	_, isMap := type_.Underlying().(*types.Map)
	return !isMap
}

func signedInteger(type_ types.Type) bool {
	basic, _ := types.Unalias(type_).Underlying().(*types.Basic)
	return basic != nil &&
		basic.Info() & types.IsInteger != 0 &&
		basic.Info() & types.IsUnsigned == 0
}

// nonNegative reports whether expression is known to be non-negative at
// position.
func nonNegative(
	info *types.Info,
	facts *functionFacts,
	expression ast.Expr,
	position token.Pos,
	visiting map[types.Object]bool,
) bool {
	expression = ast.Unparen(expression)
	if value, ok := constantInteger(info, expression); ok {
		return value >= 0
	}
	switch expression := expression.(type) {
	case *ast.CallExpr:
		if isBuiltinNamed(info, expression, "len") ||
			isBuiltinNamed(info, expression, "cap") {
			return true
		}
		if value, found := info.Types[expression.Fun];
			found && value.IsType() && len(expression.Args) == 1 {
			if _, target := unsignedConversion(
				info.TypeOf(expression.Args[0]),
				value.Type,
			);
				target != nil {
				some, _ := conversionSign(info, expression.Args[0], value.Type)
				return !some
			}
			return false
		}
	case *ast.Ident:
		variable, _ := info.ObjectOf(expression).(*types.Var)
		if variable == nil || visiting[variable] {
			return false
		}
		if facts.comparedBefore(facts.comparisons[variable], position) {
			return true
		}
		assignments := facts.assignments[variable]
		if len(assignments) == 0 {
			return false
		}
		visiting[variable] = true
		defer delete(visiting, variable)
		for _, assignment := range assignments {
			switch assignment.operator {
			case token.INC, token.RANGE:
				continue
			case token.DEFINE, token.ASSIGN:
				if assignment.value != nil &&
					nonNegative(
						info,
						facts,
						assignment.value,
						position,
						visiting,
					) {
					continue
				}
			case token.ADD_ASSIGN:
				if assignment.value != nil &&
					nonNegative(
						info,
						facts,
						assignment.value,
						position,
						visiting,
					) {
					continue
				}
			}
			return false
		}
		return true
	}
	return false
}

// portableSizes are the gc sizes on a 32-bit and a 64-bit platform, so a
// conversion is judged on every platform int and uint can have.
var portableSizes = []types.Sizes{types.SizesFor("gc", "386"), types.SizesFor("gc", "amd64")}

// unsignedConversion returns the unsigned basic operand type and the signed
// basic target type of a conversion, or nil.
func unsignedConversion(from, to types.Type) (*types.Basic, *types.Basic) {
	source, _ := types.Unalias(from).Underlying().(*types.Basic)
	target, _ := types.Unalias(to).Underlying().(*types.Basic)
	if source == nil ||
		target == nil ||
		source.Info() & types.IsInteger == 0 ||
		source.Info() & types.IsUnsigned == 0 ||
		!signedInteger(target) {
		return nil, nil
	}
	return source, target
}

// conversionSign reports, for a conversion of operand to type to, whether
// the result can be negative on some platform and whether it can be
// negative on every platform. It reports false for both when the conversion
// is not from an unsigned integer to a signed one.
func conversionSign(info *types.Info, operand ast.Expr, to types.Type) (bool, bool) {
	source, target := unsignedConversion(info.TypeOf(operand), to)
	if source == nil {
		return false, false
	}
	if _, isConstant := constantInteger(info, operand); isConstant {
		return false, false
	}
	some, every := false, true
	for _, sizes := range portableSizes {
		if conversionNegativeOn(info, sizes, operand, source, target) {
			some = true
		} else {
			every = false
		}
	}
	return some, every
}

// conversionNegativeOn reports whether converting operand, of unsigned type
// source, to the signed type target can give a negative value under sizes:
// whether the operand can have bits at or above the target's sign bit.
func conversionNegativeOn(
	info *types.Info,
	sizes types.Sizes,
	operand ast.Expr,
	source, target *types.Basic,
) bool {
	signBit := 8 * sizes.Sizeof(target) - 1
	width := 8 * sizes.Sizeof(source)
	if binary, _ := ast.Unparen(operand).(*ast.BinaryExpr); binary != nil {
		switch binary.Op {
		case token.SHR:
			if shift, known := constantInteger(info, binary.Y); known && shift > 0 {
				width -= shift
			}
		case token.AND:
			for _, side := range []ast.Expr{binary.X, binary.Y} {
				mask := info.Types[ast.Unparen(side)].Value
				if mask != nil && mask.Kind() == constant.Int {
					if bits, exact := constant.Uint64Val(mask); exact {
						width = min(width, int64(stdbits.Len64(bits)))
					}
				}
			}
		}
	}
	return width > signBit
}

// wrappedUnsigned reports whether expression is, at position, a conversion
// to a signed integer type of an unsigned value whose bits reach the sign
// bit on every platform, such as int(hash.Sum64()), which is negative for
// half of its inputs, or a variable assigned once from one and not compared before
// position.
func wrappedUnsigned(
	info *types.Info,
	facts *functionFacts,
	expression ast.Expr,
	position token.Pos,
) bool {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.CallExpr:
		value, found := info.Types[expression.Fun]
		if !found || !value.IsType() || len(expression.Args) != 1 {
			return false
		}
		_, every := conversionSign(info, expression.Args[0], value.Type)
		return every
	case *ast.Ident:
		variable, _ := info.ObjectOf(expression).(*types.Var)
		if variable == nil || facts.comparedBefore(facts.comparisons[variable], position) {
			return false
		}
		assignments := facts.assignments[variable]
		if len(assignments) != 1 ||
			assignments[0].value == nil ||
			assignments[0].end > position {
			return false
		}
		switch assignments[0].operator {
		case token.DEFINE, token.ASSIGN:
			return wrappedUnsigned(info, facts, assignments[0].value, position)
		}
	}
	return false
}
