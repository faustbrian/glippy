package rules

import (
	"fmt"
	"go/ast"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// defaultDotImportAllowList is Staticcheck's default dot_import_whitelist.
var defaultDotImportAllowList = []string{
	"simd/archsimd",
	"github.com/mmcloughlin/avo/build",
	"github.com/mmcloughlin/avo/operand",
	"github.com/mmcloughlin/avo/reg",
}

type dotImportRule struct{}

// NewDotImportRule constructs the restriction rule for dot imports outside
// test files.
func NewDotImportRule() Rule {
	return dotImportRule{}
}

func (dotImportRule) Metadata() Metadata {
	allowedDefault := StringsOption(slices.Clone(defaultDotImportAllowList))
	return Metadata{
		ID: "dot-import",
		Summary: "detects dot imports outside test files",
		Documentation: "A dot import puts every exported name of a package into the file's scope, so a reader cannot tell whether Quux is declared in this package or in an imported one. Go Code Review Comments allows import . only in a test that cannot be part of the package under test because of an import cycle. This restriction rule reports dot imports in non-test files, except for the packages in allowed-imports, whose default matches Staticcheck's dot_import_whitelist. Staticcheck reports the same convention as ST1001.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle},
		Options: []OptionMetadata{
			{
				Name: "allowed-imports",
				Summary: "import paths that may be dot-imported, like Staticcheck's dot_import_whitelist",
				Kind: OptionStrings,
				Default: &allowedDefault,
			},
		},
		KnownLimitations: []string{
			"Every file whose name ends in _test.go is skipped, including internal tests, as in Staticcheck.",
			"allowed-imports lists exact import paths; the default allows simd/archsimd and the avo build, operand and reg packages, as Staticcheck does.",
			"Generated files are excluded.",
			"No fix is offered because qualifying the imported names means finding every use.",
		},
		Examples: []Example{
			{
				Title: "Import the package under its name",
				Incorrect: "import . \"strings\"\n\nvar parts = Split(line, \",\")",
				Correct: "import \"strings\"\n\nvar parts = strings.Split(line, \",\")",
			},
		},
	}
}

func (dotImportRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf("dot-import requires a file and a source context")
	}
	if strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go") {
		return nil, nil
	}
	allowed, found := ctx.StringsOption("allowed-imports")
	if !found {
		return nil, fmt.Errorf("dot-import requires the allowed-imports option")
	}
	findings := make([]Finding, 0)
	for _, spec := range file.Imports {
		if spec.Name == nil || spec.Name.Name != "." {
			continue
		}
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("dot-import: unquote import path: %w", err)
		}
		if slices.Contains(allowed, path) {
			continue
		}
		range_, err := ctx.Range(spec)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "dot-import",
				Message: "should not use dot imports",
				Range: range_,
				Help: fmt.Sprintf(
					"import %s under its name and qualify its identifiers",
					strconv.Quote(path),
				),
			},
		)
	}
	return findings, nil
}
