package policyrules

import (
	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/noinit"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/nounsafe"
	"github.com/faustbrian/glippy/internal/rules"
)

// definitions lists the ported rules in rule ID order.
var definitions = []definition{
	{
		rule: noinit.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return noinit.New(
				noinit.Options{AllowedPackages: configured.InitPackages},
			), nil
		},
		policyKeys: []string{"init-packages"},
		owner: "platform-runtime",
		documentation: "Every package init function is reported outside the exact reviewed packages " +
			"listed in init-packages. Move the work into an explicit constructor invoked by the " +
			"composition root.",
		example: rules.Example{
			Title: "Construct explicitly",
			Incorrect: "func init() { register() }",
			Correct: "func NewRegistry() *Registry { return register() }",
		},
		limitations: []string{
			"Only the exact packages in init-packages are exempt; package trees are not.",
			"Any function named init is reported, including a method named init.",
		},
	},
	{
		rule: nounsafe.Rule,
		construct: fresh(nounsafe.Analyzer),
		owner: "platform-security",
		overlaps: "gosec G103 may remain enabled as advisory detail on individual unsafe calls; " +
			"this rule owns the policy prohibition.",
		documentation: "Imports of unsafe and cgo and go:linkname directives are reported. Isolate a " +
			"required bridge behind a narrow, reviewed suppression.",
		example: rules.Example{
			Title: "Use a safe representation API",
			Incorrect: "import \"unsafe\"",
			Correct: "import \"encoding/binary\"",
		},
		limitations: []string{
			"The rule reports the import or directive, not each unsafe operation.",
		},
	},
}
