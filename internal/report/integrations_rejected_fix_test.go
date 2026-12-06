package report

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	fixengine "github.com/faustbrian/glippy/internal/fix"
	"github.com/faustbrian/glippy/internal/source"
)

func rejectedFixIntegrationInput(t *testing.T) (IntegrationInput, *source.File) {
	t.Helper()

	original := "package sample\nfunc run(){target(); other()}\n"
	file, err := source.Load("/project/source.go", []byte(original))
	if err != nil {
		t.Fatal(err)
	}
	fixed, err := source.Load(
		"/project/source.go",
		[]byte("package sample\n\nfunc run() { target(); other() }\n"),
	)
	if err != nil {
		t.Fatal(err)
	}
	target := strings.Index(original, "target")
	other := strings.Index(original, "other")
	return IntegrationInput{
		Files: []LintTextInput{
			{
				File: fixed,
				Result: analysis.Result{Path: fixed.Path(), Digest: fixed.Digest()},
			},
		},
		Fixes: []LintFixTextInput{
			{
				File: file,
				Outcome: LintFixOutcome{
					Path: file.Path(),
					SourceDigest: file.Digest(),
					Status: LintFileConflict,
					Rejected: []fixengine.Rejection{
						{
							RuleID: "second-rule",
							FixName: "rewrite",
							Range: source.Range{
								Start: other,
								End: other + len("other"),
							},
							Reason: fixengine.RejectionAmbiguous,
							Message: "diagnostic offers several enabled fixes",
						},
						{
							RuleID: "call-rule",
							FixName: "rewrite",
							Range: source.Range{
								Start: target,
								End: target + len("target"),
							},
							Reason: fixengine.RejectionConflict,
							Message: "selected fix conflicts with another edit",
						},
					},
				},
			},
		},
	}, file
}

func TestRenderGitHubReportsRejectedFixesAtTheirOriginalPositions(t *testing.T) {
	t.Parallel()

	input, _ := rejectedFixIntegrationInput(t)
	output, err := RenderGitHub(input)
	if err != nil {
		t.Fatal(err)
	}
	want := "::warning file=/project/source.go,line=2,col=12,endLine=2,endColumn=18,title=fix%3Aconflict::rejected call-rule/rewrite fix: selected fix conflicts with another edit\n" +
		"::warning file=/project/source.go,line=2,col=22,endLine=2,endColumn=27,title=fix%3Aambiguous::rejected second-rule/rewrite fix: diagnostic offers several enabled fixes\n"
	if string(output) != want {
		t.Fatalf("RenderGitHub() =\n%s\nwant:\n%s", output, want)
	}
}

func TestRenderSARIFReportsRejectedFixesAsResults(t *testing.T) {
	t.Parallel()

	input, _ := rejectedFixIntegrationInput(t)
	output, err := RenderSARIF(input)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Runs []struct {
			Tool struct {
				Driver struct {
					Rules []struct {
						ID string `json:"id"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Results []sarifResult `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(output, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Runs) != 1 || len(decoded.Runs[0].Results) != 2 {
		t.Fatalf("RenderSARIF() = %s", output)
	}
	rules := decoded.Runs[0].Tool.Driver.Rules
	if len(rules) != 2 || rules[0].ID != "fix:ambiguous" || rules[1].ID != "fix:conflict" {
		t.Fatalf("RenderSARIF() rules = %#v", rules)
	}
	first := decoded.Runs[0].Results[0]
	if first.RuleID != "fix:conflict" ||
		first.Level != "warning" ||
		first.Message.Text !=
			"rejected call-rule/rewrite fix: selected fix conflicts with another edit" ||
		len(first.Locations) != 1 ||
		first.Locations[0].PhysicalLocation.Region == nil ||
		first.Locations[0].PhysicalLocation.Region.StartLine != 2 ||
		first.Locations[0].PhysicalLocation.Region.StartColumn != 12 {
		t.Fatalf("RenderSARIF() first result = %#v", first)
	}
}

func TestIntegrationRejectsMismatchedRejectedFixInputs(t *testing.T) {
	t.Parallel()

	tests := map[string]func(
		*IntegrationInput,
		*source.File,
	){
		"missing source": func(input *IntegrationInput, _ *source.File) {
			input.Fixes[0].File = nil
		},
		"path mismatch": func(input *IntegrationInput, _ *source.File) {
			input.Fixes[0].Outcome.Path = "/project/other.go"
		},
		"digest mismatch": func(input *IntegrationInput, _ *source.File) {
			input.Fixes[0].Outcome.SourceDigest = source.Digest{}
		},
		"invalid range": func(input *IntegrationInput, _ *source.File) {
			input.Fixes[0].Outcome.Rejected[0].Range = source.Range{Start: 5, End: 1}
		},
	}
	for name, mutate := range tests {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				input, file := rejectedFixIntegrationInput(t)
				mutate(&input, file)
				if _, err := RenderGitHub(input); err == nil {
					t.Fatal("RenderGitHub() error = nil")
				}
				if _, err := RenderSARIF(input); err == nil {
					t.Fatal("RenderSARIF() error = nil")
				}
			},
		)
	}
}

func TestRenderGitHubOrdersRejectedFixesByPath(t *testing.T) {
	t.Parallel()

	input, _ := rejectedFixIntegrationInput(t)
	earlier, err := source.Load("/project/a.go", []byte("package sample\nfunc a(){call()}\n"))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index("package sample\nfunc a(){call()}\n", "call")
	input.Fixes = append(
		input.Fixes,
		LintFixTextInput{
			File: earlier,
			Outcome: LintFixOutcome{
				Path: earlier.Path(),
				SourceDigest: earlier.Digest(),
				Rejected: []fixengine.Rejection{
					{
						RuleID: "call-rule",
						FixName: "rewrite",
						Range: source.Range{
							Start: start,
							End: start + len("call"),
						},
						Reason: fixengine.RejectionValidation,
						Message: "fixed source does not parse",
					},
				},
			},
		},
	)
	output, err := RenderGitHub(input)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(output), "\n"), "\n")
	if len(lines) != 3 ||
		!strings.HasPrefix(lines[0], "::warning file=/project/a.go,") ||
		!strings.Contains(lines[0], "title=fix%3Avalidation::") {
		t.Fatalf("RenderGitHub() =\n%s", output)
	}
}
