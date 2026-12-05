package fix

import (
	"fmt"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/rules"
)

// SelectionOptions identifies the independently authorized fix classes.
type SelectionOptions struct {
	AllowSafe bool
	AllowSuggestion bool
	AllowUnsafe bool
}

// SelectSafe chooses the only safe named fix offered by each diagnostic.
func SelectSafe(diagnostics []rules.Diagnostic) ([]Selection, []Rejection) {
	return Select(diagnostics, SelectionOptions{AllowSafe: true})
}

// Select chooses the only authorized named fix offered by each diagnostic. A
// diagnostic that offers several authorized fixes is ambiguous: none of them
// is selected, and each is returned as an ambiguous rejection.
func Select(diagnostics []rules.Diagnostic, options SelectionOptions) ([]Selection, []Rejection) {
	selections := make([]Selection, 0, len(diagnostics))
	rejections := make([]Rejection, 0)
	for _, diagnostic := range diagnostics {
		authorizedNames := make([]string, 0, 1)
		for _, offered := range diagnostic.Fixes {
			if safetyAuthorized(offered.Safety, options) {
				authorizedNames = append(authorizedNames, offered.Name)
			}
		}
		switch len(authorizedNames) {
		case 0:
			continue
		case 1:
			selections = append(
				selections,
				Selection{Diagnostic: diagnostic, FixName: authorizedNames[0]},
			)
		default:
			slices.Sort(authorizedNames)
			message := fmt.Sprintf(
				"the diagnostic offers several enabled fixes (%s), so none is applied; apply one by hand or through an editor code action",
				strings.Join(authorizedNames, ", "),
			)
			for _, name := range authorizedNames {
				rejections = append(
					rejections,
					Rejection{
						RuleID: diagnostic.RuleID,
						FixName: name,
						Range: diagnostic.Range,
						Reason: RejectionAmbiguous,
						Message: message,
					},
				)
			}
		}
	}
	return selections, rejections
}

func safetyAuthorized(safety rules.FixSafety, options SelectionOptions) bool {
	switch safety {
	case rules.FixSafe:
		return options.AllowSafe
	case rules.FixSuggestion:
		return options.AllowSuggestion
	case rules.FixUnsafe:
		return options.AllowUnsafe
	default:
		return false
	}
}
