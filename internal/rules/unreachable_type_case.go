package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type unreachableTypeCaseRule struct{}

// NewUnreachableTypeCaseRule constructs the rule for type switch cases that
// an earlier interface case always matches first.
func NewUnreachableTypeCaseRule() Rule {
	return unreachableTypeCaseRule{}
}

func (unreachableTypeCaseRule) Metadata() Metadata {
	return Metadata{
		ID: "unreachable-type-case",
		Summary: "detects type switch cases that an earlier interface case always matches first",
		Documentation: "A type switch tries its cases in source order. When an earlier case names an interface that a later case's type implements, every value of the later type matches the earlier case, so the later case never runs. case io.Reader before case *os.File, or before case io.ReadCloser, is the usual form; two interfaces with the same methods, such as two named error types, are another. Put the more specific case first. Staticcheck reports the same mistake as SA4020.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeTypeSwitchStmt},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"A case is reported once for each earlier case that always matches first, as in Staticcheck.",
			"A case listing several types is reported when an earlier case matches any one of them first, even if another of its types can still reach it, as in Staticcheck.",
			"An earlier case whose type is a type parameter is never treated as matching first, because its type is unknown until instantiation.",
		},
		Examples: []Example{
			{
				Title: "Put the specific case first",
				Incorrect: "switch v := value.(type) {\ncase io.Reader:\n\tread(v)\ncase *os.File:\n\tstat(v)\n}",
				Correct: "switch v := value.(type) {\ncase *os.File:\n\tstat(v)\ncase io.Reader:\n\tread(v)\n}",
			},
		},
	}
}

func (unreachableTypeCaseRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	typeSwitch, ok := node.(*ast.TypeSwitchStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"unreachable-type-case requires a type switch and type information",
		)
	}
	type typedClause struct {
		clause *ast.CaseClause
		types []types.Type
	}
	clauses := make([]typedClause, 0, len(typeSwitch.Body.List))
	for _, statement := range typeSwitch.Body.List {
		clause, ok := statement.(*ast.CaseClause)
		if !ok || len(clause.List) == 0 {
			continue
		}
		caseTypes := make([]types.Type, 0, len(clause.List))
		for _, expression := range clause.List {
			if caseType := ctx.Info().TypeOf(expression);
				caseType != nil && caseType != types.Typ[types.UntypedNil] {
				caseTypes = append(caseTypes, caseType)
			}
		}
		clauses = append(clauses, typedClause{clause, caseTypes})
	}
	var findings []Finding
	for index, earlier := range clauses {
		for _, later := range clauses[index + 1:] {
			first, shadowed, found := firstMatchingCaseType(earlier.types, later.types)
			if !found {
				continue
			}
			range_, err := ctx.PositionRange(later.clause.Case, later.clause.Colon + 1)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "unreachable-type-case",
					Message: fmt.Sprintf(
						"unreachable case clause: %s will always match before %s",
						first,
						shadowed,
					),
					Range: range_,
					Help: "move this case before the interface case that matches it, or remove it",
				},
			)
		}
	}
	return findings, nil
}

// firstMatchingCaseType returns the first pair of an earlier interface type
// and a later type that implements it, so the earlier case always matches
// first.
func firstMatchingCaseType(earlier, later []types.Type) (types.Type, types.Type, bool) {
	for _, first := range earlier {
		if _, parameter := types.Unalias(first).(*types.TypeParam); parameter {
			continue
		}
		iface, ok := first.Underlying().(*types.Interface)
		if !ok {
			continue
		}
		for _, shadowed := range later {
			if types.Implements(shadowed, iface) {
				return first, shadowed, true
			}
		}
	}
	return nil, nil, false
}
