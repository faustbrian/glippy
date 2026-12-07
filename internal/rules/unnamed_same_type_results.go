package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strconv"
)

const unnamedSameTypeResultsID = "unnamed-same-type-results"

type unnamedSameTypeResultsRule struct{}

// NewUnnamedSameTypeResultsRule constructs the restriction rule for
// signatures with several unnamed results of the same type.
func NewUnnamedSameTypeResultsRule() Rule {
	return unnamedSameTypeResultsRule{}
}

func (unnamedSameTypeResultsRule) Metadata() Metadata {
	return Metadata{
		ID: unnamedSameTypeResultsID,
		Summary: "detects function signatures with two or more unnamed results of the same type",
		Documentation: "A signature such as func bounds() (int, int) does not say which result is which, so a caller has to read the body or the documentation, and swapping them compiles. Code Review Comments recommends naming results when a function returns two or more parameters of the same type, and gocritic's unnamedResult reports the same shape. This restriction rule reports a signature whose results are unnamed when two or more of them have identical types, once for each such type, with the other results of that type as related locations.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncType},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Every signature is checked, including interface methods, function types and function literals.",
			"Results of the same type are reported even when their order is a well-known convention, such as a pair of byte slices from a split.",
			"An alias counts as the type it denotes.",
			"No fix is offered because the names are the author's choice.",
		},
		Examples: []Example{
			{
				Title: "Name results of the same type",
				Incorrect: "func bounds() (int, int)",
				Correct: "func bounds() (low, high int)",
			},
		},
	}
}

func (unnamedSameTypeResultsRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	signature, ok := node.(*ast.FuncType)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a function type and type information",
			unnamedSameTypeResultsID,
		)
	}
	if signature.Results == nil ||
		len(signature.Results.List) < 2 ||
		len(signature.Results.List[0].Names) != 0 {
		return nil, nil
	}
	results := signature.Results.List
	grouped := make([]bool, len(results))
	findings := make([]Finding, 0)
	for first, result := range results {
		if grouped[first] {
			continue
		}
		type_ := ctx.Info().TypeOf(result.Type)
		group := []int{first}
		for later := first + 1; later < len(results); later++ {
			if types.Identical(type_, ctx.Info().TypeOf(results[later].Type)) {
				group = append(group, later)
				grouped[later] = true
			}
		}
		if len(group) < 2 {
			continue
		}
		ranges := make([]Related, 0, len(group))
		positions := make([]string, 0, len(group))
		for _, index := range group {
			range_, err := ctx.Range(results[index].Type)
			if err != nil {
				return nil, err
			}
			ranges = append(
				ranges,
				Related{
					Range: range_,
					Message: "same type here",
					Label: "same type here",
				},
			)
			positions = append(positions, strconv.Itoa(index + 1))
		}
		findings = append(
			findings,
			Finding{
				MessageKey: unnamedSameTypeResultsID,
				Message: fmt.Sprintf(
					"unnamed results %s have the same type %s",
					joinWords(positions),
					types.TypeString(type_, types.RelativeTo(ctx.Package())),
				),
				Range: ranges[0].Range,
				Related: ranges[1:],
				Help: "name the results so callers can tell them apart",
			},
		)
	}
	return findings, nil
}
