package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type uncheckedLastIndexRule struct{}

// NewUncheckedLastIndexRule constructs the rule for x[len(x)-k] without a
// length check.
func NewUncheckedLastIndexRule() Rule {
	return uncheckedLastIndexRule{}
}

func (uncheckedLastIndexRule) Metadata() Metadata {
	return Metadata{
		ID: "unchecked-last-index",
		Summary: "detects x[len(x)-k] on a slice or string whose length nothing checks first",
		Documentation: "items[len(items)-1] panics with index -1 when items is empty, as it is when a query, a carrier response or a filter returns nothing. The rule reports an index x[len(x)-k] with a constant k of at least 1 on a local slice, array pointer or string when nothing in the function compares len(x), a conversion of it, or x with \"\" before it, the index is not inside a range loop over x, and x was not last set by an append of at least one value, a non-empty literal, or strings.Split, which never returns an empty slice.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a plain local variable or parameter is followed, within one top-level function, in source order; a field such as s.items is not reported.",
			"Any comparison of len(x), a conversion of it, or of x with \"\" earlier in the function counts as a check, whether or not it guards the index.",
			"Most reports in existing code index stacks, heaps and buffers that are non-empty by construction, so the rule is in the opt-in restriction preset for code that wants every end index guarded locally.",
			"A length the caller guarantees, for example by documenting a non-empty argument, is not seen, so the index is reported; suppress it with a reason.",
			"No fix is offered, because what an empty input should do is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Check for an empty result",
				Incorrect: "last := rows[len(rows)-1]",
				Correct: "if len(rows) == 0 {\n\treturn ErrNoRows\n}\nlast := rows[len(rows)-1]",
			},
		},
	}
}

func (uncheckedLastIndexRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("unchecked-last-index requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("unchecked-last-index requires a file")
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Body == nil {
			continue
		}
		facts := collectFunctionFacts(info, function.Body)
		var indexes []*ast.IndexExpr
		ast.Inspect(
			function.Body,
			func(node ast.Node) bool {
				if index, _ := node.(*ast.IndexExpr); index != nil {
					indexes = append(indexes, index)
				}
				return true
			},
		)
		for _, index := range indexes {
			operand, _ := ast.Unparen(index.X).(*ast.Ident)
			if operand == nil {
				continue
			}
			variable, _ := info.ObjectOf(operand).(*types.Var)
			if variable == nil ||
				variable.IsField() ||
				!lastIndexOperand(variable.Type()) {
				continue
			}
			offset, _ := ast.Unparen(index.Index).(*ast.BinaryExpr)
			if offset == nil ||
				offset.Op != token.SUB ||
				lengthOf(info, offset.X) != types.Object(variable) {
				continue
			}
			if k, ok := constantInteger(info, offset.Y); !ok || k < 1 {
				continue
			}
			if facts.comparedBefore(facts.lengthComparisons[variable], index.Pos()) ||
				facts.insideRangeOver(variable, index.Pos()) ||
				lastSetNonEmpty(info, facts, variable, index.Pos()) {
				continue
			}
			range_, err := ctx.Range(index)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "unchecked-last-index",
					Message: fmt.Sprintf(
						"%s panics when %s is empty, and nothing checks its length first",
						types.ExprString(index),
						operand.Name,
					),
					Range: range_,
					Help: fmt.Sprintf(
						"check len(%s) before indexing from its end",
						operand.Name,
					),
				},
			)
		}
	}
	return findings, nil
}

// lastIndexOperand reports whether indexing a value of type_ by a negative
// index panics: a slice, a string or a pointer to an array.
func lastIndexOperand(type_ types.Type) bool {
	switch underlying := type_.Underlying().(type) {
	case *types.Slice:
		return true
	case *types.Basic:
		return underlying.Info() & types.IsString != 0
	case *types.Pointer:
		_, isArray := underlying.Elem().Underlying().(*types.Array)
		return isArray
	}
	return false
}

// lastSetNonEmpty reports whether the variable was last set, before
// position, to a value that cannot be empty: an append of at least one
// value, a non-empty composite literal or string constant, or a strings or
// bytes Split or SplitAfter result, which is never empty.
func lastSetNonEmpty(
	info *types.Info,
	facts *functionFacts,
	variable types.Object,
	position token.Pos,
) bool {
	last, found := facts.lastAssignment(variable, position)
	if !found || last.value == nil {
		return false
	}
	value := ast.Unparen(last.value)
	if literal, _ := value.(*ast.CompositeLit); literal != nil {
		return len(literal.Elts) != 0
	}
	if constantValue := info.Types[value].Value; constantValue != nil {
		return constantValue.String() != `""`
	}
	call, _ := value.(*ast.CallExpr)
	if call == nil {
		return false
	}
	if isBuiltinNamed(info, call, "append") {
		return len(call.Args) >= 2 && !call.Ellipsis.IsValid()
	}
	switch splitFunction(info, call) {
	case "strings.Split", "strings.SplitAfter", "bytes.Split", "bytes.SplitAfter":
		return true
	}
	return false
}
