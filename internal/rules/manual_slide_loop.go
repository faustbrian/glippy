package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type manualSlideLoopRule struct{}

const manualSlideLoopFix = "replace-slide-loop"

// NewManualSlideLoopRule constructs the rule for counting loops that slide
// later elements of a slice to its start.
func NewManualSlideLoopRule() Rule {
	return manualSlideLoopRule{}
}

func (manualSlideLoopRule) Metadata() Metadata {
	return Metadata{
		ID: "manual-slide-loop",
		Summary: "detects loops that slide slice elements toward the start",
		Documentation: "A loop such as for i := 0; i < n; i++ { bs[i] = bs[offset+i] } moves n elements of a slice from offset to its start. copy(bs[:n], bs[offset:]) does the same in one call, and copy is defined for overlapping source and destination ranges, so it suits sliding. The two differ when the bounds are wrong: the loop panics once offset+i reaches len(bs), and does nothing for a negative n, while copy stops at the end of the shorter operand, panics on a negative n, and panics when offset is negative or greater than len(bs) even if n is 0. This is Staticcheck's S1018.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: manualSlideLoopFix,
				Description: "replace the loop with copy(bs[:n], bs[offset:]) after checking the bounds",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"The rule reports the loop shape Staticcheck S1018 reports: a counting loop from 0 while the index is below a named limit, whose only statement assigns bs[offset+i] to bs[i], where bs, the limit and the offset are identifiers and bs is a slice or a type parameter whose types are all slices. bs[i+offset], other start values, and other destinations are not reported, as in Staticcheck.",
			"Loops whose offset or limit is the loop index itself are not reported, because they do not slide elements; Staticcheck reports them with a fix that does not compile or changes meaning.",
			"The fix is a suggestion: it keeps behavior only when 0 <= offset, 0 <= n and offset+n <= len(bs), which the rule cannot prove.",
			"No fix is offered when the loop's first statement assigns an existing index variable instead of declaring one, since the variable keeps its final value after the loop; when the limit or offset is a negative constant, since the slice expressions would not compile; when copy is shadowed; when the loop has a label; or when replacing the loop would discard a comment.",
		},
		Examples: []Example{
			{
				Title: "Slide with copy",
				Incorrect: "for i := 0; i < n; i++ {\n\tbs[i] = bs[offset+i]\n}",
				Correct: "copy(bs[:n], bs[offset:])",
			},
		},
	}
}

func (manualSlideLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	loop, ok := node.(*ast.ForStmt)
	if !ok {
		return nil, fmt.Errorf("manual-slide-loop requires a for statement")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("manual-slide-loop requires type information")
	}
	info := ctx.Info()
	slice, limit, offset, ok := manualSlideMatch(info, loop)
	if !ok {
		return nil, nil
	}
	if _, isSlice := unusedCoreType(info.TypeOf(slice)).(*types.Slice); !isSlice {
		return nil, nil
	}
	replacement := "copy(" +
		slice.Name +
		"[:" +
		limit.Name +
		"], " +
		slice.Name +
		"[" +
		offset.Name +
		":])"
	message := "this loop slides slice elements one at a time; use copy(bs[:n], bs[offset:]) instead"
	help := "replace the loop with copy; check that 0 <= " +
		offset.Name +
		", 0 <= " +
		limit.Name +
		" and " +
		offset.Name +
		"+" +
		limit.Name +
		" <= len(" +
		slice.Name +
		"), where the loop and copy fail differently"
	site, err := newManualLoopSite(ctx, loop)
	if err != nil {
		return nil, err
	}
	var fix *manualLoopFix
	if loop.Init.(*ast.AssignStmt).Tok == token.DEFINE &&
		!manualSlideNegativeConstant(info, limit) &&
		!manualSlideNegativeConstant(info, offset) &&
		manualLoopBuiltinVisible(ctx, loop.Pos(), "copy") &&
		!manualLoopLabeled(ctx, loop) {
		fix = &manualLoopFix{
			name: manualSlideLoopFix,
			safety: FixSuggestion,
			text: replacement,
		}
	}
	return manualLoopFinding(ctx, site, "manual-slide-loop", message, help, fix), nil
}

// manualSlideMatch matches for i := 0; i < n; i++ { bs[i] = bs[offset+i] }
// and returns bs, n and offset.
func manualSlideMatch(
	info *types.Info,
	loop *ast.ForStmt,
) (*ast.Ident, *ast.Ident, *ast.Ident, bool) {
	init, _ := loop.Init.(*ast.AssignStmt)
	if init == nil {
		return nil, nil, nil, false
	}
	counter, start, ok := manualLoopAssignment(init, init.Tok)
	if !ok || !manualLoopZero(info, start) {
		return nil, nil, nil, false
	}
	_, index, ok := manualLoopIdentifier(info, counter)
	if !ok || !manualLoopCountsTo(info, loop, index) {
		return nil, nil, nil, false
	}
	limit, limitObject, ok := manualLoopIdentifier(
		info,
		ast.Unparen(loop.Cond).(*ast.BinaryExpr).Y,
	)
	if !ok || limitObject == index {
		return nil, nil, nil, false
	}
	target, value, ok := manualLoopSingleAssignment(loop.Body)
	if !ok {
		return nil, nil, nil, false
	}
	written, ok := manualLoopIndex(info, target, index)
	if !ok {
		return nil, nil, nil, false
	}
	slice, sliceObject, ok := manualLoopIdentifier(info, written)
	if !ok {
		return nil, nil, nil, false
	}
	read, ok := ast.Unparen(value).(*ast.IndexExpr)
	if !ok {
		return nil, nil, nil, false
	}
	if _, readObject, ok := manualLoopIdentifier(info, read.X);
		!ok || readObject != sliceObject {
		return nil, nil, nil, false
	}
	sum, ok := ast.Unparen(read.Index).(*ast.BinaryExpr)
	if !ok || sum.Op != token.ADD {
		return nil, nil, nil, false
	}
	offset, offsetObject, ok := manualLoopIdentifier(info, sum.X)
	if !ok || offsetObject == index {
		return nil, nil, nil, false
	}
	_, added, ok := manualLoopIdentifier(info, sum.Y)
	return slice, limit, offset, ok && added == index
}

// manualSlideNegativeConstant reports whether a bound is a negative
// constant, which a slice expression rejects at compile time.
func manualSlideNegativeConstant(info *types.Info, bound *ast.Ident) bool {
	value := info.Types[bound].Value
	return value != nil && constant.Sign(value) < 0
}
