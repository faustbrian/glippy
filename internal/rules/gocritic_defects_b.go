package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"regexp"
	"strings"
)

type reversedSearchArgumentsRule struct{}

// NewReversedSearchArgumentsRule constructs the rule that reports a strings
// or bytes search call whose constant and variable arguments look swapped.
func NewReversedSearchArgumentsRule() Rule {
	return reversedSearchArgumentsRule{}
}

func (reversedSearchArgumentsRule) Metadata() Metadata {
	return Metadata{
		ID: "reversed-search-arguments",
		Summary: "detects strings and bytes search calls whose literal and variable arguments look swapped",
		Documentation: "strings.HasPrefix(s, prefix) asks whether s starts with prefix. Writing strings.HasPrefix(\"https://\", url) instead asks whether the literal starts with the variable, which is false for almost every url. The rule reports HasPrefix, HasSuffix, Contains, TrimPrefix, TrimSuffix and Split from strings and bytes when the first argument is a constant written in place, such as a string literal or []byte(\"...\"), and the second is not constant. A named constant in the first position, unqualified or qualified by its package such as http.MethodGet, is not reported. A literal character set searched for one character, as in strings.Contains(\"0123456789\", digit), is correct code that reads the same as the swapped form, and it is the common case, so the rule is opt-in. gocritic reports the same pattern as argOrder.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"A literal set of characters searched for one character, as in strings.Contains(\"+-*/\", op), is reported, because it reads the same as the swapped form; that correct idiom is why the rule is opt-in.",
			"Only direct calls to the listed strings and bytes functions are recognized.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Pass the searched value first",
				Incorrect: "if strings.HasPrefix(\"https://\", url) {",
				Correct: "if strings.HasPrefix(url, \"https://\") {",
			},
		},
	}
}

// reversibleSearchFunctions are the strings and bytes functions whose first
// argument is the searched value and whose second is the pattern.
var reversibleSearchFunctions = map[string]bool{
	"HasPrefix": true,
	"HasSuffix": true,
	"Contains": true,
	"TrimPrefix": true,
	"TrimSuffix": true,
	"Split": true,
}

func (reversedSearchArgumentsRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"reversed-search-arguments requires a call expression and type information",
		)
	}
	info := ctx.Info()
	function := staticCalleeFunc(info, call)
	if function == nil ||
		function.Pkg() == nil ||
		len(call.Args) != 2 ||
		!reversibleSearchFunctions[function.Name()] ||
		function.Pkg().Path() != "strings" && function.Pkg().Path() != "bytes" {
		return nil, nil
	}
	first, second := ast.Unparen(call.Args[0]), ast.Unparen(call.Args[1])
	if searchNamedConstant(info, first) || !inPlaceConstant(info, first) ||
		inPlaceConstant(info, second) {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "reversed-search-arguments",
			Message: fmt.Sprintf(
				"%s.%s searches the constant for the variable; the arguments look reversed",
				function.Pkg().Name(),
				function.Name(),
			),
			Range: range_,
			Help: "pass the value being searched first and the constant pattern second",
		},
	}, nil
}

// searchNamedConstant reports whether expression names a constant, directly or
// through a package qualifier, such as scheme or http.MethodGet.
func searchNamedConstant(info *types.Info, expression ast.Expr) bool {
	switch typed := expression.(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		_, isConstant := info.Uses[typed.Sel].(*types.Const)
		return isConstant
	}
	return false
}

// inPlaceConstant reports whether expression is a constant or a conversion
// of a constant to a byte or rune slice, such as []byte("x").
func inPlaceConstant(info *types.Info, expression ast.Expr) bool {
	if info.Types[expression].Value != nil {
		return true
	}
	call, _ := expression.(*ast.CallExpr)
	return call != nil &&
		len(call.Args) == 1 &&
		info.Types[call.Fun].IsType() &&
		info.Types[ast.Unparen(call.Args[0])].Value != nil
}

type appendResultToOtherSliceRule struct{}

// NewAppendResultToOtherSliceRule constructs the rule that reports an append
// whose result is assigned to a different slice than the one appended to.
func NewAppendResultToOtherSliceRule() Rule {
	return appendResultToOtherSliceRule{}
}

func (appendResultToOtherSliceRule) Metadata() Metadata {
	return Metadata{
		ID: "append-result-to-other-slice",
		Summary: "detects x = append(y, ...) where the result goes to a different slice than y",
		Documentation: "x = append(x, v) is the usual way to grow x. x = append(y, v) instead builds on y and may write into y's backing array, so a typo such as p.positives = append(p.negatives, v) both loses x's elements and can change y. The rule reports an assignment whose right side is append on a slice variable, field or index expression that differs from the left side, unless the left side is the blank identifier, the appended values include the left side spread with ..., or the base is a slice of an array. A map or slice element assigned from append on a plain variable, as in m[k] = append(xs, v) after xs := m[k], is not reported, and neither is a declaration such as all := append(base, extra), which always builds a new slice on purpose. gocritic reports the same pattern as appendAssign, including declarations.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeAssignStmt},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Building a new slice from another on purpose with plain assignment, as in all = append(base, extra), is reported too, which is why the rule is opt-in.",
			"Slices are compared by their printed form, so an alias of the same slice in another variable is reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Append to the slice being assigned",
				Incorrect: "p.positives = append(p.negatives, x)",
				Correct: "p.positives = append(p.positives, x)",
			},
		},
	}
}

func (appendResultToOtherSliceRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	assignment, ok := node.(*ast.AssignStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"append-result-to-other-slice requires an assignment and type information",
		)
	}
	info := ctx.Info()
	if assignment.Tok != token.ASSIGN ||
		len(assignment.Lhs) != len(assignment.Rhs) {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for index, right := range assignment.Rhs {
		call, _ := ast.Unparen(right).(*ast.CallExpr)
		if call == nil ||
			len(call.Args) == 0 ||
			!isBuiltinCall(info, call, "append") ||
			!appendToOtherSlice(info, assignment.Lhs[index], call) {
			continue
		}
		range_, err := ctx.Range(call)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "append-result-to-other-slice",
				Message: fmt.Sprintf(
					"append to %s is assigned to %s, a different slice",
					types.ExprString(ast.Unparen(call.Args[0])),
					types.ExprString(assignment.Lhs[index]),
				),
				Range: range_,
				Help: "append to the slice being assigned, or copy the base first if a new slice is meant",
			},
		)
	}
	return findings, nil
}

// appendToOtherSlice reports whether target = call, an append, builds on a
// slice other than target in the way appendAssign reports.
func appendToOtherSlice(info *types.Info, target ast.Expr, call *ast.CallExpr) bool {
	target = ast.Unparen(target)
	if call.Ellipsis != token.NoPos {
		for _, argument := range call.Args[1:] {
			spread := ast.Unparen(argument)
			if slice, isSlice := spread.(*ast.SliceExpr); isSlice {
				spread = slice.X
			}
			if appendExpressionsMatch(target, spread) {
				return false
			}
		}
	}
	base := ast.Unparen(call.Args[0])
	switch typed := target.(type) {
	case *ast.Ident:
		if typed.Name == "_" {
			return false
		}
	case *ast.IndexExpr:
		if _, isIndex := base.(*ast.IndexExpr); !isIndex {
			return false
		}
	}
	switch typed := base.(type) {
	case *ast.SliceExpr:
		if _, isArray := info.TypeOf(typed.X).Underlying().(*types.Array); isArray {
			return false
		}
		return !appendExpressionsMatch(target, typed.X)
	case *ast.IndexExpr, *ast.Ident, *ast.SelectorExpr:
		return !appendExpressionsMatch(target, base)
	}
	return false
}

// appendExpressionsMatch reports whether two expressions print the same.
func appendExpressionsMatch(left, right ast.Expr) bool {
	return types.ExprString(ast.Unparen(left)) == types.ExprString(ast.Unparen(right))
}

type singleArgumentPathJoinRule struct{}

// NewSingleArgumentPathJoinRule constructs the rule that reports
// filepath.Join and path.Join called with one argument.
func NewSingleArgumentPathJoinRule() Rule {
	return singleArgumentPathJoinRule{}
}

func (singleArgumentPathJoinRule) Metadata() Metadata {
	return Metadata{
		ID: "single-argument-path-join",
		Summary: "detects filepath.Join and path.Join called with a single argument",
		Documentation: "filepath.Join(dir) joins nothing: with one argument it only cleans the path, so a call written to build dir/name has lost the name, usually because the other elements were forgotten or passed to another call. The rule reports a call to filepath.Join or path.Join with exactly one argument that is not spread with .... Use filepath.Clean or path.Clean when cleaning is the intent. gocritic reports filepath.Join with one argument as part of badCall.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"A call that spreads a slice, filepath.Join(parts...), is not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Join every element",
				Incorrect: "config := filepath.Join(dir)",
				Correct: "config := filepath.Join(dir, \"config.toml\")",
			},
		},
	}
}

func (singleArgumentPathJoinRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"single-argument-path-join requires a call expression and type information",
		)
	}
	function := staticCalleeFunc(ctx.Info(), call)
	if function == nil ||
		function.Pkg() == nil ||
		function.Name() != "Join" ||
		len(call.Args) != 1 ||
		call.Ellipsis != token.NoPos ||
		function.Pkg().Path() != "path/filepath" && function.Pkg().Path() != "path" {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "single-argument-path-join",
			Message: fmt.Sprintf(
				"%s.Join with one argument joins nothing and only cleans the path",
				function.Pkg().Name(),
			),
			Range: range_,
			Help: "pass the missing path elements, or call Clean if cleaning is all that is meant",
		},
	}, nil
}

type malformedGeneratedHeaderRule struct{}

// NewMalformedGeneratedHeaderRule constructs the rule that reports a file
// comment that says the file is generated without the standard form.
func NewMalformedGeneratedHeaderRule() Rule {
	return malformedGeneratedHeaderRule{}
}

// malformedGeneratedComment matches the wordings gocritic's codegenComment
// recognizes as a generated-file notice that is not in the standard form.
var malformedGeneratedComment = regexp.MustCompile(
	"(?i)" +
		strings.Join(
			[]string{
				"this (?:file|code) (?:was|is) auto(?:matically)? generated",
				"this (?:file|code) (?:was|is) generated automatically",
				"this (?:file|code) (?:was|is) generated by",
				"this (?:file|code) (?:was|is) (?:auto(?:matically)? )?generated",
				"this (?:file|code) (?:was|is) generated",
				"code in this file (?:was|is) auto(?:matically)? generated",
				"generated (?:file|code) - do not edit",
			},
			"|",
		),
)

func (malformedGeneratedHeaderRule) Metadata() Metadata {
	return Metadata{
		ID: "malformed-generated-header",
		Summary: "detects a package comment that says the file is generated without the standard Code generated ... DO NOT EDIT. line",
		Documentation: "Go tools, editors and linters recognize a generated file only by a line matching ^// Code generated .* DO NOT EDIT\\.$ before the package clause. A file that says \"This file was automatically generated by foogen\" instead is treated as hand-written, so it is linted, offered for refactoring and edited by hand. The rule reports the first comment of the package documentation comment that says the file or its code was generated in one of gocritic's recognized wordings. gocritic reports the same mistake as codegenComment.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only the comment attached to the package clause is read, and only the wordings gocritic recognizes; other phrasings are not reported.",
			"Files already recognized as generated are excluded.",
		},
		Examples: []Example{
			{
				Title: "Use the standard generated-file line",
				Incorrect: "// This file was automatically generated by foogen.\npackage api",
				Correct: "// Code generated by foogen. DO NOT EDIT.\npackage api",
			},
		},
	}
}

func (malformedGeneratedHeaderRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil {
		return nil, fmt.Errorf("malformed-generated-header requires a file")
	}
	if file.Doc == nil {
		return nil, nil
	}
	for _, comment := range file.Doc.List {
		if !malformedGeneratedComment.MatchString(comment.Text) {
			continue
		}
		range_, err := ctx.Range(comment)
		if err != nil {
			return nil, err
		}
		return []Finding{
			{
				MessageKey: "malformed-generated-header",
				Message: "the file says it is generated, but not in the form Go tools recognize",
				Range: range_,
				Help: "write // Code generated by <tool>. DO NOT EDIT. on its own line before the package clause",
			},
		}, nil
	}
	return nil, nil
}
