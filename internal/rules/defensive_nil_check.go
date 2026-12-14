package rules

import "slices"

type defensiveNilCheckRule struct{}

// NewDefensiveNilCheckRule constructs the restriction rule for nil checks
// that a standard library nil-error model helps decide.
func NewDefensiveNilCheckRule() Rule {
	return defensiveNilCheckRule{}
}

func (defensiveNilCheckRule) Metadata() Metadata {
	return Metadata{
		ID: "defensive-nil-check",
		Summary: "detects nil checks of standard library results that the library's nil-error contract already decides",
		Documentation: "Standard library functions such as url.Parse and http.Client.Do return a non-nil value whenever their error is nil, and os.Open returns a nil file with every error. Glippy records those relations as library models, so a check such as `u, err := url.Parse(s); if err != nil || u == nil` compares a value whose nilness is already known. The check is correct but defensive, guarding against a contract change the library will not make, so the condition is reported here, in the opt-in restriction preset, rather than by nilness. A comparison that analyzed source or a configured nil_error contract decides on its own stays with nilness, as does every dereference. A local helper that returns a modeled call's results, such as a parse helper whose body is `return url.Parse(s)`, passes the model on, so a check of its value is reported here too.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Only impossible and tautological nil comparisons are reported, with the nilness rule's exceptions: a comparison that a testing failure or skip guards in a test file is not reported, nor is code the analysis proves unreachable.",
			"A helper relation counts as modeled when any return it summarizes rests on a model, even when other returns prove the same state in source.",
		},
		Examples: []Example{
			{
				Title: "Nil check of a url.Parse result",
				Incorrect: "u, err := url.Parse(raw)\nif err != nil || u == nil {\n\treturn err\n}",
				Correct: "u, err := url.Parse(raw)\nif err != nil {\n\treturn err\n}",
			},
		},
	}
}

func (defensiveNilCheckRule) RunSSA(ctx *SSAContext) ([]Finding, error) {
	findings, modeled, err := nilnessFindings(ctx)
	if err != nil {
		return nil, err
	}
	findings = slices.DeleteFunc(
		findings,
		func(finding Finding) bool {
			_, found := modeled[nilnessFindingIdentity(finding)]
			return !found
		},
	)
	for index := range findings {
		findings[index].Help = "run `glippy explain defensive-nil-check` for the rule contract and limitations"
	}
	return findings, nil
}
