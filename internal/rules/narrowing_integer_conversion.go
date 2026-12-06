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
		Documentation: "Converting an integer to a type that cannot hold every value of its type, such as int64 to int32 or int to uint16, keeps only the low bits: a value that doesn't fit wraps silently, and a negative value converted to an unsigned type becomes a large positive one. For amounts in minor units, quantities and identifiers that come from input, the result is a wrong number with no error. The rule reports such a conversion unless the value is known to fit: a constant that fits, a value from a narrower type, len or cap, a mask, remainder or right shift that bounds it, min or max with constant bounds, strconv.ParseInt or ParseUint with a bit size that fits, including 0 or strconv.IntSize for a conversion to int or uint, or a comparison with a constant on every path to the conversion, such as an early return when the value is out of range. int, uint and uintptr are taken as 32 bits wide when converting to them from a fixed-width type, because they are on some targets. This is the gosec G115 check.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"int, uint and uintptr are 32 bits wide on some targets and 64 on others, so a conversion from them is checked as from a 64-bit type and a conversion to them from a fixed-width type as to a 32-bit type: int64 to int is reported, int32 to int is not, and int to uint is checked only for sign.",
			"Only comparisons of the converted value itself, or of a conversion of it that widens on every target such as uint64(x), with a constant count as bounds checks, where the same field read again counts as the same value unless a store to that field of any struct of its type, or to a whole struct of its type, can run between the check and the conversion; a comparison with a variable, a check of another value it was computed from, or a check through a helper function is not seen, and such a conversion is reported. A field read through a pointer is assumed not to change through a call or another goroutine between the check and the conversion.",
			"Ranges are followed through constants, widening conversions, len, cap, masks with &, remainders by a constant, right shifts of unsigned values by a constant, additions of a constant that stay within the type, min and max, strconv.ParseInt and ParseUint, and values merged at a branch; any other arithmetic has its type's full range. A loop counter that steps by one keeps its start as a bound when its step can't wrap: a comparison of the counter with another value of its type dominates the step, or a comparison of the stepped value dominates the way back to the loop and the start isn't already at the type's limit, and not both kinds at once. A value stepped by one under a dominating comparison of the counter is assumed not to pass the limit; other counters have their type's full range.",
			"Conversions written to wrap on purpose, as in hashing or checksums, are reported and need a reasoned suppression or a mask that states the intended width.",
			"Conversions to and from floating-point types, and conversions of type parameters, are not checked.",
			"A range check in the enclosing function does not count for a conversion inside a function literal or a range-over-func loop body, which reads the value as a captured variable, so such a conversion is reported.",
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
	analyzer := newIntegerRangeAnalyzer(ctx.Function())
	for _, block := range ctx.Function().Blocks {
		for _, instruction := range block.Instrs {
			conversion, ok := instruction.(*ssa.Convert)
			if !ok {
				continue
			}
			from, fromOK := integerRangeOfType(conversion.X.Type())
			to, toOK := conversionTargetRange(conversion.X.Type(), conversion.Type())
			if !fromOK || !toOK || to.contains(from) {
				continue
			}
			// Only an explicit conversion written in this function is
			// reported, not one the compiler inserts.
			call, _ := nodeAtPosition(ctx.Syntax(), conversion.Pos()).(*ast.CallExpr)
			if call == nil ||
				to.contains(analyzer.valueRange(conversion.X, block)) ||
				platformParse(ctx.Syntax(), ctx.Info(), conversion) {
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

// platformParse reports whether a conversion to int, or to uint or
// uintptr, converts the result of strconv.ParseInt, or ParseUint, whose bit
// size is 0 or strconv.IntSize, which limit the result to that type's width
// on every target.
func platformParse(syntax ast.Node, info *types.Info, conversion *ssa.Convert) bool {
	extract, ok := conversion.X.(*ssa.Extract)
	if !ok || extract.Index != 0 || !platformWord(conversion.Type()) {
		return false
	}
	call, ok := extract.Tuple.(*ssa.Call)
	if !ok {
		return false
	}
	callee := call.Call.StaticCallee()
	if callee == nil || callee.Pkg == nil || callee.Pkg.Pkg.Path() != "strconv" {
		return false
	}
	target, _ := conversion.Type().Underlying().(*types.Basic)
	switch {
	case callee.Name() == "ParseInt" && target.Kind() == types.Int,
		callee.Name() == "ParseUint" && target.Kind() != types.Int:
	default:
		return false
	}
	// A call can pass all three arguments as one multi-value call.
	expression, _ := nodeAtPosition(syntax, call.Pos()).(*ast.CallExpr)
	if expression == nil || len(expression.Args) != 3 {
		return false
	}
	bitSize := ast.Unparen(expression.Args[2])
	if literal, ok := bitSize.(*ast.BasicLit); ok {
		return literal.Value == "0"
	}
	selector, ok := bitSize.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	constant_, ok := info.Uses[selector.Sel].(*types.Const)
	return ok &&
		constant_.Pkg() != nil &&
		constant_.Pkg().Path() == "strconv" &&
		constant_.Name() == "IntSize"
}

// valueBounds is a closed interval of integers.
type valueBounds struct {
	low *big.Int
	high *big.Int
}

func (r valueBounds) contains(other valueBounds) bool {
	return r.low.Cmp(other.low) <= 0 && other.high.Cmp(r.high) <= 0
}

// intersect narrows the range to the other one where they overlap.
func (r valueBounds) intersect(other valueBounds) valueBounds {
	result := r
	if other.low.Cmp(result.low) > 0 {
		result.low = other.low
	}
	if other.high.Cmp(result.high) < 0 {
		result.high = other.high
	}
	return result
}

func (r valueBounds) union(other valueBounds) valueBounds {
	result := r
	if other.low.Cmp(result.low) < 0 {
		result.low = other.low
	}
	if other.high.Cmp(result.high) > 0 {
		result.high = other.high
	}
	return result
}

// integerRangeOfType returns the values an integer type can hold. int, uint
// and uintptr are 64 bits wide on some targets, so a value of one of them
// can hold any 64-bit value.
func integerRangeOfType(type_ types.Type) (valueBounds, bool) {
	basic, ok := type_.Underlying().(*types.Basic)
	if !ok || basic.Info() & types.IsInteger == 0 {
		return valueBounds{}, false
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
	return integerRangeOfWidth(bits, basic.Info() & types.IsUnsigned == 0), true
}

func integerRangeOfWidth(bits uint, signed bool) valueBounds {
	one := big.NewInt(1)
	if !signed {
		high := new(big.Int).Lsh(one, bits)
		return valueBounds{big.NewInt(0), high.Sub(high, one)}
	}
	high := new(big.Int).Lsh(one, bits - 1)
	return valueBounds{new(big.Int).Neg(high), new(big.Int).Sub(high, one)}
}

// platformWord reports whether the type is int, uint or uintptr, whose width
// depends on the target.
func platformWord(type_ types.Type) bool {
	basic, _ := type_.Underlying().(*types.Basic)
	return basic != nil &&
		(basic.Kind() == types.Int ||
			basic.Kind() == types.Uint ||
			basic.Kind() == types.Uintptr)
}

// conversionTargetRange returns the values a conversion's target type can
// hold on every target. int, uint and uintptr are only 32 bits wide on some
// targets, so a value from a fixed-width type must fit in 32 bits; between
// two of them the width is always the same.
func conversionTargetRange(from, to types.Type) (valueBounds, bool) {
	result, ok := integerRangeOfType(to)
	if !ok || !platformWord(to) || platformWord(from) {
		return result, ok
	}
	return integerRangeOfWidth(32, result.low.Sign() < 0), true
}

func exactIntegerRange(value *big.Int) valueBounds {
	return valueBounds{value, value}
}

// storeSite is a store to one field of a struct type, or to a whole struct
// when field is -1, through any pointer.
type storeSite struct {
	block *ssa.BasicBlock
	structure *types.Struct
	field int
}

// integerRangeAnalyzer computes the values an SSA value can hold at a block,
// with each value's definition computed once per function.
type integerRangeAnalyzer struct {
	visiting map[ssa.Value]bool
	definitions map[ssa.Value]valueBounds
	stores []storeSite
}

func newIntegerRangeAnalyzer(function *ssa.Function) *integerRangeAnalyzer {
	analyzer := &integerRangeAnalyzer{
		visiting: make(map[ssa.Value]bool),
		definitions: make(map[ssa.Value]valueBounds),
	}
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			store, ok := instruction.(*ssa.Store)
			if !ok {
				continue
			}
			if address, ok := store.Addr.(*ssa.FieldAddr); ok {
				if structure := pointedStruct(address.X.Type()); structure != nil {
					analyzer.stores = append(
						analyzer.stores,
						storeSite{block, structure, address.Field},
					)
				}
			}
			if structure := pointedStruct(store.Addr.Type()); structure != nil {
				analyzer.stores = append(
					analyzer.stores,
					storeSite{block, structure, -1},
				)
			}
		}
	}
	return analyzer
}

// storesBetween reports whether a store to the field, or to a whole struct
// of its type, can run after the entry block is entered and before the use
// block is left, without passing through the branch into the entry block
// again.
func (a *integerRangeAnalyzer) storesBetween(
	entry *ssa.BasicBlock,
	use *ssa.BasicBlock,
	structure *types.Struct,
	field int,
) bool {
	branch := entry.Preds[0]
	forward := reachableBlocks(
		entry,
		branch,
		func(block *ssa.BasicBlock) []*ssa.BasicBlock {
			return block.Succs
		},
	)
	backward := reachableBlocks(
		use,
		branch,
		func(block *ssa.BasicBlock) []*ssa.BasicBlock {
			return block.Preds
		},
	)
	for _, site := range a.stores {
		if forward[site.block] &&
			backward[site.block] &&
			site.structure == structure &&
			(site.field == -1 || site.field == field) {
			return true
		}
	}
	return false
}

// reachableBlocks returns the blocks reachable from the start, including
// it, through the next function's edges without entering the excluded block.
func reachableBlocks(
	start *ssa.BasicBlock,
	excluded *ssa.BasicBlock,
	next func(*ssa.BasicBlock) []*ssa.BasicBlock,
) map[*ssa.BasicBlock]bool {
	seen := map[*ssa.BasicBlock]bool{start: true}
	work := []*ssa.BasicBlock{start}
	for len(work) > 0 {
		current := work[len(work) - 1]
		work = work[:len(work) - 1]
		for _, following := range next(current) {
			if following == excluded || seen[following] {
				continue
			}
			seen[following] = true
			work = append(work, following)
		}
	}
	return seen
}

// pointedStruct returns the struct a pointer type points to, or nil. In a
// generic function a store address can be a type parameter, whose
// underlying type is an interface.
func pointedStruct(type_ types.Type) *types.Struct {
	pointer, ok := type_.Underlying().(*types.Pointer)
	if !ok {
		return nil
	}
	structure, _ := pointer.Elem().Underlying().(*types.Struct)
	return structure
}

// valueRange returns the range of the value where the block uses it: the
// range its definition gives it, narrowed by the comparisons with constants
// that hold on every path to the block.
func (a *integerRangeAnalyzer) valueRange(value ssa.Value, block *ssa.BasicBlock) valueBounds {
	// Callers only ask about integer values.
	full, _ := integerRangeOfType(value.Type())
	result := full.intersect(a.definition(value, full))
	for current := block; current != nil; current = current.Idom() {
		condition, holds, ok := entryCondition(current)
		if ok {
			result = result.intersect(
				a.comparisonRange(condition, value, holds, full, current, block),
			)
		}
	}
	return result
}

// entryCondition returns the condition of the branch that is the block's
// only way in, and whether it holds there.
func entryCondition(block *ssa.BasicBlock) (ssa.Value, bool, bool) {
	if len(block.Preds) != 1 {
		return nil, false, false
	}
	predecessor := block.Preds[0]
	branch, _ := predecessor.Instrs[len(predecessor.Instrs) - 1].(*ssa.If)
	var condition ssa.Value
	if branch != nil {
		condition = branch.Cond
	}
	return condition, block ==
		predecessor.Succs[0], branch != nil && predecessor.Succs[0] != predecessor.Succs[1]
}

// definition returns the range the value's definition gives it, computing
// it once. A value reached again while its own definition is being
// computed, around a loop, has its type's full range.
func (a *integerRangeAnalyzer) definition(value ssa.Value, full valueBounds) valueBounds {
	if known, found := a.definitions[value]; found {
		return known
	}
	if a.visiting[value] {
		return full
	}
	a.visiting[value] = true
	result := a.definitionRange(value, full)
	delete(a.visiting, value)
	a.definitions[value] = result
	return result
}

// definitionRange returns the range the instruction defining the value
// gives it, or the type's full range.
func (a *integerRangeAnalyzer) definitionRange(value ssa.Value, full valueBounds) valueBounds {
	switch defined := value.(type) {
	case *ssa.Const:
		if defined.Value != nil && defined.Value.Kind() == constant.Int {
			exact, _ := new(big.Int).SetString(defined.Value.ExactString(), 10)
			return exactIntegerRange(exact)
		}
	case *ssa.Convert:
		if _, ok := integerRangeOfType(defined.X.Type()); ok {
			inner := a.valueRange(defined.X, defined.Block())
			target, _ := conversionTargetRange(defined.X.Type(), defined.Type())
			if target.contains(inner) {
				return inner
			}
		}
	case *ssa.Phi:
		return a.phiRange(defined, full)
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

// phiRange unions the values merged at a branch. A loop counter that grows
// by one under a guard that keeps it below another value of its type keeps
// the low bound of its other edges, and one that shrinks by one under a
// guard that keeps it above one keeps their high bound.
func (a *integerRangeAnalyzer) phiRange(phi *ssa.Phi, full valueBounds) valueBounds {
	// The union starts empty: its low bound above its high bound.
	merged := valueBounds{
		new(big.Int).Add(full.high, big.NewInt(1)),
		new(big.Int).Sub(full.low, big.NewInt(1)),
	}
	steps := make(map[int]int)
	for index, edge := range phi.Edges {
		if step := unitStep(phi, edge); step != 0 {
			steps[index] = step
			continue
		}
		merged = merged.union(a.valueRange(edge, phi.Block().Preds[index]))
	}
	// A step that can't be shown not to wrap leaves the phi unbounded, and
	// so do steps shown in both ways: a step under a guard on the phi can
	// carry the type's limit back, which the guard on a stepped value
	// assumes the phi's other values stay below.
	result := merged
	kinds := make(map[stepGuard]bool)
	for index, step := range steps {
		limit, kind := a.stepLimit(phi, index, step, merged, full)
		kinds[kind] = true
		switch {
		case kind == stepUnguarded || kinds[stepGuardedByPhi] && kinds[stepGuardedBySum]:
			return full
		case step == 1:
			result.high = bigMax(result.high, limit)
		default:
			result.low = bigMin(result.low, limit)
		}
	}
	return result
}

// stepLimit returns the furthest value a loop step can carry back to the
// phi, and whether the step is shown not to wrap: either a comparison of
// the phi with another value of its type dominates the step, as in
// for i := 0; i < n; i++, so the sum can't pass the type's limit; or a
// comparison of the sum itself dominates the way back to the phi while the
// phi's other values can't wrap on the first step, as in a range loop that
// adds one and then checks the sum against the length.
func (a *integerRangeAnalyzer) stepLimit(
	phi *ssa.Phi,
	index int,
	step int,
	others valueBounds,
	full valueBounds,
) (*big.Int, stepGuard) {
	edge := phi.Edges[index]
	if a.guardedBy(phi, edge.(*ssa.BinOp).Block(), step) {
		if step == 1 {
			return full.high, stepGuardedByPhi
		}
		return full.low, stepGuardedByPhi
	}
	if step == 1 && others.high.Cmp(full.high) >= 0 ||
		step == -1 && others.low.Cmp(full.low) <= 0 {
		return nil, stepUnguarded
	}
	if limit, found := a.guardLimit(edge, phi.Block().Preds[index], step); found {
		return limit, stepGuardedBySum
	}
	return nil, stepUnguarded
}

// stepGuard is how a loop step is shown not to wrap.
type stepGuard int

const (
	stepUnguarded stepGuard = iota
	stepGuardedByPhi
	stepGuardedBySum
)

// guardedBy reports whether a comparison that keeps the subject below
// another value of its type, or above one when the step is -1, holds on
// every path to the block, so stepping the subject by one there can't
// pass the type's limit.
func (a *integerRangeAnalyzer) guardedBy(subject ssa.Value, block *ssa.BasicBlock, step int) bool {
	_, found := a.guardLimit(subject, block, step)
	return found
}

// guardLimit returns the furthest value the subject can hold where the
// block runs, below the type's maximum for step 1 or above its minimum for
// step -1, when a comparison on every path to the block establishes it.
func (a *integerRangeAnalyzer) guardLimit(
	subject ssa.Value,
	block *ssa.BasicBlock,
	step int,
) (*big.Int, bool) {
	full, _ := integerRangeOfType(subject.Type())
	one := big.NewInt(1)
	for current := block; current != nil; current = current.Idom() {
		condition, holds, ok := entryCondition(current)
		if !ok {
			continue
		}
		comparison, ok := condition.(*ssa.BinOp)
		if !ok {
			continue
		}
		op, other, found := normalizedComparison(comparison, subject, holds)
		if !found || !types.Identical(other.Type(), subject.Type()) {
			continue
		}
		bound, constant_ := ssaConstantInteger(other)
		switch {
		case step == 1 && op == token.LSS && constant_:
			return new(big.Int).Sub(bound, one), true
		case step == 1 && op == token.LSS:
			return new(big.Int).Sub(full.high, one), true
		case step == 1 && op == token.LEQ && constant_ && bound.Cmp(full.high) < 0:
			return bound, true
		case step == -1 && op == token.GTR && constant_:
			return new(big.Int).Add(bound, one), true
		case step == -1 && op == token.GTR:
			return new(big.Int).Add(full.low, one), true
		case step == -1 && op == token.GEQ && constant_ && bound.Cmp(full.low) > 0:
			return bound, true
		}
	}
	return nil, false
}

// unitStep returns 1 when the edge is the phi plus one, -1 when it is the
// phi minus one, and 0 otherwise.
func unitStep(phi *ssa.Phi, edge ssa.Value) int {
	operation, ok := edge.(*ssa.BinOp)
	if !ok || operation.Op != token.ADD && operation.Op != token.SUB {
		return 0
	}
	var step ssa.Value
	switch {
	case operation.X == phi:
		step = operation.Y
	case operation.Y == phi && operation.Op == token.ADD:
		step = operation.X
	default:
		return 0
	}
	value, ok := ssaConstantInteger(step)
	if !ok || value.CmpAbs(big.NewInt(1)) != 0 {
		return 0
	}
	sign := value.Sign()
	if operation.Op == token.SUB {
		sign = -sign
	}
	return sign
}

// ssaConstantInteger returns an integer constant's exact value.
func ssaConstantInteger(value ssa.Value) (*big.Int, bool) {
	defined, ok := value.(*ssa.Const)
	if !ok || defined.Value == nil || defined.Value.Kind() != constant.Int {
		return nil, false
	}
	exact, _ := new(big.Int).SetString(defined.Value.ExactString(), 10)
	return exact, true
}

// binaryRange bounds a constant offset, a mask, a remainder by a constant,
// or a right shift of an unsigned value by a constant.
func (a *integerRangeAnalyzer) binaryRange(operation *ssa.BinOp, full valueBounds) valueBounds {
	zero := big.NewInt(0)
	switch operation.Op {
	case token.ADD, token.SUB:
		step, found := ssaConstantInteger(operation.Y)
		operand := operation.X
		if !found && operation.Op == token.ADD {
			step, found = ssaConstantInteger(operation.X)
			operand = operation.Y
		}
		if !found {
			return full
		}
		if operation.Op == token.SUB {
			step = new(big.Int).Neg(step)
		}
		inner := a.valueRange(operand, operation.Block())
		shifted := valueBounds{
			new(big.Int).Add(inner.low, step),
			new(big.Int).Add(inner.high, step),
		}
		if full.contains(shifted) {
			return shifted
		}
		// A step by one of a value that a dominating comparison keeps off
		// the type's limit can't wrap, so it is clamped; any other sum past
		// the limit wraps and has the type's full range.
		if phi, ok := operand.(*ssa.Phi); ok {
			step := unitStep(phi, operation)
			if step != 0 && a.guardedBy(phi, operation.Block(), step) {
				return full.intersect(shifted)
			}
		}
		return full
	case token.AND:
		for _, operand := range []ssa.Value{operation.X, operation.Y} {
			if mask, ok := ssaConstantInteger(operand); ok && mask.Sign() >= 0 {
				return valueBounds{zero, mask}
			}
		}
	case token.REM:
		divisor, ok := ssaConstantInteger(operation.Y)
		if !ok || divisor.Sign() == 0 {
			return full
		}
		limit := new(big.Int).Abs(divisor)
		limit.Sub(limit, big.NewInt(1))
		if a.valueRange(operation.X, operation.Block()).low.Sign() >= 0 {
			return valueBounds{zero, limit}
		}
		return valueBounds{new(big.Int).Neg(limit), limit}
	case token.SHR:
		shift, ok := ssaConstantInteger(operation.Y)
		if !ok || full.low.Sign() < 0 || !shift.IsUint64() || shift.Uint64() > 64 {
			return full
		}
		return valueBounds{zero, new(big.Int).Rsh(full.high, uint(shift.Uint64()))}
	}
	return full
}

// builtinRange bounds len, cap, min and max.
func (a *integerRangeAnalyzer) builtinRange(call *ssa.Call, full valueBounds) valueBounds {
	builtin, ok := call.Call.Value.(*ssa.Builtin)
	if !ok {
		return full
	}
	switch builtin.Name() {
	case "len", "cap":
		maximum, _ := integerRangeOfType(types.Typ[types.Int])
		return valueBounds{big.NewInt(0), maximum.high}
	case "min", "max":
		var result *valueBounds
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
func parsedIntegerRange(call *ssa.Call, full valueBounds) valueBounds {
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
	// A bit size of 0 means int or uint, which hold 64-bit values on
	// 64-bit targets.
	if size == 0 {
		size = 64
	}
	one := big.NewInt(1)
	if !signed {
		high := new(big.Int).Lsh(one, uint(size))
		return valueBounds{big.NewInt(0), high.Sub(high, one)}
	}
	high := new(big.Int).Lsh(one, uint(size - 1))
	return valueBounds{new(big.Int).Neg(high), new(big.Int).Sub(high, one)}
}

// normalizedComparison returns a comparison's operator with the subject on
// the left, negated when the comparison doesn't hold, and the other operand.
func normalizedComparison(
	comparison *ssa.BinOp,
	subject ssa.Value,
	holds bool,
) (token.Token, ssa.Value, bool) {
	op := comparison.Op
	var other ssa.Value
	switch {
	case comparison.X == subject:
		other = comparison.Y
	case comparison.Y == subject:
		other = comparison.X
		// c < x is x > c.
		op = map[token.Token]token.Token{
			token.LSS: token.GTR,
			token.LEQ: token.GEQ,
			token.GTR: token.LSS,
			token.GEQ: token.LEQ,
			token.EQL: token.EQL,
			token.NEQ: token.NEQ,
		}[op]
	default:
		return token.ILLEGAL, nil, false
	}
	if !holds {
		op = map[token.Token]token.Token{
			token.LSS: token.GEQ,
			token.LEQ: token.GTR,
			token.GTR: token.LEQ,
			token.GEQ: token.LSS,
			token.EQL: token.NEQ,
			token.NEQ: token.EQL,
		}[op]
	}
	return op, other, op != token.ILLEGAL
}

// comparisonRange returns the range a condition, or its negation, allows for
// the value when it compares the value with a constant, or the full range.
func (a *integerRangeAnalyzer) comparisonRange(
	condition ssa.Value,
	value ssa.Value,
	holds bool,
	full valueBounds,
	entry *ssa.BasicBlock,
	use *ssa.BasicBlock,
) valueBounds {
	comparison, ok := condition.(*ssa.BinOp)
	if !ok {
		return full
	}
	var subject ssa.Value
	switch {
	case a.sameIntegerValue(comparison.X, value, entry, use) ||
		a.widenedValue(comparison.X, value, entry, use):
		subject = comparison.X
	case a.sameIntegerValue(comparison.Y, value, entry, use) ||
		a.widenedValue(comparison.Y, value, entry, use):
		subject = comparison.Y
	default:
		return full
	}
	op, other, found := normalizedComparison(comparison, subject, holds)
	limit, constant_ := ssaConstantInteger(other)
	if !found || !constant_ {
		return full
	}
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

// widenedValue reports whether the candidate converts the value to a type
// that holds every value of the value's type, as uint64(x) for a uint x
// does, so a bound on it is a bound on the value.
func (a *integerRangeAnalyzer) widenedValue(
	candidate ssa.Value,
	value ssa.Value,
	entry *ssa.BasicBlock,
	use *ssa.BasicBlock,
) bool {
	conversion, ok := candidate.(*ssa.Convert)
	if !ok {
		return false
	}
	from, fromOK := integerRangeOfType(conversion.X.Type())
	to, toOK := conversionTargetRange(conversion.X.Type(), conversion.Type())
	return fromOK &&
		toOK &&
		to.contains(from) &&
		a.sameIntegerValue(conversion.X, value, entry, use)
}

// sameIntegerValue reports whether two SSA values hold the same integer
// between the entry block of a check and the use: the same value, the same
// field of the same struct value, or loads of the same field through the
// same pointer when no store to that field of any struct of its type, or to
// a whole struct of its type, can run in between.
// A field read twice, as in if w.n > 9 { return }; uint8(w.n), is two SSA
// values.
func (a *integerRangeAnalyzer) sameIntegerValue(
	left ssa.Value,
	right ssa.Value,
	entry *ssa.BasicBlock,
	use *ssa.BasicBlock,
) bool {
	if left == right {
		return true
	}
	switch first := left.(type) {
	case *ssa.Field:
		second, ok := right.(*ssa.Field)
		return ok &&
			first.Field == second.Field &&
			a.sameIntegerValue(first.X, second.X, entry, use)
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
		if !ok ||
			firstAddress.Field != secondAddress.Field ||
			!a.sameIntegerValue(firstAddress.X, secondAddress.X, entry, use) {
			return false
		}
		structure := pointedStruct(firstAddress.X.Type())
		return structure != nil &&
			!a.storesBetween(entry, use, structure, firstAddress.Field)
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
