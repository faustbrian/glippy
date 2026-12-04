package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type manualAppendLoopRule struct{}

const manualAppendLoopFix = "replace-append-loop"

// NewManualAppendLoopRule constructs the rule for loops that append the
// elements of one slice to another one at a time.
func NewManualAppendLoopRule() Rule {
	return manualAppendLoopRule{}
}

func (manualAppendLoopRule) Metadata() Metadata {
	return Metadata{
		ID: "manual-append-loop",
		Summary: "detects loops that append a slice one element at a time",
		Documentation: "A loop whose only work is x = append(x, e) for every element e of a slice y of the same type, such as for _, e := range y { x = append(x, e) }, concatenates the two slices. A single x = append(x, y...) says so directly and grows x at most once. The two forms differ only in rare cases: when y shares a backing array with x and reaches past len(x), the loop reads elements it has already overwritten while the single append copies y as a block, and the capacity of the result may differ, which the language leaves unspecified. This is Staticcheck's S1011.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeRangeStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: manualAppendLoopFix,
				Description: "replace the loop with one append of the whole slice after checking that the slices do not share storage",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"The rule reports the loop shapes Staticcheck S1011 reports: for _, v := range y { x = append(x, v) }, for i := range y { x = append(x, y[i]) }, and for i := range y { v := y[i]; x = append(x, v) }, where x and y have identical types. The appended-to operand may not mention the loop variables or have side effects, and in the index forms the ranged slice may not have side effects either.",
			"The source is recognized as the same operand in the loop header and body when it is written as an identifier, literal, field selection, index expression or dereference; other forms, such as a sliced source, are not reported, where Staticcheck compares any syntax.",
			"Any call counts as a side effect, including calls to functions Staticcheck's purity analysis proves pure, so index loops over such calls are not reported.",
			"The fix is a suggestion: it keeps behavior only when the ranged slice does not share a backing array with x beyond len(x), which the rule cannot prove. The capacity of the result may differ from the loop's, which the language leaves unspecified.",
			"No fix is offered when the loop assigns existing variables with =, since they keep the last element after the loop; when the appended-to operand is not a variable or a field reached without a pointer, since a map entry, slice element or pointer target would then be written or dereferenced even for an empty slice; when the ranged expression calls a function or receives, since the single append may evaluate it in a different order; when the loop has a label; or when replacing the loop would discard a comment.",
		},
		Examples: []Example{
			{
				Title: "Append the whole slice",
				Incorrect: "for _, name := range extra {\n\tnames = append(names, name)\n}",
				Correct: "names = append(names, extra...)",
			},
		},
	}
}

func (manualAppendLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	loop, ok := node.(*ast.RangeStmt)
	if !ok {
		return nil, fmt.Errorf("manual-append-loop requires a range statement")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("manual-append-loop requires type information")
	}
	info := ctx.Info()
	target, indexed, loopObjects, ok := manualAppendMatch(info, loop)
	if !ok ||
		(indexed && !conditionIsSideEffectFree(loop.X)) ||
		manualLoopRefersTo(info, target, loopObjects...) ||
		!conditionIsSideEffectFree(target) ||
		!types.Identical(info.TypeOf(loop.X), info.TypeOf(target)) {
		return nil, nil
	}
	site, err := newManualLoopSite(ctx, loop)
	if err != nil {
		return nil, err
	}
	targetText := site.source(target)
	replacement := targetText + " = append(" + targetText + ", " + site.source(loop.X) + "...)"
	message := "this loop appends a slice one element at a time; use x = append(x, y...) instead"
	help := "append the whole slice at once; check that the ranged slice does not share a backing array with the appended-to slice beyond its length"
	var fix *manualLoopFix
	if loop.Tok == token.DEFINE &&
		manualLoopVariable(info, target) &&
		conditionIsSideEffectFree(loop.X) &&
		!manualLoopLabeled(ctx, loop) {
		fix = &manualLoopFix{
			name: manualAppendLoopFix,
			safety: FixSuggestion,
			text: replacement,
		}
	}
	return manualLoopFinding(ctx, site, "manual-append-loop", message, help, fix), nil
}

// manualAppendMatch matches the three Staticcheck S1011 loop shapes and
// returns the appended-to operand, whether the loop indexes the ranged slice,
// and the loop's own variables.
func manualAppendMatch(
	info *types.Info,
	loop *ast.RangeStmt,
) (ast.Expr, bool, []types.Object, bool) {
	if blank, ok := loop.Key.(*ast.Ident); ok && blank.Name == "_" {
		return manualAppendValueMatch(info, loop)
	}
	_, key, ok := manualLoopIdentifier(info, loop.Key)
	if !ok || loop.Value != nil {
		return nil, false, nil, false
	}
	objects := []types.Object{key}
	switch len(loop.Body.List) {
	case 1:
		target, value, ok := manualLoopAssignment(loop.Body.List[0], token.ASSIGN)
		if !ok {
			return nil, false, nil, false
		}
		read, ok := manualLoopIndex(info, manualAppendArgument(info, target, value), key)
		if !ok || !manualLoopSameOperand(info, read, loop.X) {
			return nil, false, nil, false
		}
		return target, true, objects, true
	case 2:
		element, value, ok := manualLoopAssignment(loop.Body.List[0], token.DEFINE)
		if !ok {
			return nil, false, nil, false
		}
		read, ok := manualLoopIndex(info, value, key)
		if !ok || !manualLoopSameOperand(info, read, loop.X) {
			return nil, false, nil, false
		}
		_, elementObject, _ := manualLoopIdentifier(info, element)
		target, value, ok := manualLoopAssignment(loop.Body.List[1], token.ASSIGN)
		if !ok {
			return nil, false, nil, false
		}
		_, used, ok := manualLoopIdentifier(info, manualAppendArgument(info, target, value))
		return target, true, append(
			objects,
			elementObject,
		), ok && elementObject != nil && used == elementObject
	default:
		return nil, false, nil, false
	}
}

// manualAppendValueMatch matches for _, v := range y { x = append(x, v) }
// once the key is known to be blank.
func manualAppendValueMatch(
	info *types.Info,
	loop *ast.RangeStmt,
) (ast.Expr, bool, []types.Object, bool) {
	_, element, ok := manualLoopIdentifier(info, loop.Value)
	if !ok || len(loop.Body.List) != 1 {
		return nil, false, nil, false
	}
	target, value, ok := manualLoopAssignment(loop.Body.List[0], token.ASSIGN)
	if !ok {
		return nil, false, nil, false
	}
	_, used, ok := manualLoopIdentifier(info, manualAppendArgument(info, target, value))
	return target, false, []types.Object{element}, ok && used == element
}

// manualAppendArgument returns the appended element of target =
// append(target, element), or nil when the value has another shape.
func manualAppendArgument(info *types.Info, target, value ast.Expr) ast.Expr {
	call, ok := manualLoopBuiltinCall(info, value, "append", 2)
	if !ok || !manualLoopSameOperand(info, call.Args[0], target) {
		return nil
	}
	return call.Args[1]
}
