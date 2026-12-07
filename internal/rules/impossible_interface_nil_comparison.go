package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"github.com/faustbrian/glippy/internal/typeset"
	"golang.org/x/tools/go/ssa"
)

type impossibleInterfaceNilComparisonRule struct{}

func (impossibleInterfaceNilComparisonRule) Metadata() Metadata {
	return Metadata{
		ID: "impossible-interface-nil-comparison",
		Summary: "detects nil comparisons against interfaces that can never be nil",
		Documentation: "An interface value is nil only when it holds no dynamic type. Converting a concrete value to an interface stores its type, so the interface is non-nil even when the concrete value is a nil pointer, map, slice, function or channel. The rule reports a comparison of an interface with nil when the interface comes from such a conversion in the same function, through any variable assignments, or when it is the result of a function whose summary proves it never returns a nil interface but may return one holding a nil value. Either way the comparison always has the same result, and the second form usually means the callee returns a typed nil where it meant to return nil.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		RequiresEffectFacts: true,
		RequiresPurityFacts: true,
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"A value of a type parameter is reported only when every type its constraint lists is a concrete, non-interface type; an unrestricted type parameter may hold an interface and be nil.",
			"The interface must reach the comparison through assignments alone; a value merged from several different conversions or calls is not followed.",
			"A function result is followed only for static calls to functions in the selected modules and to errors.New and fmt.Errorf. A result whose stored value is never nil, such as an error built by errors.New, is not reported, because comparing it with nil is usually a guard against a future nil return.",
			"Results of trivial functions, whose body only returns constants or untyped nil, and comparisons against function results in _test.go files are not reported, as in Staticcheck.",
			"Function summaries are generic-insensitive: a generic function's result is summarized once for its type parameters, not for each instantiation.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Return nil, not a typed nil pointer",
				Incorrect: "func find() error {\n\tvar problem *Problem\n\treturn problem\n}\n\nif err := find(); err != nil { /* always taken */ }",
				Correct: "func find() error {\n\treturn nil\n}\n\nif err := find(); err != nil { /* taken only on failure */ }",
			},
		},
	}
}

func (impossibleInterfaceNilComparisonRule) RunSSA(ctx *SSAContext) ([]Finding, error) {
	if ctx == nil || ctx.Function() == nil || ctx.Syntax() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf(
			"impossible-interface-nil-comparison requires a complete SSA context",
		)
	}
	comparisons := binaryExpressionsByOperator(ctx.Syntax())
	test := strings.HasSuffix(ctx.FileSet().Position(ctx.Syntax().Pos()).Filename, "_test.go")
	findings := make([]Finding, 0)
	for _, block := range ctx.Function().Blocks {
		for _, instruction := range block.Instrs {
			comparison, ok := instruction.(*ssa.BinOp)
			if !ok || comparison.Op != token.EQL && comparison.Op != token.NEQ {
				continue
			}
			expression := comparisons[comparison.Pos()]
			if expression == nil {
				continue
			}
			reason := impossibleNilComparisonReason(ctx, comparison, test)
			if reason == "" {
				continue
			}
			range_, err := ctx.Range(expression)
			if err != nil {
				return nil, err
			}
			result := "never"
			if comparison.Op == token.NEQ {
				result = "always"
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "impossible-interface-nil-comparison",
					Message: fmt.Sprintf(
						"this comparison is %s true: %s",
						result,
						reason,
					),
					Range: range_,
					Help: "compare the concrete value, or make the producer return a nil interface",
				},
			)
		}
	}
	return findings, nil
}

// binaryExpressionsByOperator indexes the comparisons of a function by the
// position SSA gives them: a binary expression by its operator, and a value
// switch case, which SSA compares with the switch tag, by its expression.
func binaryExpressionsByOperator(root ast.Node) map[token.Pos]ast.Node {
	result := make(map[token.Pos]ast.Node)
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.BinaryExpr:
				result[node.OpPos] = node
			case *ast.SwitchStmt:
				for _, clause := range node.Body.List {
					for _, expression := range clause.(*ast.CaseClause).List {
						result[expression.Pos()] = expression
					}
				}
			}
			return true
		},
	)
	return result
}

// impossibleNilComparisonReason explains why comparison of an interface with
// nil has a fixed result, or returns "" when it may not.
func impossibleNilComparisonReason(ctx *SSAContext, comparison *ssa.BinOp, test bool) string {
	value := comparison.X
	if !isNilSSAConstant(comparison.Y) {
		if !isNilSSAConstant(comparison.X) {
			return ""
		}
		value = comparison.Y
	}
	if _, parameter := types.Unalias(value.Type()).(*types.TypeParam);
		parameter || !types.IsInterface(value.Type()) {
		return ""
	}
	switch source := singlePhiSource(value).(type) {
	case *ssa.MakeInterface:
		if !typeset.NonInterface(source.X.Type()) {
			return ""
		}
		return "the interface holds a concrete value, so it is never nil"
	case *ssa.Call:
		return typedResultReason(ctx, source, 0, test)
	case *ssa.Extract:
		if call, ok := source.Tuple.(*ssa.Call); ok {
			return typedResultReason(ctx, call, source.Index, test)
		}
	}
	return ""
}

func isNilSSAConstant(value ssa.Value) bool {
	constant, ok := value.(*ssa.Const)
	return ok && constant.IsNil()
}

// singlePhiSource returns the one value that reaches value through phis, or
// nil when several different values do.
func singlePhiSource(value ssa.Value) ssa.Value {
	var source ssa.Value
	seen := make(map[ssa.Value]struct{})
	failed := false
	var visit func(ssa.Value)
	visit = func(current ssa.Value) {
		if _, done := seen[current]; done || failed {
			return
		}
		seen[current] = struct{}{}
		if phi, ok := current.(*ssa.Phi); ok {
			for _, edge := range phi.Edges {
				visit(edge)
			}
			return
		}
		if source != nil && source != current {
			failed = true
			return
		}
		source = current
	}
	visit(value)
	if failed {
		return nil
	}
	return source
}

// typedResultReason explains a comparison against result index of call when
// the callee's summary proves the interface is never nil but its stored value
// may be.
func typedResultReason(ctx *SSAContext, call *ssa.Call, index int, test bool) string {
	if test {
		return ""
	}
	callee := call.Common().StaticCallee()
	if callee == nil {
		return ""
	}
	object, _ := callee.Object().(*types.Func)
	if object == nil {
		return ""
	}
	summary, found := ctx.Typedness(object)
	if !found || summary.Trivial || index >= len(summary.Results) {
		return ""
	}
	result := summary.Results[index]
	if result.Outer != NilnessNever ||
		result.Inner != NilnessMaybe && result.Inner != NilnessAlways {
		return ""
	}
	return fmt.Sprintf(
		"%s never returns a nil interface, only a typed value that may be nil",
		object.Name(),
	)
}
