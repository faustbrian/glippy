package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type manualCopyLoopRule struct{}

const (
	manualCopyLoopFix = "replace-copy-loop"
	manualCopyLoopReviewedFix = "replace-copy-loop-reviewed"
)

// NewManualCopyLoopRule constructs the rule for loops that copy elements one
// at a time from one slice or array to another.
func NewManualCopyLoopRule() Rule {
	return manualCopyLoopRule{}
}

func (manualCopyLoopRule) Metadata() Metadata {
	return Metadata{
		ID: "manual-copy-loop",
		Summary: "detects loops that copy elements one at a time",
		Documentation: "A loop that assigns every element of one slice or array to the same index of another, such as for i, v := range src { dst[i] = v }, does what the copy builtin does, and for two arrays of the same type, what a plain assignment does. The builtin states the intent in one call. copy differs from the loop in three ways: it copies only as many elements as the shorter operand holds, where the loop panics on a destination shorter than the source; it copies overlapping slices as if through a temporary buffer, where the loop reads elements it has already overwritten when the destination starts inside the source; and it always evaluates the destination, where the loop over an empty source never does, so a nil pointer or out-of-range index in the destination panics only after the rewrite. This is Staticcheck's S1001.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeRangeStmt, NodeForStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: manualCopyLoopFix,
				Description: "replace a loop between two array variables with copy or an assignment",
				Safety: FixSafe,
			},
			{
				Name: manualCopyLoopReviewedFix,
				Description: "replace the loop with copy or an assignment after checking lengths and overlap",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"The rule reports the loop shapes Staticcheck S1001 reports: a range loop over the source with a key and value or a key only, and a counting loop from 0 while the index is below len of the source, whose only statement assigns the source element to the destination at the same index. Loops whose source or destination calls a function, receives, takes an address, or mentions the loop variables are not reported, nor are loops whose element types differ, or loops that need copy where copy is shadowed.",
			"The source is recognized as the same operand in the loop header and body when it is written as an identifier, literal, field selection, index expression or dereference; other forms, such as a sliced source, are not reported, where Staticcheck compares any syntax.",
			"The safe fix is offered only when both operands are arrays held in variables or in fields reached without a pointer, and the destination is at least as long as the source. Such arrays never partly overlap, and the loop never runs past the destination.",
			"For slices and pointers to arrays, the fix is a suggestion: it keeps behavior only when the destination is at least as long as the source, does not start inside it, and can be evaluated without panicking even when the source is empty, which the rule cannot prove.",
			"When the destination of an array assignment is an array variable named by a plain identifier, the fix uses copy(dst[:], src[:]) instead of dst = src, because an assignment does not count as a use of a local variable and a local written only by the loop would no longer compile. Without a visible copy builtin, or with a source that cannot be sliced, no fix is offered.",
			"No fix is offered when the destination array is shorter than the source array, because the loop always panics there and copy would not; when a source array cannot be sliced because it is not addressable, such as an array read from a map; when the loop has a label; or when replacing the loop would discard a comment.",
		},
		Examples: []Example{
			{
				Title: "Copy with the builtin",
				Incorrect: "for i, v := range src {\n\tdst[i] = v\n}",
				Correct: "copy(dst, src)",
			},
			{
				Title: "Assign arrays of the same type",
				Incorrect: "var a, b [4]int\nfor i := range a {\n\tb[i] = a[i]\n}",
				Correct: "var a, b [4]int\nb = a",
			},
		},
	}
}

// manualCopyOperand is the element type and array storage of one side of a
// copy loop.
type manualCopyOperand struct {
	expression ast.Expr
	element types.Type
	array *types.Array
	storage types.Type
	pointer bool
}

func (manualCopyLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	var (
		loop ast.Stmt
		destination, source ast.Expr
		loopObjects []types.Object
		matched bool
	)
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("manual-copy-loop requires type information")
	}
	switch statement := node.(type) {
	case *ast.RangeStmt:
		loop = statement
		destination, source, loopObjects, matched = manualCopyRange(ctx.Info(), statement)
	case *ast.ForStmt:
		loop = statement
		destination, source, loopObjects, matched = manualCopyCounting(
			ctx.Info(),
			statement,
		)
	default:
		return nil, fmt.Errorf("manual-copy-loop requires a range or for statement")
	}
	if !matched {
		return nil, nil
	}
	for _, operand := range []ast.Expr{destination, source} {
		if !conditionIsSideEffectFree(operand) ||
			manualLoopRefersTo(ctx.Info(), operand, loopObjects...) {
			return nil, nil
		}
	}
	to, ok := manualCopyOperandOf(ctx.Info(), destination)
	if !ok {
		return nil, nil
	}
	from, ok := manualCopyOperandOf(ctx.Info(), source)
	if !ok || !types.Identical(to.element, from.element) {
		return nil, nil
	}
	assignment := to.array != nil &&
		from.array != nil &&
		types.Identical(to.storage, from.storage)
	copyVisible := manualLoopBuiltinVisible(ctx, loop.Pos(), "copy")
	if !assignment && !copyVisible {
		return nil, nil
	}
	site, err := newManualLoopSite(ctx, loop)
	if err != nil {
		return nil, err
	}
	if assignment {
		return manualCopyAssignment(ctx, site, to, from, copyVisible), nil
	}
	return manualCopyCall(ctx, site, to, from), nil
}

// manualCopyRange matches for i, v := range src { dst[i] = v } and
// for i := range src { dst[i] = src[i] }.
func manualCopyRange(
	info *types.Info,
	loop *ast.RangeStmt,
) (ast.Expr, ast.Expr, []types.Object, bool) {
	if loop.Tok != token.DEFINE {
		return nil, nil, nil, false
	}
	// A range clause that declares variables always has an identifier key.
	_, key, _ := manualLoopIdentifier(info, loop.Key)
	target, value, ok := manualLoopSingleAssignment(loop.Body)
	if !ok {
		return nil, nil, nil, false
	}
	destination, ok := manualLoopIndex(info, target, key)
	if !ok {
		return nil, nil, nil, false
	}
	if loop.Value != nil {
		_, element, _ := manualLoopIdentifier(info, loop.Value)
		_, assigned, ok := manualLoopIdentifier(info, value)
		return destination, loop.X, []types.Object{
			key,
			element,
		}, ok && element != nil && assigned == element
	}
	read, ok := manualLoopIndex(info, value, key)
	return destination, loop.X, []types.Object{
		key,
	}, ok && manualLoopSameOperand(info, read, loop.X)
}

// manualCopyCounting matches for i := 0; i < len(src); i++ { dst[i] = src[i] }.
func manualCopyCounting(
	info *types.Info,
	loop *ast.ForStmt,
) (ast.Expr, ast.Expr, []types.Object, bool) {
	counter, start, ok := manualLoopAssignment(loop.Init, token.DEFINE)
	if !ok || !manualLoopZero(info, start) {
		return nil, nil, nil, false
	}
	_, key, ok := manualLoopIdentifier(info, counter)
	if !ok || !manualLoopCountsTo(info, loop, key) {
		return nil, nil, nil, false
	}
	condition := ast.Unparen(loop.Cond).(*ast.BinaryExpr)
	length, ok := manualLoopBuiltinCall(info, condition.Y, "len", 1)
	if !ok {
		return nil, nil, nil, false
	}
	target, value, ok := manualLoopSingleAssignment(loop.Body)
	if !ok {
		return nil, nil, nil, false
	}
	destination, ok := manualLoopIndex(info, target, key)
	if !ok {
		return nil, nil, nil, false
	}
	source := length.Args[0]
	read, ok := manualLoopIndex(info, value, key)
	return destination, source, []types.Object{
		key,
	}, ok && manualLoopSameOperand(info, read, source)
}

// manualLoopCountsTo reports whether the loop's condition compares the counter
// with < and its post statement increments the counter.
func manualLoopCountsTo(info *types.Info, loop *ast.ForStmt, counter types.Object) bool {
	condition, ok := ast.Unparen(loop.Cond).(*ast.BinaryExpr)
	if !ok || condition.Op != token.LSS {
		return false
	}
	if _, compared, ok := manualLoopIdentifier(info, condition.X); !ok || compared != counter {
		return false
	}
	post, ok := loop.Post.(*ast.IncDecStmt)
	if !ok || post.Tok != token.INC {
		return false
	}
	_, incremented, ok := manualLoopIdentifier(info, post.X)
	return ok && incremented == counter
}

// manualCopyOperandOf describes a slice, array or pointer to array operand.
func manualCopyOperandOf(info *types.Info, expression ast.Expr) (manualCopyOperand, bool) {
	type_ := info.TypeOf(expression)
	operand := manualCopyOperand{expression: expression, storage: type_}
	switch underlying := type_.Underlying().(type) {
	case *types.Slice:
		operand.element = underlying.Elem()
		return operand, true
	case *types.Array:
		operand.element = underlying.Elem()
		operand.array = underlying
		return operand, true
	case *types.Pointer:
		// Only a pointer to an array can be ranged over or indexed.
		array, ok := underlying.Elem().Underlying().(*types.Array)
		if ok {
			operand.element = array.Elem()
			operand.array = array
			operand.storage = underlying.Elem()
			operand.pointer = true
		}
		return operand, ok
	default:
		return manualCopyOperand{}, false
	}
}

// manualCopyArrayVariables reports whether both operands are arrays held in
// variables, so they either share all their storage or none of it.
func manualCopyArrayVariables(info *types.Info, to, from manualCopyOperand) bool {
	return to.array != nil &&
		from.array != nil &&
		!to.pointer &&
		!from.pointer &&
		manualLoopVariable(info, to.expression) &&
		manualLoopVariable(info, from.expression)
}

func manualCopyAssignment(
	ctx *TypesContext,
	site manualLoopSite,
	to manualCopyOperand,
	from manualCopyOperand,
	copyVisible bool,
) []Finding {
	message := "this loop copies an array into an array of the same type; assign the array instead"
	_, identifier := ast.Unparen(to.expression).(*ast.Ident)
	bare := identifier && !to.pointer
	if bare && copyVisible {
		// dst = src does not count as a use of a local dst, so a local
		// array written only by the loop would no longer compile; copy
		// keeps the use and has the same effect for identical arrays.
		return manualCopyCall(ctx, site, to, from)
	}
	if bare || manualLoopLabeled(ctx, site.loop) {
		return manualLoopFinding(
			ctx,
			site,
			"manual-copy-loop",
			message,
			"assign the array",
			nil,
		)
	}
	fix := &manualLoopFix{
		name: manualCopyLoopFix,
		safety: FixSafe,
		text: manualCopyArray(site, to) + " = " + manualCopyArray(site, from),
	}
	help := "assign the array"
	if !manualCopyArrayVariables(ctx.Info(), to, from) {
		fix.name = manualCopyLoopReviewedFix
		fix.safety = FixSuggestion
		help = "assign the array; the loop and the assignment differ only when the two arrays partly overlap in memory, which pointers and dereferences can reach"
	}
	return manualLoopFinding(ctx, site, "manual-copy-loop", message, help, fix)
}

func manualCopyCall(
	ctx *TypesContext,
	site manualLoopSite,
	to manualCopyOperand,
	from manualCopyOperand,
) []Finding {
	toName, fromName := "to", "from"
	if to.array != nil {
		toName += "[:]"
	}
	if from.array != nil {
		fromName += "[:]"
	}
	message := "this loop copies elements one at a time; use copy(" +
		toName +
		", " +
		fromName +
		") instead"
	help := "replace the loop with copy; check that the destination is at least as long as the source, where the loop would panic and copy truncates, that the destination does not start inside the source, and that evaluating the destination cannot panic when the source is empty"
	switch {
	case manualLoopLabeled(ctx, site.loop):
		return manualLoopFinding(ctx, site, "manual-copy-loop", message, help, nil)
	case to.array != nil && from.array != nil && to.array.Len() < from.array.Len():
		return manualLoopFinding(
			ctx,
			site,
			"manual-copy-loop",
			message,
			"the destination array is shorter than the source array, so this loop always panics and copy would not; fix the lengths first",
			nil,
		)
	case from.array != nil && !from.pointer && !ctx.Info().Types[from.expression].Addressable():
		return manualLoopFinding(ctx, site, "manual-copy-loop", message, help, nil)
	}
	fix := &manualLoopFix{
		name: manualCopyLoopReviewedFix,
		safety: FixSuggestion,
		text: "copy(" +
			manualCopySlice(site, to) +
			", " +
			manualCopySlice(site, from) +
			")",
	}
	if manualCopyArrayVariables(ctx.Info(), to, from) {
		fix.name = manualCopyLoopFix
		fix.safety = FixSafe
		help = "replace the loop with copy"
	}
	return manualLoopFinding(ctx, site, "manual-copy-loop", message, help, fix)
}

// manualCopyArray renders an array operand as an array value.
func manualCopyArray(site manualLoopSite, operand manualCopyOperand) string {
	text := manualCopyOperandText(site, operand)
	if operand.pointer {
		return "*" + text
	}
	return text
}

// manualCopySlice renders an operand as a slice value.
func manualCopySlice(site manualLoopSite, operand manualCopyOperand) string {
	text := manualCopyOperandText(site, operand)
	if operand.array != nil {
		return text + "[:]"
	}
	return text
}

// manualCopyOperandText returns an operand's source as a primary
// expression, so a dereference such as *ap becomes (*ap) before [:] or
// another * is attached to it.
func manualCopyOperandText(site manualLoopSite, operand manualCopyOperand) string {
	text := site.source(operand.expression)
	if _, dereference := operand.expression.(*ast.StarExpr); dereference {
		return "(" + text + ")"
	}
	return text
}
