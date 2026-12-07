package rules

import (
	"fmt"
	"go/ast"
	"strconv"
)

const mathRandV1ImportID = "math-rand-v1-import"

type mathRandV1ImportRule struct{}

// NewMathRandV1ImportRule constructs the restriction rule for imports of the
// original math/rand package.
func NewMathRandV1ImportRule() Rule {
	return mathRandV1ImportRule{}
}

func (mathRandV1ImportRule) Metadata() Metadata {
	return Metadata{
		ID: mathRandV1ImportID,
		Summary: "detects imports of math/rand, which math/rand/v2 replaces",
		Documentation: "Go 1.22 added math/rand/v2, the first v2 package in the standard library. It drops the deprecated global Seed and Read, uses faster generators, renames Intn and its siblings to IntN, and adds the generic N. go-skills' standard library reference asks new code to use it. This restriction rule reports every import of math/rand, in tests too, so a codebase can finish the migration. It is about the API, not security: math-rand-use and math-rand-token report predictable numbers used where they must be unguessable, in either version.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeImportSpec},
		Categories: []Category{CategoryMigration},
		KnownLimitations: []string{
			"Every import is reported, including test files; code that needs the v1 generator's exact sequence for a fixed seed, such as golden test data, needs a reasoned suppression.",
			"testing/quick's Config.Rand takes a math/rand *Rand, so a property test that seeds it cannot move to v2 and needs a reasoned suppression.",
			"No fix is offered because several functions change names and rand.Seed has no replacement.",
		},
		Examples: []Example{
			{
				Title: "Import the v2 package",
				Incorrect: "import \"math/rand\"\n\nn := rand.Intn(10)",
				Correct: "import \"math/rand/v2\"\n\nn := rand.IntN(10)",
			},
		},
	}
}

func (mathRandV1ImportRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	spec, _ := node.(*ast.ImportSpec)
	if spec == nil || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires an import and a source file",
			mathRandV1ImportID,
		)
	}
	path, err := strconv.Unquote(spec.Path.Value)
	if err != nil || path != "math/rand" {
		return nil, err
	}
	range_, err := ctx.Range(spec)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: mathRandV1ImportID,
			Message: "math/rand is the original random API; math/rand/v2 replaces it",
			Range: range_,
			Help: "import math/rand/v2: Intn and its siblings become IntN, and the generator needs no seeding",
		},
	}, nil
}
