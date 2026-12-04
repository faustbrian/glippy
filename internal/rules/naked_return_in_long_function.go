package rules

import (
	"fmt"
	"go/ast"
)

type nakedReturnInLongFunctionRule struct{}

// NewNakedReturnInLongFunctionRule constructs the rule for bare returns in
// functions too long to keep the named results in view.
func NewNakedReturnInLongFunctionRule() Rule {
	return nakedReturnInLongFunctionRule{}
}

func (nakedReturnInLongFunctionRule) Metadata() Metadata {
	return Metadata{
		ID: "naked-return-in-long-function",
		Summary: "detects bare return statements in functions longer than a configured number of logical lines",
		Documentation: "A bare return hands back whatever the named results hold at that point. In a short function the reader can see every assignment; in a long one the return site no longer shows which values are returned, so the reader must scan back through the body to learn them. Code Review Comments and the Google style guide allow bare returns only in small functions. Glippy counts logical lines exactly as too-many-lines counts them: physical lines with Go tokens inside the body, excluding comment-only and blank lines and the bodies of nested function literals.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		Options: []OptionMetadata{
			boundedMaximumOption(
				30,
				1,
				10_000,
				"maximum logical lines of a function whose bare returns are allowed",
			),
		},
		KnownLimitations: []string{
			"Each function literal is measured on its own, so a bare return in a short closure inside a long function is not reported.",
			"A multiline literal counts as one logical line, as in too-many-lines.",
			"The other half of the guidance, not naming results only to allow bare returns, is a judgment the rule does not check.",
			"No fix is offered; listing the named results explicitly is mechanical except for blank results, which need an explicit zero value, and the rule leaves that rewrite to review.",
		},
		Examples: []Example{
			{
				Title: "Return the results explicitly",
				Incorrect: "func parse(input string) (value int, err error) { /* 40 lines */ return }",
				Correct: "func parse(input string) (value int, err error) { /* 40 lines */ return value, err }",
			},
		},
	}
}

func (nakedReturnInLongFunctionRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	if ctx == nil {
		return nil, fmt.Errorf("naked-return-in-long-function requires a syntax context")
	}
	var function *ast.FuncType
	switch value := node.(type) {
	case *ast.FuncDecl:
		function = value.Type
	case *ast.FuncLit:
		function = value.Type
	default:
		return nil, fmt.Errorf(
			"naked-return-in-long-function requires a function declaration or literal",
		)
	}
	body, _, _, err := complexityFunction(node)
	if err != nil {
		return nil, err
	}
	if body == nil || !namedResults(function) {
		return nil, nil
	}
	returns := bareReturns(body)
	if len(returns) == 0 {
		return nil, nil
	}
	maximum, found := ctx.IntegerOption(complexityMaximumOption)
	if !found {
		return nil, fmt.Errorf("naked-return-in-long-function requires the maximum option")
	}
	lines, err := logicalFunctionLines(ctx, body)
	if err != nil {
		return nil, err
	}
	if int64(lines) <= maximum {
		return nil, nil
	}
	findings := make([]Finding, 0, len(returns))
	for _, statement := range returns {
		range_, err := ctx.Range(statement)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "naked-return-in-long-function",
				Message: fmt.Sprintf(
					"bare return in a function of %d logical lines (maximum %d)",
					lines,
					maximum,
				),
				Range: range_,
				Help: "return the result values explicitly",
			},
		)
	}
	return findings, nil
}

func namedResults(function *ast.FuncType) bool {
	if function == nil || function.Results == nil {
		return false
	}
	for _, field := range function.Results.List {
		if len(field.Names) > 0 {
			return true
		}
	}
	return false
}

// bareReturns returns the return statements without results that belong to
// the function body itself, not to nested function literals.
func bareReturns(body *ast.BlockStmt) []*ast.ReturnStmt {
	var returns []*ast.ReturnStmt
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				if len(value.Results) == 0 {
					returns = append(returns, value)
				}
			}
			return true
		},
	)
	return returns
}
