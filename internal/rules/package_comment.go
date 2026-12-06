package rules

import (
	"fmt"
	"go/ast"
	"strings"
)

type packageCommentRule struct{}

// NewPackageCommentRule constructs the restriction rule for packages
// without a package comment and for package comments that do not start with
// "Package name".
func NewPackageCommentRule() Rule {
	return packageCommentRule{}
}

func (packageCommentRule) Metadata() Metadata {
	return Metadata{
		ID: "package-comment",
		Summary: "requires a package comment of the form \"Package name ...\"",
		Documentation: "Go Code Review Comments asks every package other than main to have a package comment, and asks it to start with \"Package\" followed by the package name, so go doc and pkg.go.dev show a sentence that introduces the package. This restriction rule reports a non-test file whose package comment does not start that way, and, when no non-test file of a package has a package comment, every non-test file of the package. Staticcheck reports the same convention as ST1000, which it leaves off by default.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Package main and test files are not checked, and a package comment in a test file does not count, as in Staticcheck.",
			"A package comment in a generated file counts for the package, but generated files themselves are never reported, where Staticcheck also reports a generated file in a package with no package comment.",
			"The character after the package name must not be an ASCII letter or digit, so a malformed comment that continues with a non-ASCII letter is not reported, as in Staticcheck.",
			"Only the files built for the analysed target are seen, so a package comment kept in a file for another platform does not count.",
			"No fix is offered because the comment's wording has to come from the author.",
		},
		Examples: []Example{
			{
				Title: "Start the package comment with the package name",
				Incorrect: "// This package parses tracking codes.\npackage tracking",
				Correct: "// Package tracking parses tracking codes.\npackage tracking",
			},
		},
	}
}

func (packageCommentRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.fileSet == nil {
		return nil, fmt.Errorf("package-comment requires a file and a typed context")
	}
	if file.Name.Name == "main" || ctx.fileIsTest(file) {
		return nil, nil
	}
	if text, documented := packageCommentText(file.Doc); documented {
		prefix := "Package " + file.Name.Name
		if strings.HasPrefix(text, prefix) &&
			(len(text) == len(prefix) || !asciiAlphanumeric(text[len(prefix)])) {
			return nil, nil
		}
		range_, err := ctx.Range(file.Doc)
		if err != nil {
			return nil, err
		}
		return []Finding{
			{
				MessageKey: "package-comment-form",
				Message: fmt.Sprintf(
					"package comment should be of the form %q",
					prefix + "...",
				),
				Range: range_,
				Help: fmt.Sprintf("start the package comment with %q", prefix),
			},
		}, nil
	}
	if packageHasComment(ctx) {
		return nil, nil
	}
	range_, err := ctx.PositionRange(file.Package, file.Name.End())
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "package-comment-missing",
			Message: "at least one file in a package should have a package comment",
			Range: range_,
			Help: fmt.Sprintf(
				"add a comment starting with %q directly above the package clause of one file",
				"Package " + file.Name.Name,
			),
		},
	}, nil
}

// packageHasComment reports whether any non-test file of the package being
// analysed has a package comment. It reads every package file once per
// package; without package syntax it reads only the current file.
func packageHasComment(ctx *TypesContext) bool {
	build := func() any {
		files := []*ast.File{ctx.Syntax()}
		if syntax := ctx.PackageSyntax(); syntax.Len() > 0 {
			files = syntax.files
		}
		for _, file := range files {
			if ctx.fileIsTest(file) {
				continue
			}
			if _, documented := packageCommentText(file.Doc); documented {
				return true
			}
		}
		return false
	}
	if ctx.PackageSyntax() != nil {
		return ctx.PackageSyntax().memoized("package-comment", build).(bool)
	}
	return build().(bool)
}

// fileIsTest reports whether file comes from a _test.go file.
func (c *TypesContext) fileIsTest(file *ast.File) bool {
	return isTestFilePath(c.fileSet.PositionFor(file.Package, false).Filename)
}

// packageCommentText returns the trimmed text of a package comment and
// whether it has any. Spaces are trimmed mainly for /* */ comments.
func packageCommentText(doc *ast.CommentGroup) (string, bool) {
	if doc == nil {
		return "", false
	}
	text := strings.TrimSpace(doc.Text())
	return text, text != ""
}

// asciiAlphanumeric reports whether b is an ASCII letter or digit.
func asciiAlphanumeric(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}
