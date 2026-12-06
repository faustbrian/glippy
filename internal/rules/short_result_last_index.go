package rules

import (
	"go/ast"
)

type shortResultLastIndexRule struct{}

// NewShortResultLastIndexRule constructs the rule for x[len(x)-k] on a
// result that ordinary input leaves shorter than k elements.
func NewShortResultLastIndexRule() Rule {
	return shortResultLastIndexRule{}
}

func (shortResultLastIndexRule) Metadata() Metadata {
	return Metadata{
		ID: "short-result-last-index",
		Summary: "detects x[len(x)-k] on a Fields, Split, SplitList or regexp Find result that can be shorter than k",
		Documentation: "Some standard library results are short on ordinary input: strings.Fields of a blank string and filepath.SplitList of an empty string are empty, strings.Split of a string without the separator has one element, and a regexp.Regexp Find method returns nil when nothing matches. words[len(words)-1] or parts[len(parts)-2] on such a result then panics on input that is merely blank, unseparated or unmatched. The rule reports an index x[len(x)-k] with a constant k of at least 1 on a local slice last set from strings or bytes Fields or FieldsFunc, from strings or bytes Split or SplitAfter when k is at least 2, from filepath.SplitList, or from a regexp.Regexp Find method returning a slice, in a statement whose block encloses the index with no loop, branch or function literal between them, unless the function compares len(x), a conversion of it, or x with nil between that assignment and the index, or, before the index and on the branch where the check holds, with no assignment to the input between the check and the split: for Split or SplitAfter with k of 2, the input is checked with strings or bytes Contains, ContainsRune, HasPrefix, HasSuffix, Cut or an Index-family search for the same separator text; for Split or SplitAfter with any k, strings or bytes Count of the same separator is compared to be at least k-1; for Fields with k of 1, TrimSpace of the input is compared to differ from \"\"; for SplitList with k of 1, the input or its length is compared to be non-empty; for a regexp Find method, MatchString or Match on the same regexp and input holds, and for a FindAll method only with k of 1; or the index is inside a range loop over x.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a plain local variable or parameter set in the same top-level function is followed; a result passed through a field or another function is not.",
			"Any comparison of len(x), a conversion of it, or of x with nil between the assignment and the index counts as a check, whether or not it guards the index.",
			"A check of the input counts only as the condition of an if statement, combined with && or || only where the combination still decides it, when the index is in the branch where the check holds or after an if whose other branch always returns, breaks, continues, panics or exits, or as the only expression of a case in a switch without a tag, when the index is in that case and no fallthrough reaches it; a check stored in a variable first, other than the ok result of Cut, is not seen.",
			"An emptiness check of the input never counts for Split or SplitAfter with k of at least 2, because a non-empty input can lack the separator.",
			"For a regexp FindSubmatch or FindStringSubmatch result, a successful match is taken to give every group the pattern has, without comparing k with the number of groups.",
			"Input the program has validated elsewhere, such as a line already known to hold a word, is not seen, so the index is reported; suppress it with a reason.",
			"Slice bounds such as parts[:len(parts)-1] are not reported.",
			"No fix is offered, because what a short result should do is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Check the number of fields",
				Incorrect: "words := strings.Fields(line)\nlast := words[len(words)-1]",
				Correct: "words := strings.Fields(line)\nif len(words) == 0 {\n\treturn ErrBlankLine\n}\nlast := words[len(words)-1]",
			},
		},
	}
}

func (shortResultLastIndexRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return lastIndexFindings(ctx, node, "short-result-last-index", true)
}
