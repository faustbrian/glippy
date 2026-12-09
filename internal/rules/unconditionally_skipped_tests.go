package rules

import (
	"fmt"
	"go/ast"
)

const unconditionallySkippedTestID = "unconditionally-skipped-test"

type unconditionallySkippedTestRule struct{}

// NewUnconditionallySkippedTestRule constructs the restriction rule for
// tests that skip before doing anything.
func NewUnconditionallySkippedTestRule() Rule {
	return unconditionallySkippedTestRule{}
}

func (unconditionallySkippedTestRule) Metadata() Metadata {
	return Metadata{
		ID: unconditionallySkippedTestID,
		Summary: "detects tests that always skip",
		Documentation: "A test whose first statement, after any t.Parallel call, is t.Skip, t.Skipf or t.SkipNow never runs its body. go test reports it as skipped only with -v, so a test quarantined while it was flaky or unfinished is easily forgotten and the code it covered goes untested. Delete the test, fix it, or skip it only under the condition that makes it unable to run, such as a missing service. A deliberate quarantine can stay with a suppression that says why and until when.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"Only Test functions in _test.go files are checked, not subtests, benchmarks or fuzz targets, and only a skip that is the first statement after t.Parallel calls; a skip behind a constant condition or after other statements is not reported.",
			"No fix is offered, because whether to delete, fix or keep the test is a test decision.",
		},
		Examples: []Example{
			{
				Title: "Skip only when the test cannot run",
				Incorrect: "func TestUpload(t *testing.T) {\n\tt.Skip(\"flaky\")\n\tupload(t)\n}",
				Correct: "func TestUpload(t *testing.T) {\n\tif os.Getenv(\"STORAGE_URL\") == \"\" {\n\t\tt.Skip(\"STORAGE_URL is not set\")\n\t}\n\tupload(t)\n}",
			},
		},
	}
}

func (unconditionallySkippedTestRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	declaration, _ := node.(*ast.FuncDecl)
	if declaration == nil ||
		ctx == nil ||
		ctx.Info() == nil ||
		ctx.File() == nil ||
		ctx.PackageSyntax() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration, type information and package syntax",
			unconditionallySkippedTestID,
		)
	}
	if !testFunction(ctx, declaration) {
		return nil, nil
	}
	skip := unconditionalSkip(ctx.Info(), declaration.Body)
	if skip == nil {
		return nil, nil
	}
	range_, err := ctx.Range(skip)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: unconditionallySkippedTestID,
			Message: declaration.Name.Name +
				" always skips: its first statement is a skip, so the test never runs",
			Range: range_,
			Help: "fix or delete the test, or skip only under the condition that keeps it from running",
		},
	}, nil
}
