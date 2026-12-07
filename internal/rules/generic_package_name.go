package rules

import (
	"fmt"
	"go/ast"
	"slices"
)

const genericPackageNameID = "generic-package-name"

// defaultGenericPackageNames lists the names the Uber and Google style
// guides and Code Review Comments call out as saying nothing.
var defaultGenericPackageNames = []string{
	"base",
	"common",
	"helper",
	"helpers",
	"lib",
	"misc",
	"shared",
	"util",
	"utilities",
	"utility",
	"utils",
}

type genericPackageNameRule struct{}

// NewGenericPackageNameRule constructs the restriction rule for package
// names such as util and common.
func NewGenericPackageNameRule() Rule {
	return genericPackageNameRule{}
}

func (genericPackageNameRule) Metadata() Metadata {
	names := StringsOption(slices.Clone(defaultGenericPackageNames))
	return Metadata{
		ID: genericPackageNameID,
		Summary: "detects packages with names such as util, common or helpers that say nothing about their contents",
		Documentation: "A package name is part of every use of its exported names, so util.Parse tells the reader nothing that parse or a package named for its subject would not. Code Review Comments, the Uber style guide and the Google style guide ask for package names that describe what the package provides, and name util, common, shared, helper and lib as names to avoid; such packages also tend to collect unrelated code and many importers. This restriction rule reports the package clause of a package whose name is one of names, once per package, in its first file that is neither a test nor generated. Names that only contain such a word, such as httputil, are not reported.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle},
		Options: []OptionMetadata{
			{
				Name: "names",
				Summary: "package names that are reported",
				Kind: OptionStrings,
				Default: &names,
			},
		},
		KnownLimitations: []string{
			"Only the exact names are matched; a name that contains one as a part, such as httputil or commonpb, is not reported.",
			"A package made only of test files is not reported.",
			"No fix is offered because renaming a package changes every import of it.",
		},
		Examples: []Example{
			{
				Title: "Name the package for what it provides",
				Incorrect: "package util\n\nfunc ParseDuration(text string) (time.Duration, error)",
				Correct: "package durations\n\nfunc Parse(text string) (time.Duration, error)",
			},
		},
	}
}

func (genericPackageNameRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Syntax() == nil {
		return nil, fmt.Errorf(
			"%s requires a file and package syntax",
			genericPackageNameID,
		)
	}
	names, _ := ctx.StringsOption("names")
	if ctx.fileIsTest(file) || !slices.Contains(names, file.Name.Name) {
		return nil, nil
	}
	if syntax := ctx.PackageSyntax(); syntax.Len() > 0 {
		for index := range syntax.Len() {
			candidate := syntax.At(index)
			if !ctx.fileIsTest(candidate) && !ast.IsGenerated(candidate) {
				if candidate != file {
					return nil, nil
				}
				break
			}
		}
	}
	range_, err := ctx.PositionRange(file.Package, file.Name.End())
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: genericPackageNameID,
			Message: fmt.Sprintf(
				"package name %s says nothing about what the package provides",
				file.Name.Name,
			),
			Range: range_,
			Help: "name the package after what it provides, and move unrelated code into packages of their own",
		},
	}, nil
}
