package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math/big"

	"golang.org/x/tools/go/ssa"
)

type narrowingIntegerConversionRule struct{}

// NewNarrowingIntegerConversionRule constructs the rule for integer
// conversions that can wrap because nothing proves the value fits.
func NewNarrowingIntegerConversionRule() Rule {
	return narrowingIntegerConversionRule{}
}

func (narrowingIntegerConversionRule) Metadata() Metadata {
	return Metadata{
		ID: "narrowing-integer-conversion",
		Summary: "detects integer conversions that can wrap because nothing proves the value fits",
		Documentation: "Converting an integer to a type that cannot hold every value of its type, such as int64 to int32 or int to uint16, keeps only the low bits: a value that doesn't fit wraps silently, and a negative value converted to an unsigned type becomes a large positive one. For amounts in minor units, quantities and identifiers that come from input, the result is a wrong number with no error. The rule reports such a conversion unless the value is known to fit: a constant that fits, a value from a narrower type, len or cap, a mask, remainder or right shift that bounds it, min or max with constant bounds, strconv.ParseInt or ParseUint with a bit size that fits, or a comparison with a constant on every path to the conversion, such as an early return when the value is out of range. This is the gosec G115 check.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"int, uint and uintptr are treated as 64 bits wide, so int64 to int is not reported and int to int32 is; on a 32-bit target a conversion from int64 to int can still wrap.",
			"Only comparisons of the converted value itself with a constant count as bounds checks, where the same field read again counts as the same value unless the function stores to it; a comparison with a variable, a check of another value it was computed from, or a check through a helper function is not seen, and such a conversion is reported. A field read through a pointer is assumed not to change between the check and the conversion except by a store in the same function.",
			"Ranges are followed through constants, widening conversions, len, cap, masks with &, remainders by a constant, right shifts of unsigned values by a constant, additions of a constant that stay within the type, min and max, strconv.ParseInt and ParseUint, and values merged at a branch; any other arithmetic has its type's full range. A loop counter that only grows or only shrinks keeps its start as a bound and is assumed not to pass its type's limit; a counter bounded only by a variable has no other bound.",
			"Conversions written to wrap on purpose, as in hashing or checksums, are reported and need a reasoned suppression or a mask that states the intended width.",
			"Conversions to and from floating-point types, and conversions of type parameters, are not checked.",
			"Package-level variable initializers are not checked.",
			"No fix is offered because whether to reject, clamp or widen an out-of-range value is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Check the range before converting",
				Incorrect: "func quantity(n int64) int32 {\n\treturn int32(n)\n}",
				Correct: "func quantity(n int64) (int32, error) {\n\tif n < math.MinInt32 || n > math.MaxInt32 {\n\t\treturn 0, fmt.Errorf(\"quantity %d out of range\", n)\n\t}\n\treturn int32(n), nil\n}",
			},
		},
	}
}

func (narrowingIntegerConversionRule) RunSSA(ctx *SSAContext) ([]Finding, error) {
	if ctx == nil || ctx.Function() == nil || ctx.Syntax() == nil {
		return nil, fmt.Errorf(
			"narrowing-integer-conversion requires a complete SSA context",
		)
	}
	findings := make([]Finding, 0)
	for _, block := range ctx.Function().Blocks {
		for _, instruction := range block.Instrs {
			conversion, ok := instruction.(*ssa.Convert)
			if !ok {
				continue
			}
			from, fromOK := integerRangeOfType(conversion.X.Type())
			to, toOK := integerRangeOfType(conversion.Type())
			if !fromOK || !toOK || to.contains(from) {
				continue
			}
			// Only an explicit conversion written in this function is
			// reported, not one the compiler inserts.
			call, _ := nodeAtPosition(ctx.Syntax(), conversion.Pos()).(*ast.CallExpr)
			if call == nil || len(call.Args) != 1 {
				continue
			}
			analyzer := integerRangeAnalyzer{visiting: make(map[ssa.Value]bool)}
			if to.contains(analyzer.valueRange(conversion.X, block)) {
				continue
			}
			range_, err := ctx.Range(call)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "narrowing-integer-conversion",
					Message: fmt.Sprintf(
						"converting %s to %s can wrap because nothing proves the value fits",
						types.TypeString(
							conversion.X.Type(),
							types.RelativeTo(ctx.Package()),
						),
						types.TypeString(
							conversion.Type(),
							types.RelativeTo(ctx.Package()),
						),
					),
					Range: range_,
					Help: "check the value against the target type's limits before converting, or widen the target type",
				},
			)
		}
	}
	return findings, nil
}

// integerRange is a closed interval of integers.
type integerRange struct {
	low *big.Int
	high *big.Int
}

func (r integerRange) contains(other integerRange) bool {
	return r.low.Cmp(other.low) <= 0 && other.high.Cmp(r.high) <= 0
}

// intersect narrows the range to the other one where they overlap.
func (r integerRange) intersect(other integerRange) integerRange {
	result := r
	if other.low.Cmp(result.low) > 0 {
		result.low = other.low
	}
	if other.high.Cmp(result.high) < 0 {
		result.high = other.high
	}
	return result
}

func (r integerRange) union(other integerRange) integerRange {
	result := r
	if other.low.Cmp(result.low) < 0 {
		result.low = other.low
	}
	if other.high.Cmp(result.high) > 0 {
		result.high = other.high
	}
	return result
}

// integerRangeOfType returns the values an integer type can hold, treating
// int, uint and uintptr as 64 bits wide.
func integerRangeOfType(type_ types.Type) (integerRange, bool) {
	basic, ok := type_.Underlying().(*types.Basic)
	if !ok || basic.Info() & types.IsInteger == 0 {
		return integerRange{}, false
	}
	bits := uint(64)
	switch basic.Kind() {
	case types.Int8, types.Uint8:
		bits = 8
	case types.Int16, types.Uint16:
		bits = 16
	case types.Int32, types.Uint32:
		bits = 32
	}
	one := big.NewInt(1)
	if basic.Info() & types.IsUnsigned != 0 {
		high := new(big.Int).Lsh(one, bits)
		return integerRange{big.NewInt(0), high.Sub(high, one)}, true
	}
	high := new(big.Int).Lsh(one, bits - 1)
	low := new(big.Int).Neg(high)
	return integerRange{low, new(big.Int).Sub(high, one)}, true
}

func exactIntegerRange(value *big.Int) integerRange {
	return integerRange{value, value}
}

// integerRangeAnalyzer computes the values an SSA value can hold at a block.
type integerRangeAnalyzer struct {
	visiting map[ssa.Value]bool
}

// valueRange returns the range of the value where the block uses it: the
// range its definition gives it, narrowed by the comparisons with constants
// that hold on every path to the block.
func (a integerRangeAnalyzer) valueRange(value ssa.Value, block *ssa.BasicBlock) integerRange {
	full, ok := integerRangeOfType(value.Type())
	if !ok {
		// Callers only ask about integer values.
		panic(
			fmt.Sprintf(
				"narrowing-integer-conversion: %s is not an integer",
				value.Type(),
			),
		)
	}
	if a.visiting[value] {
		return full
	}
	a.visiting[value] = true
	defer delete(a.visiting, value)
	result := full.intersect(a.definitionRange(value, full))
	for current := block; current != nil; current = current.Idom() {
		if len(current.Preds) != 1 {
			continue
		}
		predecessor := current.Preds[0]
		branch, _ := predecessor.Instrs[len(predecessor.Instrs) - 1].(*ssa.If)
		if branch == nil || predecessor.Succs[0] == predecessor.Succs[1] {
			continue
		}
		result = result.intersect(
			comparisonRange(branch.Cond, value, current == predecessor.Succs[0], full),
		)
	}
	return result
}

// definitionRange returns the range the instruction defining the value
// gives it, or the type's full range.
func (a integerRangeAnalyzer) definitionRange(value ssa.Value, full integerRange) integerRange {
	switch defined := value.(type) {
	case *ssa.Const:
		if defined.Value != nil && defined.Value.Kind() == constant.Int {
			exact, _ := new(big.Int).SetString(defined.Value.ExactString(), 10)
			return exactIntegerRange(exact)
		}
	case *ssa.Convert:
		if _, ok := integerRangeOfType(defined.X.Type()); ok {
			inner := a.valueRange(defined.X, defined.Block())
			if full.contains(inner) {
				return inner
			}
		}
	case *ssa.Phi:
		// A loop counter that only grows, as in i++ or i += 2, keeps the
		// low bound of its other edges, and one that only shrinks keeps
		// their high bound.
		var merged *integerRange
		growing, shrinking := false, false
		for index, edge := range defined.Edges {
			switch inductionStep(defined, edge) {
			case 1:
				growing = true
				continue
			case -1:
				shrinking = true
				continue
			}
			edgeRange := a.valueRange(edge, defined.Block().Preds[index])
			if merged == nil {
				merged = &edgeRange
			} else {
				union := merged.union(edgeRange)
				merged = &union
			}
		}
		if merged == nil || growing && shrinking {
			return full
		}
		if growing {
			merged.high = full.high
		}
		if shrinking {
			merged.low = full.low
		}
		return *merged
	case *ssa.BinOp:
		return a.binaryRange(defined, full)
	case *ssa.Extract:
		if call, ok := defined.Tuple.(*ssa.Call); ok && defined.Index == 0 {
			return parsedIntegerRange(call, full)
		}
	case *ssa.Call:
		return a.builtinRange(defined, full)
	}
	return full
}

// binaryRange bounds a mask, a remainder by a constant, or a right shift of
// an unsigned value by a constant.
func (a integerRangeAnalyzer) binaryRange(operation *ssa.BinOp, full integerRange) integerRange {
	zero := big.NewInt(0)
	constantOperand := func(value ssa.Value) *big.Int {
		defined, ok := value.(*ssa.Const)
		if !ok || defined.Value == nil || defined.Value.Kind() != constant.Int {
			return nil
		}
		exact, _ := new(big.Int).SetString(defined.Value.ExactString(), 10)
		return exact
	}
	switch operation.Op {
	case token.ADD, token.SUB:
		// Adding a constant shifts the range.
		step := constantOperand(operation.Y)
		operand := operation.X
		if step == nil && operation.Op == token.ADD {
			step, operand = constantOperand(operation.X), operation.Y
		}
		if step == nil {
			return full
		}
		if operation.Op == token.SUB {
			step = new(big.Int).Neg(step)
		}
		inner := a.valueRange(operand, operation.Block())
		shifted := integerRange{
			new(big.Int).Add(inner.low, step),
			new(big.Int).Add(inner.high, step),
		}
		if full.contains(shifted) {
			return shifted
		}
		// A loop counter's own step can only pass the type's limit after
		// it has run through every value, so it is clamped; any other sum
		// past the limit wraps and has the type's full range.
		if phi, ok := operand.(*ssa.Phi); ok && inductionStep(phi, operation) != 0 {
			return full.intersect(shifted)
		}
		return full
	case token.AND:
		for _, operand := range []ssa.Value{operation.X, operation.Y} {
			if mask := constantOperand(operand); mask != nil && mask.Sign() >= 0 {
				return integerRange{zero, mask}
			}
		}
	case token.REM:
		divisor := constantOperand(operation.Y)
		if divisor == nil || divisor.Sign() == 0 {
			return full
		}
		limit := new(big.Int).Abs(divisor)
		limit.Sub(limit, big.NewInt(1))
		if a.valueRange(operation.X, operation.Block()).low.Sign() >= 0 {
			return integerRange{zero, limit}
		}
		return integerRange{new(big.Int).Neg(limit), limit}
	case token.SHR:
		shift := constantOperand(operation.Y)
		if shift == nil || full.low.Sign() < 0 || !shift.IsUint64() || shift.Uint64() > 64 {
			return full
		}
		return integerRange{zero, new(big.Int).Rsh(full.high, uint(shift.Uint64()))}
	}
	return full
}

// inductionStep returns 1 when the edge adds a positive constant to the phi
// itself, -1 when it subtracts one, and 0 otherwise.
func inductionStep(phi *ssa.Phi, edge ssa.Value) int {
	operation, ok := edge.(*ssa.BinOp)
	if !ok || operation.Op != token.ADD && operation.Op != token.SUB {
		return 0
	}
	var step *ssa.Const
	switch {
	case operation.X == phi:
		step, _ = operation.Y.(*ssa.Const)
	case operation.Y == phi && operation.Op == token.ADD:
		step, _ = operation.X.(*ssa.Const)
	}
	if step == nil || step.Value == nil || step.Value.Kind() != constant.Int {
		return 0
	}
	sign := constant.Sign(step.Value)
	if operation.Op == token.SUB {
		sign = -sign
	}
	return sign
}

// builtinRange bounds len, cap, min and max.
func (a integerRangeAnalyzer) builtinRange(call *ssa.Call, full integerRange) integerRange {
	builtin, ok := call.Call.Value.(*ssa.Builtin)
	if !ok {
		return full
	}
	switch builtin.Name() {
	case "len", "cap":
		maximum, _ := integerRangeOfType(types.Typ[types.Int])
		return integerRange{big.NewInt(0), maximum.high}
	case "min", "max":
		var result *integerRange
		for _, argument := range call.Call.Args {
			argumentRange := a.valueRange(argument, call.Block())
			if result == nil {
				result = &argumentRange
				continue
			}
			combined := *result
			if builtin.Name() == "min" {
				combined.low = bigMin(result.low, argumentRange.low)
				combined.high = bigMin(result.high, argumentRange.high)
			} else {
				combined.low = bigMax(result.low, argumentRange.low)
				combined.high = bigMax(result.high, argumentRange.high)
			}
			result = &combined
		}
		if result != nil {
			return *result
		}
	}
	return full
}

// parsedIntegerRange bounds strconv.ParseInt and ParseUint results by their
// constant bit size; both return the bit size's limit on a range error.
func parsedIntegerRange(call *ssa.Call, full integerRange) integerRange {
	callee := call.Call.StaticCallee()
	if callee == nil || callee.Pkg == nil || callee.Pkg.Pkg.Path() != "strconv" {
		return full
	}
	signed := false
	switch callee.Name() {
	case "ParseInt":
		signed = true
	case "ParseUint":
	default:
		return full
	}
	bitSize, ok := call.Call.Args[2].(*ssa.Const)
	if !ok || bitSize.Value == nil || bitSize.Value.Kind() != constant.Int {
		return full
	}
	size, exact := constant.Int64Val(bitSize.Value)
	if !exact || size < 0 || size > 64 {
		return full
	}
	// A bit size of 0 means int, which the rule treats as 64 bits wide.
	if size == 0 {
		size = 64
	}
	one := big.NewInt(1)
	if !signed {
		high := new(big.Int).Lsh(one, uint(size))
		return integerRange{big.NewInt(0), high.Sub(high, one)}
	}
	high := new(big.Int).Lsh(one, uint(size - 1))
	return integerRange{new(big.Int).Neg(high), new(big.Int).Sub(high, one)}
}

// comparisonRange returns the range a condition, or its negation, allows for
// the value when it compares the value with a constant, or the full range.
func comparisonRange(
	condition ssa.Value,
	value ssa.Value,
	holds bool,
	full integerRange,
) integerRange {
	comparison, ok := condition.(*ssa.BinOp)
	if !ok {
		return full
	}
	op := comparison.Op
	var bound *ssa.Const
	switch {
	case sameIntegerValue(comparison.X, value):
		bound, _ = comparison.Y.(*ssa.Const)
	case sameIntegerValue(comparison.Y, value):
		bound, _ = comparison.X.(*ssa.Const)
		// c < x is x > c.
		switch op {
		case token.LSS:
			op = token.GTR
		case token.LEQ:
			op = token.GEQ
		case token.GTR:
			op = token.LSS
		case token.GEQ:
			op = token.LEQ
		}
	}
	if bound == nil || bound.Value == nil || bound.Value.Kind() != constant.Int {
		return full
	}
	if !holds {
		switch op {
		case token.LSS:
			op = token.GEQ
		case token.LEQ:
			op = token.GTR
		case token.GTR:
			op = token.LEQ
		case token.GEQ:
			op = token.LSS
		case token.EQL:
			op = token.NEQ
		case token.NEQ:
			op = token.EQL
		}
	}
	limit, _ := new(big.Int).SetString(bound.Value.ExactString(), 10)
	one := big.NewInt(1)
	result := full
	switch op {
	case token.LSS:
		result.high = new(big.Int).Sub(limit, one)
	case token.LEQ:
		result.high = limit
	case token.GTR:
		result.low = new(big.Int).Add(limit, one)
	case token.GEQ:
		result.low = limit
	case token.EQL:
		return exactIntegerRange(limit)
	}
	return result
}

// sameIntegerValue reports whether two SSA values hold the same integer:
// the same value, the same field of the same struct value, or loads of the
// same field through the same pointer that the function never stores to.
// A field read twice, as in if w.n > 9 { return }; uint8(w.n), is two SSA
// values.
func sameIntegerValue(left, right ssa.Value) bool {
	if left == right {
		return true
	}
	switch first := left.(type) {
	case *ssa.Field:
		second, ok := right.(*ssa.Field)
		return ok && first.Field == second.Field && sameIntegerValue(first.X, second.X)
	case *ssa.UnOp:
		second, ok := right.(*ssa.UnOp)
		if !ok || first.Op != token.MUL || second.Op != token.MUL {
			return false
		}
		firstAddress, ok := first.X.(*ssa.FieldAddr)
		if !ok {
			return false
		}
		secondAddress, ok := second.X.(*ssa.FieldAddr)
		return ok &&
			firstAddress.Field == secondAddress.Field &&
			sameIntegerValue(firstAddress.X, secondAddress.X) &&
			!storesField(first.Parent(), firstAddress)
	}
	return false
}

// storesField reports whether the function stores to the same field of the
// same base as the address.
func storesField(function *ssa.Function, address *ssa.FieldAddr) bool {
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			store, ok := instruction.(*ssa.Store)
			if !ok {
				continue
			}
			target, ok := store.Addr.(*ssa.FieldAddr)
			if ok &&
				target.Field == address.Field &&
				sameIntegerValue(target.X, address.X) {
				return true
			}
		}
	}
	return false
}

func bigMin(left, right *big.Int) *big.Int {
	if left.Cmp(right) <= 0 {
		return left
	}
	return right
}

func bigMax(left, right *big.Int) *big.Int {
	if left.Cmp(right) >= 0 {
		return left
	}
	return right
}
