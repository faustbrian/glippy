package rules

import (
	"fmt"
	"go/ast"
	"strconv"
)

type duplicateImportRule struct{}

// NewDuplicateImportRule constructs the restriction rule for a file that
// imports one package under more than one name.
func NewDuplicateImportRule() Rule {
	return duplicateImportRule{}
}

func (duplicateImportRule) Metadata() Metadata {
	return Metadata{
		ID: "duplicate-import",
		Summary: "detects a package imported more than once in one file",
		Documentation: "Go accepts the same import path more than once in a file as long as each import has a different name, but this is rarely meant. It usually comes from a refactor or a tool that added a second import, and a reader then has to work out that two names refer to one package. This restriction rule reports the first import of a path that a file imports again under another name. A blank import next to a named one is allowed, so a package used both for its side effects and for its API keeps the blank import that guards the side effects. Staticcheck reports the same convention as ST1019.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Import paths are compared after unquoting, so \"fmt\" and `fmt` count as the same package, where Staticcheck compares the quoted text.",
			"Blank imports are ignored, and unsafe is never reported because cgo-generated code imports it a second time, as in Staticcheck.",
			"Imports are compared per file, so the same package imported under different names in two files of a package is not reported.",
			"A deliberate second name, such as one kept during a staged rename, needs a reasoned suppression.",
			"Generated files are excluded.",
			"No fix is offered because removing an import means renaming its uses.",
		},
		Examples: []Example{
			{
				Title: "Import each package once",
				Incorrect: "import (\n\t\"fmt\"\n\tformat \"fmt\"\n)",
				Correct: "import \"fmt\"",
			},
		},
	}
}

func (duplicateImportRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil {
		return nil, fmt.Errorf("duplicate-import requires a file")
	}
	first := make(map[string]*ast.ImportSpec, len(file.Imports))
	count := make(map[string]int, len(file.Imports))
	order := make([]string, 0, len(file.Imports))
	for _, spec := range file.Imports {
		if spec.Name != nil && spec.Name.Name == "_" {
			continue
		}
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("duplicate-import: unquote import path: %w", err)
		}
		if count[path] == 0 {
			first[path] = spec
			order = append(order, path)
		}
		count[path]++
	}
	findings := make([]Finding, 0)
	for _, path := range order {
		if count[path] < 2 || path == "unsafe" {
			continue
		}
		range_, err := ctx.Range(first[path])
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "duplicate-import",
				Message: fmt.Sprintf(
					"package %s is being imported more than once",
					strconv.Quote(path),
				),
				Range: range_,
				Help: "keep one import of the package and use its name everywhere",
			},
		)
	}
	return findings, nil
}
