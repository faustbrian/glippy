package rules

import (
	"fmt"
	"go/ast"
	"path/filepath"
	"strconv"
	"strings"
)

type blankImportInLibraryRule struct{}

// NewBlankImportInLibraryRule constructs the restriction rule for blank
// imports outside package main and tests.
func NewBlankImportInLibraryRule() Rule {
	return blankImportInLibraryRule{}
}

func (blankImportInLibraryRule) Metadata() Metadata {
	return Metadata{
		ID: "blank-import-in-library",
		Summary: "forbids blank imports outside package main and tests",
		Documentation: "A blank import exists only for the imported package's side effects, such as registering a database driver, image decoder, or codec. When a library package does it, every program that imports the library inherits that registration whether it wants it or not, and the dependency is invisible at the call site. Go Code Review Comments and the Google Go Style Guide keep blank imports in package main and in tests, so the program decides which side effects it links in. This restriction rule reports the remaining blank imports.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Package main and files whose base name ends in _test.go are allowed, as the guidance permits.",
			"The blank imports of embed, which //go:embed directives require, and unsafe, which //go:linkname directives require, are always allowed; neither package has side effects.",
			"Build constraints are not evaluated, so a tool-pin file such as one guarded by //go:build tools is reported; Go 1.24 and later record tool dependencies with the go.mod tool directive instead.",
			"A library that deliberately owns a registration, such as a driver adapter package, needs a reasoned suppression.",
			"No fix is offered because moving a registration to package main changes every program that relies on it.",
		},
		Examples: []Example{
			{
				Title: "Register the driver in package main",
				Incorrect: "package store\n\nimport _ \"github.com/lib/pq\"",
				Correct: "package main\n\nimport _ \"github.com/lib/pq\"",
			},
		},
	}
}

func (blankImportInLibraryRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf("blank-import-in-library requires a source file")
	}
	file, ok := node.(*ast.File)
	if !ok {
		return nil, fmt.Errorf("blank-import-in-library requires a file")
	}
	findings := make([]Finding, 0)
	if file.Name == nil ||
		file.Name.Name == "main" ||
		strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go") {
		return findings, nil
	}
	for _, spec := range file.Imports {
		if spec.Name == nil || spec.Name.Name != "_" || spec.Path == nil {
			continue
		}
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, fmt.Errorf(
				"blank-import-in-library: unquote import path: %w",
				err,
			)
		}
		// embed and unsafe have no side effects; //go:embed and
		// //go:linkname need their blank imports in the file that uses them.
		if path == "embed" || path == "unsafe" {
			continue
		}
		range_, err := ctx.Range(spec)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "blank-import-in-library",
				Message: fmt.Sprintf(
					"library package %s blank-imports %s for its side effects",
					file.Name.Name,
					strconv.Quote(path),
				),
				Range: range_,
				Help: "move the blank import to package main or a test, or suppress it with the reason this package must own the registration",
			},
		)
	}
	return findings, nil
}
