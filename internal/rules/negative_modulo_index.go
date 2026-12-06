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
		Documentation: "Go's remainder keeps the sign of the dividend, so -7 % 3 is -1, and items[x%len(items)] panics with a negative index when x is negative. Offsets, differences and counters are typical sources. The rule reports an index or slice bound that is x % n where x has a signed integer type, or a type parameter whose core type is one, and is not known to be non-negative. Known non-negative values are non-negative constants, len and cap results, the key of a range over a slice, array, array pointer, string or integer, the canonical (x % n + n) with n non-negative, a remainder or right shift of a non-negative value, a mask with a non-negative side, a widening signed conversion of a non-negative value, a conversion of an unsigned value that cannot reach the sign bit on any platform after inner conversions, shifts, masks, remainders, quotients and the definition of an unsigned local defined once narrow it, a variable declared in the function and only ever set to such values or incremented, and a variable that the function compares before the index. Most reports in practice are values kept non-negative by invariants the function cannot show, so the rule is opt-in. A conversion of an unsigned value that reaches the sign bit on every platform, which is negative for half its inputs, is left to wrapped-unsigned-modulo-index. Use ((x % n) + n) % n or an unsigned type.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"The dividend is followed only through plain local variables declared in the function body, in source order; parameters, named results and package variables are never known to be non-negative, even when only incremented.",
			"Any comparison of the variable earlier in the function counts as a non-negativity check, whether or not it is one.",
			"A dividend that is a sum other than (x % n + n), a product, a field or a call result is reported unless it is a len or cap call, even when the program keeps it non-negative through struct invariants or validation elsewhere.",
			"A conversion of an unsigned value counts as non-negative only when the operand cannot reach the sign bit on both 32-bit and 64-bit platforms, so int(uint32(x)) and int(wide>>1) are reported here as negative on 32-bit platforms.",
			"A type parameter is judged by its core type; one whose type set mixes integer types has none and is not checked.",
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
	_, isMap := unusedCoreType(type_).(*types.Map)
	return !isMap
}

// signedInteger reports whether type_, or the core type of a type
// parameter, is a signed integer type.
func signedInteger(type_ types.Type) bool {
	basic, _ := unusedCoreType(type_).(*types.Basic)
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
			operand := expression.Args[0]
			if _, target := unsignedConversion(info.TypeOf(operand), value.Type);
				target != nil {
				some, _ := conversionSign(info, facts, operand, value.Type)
				return !some
			}
			return widerSigned(info.TypeOf(operand), value.Type) &&
				nonNegative(info, facts, operand, position, visiting)
		}
	case *ast.BinaryExpr:
		switch expression.Op {
		case token.REM, token.SHR:
			// The remainder keeps the sign of the dividend.
			return nonNegative(info, facts, expression.X, position, visiting)
		case token.AND:
			return nonNegative(info, facts, expression.X, position, visiting) ||
				nonNegative(info, facts, expression.Y, position, visiting)
		case token.ADD:
			// (x % m) + m, the canonical non-negative remainder.
			for _, pair := range
				[][2]ast.Expr{
					{expression.X, expression.Y},
					{expression.Y, expression.X},
				} {
				remainder, _ := ast.Unparen(pair[0]).(*ast.BinaryExpr)
				if remainder != nil &&
					remainder.Op == token.REM &&
					types.ExprString(ast.Unparen(remainder.Y)) ==
						types.ExprString(ast.Unparen(pair[1])) &&
					nonNegative(info, facts, pair[1], position, visiting) {
					return true
				}
			}
		}
	case *ast.Ident:
		variable, _ := info.ObjectOf(expression).(*types.Var)
		if variable == nil || visiting[variable] {
			return false
		}
		if facts.comparedBefore(facts.comparisons[variable], position) {
			return true
		}
		// Parameters, named results and package variables start from a
		// value the function cannot see, so only a variable declared in
		// the body counts.
		if facts.body == nil ||
			variable.Pos() < facts.body.Pos() ||
			variable.Pos() >= facts.body.End() {
			return false
		}
		assignments := facts.assignments[variable]
		declared := false
		visiting[variable] = true
		defer delete(visiting, variable)
		for _, assignment := range assignments {
			switch assignment.operator {
			case token.INC:
				continue
			case token.RANGE:
				declared = true
				continue
			case token.DEFINE, token.ASSIGN, token.ADD_ASSIGN:
				if assignment.operator != token.ADD_ASSIGN {
					declared = true
				}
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
		return declared
	}
	return false
}

// widerSigned reports whether converting a signed integer of type from to
// the signed integer type to keeps its value on every platform.
func widerSigned(from, to types.Type) bool {
	if !signedInteger(from) || !signedInteger(to) {
		return false
	}
	source, _ := unusedCoreType(from).(*types.Basic)
	target, _ := unusedCoreType(to).(*types.Basic)
	for _, sizes := range portableSizes {
		if sizes.Sizeof(target) < sizes.Sizeof(source) {
			return false
		}
	}
	return true
}

// portableSizes are the gc sizes on a 32-bit and a 64-bit platform, so a
// conversion is judged on every platform int and uint can have.
var portableSizes = []types.Sizes{types.SizesFor("gc", "386"), types.SizesFor("gc", "amd64")}

// unsignedConversion returns the unsigned basic operand type and the signed
// basic target type of a conversion, or nil.
func unsignedConversion(from, to types.Type) (*types.Basic, *types.Basic) {
	source, _ := unusedCoreType(from).(*types.Basic)
	target, _ := unusedCoreType(to).(*types.Basic)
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
func conversionSign(
	info *types.Info,
	facts *functionFacts,
	operand ast.Expr,
	to types.Type,
) (bool, bool) {
	source, target := unsignedConversion(info.TypeOf(operand), to)
	if source == nil {
		return false, false
	}
	if _, isConstant := constantInteger(info, operand); isConstant {
		return false, false
	}
	some, every := false, true
	for _, sizes := range portableSizes {
		if conversionNegativeOn(info, facts, sizes, operand, source, target) {
			some = true
		} else {
			every = false
		}
	}
	return some, every
}

// conversionNegativeOn reports whether converting operand, of unsigned type
// source, to the signed type target can give a negative value under sizes:
// whether the operand's value can have bits at or above the target's sign
// bit.
func conversionNegativeOn(
	info *types.Info,
	facts *functionFacts,
	sizes types.Sizes,
	operand ast.Expr,
	source, target *types.Basic,
) bool {
	return unsignedWidth(info, facts, sizes, operand, map[types.Object]bool{}) >
		8 * sizes.Sizeof(target) - 1
}

// unsignedWidth returns the number of low bits an unsigned operand's value
// can occupy under sizes, narrowed by inner unsigned conversions, constant
// shifts, masks, remainders and quotients, remainders by a length, and the
// value of a local variable defined once. A pointer converted to uintptr
// keeps its top bit clear on 64-bit platforms, whose user-space addresses
// do not reach it, but not on 32-bit platforms.
func unsignedWidth(
	info *types.Info,
	facts *functionFacts,
	sizes types.Sizes,
	operand ast.Expr,
	visiting map[types.Object]bool,
) int64 {
	operand = ast.Unparen(operand)
	basic, _ := unusedCoreType(info.TypeOf(operand)).(*types.Basic)
	if basic == nil || basic.Info() & types.IsUnsigned == 0 {
		return 64
	}
	width := 8 * sizes.Sizeof(basic)
	if value := info.Types[operand].Value; value != nil && value.Kind() == constant.Int {
		if bits, exact := constant.Uint64Val(value); exact {
			return int64(stdbits.Len64(bits))
		}
	}
	switch operand := operand.(type) {
	case *ast.Ident:
		if value := definedOnce(facts, info, operand, visiting); value != nil {
			variable := info.ObjectOf(operand)
			visiting[variable] = true
			width = min(width, unsignedWidth(info, facts, sizes, value, visiting))
			delete(visiting, variable)
		}
	case *ast.CallExpr:
		if conversion, found := info.Types[operand.Fun];
			found && conversion.IsType() && len(operand.Args) == 1 {
			inner, _ := unusedCoreType(info.TypeOf(operand.Args[0])).(*types.Basic)
			if inner != nil && inner.Info() & types.IsUnsigned != 0 {
				width = min(
					width,
					unsignedWidth(
						info,
						facts,
						sizes,
						operand.Args[0],
						visiting,
					),
				)
			}
			if lengthCall(info, operand.Args[0]) {
				width = min(width, 8 * sizes.Sizeof(types.Typ[types.Int]) - 1)
			}
			if moduloPointerType(info.TypeOf(operand.Args[0])) &&
				sizes.Sizeof(basic) == 8 {
				width = min(width, 63)
			}
		}
	case *ast.BinaryExpr:
		divisor, divisorKnown := positiveConstant(info, operand.Y)
		switch operand.Op {
		case token.SHR:
			if shift, known := constantInteger(info, operand.Y); known && shift > 0 {
				width = max(
					0,
					unsignedWidth(info, facts, sizes, operand.X, visiting) -
						shift,
				)
			}
		case token.AND:
			width = min(
				width,
				unsignedWidth(info, facts, sizes, operand.X, visiting),
				unsignedWidth(info, facts, sizes, operand.Y, visiting),
			)
		case token.REM:
			width = min(width, unsignedWidth(info, facts, sizes, operand.X, visiting))
			if divisorKnown {
				width = min(width, int64(stdbits.Len64(divisor - 1)))
			} else {
				width = min(
					width,
					unsignedWidth(info, facts, sizes, operand.Y, visiting),
				)
			}
		case token.QUO:
			width = min(width, unsignedWidth(info, facts, sizes, operand.X, visiting))
			if divisorKnown {
				width = max(0, width - int64(stdbits.Len64(divisor)) + 1)
			}
		}
	}
	return width
}

// definedOnce returns the value of a local variable that is defined once,
// with := or a var declaration with a value, and never assigned again, or
// nil when the variable is being followed already.
func definedOnce(
	facts *functionFacts,
	info *types.Info,
	identifier *ast.Ident,
	visiting map[types.Object]bool,
) ast.Expr {
	variable, _ := info.ObjectOf(identifier).(*types.Var)
	if facts == nil || variable == nil || visiting[variable] {
		return nil
	}
	assignments := facts.assignments[variable]
	if len(assignments) != 1 ||
		assignments[0].operator != token.DEFINE ||
		assignments[0].value == nil ||
		assignments[0].end > identifier.Pos() {
		return nil
	}
	return assignments[0].value
}

// pointerType reports whether type_ is unsafe.Pointer.
func moduloPointerType(type_ types.Type) bool {
	basic, _ := types.Unalias(type_).Underlying().(*types.Basic)
	return basic != nil && basic.Kind() == types.UnsafePointer
}

// lengthCall reports whether expression is a len or cap call, possibly
// converted, whose value fits a non-negative int.
func lengthCall(info *types.Info, expression ast.Expr) bool {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil {
		return false
	}
	if isBuiltinNamed(info, call, "len") || isBuiltinNamed(info, call, "cap") {
		return true
	}
	if conversion, found := info.Types[call.Fun];
		found && conversion.IsType() && len(call.Args) == 1 {
		return lengthCall(info, call.Args[0])
	}
	return false
}

// positiveConstant returns the value of a positive integer constant.
func positiveConstant(info *types.Info, expression ast.Expr) (uint64, bool) {
	value := info.Types[ast.Unparen(expression)].Value
	if value == nil || value.Kind() != constant.Int {
		return 0, false
	}
	bits, exact := constant.Uint64Val(value)
	return bits, exact && bits > 0
}

// wrappedUnsigned reports whether expression is, at position, a conversion
// to a signed integer type of an unsigned value whose bits reach the sign
// bit on every platform, such as int(hash.Sum64()), which is negative for
// half of its inputs, or a variable defined once from one and not compared
// before position.
func wrappedUnsigned(
	info *types.Info,
	facts *functionFacts,
	expression ast.Expr,
	position token.Pos,
) bool {
	return wrappedUnsignedVisiting(info, facts, expression, position, map[types.Object]bool{})
}

func wrappedUnsignedVisiting(
	info *types.Info,
	facts *functionFacts,
	expression ast.Expr,
	position token.Pos,
	visiting map[types.Object]bool,
) bool {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.CallExpr:
		value, found := info.Types[expression.Fun]
		if !found || !value.IsType() || len(expression.Args) != 1 {
			return false
		}
		_, every := conversionSign(info, facts, expression.Args[0], value.Type)
		return every
	case *ast.Ident:
		variable, _ := info.ObjectOf(expression).(*types.Var)
		if variable == nil ||
			visiting[variable] ||
			facts.comparedBefore(facts.comparisons[variable], position) {
			return false
		}
		assignments := facts.assignments[variable]
		if len(assignments) != 1 ||
			assignments[0].operator != token.DEFINE ||
			assignments[0].value == nil ||
			assignments[0].end > position {
			return false
		}
		visiting[variable] = true
		defer delete(visiting, variable)
		return wrappedUnsignedVisiting(
			info,
			facts,
			assignments[0].value,
			position,
			visiting,
		)
	}
	return false
}
