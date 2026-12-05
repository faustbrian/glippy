package rules

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"slices"
	"strings"
)

type duplicateBuildConstraintRule struct{}

// NewDuplicateBuildConstraintRule constructs the rule for legacy // +build
// lines that repeat an earlier line in the same file header.
func NewDuplicateBuildConstraintRule() Rule {
	return duplicateBuildConstraintRule{}
}

func (duplicateBuildConstraintRule) Metadata() Metadata {
	return Metadata{
		ID: "duplicate-build-constraint",
		Summary: "detects legacy // +build lines that repeat an earlier line",
		Documentation: "In a file without a //go:build line, every legacy // +build line in the header must hold for the file to build, and the terms on one line are alternatives, so their order does not matter; with a //go:build line, the // +build lines are stale copies that should agree with it. A line with the same terms as an earlier line adds nothing; it usually comes from a merge or a copy that was meant to state a different constraint. Staticcheck SA4019 reports the same repetition.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategoryMaintainability},
		KnownLimitations: []string{
			"Only // +build line comments before the package clause and its doc comment are compared; the go command ignores +build text in block comments, and a repeated //go:build line is a build error that invalid-build-constraint reports.",
			"Lines are compared as sorted term lists, so // +build linux,amd64 and // +build amd64,linux, or // +build linux linux and // +build linux, count as different, as in Staticcheck.",
			"A line is recognized as the go command recognizes it, with any whitespace around +build and a bare // +build that never builds; Staticcheck recognizes only // +build or //+build followed by a single space, so it misses repeats in the other forms.",
			"Each repeating line is reported once, at that line, rather than once per pair as Staticcheck does.",
			"No fix is offered because the repeated line may have been meant to state a different constraint.",
		},
		Examples: []Example{
			{
				Title: "State each constraint once",
				Incorrect: "// +build linux darwin\n// +build darwin linux\n\npackage sample",
				Correct: "// +build linux darwin\n\npackage sample",
			},
		},
	}
}

func (duplicateBuildConstraintRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf("duplicate-build-constraint requires a source file")
	}
	file, ok := node.(*ast.File)
	if !ok {
		return nil, fmt.Errorf("duplicate-build-constraint requires a file")
	}
	cutoff := file.Package
	if file.Doc != nil {
		cutoff = file.Doc.Pos()
	}
	type constraint struct {
		text string
		terms []string
	}
	seen := make([]constraint, 0)
	findings := make([]Finding, 0)
	for _, group := range file.Comments {
		if group.Pos() >= cutoff {
			break
		}
		for _, comment := range group.List {
			terms, ok := legacyBuildTerms(comment.Text)
			if !ok {
				continue
			}
			index := slices.IndexFunc(
				seen,
				func(earlier constraint) bool {
					return slices.Equal(earlier.terms, terms)
				},
			)
			if index < 0 {
				seen = append(seen, constraint{text: comment.Text, terms: terms})
				continue
			}
			range_, err := ctx.Range(comment)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "duplicate-build-constraint",
					Message: fmt.Sprintf(
						"%s repeats the earlier build constraint %s",
						comment.Text,
						seen[index].text,
					),
					Range: range_,
					Help: "remove the repeated line, or correct it to the constraint it was meant to add",
				},
			)
		}
	}
	return findings, nil
}

// legacyBuildTerms returns the sorted terms of a // +build line comment, as
// the go command recognizes the line.
func legacyBuildTerms(text string) ([]string, bool) {
	if !constraint.IsPlusBuild(text) {
		return nil, false
	}
	body := strings.TrimSpace(strings.TrimPrefix(text, "//"))
	terms := strings.Fields(strings.TrimPrefix(body, "+build"))
	slices.Sort(terms)
	return terms, true
}
