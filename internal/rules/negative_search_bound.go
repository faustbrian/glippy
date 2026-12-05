package rules

import (
	"go/ast"
)

type negativeSearchBoundRule struct{}

// NewNegativeSearchBoundRule constructs the rule for a strings or bytes
// search result used directly as a slice bound, which panics when the search
// finds nothing.
func NewNegativeSearchBoundRule() Rule {
	return negativeSearchBoundRule{}
}

func (negativeSearchBoundRule) Metadata() Metadata {
	return Metadata{
		ID: "negative-search-bound",
		Summary: "detects a strings or bytes search call used directly as a slice bound, which panics when nothing is found",
		Documentation: "strings.Index and its relatives return -1 when nothing is found, and a slice bound of -1 panics, so s[:strings.Index(s, \":\")] panics on input without the separator, as carrier responses and headers that lack it do. The rule reports a slice bound that is such a call itself, outside test files, unless an earlier strings or bytes Contains, ContainsRune, ContainsAny, ContainsFunc, HasPrefix, HasSuffix, Count or Cut call on the same arguments, or an earlier comparison of the same search call, shows the search succeeds. An Index or LastIndex search for \"\" or nil never returns -1 and is not reported. A result stored in a variable first, a result plus a constant and test files, where a panic only fails the test, are left to the opt-in unchecked-index-bound. strings.Cut and bytes.Cut report whether the separator was found.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: searchBoundLimitations,
		Examples: []Example{
			{
				Title: "Use strings.Cut",
				Incorrect: "name := header[:strings.Index(header, \":\")]",
				Correct: "name, _, found := strings.Cut(header, \":\")\nif !found {\n\treturn ErrMalformedHeader\n}",
			},
		},
	}
}

func (negativeSearchBoundRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSearchBounds(ctx, node, "negative-search-bound", true)
}
