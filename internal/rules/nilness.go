package rules

import (
	"slices"
	"go/constant"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/analysis/passes/nilness"
	"golang.org/x/tools/go/ssa"
)

type nilnessRule struct{}

func (nilnessRule) Metadata() Metadata {
	return Metadata{
		ID: "nilness",
		Summary: "detects operations on values proven to be nil",
		Documentation: "Reports nil dereferences, degenerate nil comparisons, nil channel and map operations, nil panics, and invalid nil-slice conversions when SSA dominance proves the value's nilness. The implementation reuses the current x/tools nilness analyzer over Glippy's shared SSA function and augments it with conservative nil/error return relationships from selected local-source modules.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety},
		TargetMatrix: TargetMatrixMerge{
			UnionSafe: "a nil dereference asks for a nil check, which stays correct on a target where the value is never nil",
			UnionMessageKeys: []string{"nilderef"},
		},
		KnownLimitations: []string{
			"Control-flow joins may lose nilness facts, so the rule intentionally misses some defects rather than guessing.",
			"The shared SSA program propagates no-return behavior and explicit nil/error return relationships through selected local-source modules. Third-party helpers outside those modules remain conservative unless they match an exact standard-library terminal API.",
			"Functions defined in build-constrained, GOOS/GOARCH-suffixed or cgo files do not export no-return behavior or return-state relationships because an unloaded platform, tag or !cgo variant may have a different contract.",
			"Return relationships require explicit results with exact nil, definitely non-nil allocation forms, errors.New, fmt.Errorf, or an interface-typed local error variable returned where an err != nil or err == nil guard on that variable proves it non-nil, with no reassignment, closure capture or address taken. Exact static same-arity delegation may reuse a selected local-source relationship through a bounded recursion-rejecting summary. A standard library callee reads the nil-error relation its library model records for a value and an error result, as os.Open has a nil file beside every error and a non-nil file beside a nil error, while net.Dial, sql.Open and DB.QueryContext only promise a non-nil value beside a nil error; a comparison that a testing failure or skip guards in a test file is not reported. An impossible or tautological comparison that only such a model decides, directly or through a local helper that returns the modeled call's results, is defensive rather than a defect, so the opt-in restriction rule defensive-nil-check reports it instead; a dereference the model proves is still reported here. Bare returns, dynamic or recursive results, &*x expressions, unknown error construction, aliases, and conflicting returns remain unknown.",
			"Functions marked with //go:cgo_unsafe_args are excluded because their runtime behavior is not represented faithfully in SSA.",
			"A load, store, field or index address, or array slice of a pointer that an earlier such dereference of the same value dominates is not reported, as the second and third loads of x in *(&(*(&(*x)))) or the second of x.a; x.b, since the earlier one panics when the pointer is nil.",
			"An index of a slice proven nil is not reported where a dominating length check of the same variable and value, such as len(s) > 0, len(s)-1 >= 0, or i < len(s) for a loop index counting up from zero, shows the slice is not empty, since that code cannot run. The body of a range loop over a nil slice never runs, so no index of a nil slice of the same type in it is reported.",
			"A slice expression on a slice proven nil is reported when a bound is neither the constant zero nor bounded by the same slice's length (len(s), min with such an argument, max with only such arguments), even when it is zero at run time, as in s[:cap(s)] or s[:max(len(s), 0)]; under a length check that proves the slice not empty it is not reported, as for an index.",
			"Code after a testing.TB method call that never returns, such as Fatal, FailNow or SkipNow, is not reported, even when the value is a type that embeds testing.TB and overrides the method to return.",
			"Code nil-flow proves unreachable is not reported: past a call whose model or contract cannot hold, such as require.Nil on a value made by new, past a dereference of a value found nil, and on a branch whose condition contradicts a known value. A discarded testify assert call continues when it fails, so it rules nothing out.",
			"Generated files and packages with type errors are excluded.",
			"An impossible return-state comparison in a _test.go file is treated as an intentional contract assertion when it is the condition of an if statement without an else, or an operand reached from that condition through parentheses, || and &&, and the branch only calls testing failure or skip methods (Error, Errorf, Fail, FailNow, Fatal, Fatalf, Skip, Skipf, SkipNow on testing.T, B, F or TB), optionally followed by a bare return. Receivers must be side-effect free; arguments must be side-effect free, a binary or non-receive unary expression of such values such as value != nil or !ok, or fmt.Sprint, Sprintf or Sprintln of such arguments. A comparison under !, inside a call, or guarding any other statement still reports.",
		},
		Examples: []Example{
			{
				Title: "Dereference in a nil branch",
				Incorrect: `if pointer == nil {
	return *pointer
}`,
				Correct: `if pointer != nil {
	return *pointer
}`,
			},
			{
				Title: "Impossible nil comparison",
				Incorrect: "channel := make(chan int)\nif channel == nil { use(channel) }",
				Correct: "channel := make(chan int)\nuse(channel)",
			},
		},
	}
}

func (nilnessRule) RunSSA(ctx *SSAContext) ([]Finding, error) {
	findings, modeled, err := nilnessFindings(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(
		findings,
		func(finding Finding) bool {
			_, found := modeled[nilnessFindingIdentity(finding)]
			return found
		},
	), nil
}

// nilnessFindings runs the nilness analysis and returns its
// findings with the identities of the conditions that only a standard
// library nil-error model decides, which defensive-nil-check reports
// instead of nilness (DEVELOP-7545).
func nilnessFindings(ctx *SSAContext) ([]Finding, map[string]struct{}, error) {
	if ctx == nil ||
		ctx.Function() == nil ||
		ctx.SSAPackage() == nil ||
		ctx.Package() == nil ||
		ctx.Info() == nil ||
		ctx.FileSet() == nil {
		return nil, nil, fmt.Errorf("nilness requires a complete SSA context")
	}
	if len(nilness.Analyzer.Requires) != 1 ||
		nilness.Analyzer.Requires[0] != buildssa.Analyzer {
		return nil, nil, fmt.Errorf("x/tools nilness prerequisite contract changed")
	}

	diagnostics := make([]goanalysis.Diagnostic, 0)
	pass := &goanalysis.Pass{
		Analyzer: nilness.Analyzer,
		Fset: ctx.FileSet(),
		Pkg: ctx.Package(),
		TypesInfo: ctx.Info(),
		Report: func(diagnostic goanalysis.Diagnostic) {
			diagnostics = append(diagnostics, diagnostic)
		},
		ResultOf: map[*goanalysis.Analyzer]any{
			buildssa.Analyzer: &buildssa.SSA{
				Pkg: ctx.SSAPackage(),
				SrcFuncs: []*ssa.Function{ctx.Function()},
			},
		},
	}
	result, err := runNilnessAnalyzer(pass)
	if err != nil {
		return nil, nil, err
	}
	if result != nil {
		return nil, nil, fmt.Errorf("x/tools nilness returned an unexpected result")
	}

	findings := make([]Finding, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		if len(diagnostic.Related) != 0 || len(diagnostic.SuggestedFixes) != 0 {
			return nil, nil, fmt.Errorf("x/tools nilness diagnostic contract changed")
		}
		range_, err := nilnessDiagnosticRange(ctx, diagnostic)
		if err != nil {
			return nil, nil, err
		}
		if !validNilnessCategory(diagnostic.Category) {
			return nil, nil, fmt.Errorf(
				"x/tools nilness returned unknown category %q",
				diagnostic.Category,
			)
		}
		findings = append(
			findings,
			Finding{
				MessageKey: diagnostic.Category,
				Message: diagnostic.Message,
				Range: range_,
				Help: "run `glippy explain nilness` for the rule contract and limitations",
			},
		)
	}
	modeled := make(map[string]struct{})
	findings, err = appendReturnStateFindings(ctx, findings, modeled)
	if err != nil {
		return nil, nil, err
	}
	findings, err = appendNilSliceSlicings(ctx, findings)
	if err != nil {
		return nil, nil, err
	}
	findings, err = dropUnreachableFindings(ctx, findings)
	if err != nil {
		return nil, nil, err
	}
	findings, err = dropRepeatedDereferences(ctx, findings)
	if err != nil {
		return nil, nil, err
	}
	findings, err = dropLengthCheckedIndexes(ctx, findings)
	return findings, modeled, err
}

// dropLengthCheckedIndexes removes "index of nil slice" findings where a
// dominating length check, such as `len(s) > 0 && s[0] == 1`, shows the
// slice is not empty. A nil slice has length zero, so that code cannot run.
// The check and the index must name the same variable in source and read
// the same SSA value, or both a nil constant. SSA shares the nil constant a
// lifted zero value becomes among the uses one definition reaches, but a
// literal nil gets its own, so two nil constants of identical type count
// as the same slice.
func dropLengthCheckedIndexes(ctx *SSAContext, findings []Finding) ([]Finding, error) {
	indexed := false
	for _, finding := range findings {
		indexed = indexed ||
			finding.Message == "index of nil slice" ||
			finding.Message == nilSliceSlicing
	}
	if !indexed || ctx.Syntax() == nil || ctx.Info() == nil {
		return findings, nil
	}
	// variables maps the position of each `len(x)` call's parenthesis and
	// each `x[i]` bracket to the variable x names.
	variables := make(map[token.Pos]types.Object)
	ast.Inspect(
		ctx.Syntax(),
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CallExpr:
				if function, isIdent := node.Fun.(*ast.Ident);
					isIdent && len(node.Args) == 1 {
					if builtin, isBuiltin := ctx.
						Info().
						Uses[function].(*types.Builtin);
						isBuiltin && builtin.Name() == "len" {
						if variable := namedVariable(
							ctx.Info(),
							node.Args[0],
						);
							variable != nil {
							variables[node.Lparen] = variable
						}
					}
				}
			case *ast.IndexExpr:
				if variable := namedVariable(ctx.Info(), node.X); variable != nil {
					variables[node.Lbrack] = variable
				}
			case *ast.SliceExpr:
				if variable := namedVariable(ctx.Info(), node.X); variable != nil {
					variables[node.Lbrack] = variable
				}
			}
			return true
		},
	)
	filename := ctx.FileSet().PositionFor(ctx.Function().Pos(), false).Filename
	checked := make(map[int]bool)
	for _, block := range ctx.Function().Blocks {
		for _, instruction := range block.Instrs {
			var operand ssa.Value
			switch access := instruction.(type) {
			case *ssa.IndexAddr:
				operand = access.X
			case *ssa.Slice:
				operand = access.X
			default:
				continue
			}
			position := instruction.Pos()
			if !position.IsValid() ||
				ctx.FileSet().PositionFor(position, false).Filename != filename {
				continue
			}
			variable := variables[position]
			// An index a range loop emits has no variable of its own; a
			// nil constant's is any nil constant's (nilConstant).
			if variable == nil && !nilConstant(operand) ||
				!lengthPositive(block, variable, operand, variables) {
				continue
			}
			range_, err := ctx.TokenRange(position)
			if err != nil {
				return nil, err
			}
			checked[range_.Start] = true
		}
	}
	kept := findings[:0]
	for _, finding := range findings {
		if (finding.Message == "index of nil slice" ||
			finding.Message == nilSliceSlicing) &&
			checked[finding.Range.Start] {
			continue
		}
		kept = append(kept, finding)
	}
	return kept, nil
}

// namedVariable returns the local variable or parameter an expression names.
func namedVariable(info *types.Info, expression ast.Expr) types.Object {
	ident, isIdent := ast.Unparen(expression).(*ast.Ident)
	if !isIdent {
		return nil
	}
	variable, isVar := info.Uses[ident].(*types.Var)
	if !isVar || variable.Parent() == nil || variable.Parent() == variable.Pkg().Scope() {
		return nil
	}
	return variable
}

// lengthPositive reports whether the branches that lead to block show that
// slice, the value the index reads through variable, has at least one
// element: each block on its dominator chain that is entered only from a
// branch contributes what that branch's condition says. A fact counts only
// for the same variable and the same SSA value, or two nil constants, so a
// variable reassigned after its length check is not covered. An SSA
// value's length cannot change, and the check's block dominates the index.
func lengthPositive(
	block *ssa.BasicBlock,
	variable types.Object,
	slice ssa.Value,
	variables map[token.Pos]types.Object,
) bool {
	type edge struct {
		cond ssa.Value
		truth bool
	}
	var edges []edge
	for current := block; current.Idom() != nil; current = current.Idom() {
		if len(current.Preds) != 1 {
			continue
		}
		pred := current.Preds[0]
		branch, isIf := pred.Instrs[len(pred.Instrs) - 1].(*ssa.If)
		if !isIf {
			continue
		}
		edges = append(edges, edge{cond: branch.Cond, truth: pred.Succs[0] == current})
	}
	positive := make(map[types.Object][]ssa.Value)
	// Two passes let an equality of lengths use a fact from either order.
	for range 2 {
		for index := len(edges) - 1; index >= 0; index-- {
			for _, implied := range
				impliedNonEmpty(
					edges[index].cond,
					edges[index].truth,
					positive,
					variables,
				) {
				positive[implied.variable] = append(
					positive[implied.variable],
					implied.value,
				)
			}
		}
	}
	return knownNonEmpty(positive, nonEmpty{variable: variable, value: slice})
}

// nonEmpty is a slice value, read through a variable, with an element.
type nonEmpty struct {
	variable types.Object
	value ssa.Value
}

func knownNonEmpty(positive map[types.Object][]ssa.Value, slice nonEmpty) bool {
	for _, known := range positive[slice.variable] {
		if sameSlice(known, slice.value) {
			return true
		}
	}
	// A nil constant known non-empty through no variable, as a range loop
	// over it shows in its body, is one that body never runs with.
	if nilConstant(slice.value) {
		for _, known := range positive[nil] {
			if sameSlice(known, slice.value) {
				return true
			}
		}
	}
	return false
}

// sameSlice reports whether two values are the same slice: one SSA value,
// or two nil constants of identical type.
func sameSlice(left, right ssa.Value) bool {
	if left == right {
		return true
	}
	leftConst, leftIsConst := left.(*ssa.Const)
	rightConst, rightIsConst := right.(*ssa.Const)
	return leftIsConst &&
		rightIsConst &&
		leftConst.IsNil() &&
		rightConst.IsNil() &&
		types.Identical(leftConst.Type(), rightConst.Type())
}

// impliedNonEmpty lists the slices a branch condition with the given truth
// shows to be non-empty.
func impliedNonEmpty(
	cond ssa.Value,
	truth bool,
	positive map[types.Object][]ssa.Value,
	variables map[token.Pos]types.Object,
) []nonEmpty {
	switch cond := cond.(type) {
	case *ssa.UnOp:
		if cond.Op == token.NOT {
			return impliedNonEmpty(cond.X, !truth, positive, variables)
		}
	case *ssa.BinOp:
		op := cond.Op
		if !truth {
			negated, ok := map[token.Token]token.Token{
				token.GTR: token.LEQ,
				token.GEQ: token.LSS,
				token.LSS: token.GEQ,
				token.LEQ: token.GTR,
				token.EQL: token.NEQ,
				token.NEQ: token.EQL,
			}[op]
			if !ok {
				return nil
			}
			op = negated
		}
		left, leftOffset, leftFound := lengthTerm(cond.X, variables)
		right, rightOffset, rightFound := lengthTerm(cond.Y, variables)
		if leftFound && rightFound {
			if leftOffset != 0 || rightOffset != 0 {
				return nil
			}
			switch {
			case op != token.EQL:
			case knownNonEmpty(positive, right):
				return []nonEmpty{left}
			case knownNonEmpty(positive, left):
				return []nonEmpty{right}
			}
			return nil
		}
		operand, offset, bound, mirrored := left, leftOffset, cond.Y, false
		if !leftFound {
			operand, offset, bound, mirrored = right, rightOffset, cond.X, true
		}
		if !leftFound && !rightFound {
			return nil
		}
		// The other side is a constant, or a loop index that starts at a
		// constant and only grows, plus a constant: both have a least
		// value, which bounds the length from below for < and <= when it
		// is not negative.
		value, lower, known := lowerBound(bound)
		if !known {
			return nil
		}
		if mirrored {
			op = map[token.Token]token.Token{
				token.GTR: token.LSS,
				token.GEQ: token.LEQ,
				token.LSS: token.GTR,
				token.LEQ: token.GEQ,
				token.EQL: token.EQL,
				token.NEQ: token.NEQ,
			}[op]
		}
		// The condition reads len + offset op value, so len op value - offset.
		if offset != 0 {
			if !small(value) || !small(offset) {
				return nil
			}
			value -= offset
		}
		// A length is never negative, so len != 0 means at least one. A
		// bound that is only a least value proves only > and >=.
		if op == token.GTR && value >= 0 ||
			op == token.GEQ && value >= 1 ||
			!lower && op == token.EQL && value >= 1 ||
			!lower && op == token.NEQ && value == 0 {
			return []nonEmpty{operand}
		}
	}
	return nil
}

// lengthTerm returns the slice a `len(x)` call measures in a value that is
// that call plus or minus constants, with the sum of those constants.
func lengthTerm(value ssa.Value, variables map[token.Pos]types.Object) (nonEmpty, int64, bool) {
	if binary, isBinary := value.(*ssa.BinOp);
		isBinary && (binary.Op == token.ADD || binary.Op == token.SUB) {
		if term, offset, found := lengthTerm(binary.X, variables); found {
			if constant_, known := offsetConstant(binary.Y); known && small(offset) {
				if binary.Op == token.SUB {
					constant_ = -constant_
				}
				return term, offset + constant_, true
			}
		}
		if binary.Op == token.ADD {
			if term, offset, found := lengthTerm(binary.Y, variables); found {
				if constant_, known := offsetConstant(binary.X);
					known && small(offset) {
					return term, offset + constant_, true
				}
			}
		}
		return nonEmpty{}, 0, false
	}
	operand, found := lengthOperand(value, variables)
	return operand, 0, found
}

// maxOffset bounds the constants length arithmetic adds or subtracts, and
// the values it adds them to, so no sum can overflow int on any
// architecture.
const maxOffset = 1 << 20

// intConstant returns the value of an integer constant that fits in int64.
func intConstant(value ssa.Value) (int64, bool) {
	constant_, isConst := value.(*ssa.Const)
	if !isConst || constant_.Value == nil || constant_.Value.Kind() != constant.Int {
		return 0, false
	}
	return constant.Int64Val(constant_.Value)
}

// offsetConstant returns an integer constant of at most maxOffset in
// magnitude, as length arithmetic may add.
func offsetConstant(value ssa.Value) (int64, bool) {
	result, known := intConstant(value)
	if !known || result > maxOffset || result < -maxOffset {
		return 0, false
	}
	return result, true
}

// small reports whether a value is at most maxOffset in magnitude.
func small(value int64) bool {
	return value <= maxOffset && value >= -maxOffset
}

// lowerBound returns a constant's value, or the least value of a loop
// index that starts at a constant, negative as a range loop's -1 is too,
// and only grows by positive constants, plus or minus constants, and
// reports whether it is only a least value.
func lowerBound(value ssa.Value) (int64, bool, bool) {
	if constant_, known := intConstant(value); known {
		return constant_, false, true
	}
	if binary, isBinary := value.(*ssa.BinOp);
		isBinary && (binary.Op == token.ADD || binary.Op == token.SUB) {
		if constant_, known := offsetConstant(binary.Y); known {
			if base, _, found := lowerBound(binary.X); found && small(base) {
				if binary.Op == token.SUB {
					constant_ = -constant_
				}
				return base + constant_, true, true
			}
		}
		return 0, false, false
	}
	phi, isPhi := value.(*ssa.Phi)
	if !isPhi {
		return 0, false, false
	}
	least, found := int64(0), false
	for _, edge := range phi.Edges {
		if constant_, known := intConstant(edge); known {
			// A negative start, as a range loop's index takes before its
			// first increment, is a least value like any other; callers
			// prove a length only from bounds that are not negative.
			if !small(constant_) {
				return 0, false, false
			}
			if !found || constant_ < least {
				least, found = constant_, true
			}
			continue
		}
		step, isStep := edge.(*ssa.BinOp)
		if !isStep || step.Op != token.ADD || step.X != phi {
			return 0, false, false
		}
		if increment, known := intConstant(step.Y); !known || increment <= 0 {
			return 0, false, false
		}
	}
	return least, true, found
}

// lengthOperand returns the slice a `len(x)` call value measures, with the
// variable x names. A map's or channel's length can change, so only slices
// count.
func lengthOperand(value ssa.Value, variables map[token.Pos]types.Object) (nonEmpty, bool) {
	call, isCall := value.(*ssa.Call)
	if !isCall || len(call.Call.Args) != 1 {
		return nonEmpty{}, false
	}
	if builtin, isBuiltin := call.Call.Value.(*ssa.Builtin);
		!isBuiltin || builtin.Name() != "len" {
		return nonEmpty{}, false
	}
	argument := call.Call.Args[0]
	if _, isSlice := argument.Type().Underlying().(*types.Slice); !isSlice {
		return nonEmpty{}, false
	}
	variable := variables[call.Pos()]
	// A range loop's length call has no position; over a nil constant its
	// length is the nil slice's, whatever variable held it.
	if variable == nil && !call.Pos().IsValid() && nilConstant(argument) {
		return nonEmpty{value: argument}, true
	}
	return nonEmpty{variable: variable, value: argument}, variable != nil
}

// nilConstant reports whether a value is the nil constant.
func nilConstant(value ssa.Value) bool {
	constant_, isConst := value.(*ssa.Const)
	return isConst && constant_.IsNil()
}

// dropUnreachableFindings removes findings in code that follows an interface
// method call that never returns, such as testing.TB.Fatal. SSA cuts the
// control flow only after static calls that never return, so x/tools nilness
// would otherwise report a nil value in code that cannot run.
func dropUnreachableFindings(ctx *SSAContext, findings []Finding) ([]Finding, error) {
	if len(findings) == 0 {
		return findings, nil
	}
	function := ctx.Function()
	ends := make([]int, len(function.Blocks))
	cut := false
	for index, block := range function.Blocks {
		ends[index] = len(block.Instrs)
		for position, instruction := range block.Instrs {
			call, isCall := instruction.(*ssa.Call)
			if isCall && call.Call.IsInvoke() && ctx.NoReturn(call.Call.Method) {
				ends[index] = position + 1
				cut = true
				break
			}
		}
	}
	// nil-flow knows more paths that cannot run: past a call whose model
	// cannot hold, such as require.Nil on a value made by new, and on
	// branches the observed values rule out.
	flow := ctx.Nilability()
	reachesAll := true
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			if !flow.Reaches(instruction) {
				reachesAll = false
			}
		}
	}
	if !cut && reachesAll {
		return findings, nil
	}
	reached := make([]bool, len(function.Blocks))
	if len(function.Blocks) > 0 {
		pending := []*ssa.BasicBlock{function.Blocks[0]}
		reached[0] = true
		for len(pending) > 0 {
			block := pending[len(pending) - 1]
			pending = pending[:len(pending) - 1]
			if ends[block.Index] < len(block.Instrs) {
				continue
			}
			for _, successor := range block.Succs {
				if !reached[successor.Index] {
					reached[successor.Index] = true
					pending = append(pending, successor)
				}
			}
		}
	}
	// Only this file's instructions can share a start offset with a
	// finding; a stored function value carries its declaration's position,
	// which may be in another file.
	filename := ctx.FileSet().PositionFor(function.Pos(), false).Filename
	live := make(map[int]bool)
	for index, block := range function.Blocks {
		for position, instruction := range block.Instrs {
			at := instruction.Pos()
			if !at.IsValid() ||
				ctx.FileSet().PositionFor(at, false).Filename != filename {
				continue
			}
			range_, err := ctx.TokenRange(at)
			if err != nil {
				return nil, err
			}
			runs := reached[index] &&
				position < ends[index] &&
				flow.Reaches(instruction)
			live[range_.Start] = live[range_.Start] || runs
		}
	}
	kept := findings[:0]
	for _, finding := range findings {
		if runs, known := live[finding.Range.Start]; known && !runs {
			continue
		}
		kept = append(kept, finding)
	}
	return kept, nil
}

// dropRepeatedDereferences removes findings at a dereference of a value
// that an earlier dereference of the same value dominates, as the second
// and third loads of x in `*(&(*(&(*x))))` or the second of `x.a; x.b`
// (DEVELOP-7349). The earlier one panics when the value is nil, so the
// later one runs only with a non-nil value. Only nilness findings are
// dropped; nil-flow analyzes the code after the panic on its own terms
// (divergence N18).
func dropRepeatedDereferences(ctx *SSAContext, findings []Finding) ([]Finding, error) {
	if len(findings) == 0 {
		return findings, nil
	}
	function := ctx.Function()
	filename := ctx.FileSet().PositionFor(function.Pos(), false).Filename
	// offsets tallies, by start offset, the dereferences there that nilness
	// could report: whether the first repeats a dominating one, and
	// whether all later ones do.
	type tally struct {
		first, rest bool
		count int
	}
	offsets := make(map[int]tally)
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			operand := dereferencedOperand(instruction)
			if operand == nil || madeNonNil(operand) {
				continue
			}
			at := instruction.Pos()
			if !at.IsValid() ||
				ctx.FileSet().PositionFor(at, false).Filename != filename {
				continue
			}
			range_, err := ctx.TokenRange(at)
			if err != nil {
				return nil, err
			}
			repeats := dereferencedBefore(instruction, operand)
			counted := offsets[range_.Start]
			if counted.count == 0 {
				counted.first, counted.rest = repeats, true
			} else {
				counted.rest = counted.rest && repeats
			}
			counted.count++
			offsets[range_.Start] = counted
		}
	}
	kept := findings[:0]
	seen := make(map[int]bool)
	for _, finding := range findings {
		counted := offsets[finding.Range.Start]
		switch {
		case counted.count > 0 && counted.first && counted.rest:
			// Every dereference here repeats one that runs before.
			continue
		case counted.count > 1 && counted.rest:
			// A compound assignment, as `*x += 1` or `x.f++`, loads and
			// stores at one token: only its first dereference can see nil.
			if seen[finding.Range.Start] {
				continue
			}
			seen[finding.Range.Start] = true
		}
		kept = append(kept, finding)
	}
	return kept, nil
}

// dereferencedOperand returns the pointer an instruction dereferences, so
// that it panics when the pointer is nil: a load, a store, a field or
// index address of a pointer, and a slice of a pointer to an array.
func dereferencedOperand(instruction ssa.Instruction) ssa.Value {
	switch typed := instruction.(type) {
	case *ssa.UnOp:
		if typed.Op == token.MUL {
			return typed.X
		}
	case *ssa.Store:
		return typed.Addr
	case *ssa.FieldAddr:
		return typed.X
	case *ssa.IndexAddr:
		if _, isPointer := typed.X.Type().Underlying().(*types.Pointer); isPointer {
			return typed.X
		}
	case *ssa.Slice:
		if _, isPointer := typed.X.Type().Underlying().(*types.Pointer); isPointer {
			return typed.X
		}
	}
	return nil
}

// madeNonNil reports whether a pointer is never nil by construction, as
// nilness itself assumes, so no dereference of it is reported.
func madeNonNil(value ssa.Value) bool {
	switch value.(type) {
	case *ssa.FieldAddr, *ssa.IndexAddr, *ssa.Alloc, *ssa.Global, *ssa.FreeVar:
		return true
	}
	return false
}

// dereferencedBefore reports whether another dereference of operand
// dominates instruction: one earlier in its block, or one in a block that
// strictly dominates its block.
func dereferencedBefore(instruction ssa.Instruction, operand ssa.Value) bool {
	block := instruction.Block()
	referrers := operand.Referrers()
	if referrers == nil {
		// A constant has no referrers, so scan the instructions before
		// this one and those of the blocks that dominate it.
		for _, other := range block.Instrs[:instructionIndex(block, instruction)] {
			if dereferencedOperand(other) == operand {
				return true
			}
		}
		for dominator := block.Idom(); dominator != nil; dominator = dominator.Idom() {
			for _, other := range dominator.Instrs {
				if dereferencedOperand(other) == operand {
					return true
				}
			}
		}
		return false
	}
	for _, other := range *referrers {
		if other == instruction || dereferencedOperand(other) != operand {
			continue
		}
		if other.Block() == block {
			if instructionIndex(block, other) < instructionIndex(block, instruction) {
				return true
			}
			continue
		}
		if other.Block() != nil && other.Block().Dominates(block) {
			return true
		}
	}
	return false
}

// instructionIndex returns an instruction's position in its block.
func instructionIndex(block *ssa.BasicBlock, instruction ssa.Instruction) int {
	return slices.Index(block.Instrs, instruction)
}

// appendReturnStateFindings adds the findings that return-state facts
// prove and records in modeled the identity of each condition whose state
// rests on a standard library model.
func appendReturnStateFindings(
	ctx *SSAContext,
	findings []Finding,
	modeled map[string]struct{},
) ([]Finding, error) {
	deduplicated := make(map[string]struct{}, len(findings))
	for _, finding := range findings {
		deduplicated[nilnessFindingIdentity(finding)] = struct{}{}
	}
	testingAssertions := testingAssertionPositions(ctx)
	for _, block := range ctx.Function().Blocks {
		for _, instruction := range block.Instrs {
			call, ok := instruction.(*ssa.Call)
			if !ok {
				continue
			}
			callee := call.Call.StaticCallee()
			if callee == nil {
				continue
			}
			function, _ := callee.Object().(*types.Func)
			signature := call.Call.Signature().Results()
			if function == nil || signature == nil {
				continue
			}
			extracts := callResultExtracts(call)
			for errorIndex, errorExtract := range extracts {
				if !isBuiltinErrorType(signature.At(errorIndex).Type()) {
					continue
				}
				for _, condition := range nilBranchConditions(errorExtract) {
					if condition.branch.Block() == nil ||
						len(condition.branch.Block().Succs) != 2 {
						continue
					}
					for valueIndex, valueExtract := range extracts {
						if valueIndex == errorIndex {
							continue
						}
						summary := ctx.ReturnState(
							function,
							valueIndex,
							errorIndex,
						)
						states := []NilState{
							summary.WhenErrorNil,
							summary.WhenErrorNonNil,
						}
						successors := condition.branch.Block().Succs
						if !condition.nilOnTrue {
							successors = []*ssa.BasicBlock{
								successors[1],
								successors[0],
							}
						}
						for index, state := range states {
							if state == NilStateUnknown {
								continue
							}
							var err error
							findings, err = addDominatedReturnStateFindings(
								ctx,
								findings,
								deduplicated,
								valueExtract,
								condition.branch.Block(),
								successors[index],
								state,
								testingAssertions,
								modeledConditions(
									modeled,
									summary.Modeled,
								),
							)
							if err != nil {
								return nil, err
							}
						}
					}
				}
			}
		}
	}
	return findings, nil
}

func callResultExtracts(call *ssa.Call) map[int]*ssa.Extract {
	result := make(map[int]*ssa.Extract)
	if call == nil || call.Referrers() == nil {
		return result
	}
	for _, reference := range *call.Referrers() {
		if extract, ok := reference.(*ssa.Extract); ok {
			result[extract.Index] = extract
		}
	}
	return result
}

type nilBranch struct {
	branch *ssa.If
	nilOnTrue bool
}

func nilBranchConditions(value ssa.Value) []nilBranch {
	if value == nil || value.Referrers() == nil {
		return nil
	}
	conditions := make([]nilBranch, 0)
	for _, reference := range *value.Referrers() {
		comparison, ok := reference.(*ssa.BinOp)
		if !ok ||
			(comparison.Op != token.EQL && comparison.Op != token.NEQ) ||
			!comparisonWithNil(comparison, value) {
			continue
		}
		if comparison.Referrers() == nil {
			continue
		}
		for _, comparisonReference := range *comparison.Referrers() {
			if branch, ok := comparisonReference.(*ssa.If); ok {
				conditions = append(
					conditions,
					nilBranch{
						branch: branch,
						nilOnTrue: comparison.Op == token.EQL,
					},
				)
			}
		}
	}
	return conditions
}

func comparisonWithNil(comparison *ssa.BinOp, value ssa.Value) bool {
	if comparison == nil {
		return false
	}
	if comparison.X == value {
		constant, ok := comparison.Y.(*ssa.Const)
		return ok && constant.IsNil()
	}
	if comparison.Y == value {
		constant, ok := comparison.X.(*ssa.Const)
		return ok && constant.IsNil()
	}
	return false
}

func addDominatedReturnStateFindings(
	ctx *SSAContext,
	findings []Finding,
	deduplicated map[string]struct{},
	value ssa.Value,
	from *ssa.BasicBlock,
	to *ssa.BasicBlock,
	state NilState,
	testingAssertions map[token.Pos]struct{},
	modeled map[string]struct{},
) ([]Finding, error) {
	if value == nil || value.Referrers() == nil || from == nil || to == nil {
		return findings, nil
	}
	for _, reference := range *value.Referrers() {
		if reference.Block() == nil ||
			!ssaControlFlowEdgeDominates(ctx.Function(), from, to, reference.Block()) {
			continue
		}
		var finding Finding
		switch instruction := reference.(type) {
		case *ssa.UnOp:
			// A load the compiler inserted, such as the receiver of a
			// value-receiver method call, has no position; x/tools
			// nilness skips those too.
			if state != NilStateNil ||
				instruction.Op != token.MUL ||
				!instruction.Pos().IsValid() {
				continue
			}
			range_, err := ctx.TokenRange(instruction.Pos())
			if err != nil {
				return nil, err
			}
			finding = Finding{
				MessageKey: "nilderef",
				Message: "nil dereference in load",
				Range: range_,
				Help: "run `glippy explain nilness` for the rule contract and limitations",
			}
		case *ssa.BinOp:
			if (instruction.Op != token.EQL && instruction.Op != token.NEQ) ||
				!comparisonWithNil(instruction, value) {
				continue
			}
			if returnStateComparisonIsTestingAssertion(
				testingAssertions,
				instruction,
				state,
			) {
				continue
			}
			range_, err := ctx.TokenRange(instruction.Pos())
			if err != nil {
				return nil, err
			}
			message := "tautological condition: nil == nil"
			if state == NilStateNil {
				if instruction.Op == token.NEQ {
					message = "impossible condition: nil != nil"
				}
			} else if instruction.Op == token.EQL {
				message = "impossible condition: non-nil == nil"
			} else {
				message = "tautological condition: non-nil != nil"
			}
			finding = Finding{
				MessageKey: "cond",
				Message: message,
				Range: range_,
				Help: "run `glippy explain nilness` for the rule contract and limitations",
			}
		default:
			continue
		}
		identity := nilnessFindingIdentity(finding)
		if _, found := deduplicated[identity]; found {
			continue
		}
		deduplicated[identity] = struct{}{}
		if modeled != nil && finding.MessageKey == "cond" {
			modeled[identity] = struct{}{}
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

// modeledConditions returns the set that records modeled conditions when
// the summary is modeled, and nil otherwise.
func modeledConditions(set map[string]struct{}, summaryModeled bool) map[string]struct{} {
	if !summaryModeled {
		return nil
	}
	return set
}

func testingAssertionPositions(ctx *SSAContext) map[token.Pos]struct{} {
	positions := make(map[token.Pos]struct{})
	if ctx == nil ||
		ctx.File() == nil ||
		ctx.Info() == nil ||
		ctx.Syntax() == nil ||
		!strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return positions
	}
	ast.Inspect(
		ctx.Syntax(),
		func(node ast.Node) bool {
			statement, ok := node.(*ast.IfStmt)
			if !ok {
				return true
			}
			if statement.Else != nil ||
				!testingFailureOnlyBranch(ctx.Info(), statement.Body) {
				return true
			}
			addTestingAssertionComparisons(positions, statement.Cond)
			return true
		},
	)
	return positions
}

// addTestingAssertionComparisons records the operator of every comparison
// the condition reaches through parentheses, || and &&, so an impossible
// operand of a compound assertion such as err == nil || value != nil is
// treated like a lone one. A comparison under !, inside a call or under
// any other operator is not recorded.
func addTestingAssertionComparisons(positions map[token.Pos]struct{}, condition ast.Expr) {
	binary, _ := ast.Unparen(condition).(*ast.BinaryExpr)
	if binary == nil {
		return
	}
	switch binary.Op {
	case token.LAND, token.LOR:
		addTestingAssertionComparisons(positions, binary.X)
		addTestingAssertionComparisons(positions, binary.Y)
	default:
		positions[binary.OpPos] = struct{}{}
	}
}

func returnStateComparisonIsTestingAssertion(
	positions map[token.Pos]struct{},
	comparison *ssa.BinOp,
	state NilState,
) bool {
	if comparison == nil ||
		!(state == NilStateNil && comparison.Op == token.NEQ ||
			state == NilStateNonNil && comparison.Op == token.EQL) {
		return false
	}
	_, assertion := positions[comparison.Pos()]
	return assertion
}

// directTestingFailureMethods are the testing methods that report a
// failure.
var directTestingFailureMethods = map[string]bool{
	"Error": true,
	"Errorf": true,
	"Fail": true,
	"FailNow": true,
	"Fatal": true,
	"Fatalf": true,
}

// testingAssertionMethods are the testing methods a nilness contract
// assertion may call: the failure methods and the skip methods.
var testingAssertionMethods = map[string]bool{
	"Error": true,
	"Errorf": true,
	"Fail": true,
	"FailNow": true,
	"Fatal": true,
	"Fatalf": true,
	"Skip": true,
	"Skipf": true,
	"SkipNow": true,
}

func directTestingFailure(info *types.Info, body *ast.BlockStmt) bool {
	return info != nil &&
		body != nil &&
		len(body.List) == 1 &&
		testingCallStatement(
			info,
			body.List[0],
			directTestingFailureMethods,
			testingFailureOperandIsSideEffectFree,
		)
}

// testingFailureOnlyBranch reports whether a branch only fails or skips
// the test: one or more testing failure or skip calls whose receiver is
// side-effect free and whose arguments are side-effect free values, binary
// or non-receive unary expressions over such values, or fmt.Sprint
// formatting of them, optionally followed by a bare return.
func testingFailureOnlyBranch(info *types.Info, body *ast.BlockStmt) bool {
	if len(body.List) == 0 {
		return false
	}
	statements := body.List
	if final, _ := statements[len(statements) - 1].(*ast.ReturnStmt);
		final != nil && len(final.Results) == 0 {
		statements = statements[:len(statements) - 1]
	}
	if len(statements) == 0 {
		return false
	}
	for _, statement := range statements {
		if !testingCallStatement(
			info,
			statement,
			testingAssertionMethods,
			testingAssertionArgumentIsPure,
		) {
			return false
		}
	}
	return true
}

func testingCallStatement(
	info *types.Info,
	statement ast.Stmt,
	methods map[string]bool,
	argumentIsPure func(*types.Info, ast.Expr) bool,
) bool {
	expression, _ := statement.(*ast.ExprStmt)
	if expression == nil {
		return false
	}
	call, _ := ast.Unparen(expression.X).(*ast.CallExpr)
	if call == nil {
		return false
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	if !testingFailureOperandIsSideEffectFree(info, selector.X) {
		return false
	}
	for _, argument := range call.Args {
		if !argumentIsPure(info, argument) {
			return false
		}
	}
	selection := info.Selections[selector]
	if selection == nil {
		return false
	}
	method, _ := selection.Obj().(*types.Func)
	return method != nil &&
		method.Pkg() != nil &&
		method.Pkg().Path() == "testing" &&
		methods[method.Name()]
}

// testingAssertionArgumentIsPure accepts a side-effect-free operand, a
// binary or non-receive unary expression over pure operands, or a
// fmt.Sprint, fmt.Sprintf or fmt.Sprintln call whose arguments are
// themselves pure.
func testingAssertionArgumentIsPure(info *types.Info, expression ast.Expr) bool {
	if testingAssertionOperandIsPure(info, expression) {
		return true
	}
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil {
		return false
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	function, _ := info.Uses[selector.Sel].(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "fmt" {
		return false
	}
	switch function.Name() {
	case "Sprint", "Sprintf", "Sprintln":
	default:
		return false
	}
	for _, argument := range call.Args {
		if !testingAssertionArgumentIsPure(info, argument) {
			return false
		}
	}
	return true
}

// testingAssertionOperandIsPure accepts a side-effect-free operand, or a
// binary or unary expression other than a receive whose operands are
// themselves pure, such as value != nil, !ok or total + extra. A call
// anywhere inside the expression disqualifies it.
func testingAssertionOperandIsPure(info *types.Info, expression ast.Expr) bool {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.BinaryExpr:
		return testingAssertionOperandIsPure(info, expression.X) &&
			testingAssertionOperandIsPure(info, expression.Y)
	case *ast.UnaryExpr:
		return expression.Op != token.ARROW &&
			testingAssertionOperandIsPure(info, expression.X)
	default:
		return testingFailureOperandIsSideEffectFree(info, expression)
	}
}

func testingFailureOperandIsSideEffectFree(info *types.Info, expression ast.Expr) bool {
	if info == nil {
		return false
	}
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident, *ast.BasicLit:
		return true
	case *ast.SelectorExpr:
		selection := info.Selections[expression]
		if selection == nil {
			qualifier, _ := ast.Unparen(expression.X).(*ast.Ident)
			if qualifier == nil {
				return false
			}
			_, packageName := info.Uses[qualifier].(*types.PkgName)
			return packageName
		}
		return selection.Kind() == types.FieldVal &&
			!selection.Indirect() &&
			testingFailureOperandIsSideEffectFree(info, expression.X)
	default:
		return false
	}
}

func nilnessFindingIdentity(finding Finding) string {
	return fmt.Sprintf("%s:%d:%d", finding.MessageKey, finding.Range.Start, finding.Range.End)
}

func isBuiltinErrorType(type_ types.Type) bool {
	errorObject := types.Universe.Lookup("error")
	return errorObject != nil && types.Identical(type_, errorObject.Type())
}

// nilSliceSlicing is the message of a slice expression on a nil slice
// with a bound that may be positive.
const nilSliceSlicing = "slice of nil slice with a bound that may be positive"

// appendNilSliceSlicings reports a slice expression on the nil constant, as
// a nil slice variable is in SSA, whose low, high or max bound is not the
// constant zero: a nil slice has length and capacity zero, so a positive
// bound panics with an out-of-range slice.
func appendNilSliceSlicings(ctx *SSAContext, findings []Finding) ([]Finding, error) {
	filename := ctx.FileSet().PositionFor(ctx.Function().Pos(), false).Filename
	for _, block := range ctx.Function().Blocks {
		for _, instruction := range block.Instrs {
			slice, isSlice := instruction.(*ssa.Slice)
			if !isSlice ||
				!slice.Pos().IsValid() ||
				ctx.FileSet().PositionFor(slice.Pos(), false).Filename != filename {
				continue
			}
			operand, isNil := nilSlice(slice.X)
			if !isNil {
				continue
			}
			mayBePositive := false
			for _, bound := range []ssa.Value{slice.Low, slice.High, slice.Max} {
				if bound == nil {
					continue
				}
				if !zeroOnNil(bound, operand) {
					mayBePositive = true
				}
			}
			if !mayBePositive {
				continue
			}
			range_, err := ctx.TokenRange(slice.Pos())
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "nilderef",
					Message: nilSliceSlicing,
					Range: range_,
					Help: "run `glippy explain nilness` for the rule contract and limitations",
				},
			)
		}
	}
	return findings, nil
}

// nilSlice returns the nil constant a slice value is, directly or as a
// slice of it whose bounds are all zero on nil, as `s[:0]` of a nil s is.
func nilSlice(value ssa.Value) (*ssa.Const, bool) {
	switch value := value.(type) {
	case *ssa.Const:
		if _, isSlice := value.Type().Underlying().(*types.Slice);
			isSlice && value.IsNil() {
			return value, true
		}
	case *ssa.Slice:
		operand, isNil := nilSlice(value.X)
		if !isNil {
			return nil, false
		}
		for _, bound := range []ssa.Value{value.Low, value.High, value.Max} {
			if bound != nil && !zeroOnNil(bound, operand) {
				return nil, false
			}
		}
		return operand, true
	}
	return nil, false
}

// zeroOnNil reports whether a slice bound is zero when the sliced slice
// is the nil constant: the constant zero, the length of that same slice,
// min of arguments one of which is, or max of arguments all of which are.
// The capacity is not counted, as NilAway does not count it.
func zeroOnNil(bound ssa.Value, slice *ssa.Const) bool {
	if value, known := intConstant(bound); known {
		return value == 0
	}
	return lengthBounded(bound, slice)
}

// lengthBounded reports whether a bound is the length of slice, min of
// arguments one of which is, or max of arguments all of which are. As in
// NilAway, a constant argument of min or max does not count.
func lengthBounded(bound ssa.Value, slice *ssa.Const) bool {
	call, isCall := bound.(*ssa.Call)
	if !isCall {
		return false
	}
	builtin, isBuiltin := call.Call.Value.(*ssa.Builtin)
	if !isBuiltin {
		return false
	}
	switch builtin.Name() {
	case "len":
		return len(call.Call.Args) == 1 && sameSlice(call.Call.Args[0], slice)
	case "min":
		for _, argument := range call.Call.Args {
			if lengthBounded(argument, slice) {
				return true
			}
		}
	case "max":
		for _, argument := range call.Call.Args {
			if !lengthBounded(argument, slice) {
				return false
			}
		}
		return len(call.Call.Args) > 0
	}
	return false
}

func validNilnessCategory(category string) bool {
	switch category {
	case "cond", "conversionpanic", "nilderef", "nilpanic":
		return true
	default:
		return false
	}
}

func nilnessDiagnosticRange(
	ctx *SSAContext,
	diagnostic goanalysis.Diagnostic,
) (source.Range, error) {
	if !diagnostic.Pos.IsValid() {
		return source.Range{}, fmt.Errorf(
			"x/tools nilness returned an invalid diagnostic position",
		)
	}
	if diagnostic.End.IsValid() {
		return ctx.PositionRange(diagnostic.Pos, diagnostic.End)
	}
	return ctx.TokenRange(diagnostic.Pos)
}

func runNilnessAnalyzer(pass *goanalysis.Pass) (result any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("x/tools nilness panicked: %v", recovered)
		}
	}()
	return nilness.Analyzer.Run(pass)
}
