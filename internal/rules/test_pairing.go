package rules

import (
	"fmt"
	"go/ast"
	"path"
	"path/filepath"
	"strings"
)

type testPairingRule struct{}

// NewTestPairingRule constructs the restriction rule that requires each source
// file to have a test file of the same name.
func NewTestPairingRule() Rule {
	return testPairingRule{}
}

func (testPairingRule) Metadata() Metadata {
	excludeDefault := StringsOption([]string{})
	return Metadata{
		ID: "test-pairing",
		Summary: "requires each source file with functions to have a test file of the same name",
		Documentation: "A project that keeps each source file's tests in a file of the same name can see untested code by its missing pair. The rule reports a non-test file foo.go that declares a function or method with a body, at the first such function, when the package directory has no foo_test.go in any build configuration. The test file may belong to the package or to its external test package. Files that only declare types, constants, or variables are not reported, and exclude-files lists base-name patterns, in path.Match syntax, of files that need no pair, such as doc.go or *_string.go.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryMaintainability},
		Options: []OptionMetadata{
			{
				Name: "exclude-files",
				Summary: "base-name patterns, in path.Match syntax, of source files that need no test file",
				Kind: OptionStrings,
				Default: &excludeDefault,
			},
		},
		KnownLimitations: []string{
			"The rule reports nothing when the analysis did not load every test variant, which includes editor sessions and any run with an explicit file input, because a file query never loads the external test package. A run that mixes package patterns with a file, such as ./... cmd/main.go, therefore reports nothing for every package; run the package patterns alone to check pairing.",
			"The report sits on the first function with a body, so a changed-code run does not report an unchanged file whose test file was deleted.",
			"Pairing is by file name only; a test file that exists but does not exercise its pair is accepted.",
			"Directories are excluded with a [[lint.overrides]] entry that turns the rule off, not with exclude-files.",
			"An invalid exclude-files pattern fails the analysis when the rule runs, not when configuration loads.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Add the test file of the same name",
				Incorrect: "// parse.go\nfunc Parse(input string) (Value, error) { ... }\n// no parse_test.go",
				Correct: "// parse.go\nfunc Parse(input string) (Value, error) { ... }\n// parse_test.go\nfunc TestParse(t *testing.T) { ... }",
			},
		},
	}
}

func (testPairingRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	tests := ctx.Tests()
	if !tests.Loaded {
		return []PackageFinding{}, nil
	}
	excluded, _ := ctx.StringsOption("exclude-files")
	for _, pattern := range excluded {
		if _, err := path.Match(pattern, ""); err != nil {
			return nil, fmt.Errorf("exclude-files pattern %q: %w", pattern, err)
		}
	}
	present := make(map[string]struct{}, len(tests.Files))
	for _, file := range tests.Files {
		present[file] = struct{}{}
	}
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		filename := file.Source().Path()
		base := filepath.Base(filename)
		if !file.Target() ||
			strings.HasSuffix(base, "_test.go") ||
			matchesAny(excluded, base) {
			continue
		}
		function := firstFunctionWithBody(file.Syntax())
		if function == nil {
			continue
		}
		pair := strings.TrimSuffix(base, ".go") + "_test.go"
		if _, found := present[filepath.Join(filepath.Dir(filename), pair)]; found {
			continue
		}
		range_, err := file.Range(function.Name)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			PackageFinding{
				File: file,
				Finding: Finding{
					MessageKey: "test-pairing",
					Message: fmt.Sprintf("%s has no %s", base, pair),
					Range: range_,
					Help: fmt.Sprintf(
						"add %s beside %s, or list the file in exclude-files",
						pair,
						base,
					),
				},
			},
		)
	}
	return findings, nil
}

// matchesAny reports whether base matches one of the validated patterns.
func matchesAny(patterns []string, base string) bool {
	for _, pattern := range patterns {
		if matched, _ := path.Match(pattern, base); matched {
			return true
		}
	}
	return false
}

func firstFunctionWithBody(file *ast.File) *ast.FuncDecl {
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if ok && function.Body != nil {
			return function
		}
	}
	return nil
}
