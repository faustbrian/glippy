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
		Documentation: "Some standard library results are short on ordinary input: strings.Fields of a blank string and filepath.SplitList of an empty string are empty, strings.Split of a string without the separator has one element, and a regexp.Regexp Find method returns nil when nothing matches. words[len(words)-1] or parts[len(parts)-2] on such a result then panics on input that is merely blank, unseparated or unmatched. The rule reports an index x[len(x)-k] with a constant k of at least 1 on a local slice last set from strings or bytes Fields or FieldsFunc, from strings or bytes Split or SplitAfter when k is at least 2, from filepath.SplitList, or from a regexp.Regexp Find method returning a slice, in a statement whose block encloses the index with no loop, branch or function literal between them, unless the function compares len(x), a conversion of it, or x with nil between that assignment and the index, checks the split or matched input with strings or bytes Contains, Count, Index, HasPrefix, HasSuffix or Cut, a comparison of it or its TrimSpace with \"\", or a regexp.Regexp MatchString or Match between that input's last assignment and the index, or the index is inside a range loop over x.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a plain local variable or parameter set in the same top-level function is followed; a result passed through a field or another function is not.",
			"Any comparison of len(x), a conversion of it, or of x with nil between the assignment and the index counts as a check, whether or not it guards the index; so does any check of the split or matched input after its last assignment, although strings.Contains(s, sep) proves only one separator, so parts[len(parts)-3] after it is not reported either.",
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
