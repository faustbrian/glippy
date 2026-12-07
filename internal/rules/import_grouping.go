package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"regexp"
	"strconv"
	"strings"
)

const importGroupingID = "import-grouping"

// blankLinePattern matches a line break followed by a line holding only
// spaces and tabs.
var blankLinePattern = regexp.MustCompile(`\n[ \t]*\r?\n`)

type importGroupingRule struct{}

// NewImportGroupingRule constructs the restriction rule that keeps standard
// library imports in their own groups, before other imports.
func NewImportGroupingRule() Rule {
	return importGroupingRule{}
}

func (importGroupingRule) Metadata() Metadata {
	none := StringsOption([]string{})
	return Metadata{
		ID: importGroupingID,
		Summary: "detects import groups that mix standard-library and other imports, or put them out of order",
		Documentation: "Code Review Comments, the Uber style guide and goimports separate standard-library imports from the rest with a blank line, and list them first. The Google style guide also separates the project's own packages from third-party ones, so the number of groups is a project choice, and glippy fmt keeps import groups as written. This restriction rule treats imports separated by a blank line, or in different import declarations, as different groups. It reports an import whose class differs from the first import of its group, and a group that comes after a group of a later class: standard-library imports first, then the others. When local-prefixes is set, imports under those paths form a third class that comes last, after third-party imports. A standard-library import is one whose first path element has no dot, as goimports decides.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle},
		Options: []OptionMetadata{
			{
				Name: "local-prefixes",
				Summary: "import path prefixes, such as the module path, whose imports form their own last group",
				Kind: OptionStrings,
				Default: &none,
			},
		},
		KnownLimitations: []string{
			"A group's class is the class of its first import; the imports after it that differ are reported as mixed, not as out of order.",
			"Imports are not checked for order within a group, which gofmt sorts.",
			"Cgo's import \"C\" counts as a standard-library import.",
			"No fix is offered: moving imports between groups also moves their comments, which is left to goimports or the author.",
		},
		Examples: []Example{
			{
				Title: "Put the standard library in its own first group",
				Incorrect: "import (\n\t\"example.com/project/store\"\n\t\"fmt\"\n)",
				Correct: "import (\n\t\"fmt\"\n\n\t\"example.com/project/store\"\n)",
			},
		},
	}
}

// importClass orders the import groups: standard library, then third
// party, then local.
type importClass int

const (
	standardImport importClass = iota
	otherImport
	localImport
)

func (importGroupingRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf("%s requires a file and source context", importGroupingID)
	}
	prefixes, _ := ctx.StringsOption("local-prefixes")
	text := ctx.File().Bytes()
	groups := [][]*ast.ImportSpec{}
	for _, declaration := range file.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok || general.Tok != token.IMPORT || len(general.Specs) == 0 {
			continue
		}
		groups = append(groups, nil)
		for index, spec := range general.Specs {
			current := spec.(*ast.ImportSpec)
			if index > 0 {
				start, _ := ctx.File().PhysicalOffset(
					general.Specs[index - 1].End(),
				)
				end, _ := ctx.File().PhysicalOffset(current.Pos())
				if blankLinePattern.Match(text[start:end]) {
					groups = append(groups, nil)
				}
			}
			groups[len(groups) - 1] = append(groups[len(groups) - 1], current)
		}
	}
	findings := []Finding{}
	var latest *ast.ImportSpec
	for _, group := range groups {
		first := group[0]
		firstClass := classifyImport(first, prefixes)
		if latest != nil && firstClass < classifyImport(latest, prefixes) {
			finding, err := importGroupingFinding(
				ctx,
				"import-group-order",
				fmt.Sprintf(
					"%s import %s comes after a group of %s imports",
					importClassName(firstClass, prefixes),
					first.Path.Value,
					importClassName(classifyImport(latest, prefixes), prefixes),
				),
				first,
				latest,
				"earlier group",
			)
			if err != nil {
				return nil, err
			}
			findings = append(findings, finding)
		}
		if latest == nil || firstClass > classifyImport(latest, prefixes) {
			latest = first
		}
		for _, spec := range group[1:] {
			if classifyImport(spec, prefixes) == firstClass {
				continue
			}
			finding, err := importGroupingFinding(
				ctx,
				"import-group-mixed",
				fmt.Sprintf(
					"import %s is in the same group as the %s import %s",
					spec.Path.Value,
					importClassName(firstClass, prefixes),
					first.Path.Value,
				),
				spec,
				first,
				"group starts here",
			)
			if err != nil {
				return nil, err
			}
			findings = append(findings, finding)
		}
	}
	return findings, nil
}

func importGroupingFinding(
	ctx *Context,
	key, message string,
	reported, related *ast.ImportSpec,
	label string,
) (Finding, error) {
	range_, err := ctx.Range(reported.Path)
	if err != nil {
		return Finding{}, err
	}
	relatedRange, err := ctx.Range(related.Path)
	if err != nil {
		return Finding{}, err
	}
	return Finding{
		MessageKey: key,
		Message: message,
		Range: range_,
		Related: []Related{
			{Range: relatedRange, Message: "the other group's import", Label: label},
		},
		Help: "separate standard-library imports from other imports with a blank line and list them first",
	}, nil
}

// classifyImport returns the class of an import: standard library when its
// first path element has no dot, local when it is under a local prefix.
func classifyImport(spec *ast.ImportSpec, prefixes []string) importClass {
	path, _ := strconv.Unquote(spec.Path.Value)
	for _, prefix := range prefixes {
		prefix = strings.TrimSuffix(prefix, "/")
		if path == prefix || strings.HasPrefix(path, prefix + "/") {
			return localImport
		}
	}
	first, _, _ := strings.Cut(path, "/")
	if !strings.Contains(first, ".") {
		return standardImport
	}
	return otherImport
}

func importClassName(class importClass, prefixes []string) string {
	switch {
	case class == standardImport:
		return "standard-library"
	case class == localImport:
		return "local"
	case len(prefixes) > 0:
		return "third-party"
	}
	return "other"
}
