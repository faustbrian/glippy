package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type preallocatableSliceRule struct{}

const makeWithCapacityFix = "make-with-capacity"

// NewPreallocatableSliceRule constructs the rule that reports an empty slice
// that the next loop to use it grows by one element per iteration.
func NewPreallocatableSliceRule() Rule {
	return preallocatableSliceRule{}
}

func (preallocatableSliceRule) Metadata() Metadata {
	return Metadata{
		ID: "preallocatable-slice",
		Summary: "detects empty slices that a loop of known length grows one element at a time",
		Documentation: "A slice declared empty and then appended to once per iteration of a loop whose iteration count is known before it starts reallocates and copies its backing array repeatedly as it grows. Making it with that count as its capacity allocates once. The rule reports a slice declared with var and no value, as nil, as an empty composite literal or as make with length 0 and no capacity, when the first statement after the declaration that uses it is a range loop over a slice, array, map or integer, or a counted loop such as for i := 0; i < n; i++, and that loop's body appends exactly one element to it with a top-level s = append(s, e) statement, uses it nowhere else, and has no break, continue, goto or return. It follows prealloc v1.1.0's default simple mode, which leaves loops with those statements alone, and extends it to counted loops, which prealloc checks only with its forloops option.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPerformance},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBlockStmt, NodeCaseClause, NodeCommClause},
		Categories: []Category{CategoryPerformance},
		Fixes: []FixMetadata{
			{
				Name: makeWithCapacityFix,
				Description: "declare the slice with make, length 0 and the loop's iteration count as capacity",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"Only a loop that appends on every iteration is reported: an append under a condition, a second append, an append of several elements or a spread, and a loop with break, continue, goto or return are left alone, because the final length is then unknown.",
			"Range loops over strings, channels and functions, and counted loops other than from 0 below n, from 0 to n inclusive, or from 1 to n inclusive with an increment of one, are left alone, as are counted loops whose bound the body may change.",
			"A slice declared as nil stays nil when the loop runs no iterations, while the fix makes it empty and non-nil; code that compares it with nil or encodes it as JSON null sees the difference, which is why the fix is a suggestion.",
			"A count that may be negative, such as a signed n in range n or i < n, runs the loop zero times but would make make panic, so the fix writes max(n, 0) as the capacity, and is withheld when max is shadowed.",
			"The fix is withheld when statements between the declaration and the loop could change the count, when the count calls a function other than len, when len or make is shadowed, when the declaration declares several names, and when it would remove comments.",
		},
		Examples: []Example{
			{
				Title: "Make the slice with the loop's length as capacity",
				Incorrect: "var names []string\nfor _, user := range users {\n\tnames = append(names, user.Name)\n}",
				Correct: "names := make([]string, 0, len(users))\nfor _, user := range users {\n\tnames = append(names, user.Name)\n}",
			},
		},
	}
}

// emptySlice is a slice variable declared without elements or capacity.
type emptySlice struct {
	variable *types.Var
	// statement is the declaration statement.
	statement ast.Stmt
	// elementType is the slice type expression to make it with.
	elementType ast.Expr
	// alone reports that the statement declares only this variable.
	alone bool
}

func (preallocatableSliceRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	var list []ast.Stmt
	switch node := node.(type) {
	case *ast.BlockStmt:
		list = node.List
	case *ast.CaseClause:
		list = node.Body
	case *ast.CommClause:
		list = node.Body
	default:
		return nil, fmt.Errorf("preallocatable-slice requires a statement list")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("preallocatable-slice requires complete type information")
	}
	var findings []Finding
	for index, statement := range list {
		for _, slice := range emptySliceDeclarations(ctx.Info(), statement) {
			next := index + 1
			for next < len(list) &&
				!usesObject(ctx.Info(), list[next], slice.variable) {
				next++
			}
			if next == len(list) {
				continue
			}
			capacity, found := preallocationCapacity(
				ctx.Info(),
				list[next],
				slice.variable,
			)
			if !found {
				continue
			}
			finding, err := preallocatableSliceFinding(
				ctx,
				slice,
				list[next],
				capacity,
				next == index + 1,
			)
			if err != nil {
				return nil, err
			}
			findings = append(findings, finding)
		}
	}
	return findings, nil
}

// emptySliceDeclarations returns the slices a statement declares without
// elements or capacity: var s []T, var s []T = nil, s := []T{} and
// s := make([]T, 0), and their var forms.
func emptySliceDeclarations(info *types.Info, statement ast.Stmt) []emptySlice {
	var slices []emptySlice
	add := func(name *ast.Ident, typeExpression ast.Expr, value ast.Expr, alone bool) {
		// Every name a var declaration or := defines is a variable.
		variable := info.Defs[name].(*types.Var)
		if _, isSlice := variable.Type().Underlying().(*types.Slice); !isSlice {
			return
		}
		if value != nil {
			typeExpression = emptySliceValueType(info, value, typeExpression)
		}
		if typeExpression != nil {
			slices = append(
				slices,
				emptySlice{
					variable: variable,
					statement: statement,
					elementType: typeExpression,
					alone: alone,
				},
			)
		}
	}
	switch statement := statement.(type) {
	case *ast.DeclStmt:
		declaration := statement.Decl.(*ast.GenDecl)
		if declaration.Tok != token.VAR || len(declaration.Specs) != 1 {
			return nil
		}
		spec := declaration.Specs[0].(*ast.ValueSpec)
		if len(spec.Values) != 0 && len(spec.Values) != len(spec.Names) {
			return nil
		}
		for index, name := range spec.Names {
			var value ast.Expr
			if len(spec.Values) != 0 {
				value = spec.Values[index]
			}
			add(name, spec.Type, value, len(spec.Names) == 1)
		}
	case *ast.AssignStmt:
		if statement.Tok != token.DEFINE ||
			len(statement.Lhs) != 1 ||
			len(statement.Rhs) != 1 {
			return nil
		}
		if name, ok := statement.Lhs[0].(*ast.Ident); ok {
			add(name, nil, statement.Rhs[0], true)
		}
	}
	return slices
}

// emptySliceValueType returns the slice type to make a value with when the
// value is nil, an empty composite literal or make with length 0 and no
// capacity, and nil otherwise.
func emptySliceValueType(info *types.Info, value ast.Expr, declared ast.Expr) ast.Expr {
	value = ast.Unparen(value)
	switch value := value.(type) {
	case *ast.Ident:
		if _, isNil := info.ObjectOf(value).(*types.Nil); isNil {
			return declared
		}
	case *ast.CompositeLit:
		if len(value.Elts) == 0 && value.Type != nil {
			return value.Type
		}
	case *ast.CallExpr:
		builtin, isBuiltin := info.ObjectOf(directCallName(value)).(*types.Builtin)
		if isBuiltin && builtin.Name() == "make" && len(value.Args) == 2 {
			length := info.Types[value.Args[1]].Value
			if length != nil && constant.Sign(length) == 0 {
				return value.Args[0]
			}
		}
	}
	return nil
}

// directCallName returns the identifier a call names directly, or nil.
func directCallName(call *ast.CallExpr) *ast.Ident {
	name, _ := ast.Unparen(call.Fun).(*ast.Ident)
	return name
}

// usesObject reports whether node refers to object.
func usesObject(info *types.Info, node ast.Node, object types.Object) bool {
	return countUses(info, node, object) > 0
}

func countUses(info *types.Info, node ast.Node, object types.Object) int {
	count := 0
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			if identifier, ok := current.(*ast.Ident);
				ok && info.Uses[identifier] == object {
				count++
			}
			return true
		},
	)
	return count
}

// preallocationCapacity returns the iteration count of a loop that appends
// one element to the slice per iteration, as the expression to make the
// slice with.
func preallocationCapacity(
	info *types.Info,
	statement ast.Stmt,
	slice *types.Var,
) (ast.Expr, bool) {
	var body *ast.BlockStmt
	var capacity ast.Expr
	switch loop := statement.(type) {
	case *ast.RangeStmt:
		body = loop.Body
		capacity = rangeCount(info, loop)
	case *ast.ForStmt:
		body = loop.Body
		capacity = countedLoopBound(info, loop)
	default:
		return nil, false
	}
	if capacity == nil ||
		countUses(info, statement, slice) != 2 ||
		loopMayStopEarly(statement) {
		return nil, false
	}
	for _, current := range body.List {
		if isSingleAppend(info, current, slice) {
			return capacity, true
		}
	}
	return nil, false
}

// rangeCount returns how many times a range loop iterates, as len(x) for a
// slice, array, pointer to array or map, and as x for an integer.
func rangeCount(info *types.Info, loop *ast.RangeStmt) ast.Expr {
	type_ := info.TypeOf(loop.X)
	if pointer, ok := type_.Underlying().(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	switch underlying := type_.Underlying().(type) {
	case *types.Slice, *types.Array, *types.Map:
		return &ast.CallExpr{Fun: ast.NewIdent("len"), Args: []ast.Expr{loop.X}}
	case *types.Basic:
		if underlying.Info() & types.IsInteger != 0 {
			return loop.X
		}
	}
	return nil
}

// countedLoopBound returns n for for i := 0; i < n; i++, for
// i := 1; i <= n; i++ and, as n + 1, for i := 0; i <= n; i++, when the body
// assigns neither i nor anything n reads, and n calls no function but len.
func countedLoopBound(info *types.Info, loop *ast.ForStmt) ast.Expr {
	initial, ok := loop.Init.(*ast.AssignStmt)
	if !ok || initial.Tok != token.DEFINE || len(initial.Lhs) != 1 || len(initial.Rhs) != 1 {
		return nil
	}
	counter, ok := initial.Lhs[0].(*ast.Ident)
	condition, isBinary := loop.Cond.(*ast.BinaryExpr)
	increment, isIncrement := loop.Post.(*ast.IncDecStmt)
	if !ok || !isBinary || !isIncrement || increment.Tok != token.INC {
		return nil
	}
	compared, isIdent := condition.X.(*ast.Ident)
	incremented, isIncremented := increment.X.(*ast.Ident)
	object := info.Defs[counter]
	counterType, _ := info.TypeOf(counter).Underlying().(*types.Basic)
	if counterType == nil || counterType.Info() & types.IsInteger == 0 {
		return nil
	}
	if !isIdent ||
		!isIncremented ||
		info.Uses[compared] != object ||
		info.Uses[incremented] != object {
		return nil
	}
	start := info.Types[initial.Rhs[0]].Value
	if start == nil ||
		!stableBound(info, condition.Y) ||
		assignsAny(info, loop.Body, condition.Y, object) {
		return nil
	}
	switch {
	case condition.Op == token.LSS && constant.Sign(start) == 0,
		condition.Op == token.LEQ &&
			constant.Compare(start, token.EQL, constant.MakeInt64(1)):
		return condition.Y
	case condition.Op == token.LEQ && constant.Sign(start) == 0:
		return &ast.BinaryExpr{
			X: condition.Y,
			Op: token.ADD,
			Y: &ast.BasicLit{Kind: token.INT, Value: "1"},
		}
	default:
		return nil
	}
}

// stableBound reports whether a loop bound is an identifier, a selector, a
// literal, or the builtin len of one, so evaluating it again gives the same
// value while nothing assigns what it reads. A len call the rule builds for
// a range loop has no parentheses in the source.
func stableBound(info *types.Info, expression ast.Expr) bool {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident, *ast.BasicLit:
		return true
	case *ast.SelectorExpr:
		return stableBound(info, expression.X)
	case *ast.CallExpr:
		if len(expression.Args) != 1 {
			return false
		}
		if !expression.Lparen.IsValid() {
			return stableBound(info, expression.Args[0])
		}
		builtin, isBuiltin := info.ObjectOf(directCallName(expression)).(*types.Builtin)
		return isBuiltin && builtin.Name() == "len" && stableBound(info, expression.Args[0])
	default:
		return false
	}
}

// nonNegativeCount reports whether a count can never be negative: a len
// call, a non-negative constant, a value of an unsigned type, or one plus
// such a count.
func nonNegativeCount(info *types.Info, count ast.Expr) bool {
	switch count := ast.Unparen(count).(type) {
	case *ast.CallExpr:
		// stableBound already limits calls to len.
		return true
	case *ast.BinaryExpr:
		if !count.OpPos.IsValid() {
			return nonNegativeCount(info, count.X)
		}
	}
	if value := info.Types[count].Value; value != nil {
		return constant.Sign(value) >= 0
	}
	basic, ok := info.TypeOf(count).Underlying().(*types.Basic)
	return ok && basic.Info() & types.IsUnsigned != 0
}

// assignsAny reports whether body assigns, increments or takes the address of
// the counter or a variable the bound reads.
func assignsAny(info *types.Info, body ast.Node, bound ast.Expr, counter types.Object) bool {
	read := map[types.Object]bool{counter: true}
	ast.Inspect(
		bound,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident); ok && info.Uses[identifier] != nil {
				read[info.Uses[identifier]] = true
			}
			return true
		},
	)
	written := false
	mark := func(expression ast.Expr) {
		ast.Inspect(
			expression,
			func(node ast.Node) bool {
				if identifier, ok := node.(*ast.Ident);
					ok && read[info.ObjectOf(identifier)] {
					written = true
				}
				return !written
			},
		)
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					mark(target)
				}
			case *ast.IncDecStmt:
				mark(node.X)
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					mark(node.X)
				}
			}
			return !written
		},
	)
	return written
}

// isSingleAppend reports whether statement is s = append(s, e) for the slice.
func isSingleAppend(info *types.Info, statement ast.Stmt, slice *types.Var) bool {
	assignment, ok := statement.(*ast.AssignStmt)
	if !ok ||
		assignment.Tok != token.ASSIGN ||
		len(assignment.Lhs) != 1 ||
		len(assignment.Rhs) != 1 {
		return false
	}
	target, isIdent := assignment.Lhs[0].(*ast.Ident)
	call, isCall := ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
	if !isIdent ||
		!isCall ||
		info.Uses[target] != slice ||
		len(call.Args) != 2 ||
		call.Ellipsis.IsValid() {
		return false
	}
	builtin, isBuiltin := info.ObjectOf(directCallName(call)).(*types.Builtin)
	first, isFirst := ast.Unparen(call.Args[0]).(*ast.Ident)
	return isBuiltin && builtin.Name() == "append" && isFirst && info.Uses[first] == slice
}

func preallocatableSliceFinding(
	ctx *TypesContext,
	slice emptySlice,
	loop ast.Stmt,
	capacity ast.Expr,
	adjacent bool,
) (Finding, error) {
	range_, err := ctx.Range(slice.statement)
	if err != nil {
		return Finding{}, err
	}
	keyword, err := ctx.PositionRange(loop.Pos(), loop.Pos() + token.Pos(len("for")))
	if err != nil {
		return Finding{}, err
	}
	capacityText, err := preallocationSource(ctx, capacity)
	if err != nil {
		return Finding{}, err
	}
	finding := Finding{
		MessageKey: "preallocatable-slice",
		Message: "slice " +
			slice.variable.Name() +
			" grows by one element per loop iteration and could be preallocated with capacity " +
			capacityText,
		Range: range_,
		Label: "declared without capacity here",
		Related: []Related{
			{
				Range: keyword,
				Message: "the loop appends one element per iteration",
				Label: "appended once per iteration",
			},
		},
		Help: "make the slice with capacity " + capacityText,
	}
	if !adjacent ||
		!slice.alone ||
		!stableBound(ctx.Info(), capacitySource(capacity)) ||
		!manualLoopBuiltinVisible(ctx, slice.statement.Pos(), "len") ||
		!manualLoopBuiltinVisible(ctx, slice.statement.Pos(), "make") {
		return finding, nil
	}
	for _, comment := range ctx.File().Comments() {
		if comment.Range.Start >= range_.Start && comment.Range.End <= range_.End {
			return finding, nil
		}
	}
	if !nonNegativeCount(ctx.Info(), capacity) {
		// A negative count runs the loop zero times, but make panics on a
		// negative capacity.
		if !manualLoopBuiltinVisible(ctx, slice.statement.Pos(), "max") {
			return finding, nil
		}
		capacityText = "max(" + capacityText + ", 0)"
	}
	typeText, err := preallocationSource(ctx, slice.elementType)
	if err != nil {
		return Finding{}, err
	}
	finding.Fixes = []Fix{
		{
			Name: makeWithCapacityFix,
			Safety: FixSuggestion,
			Edits: []Edit{
				{
					Range: range_,
					NewText: slice.variable.Name() +
						" := make(" +
						typeText +
						", 0, " +
						capacityText +
						")",
				},
			},
		},
	}
	return finding, nil
}

// preallocationSource writes an expression as the source has it, rebuilding
// the len calls and sums the rule synthesizes around source operands.
func preallocationSource(ctx *TypesContext, expression ast.Expr) (string, error) {
	switch synthesized := expression.(type) {
	case *ast.CallExpr:
		if !synthesized.Lparen.IsValid() {
			argument, err := preallocationSource(ctx, synthesized.Args[0])
			return "len(" + argument + ")", err
		}
	case *ast.BinaryExpr:
		if !synthesized.OpPos.IsValid() {
			operand, err := preallocationSource(ctx, synthesized.X)
			return operand + " + 1", err
		}
	}
	range_, err := ctx.Range(expression)
	if err != nil {
		return "", err
	}
	text, _ := ctx.File().Slice(range_)
	return text, nil
}

// capacitySource returns the source operand of a synthesized n + 1.
func capacitySource(capacity ast.Expr) ast.Expr {
	if sum, ok := capacity.(*ast.BinaryExpr); ok && !sum.OpPos.IsValid() {
		return sum.X
	}
	return capacity
}

// loopMayStopEarly reports whether the loop contains a break, continue, goto
// or return outside function literals, which can end it or skip an append
// before the count runs out.
func loopMayStopEarly(loop ast.Node) bool {
	stops := false
	ast.Inspect(
		loop,
		func(node ast.Node) bool {
			switch node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt, *ast.BranchStmt:
				stops = true
			}
			return !stops
		},
	)
	return stops
}
