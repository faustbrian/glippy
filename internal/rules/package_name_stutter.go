package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"strings"
	"unicode"
	"unicode/utf8"
)

type packageNameStutterRule struct{}

// NewPackageNameStutterRule constructs the rule for exported names that
// repeat their package name, as in parser.ParserCode.
func NewPackageNameStutterRule() Rule {
	return packageNameStutterRule{}
}

func (packageNameStutterRule) Metadata() Metadata {
	constructors := BooleanOption(false)
	return Metadata{
		ID: "package-name-stutter",
		Summary: "detects exported names that repeat the package name, as in pkg.PkgThing",
		Documentation: "Other packages refer to an exported name through its package name, so a name that starts with the package name repeats it at every use: callers write parser.ParserCode where parser.Code says the same. Effective Go and Go Code Review Comments ask names not to stutter, and revive's exported rule reports it. The rule reports an exported package-level function or type whose name starts with the package name, in any letter case, followed by an upper-case letter or an underscore that starts a new word. It is an opt-in restriction rule because such names are often deliberate, such as adapter types named after their backend or product names that contain the package name. With constructors set it also reports a constructor named New followed by the package name, such as widget.NewWidget, which the Google style guide asks to call widget.New; revive does not report it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle},
		Options: []OptionMetadata{
			{
				Name: "constructors",
				Summary: "also report a function named New followed by the package name, such as widget.NewWidget",
				Kind: OptionBoolean,
				Default: &constructors,
			},
		},
		KnownLimitations: []string{
			"With constructors set, only a function named exactly New and the package name, in any letter case, is reported as a constructor; NewWidgetFrom is not.",
			"Only package-level functions and types are checked, as in revive; methods, constants, and variables are not.",
			"Files of package main and _test.go files are not checked, because nothing can import their declarations, as in revive.",
			"A name equal to the package name, such as list.List, is not reported.",
			"No fix is offered because renaming an exported name breaks its callers.",
		},
		Examples: []Example{
			{
				Title: "Drop the package name from the exported name",
				Incorrect: "package parser\n\ntype ParserCode string",
				Correct: "package parser\n\ntype Code string",
			},
		},
	}
}

func (packageNameStutterRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf("package-name-stutter requires a file and source file")
	}
	pkg := file.Name.Name
	if pkg == "main" || isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	constructors, _ := ctx.BooleanOption("constructors")
	findings := make([]Finding, 0)
	report := func(name *ast.Ident, kind string) error {
		remainder, stutters := stutteringName(pkg, name.Name)
		if constructors &&
			kind == "func" &&
			ast.IsExported(name.Name) &&
			strings.EqualFold(name.Name, "New" + pkg) {
			remainder, stutters = "New", true
		}
		if !stutters {
			return nil
		}
		range_, err := ctx.Range(name)
		if err != nil {
			return err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "package-name-stutter",
				Message: fmt.Sprintf(
					"%s name will be used as %s.%s by other packages, and that stutters; consider calling this %s",
					kind,
					pkg,
					name.Name,
					remainder,
				),
				Range: range_,
				Help: fmt.Sprintf("rename %s to %s", name.Name, remainder),
			},
		)
		return nil
	}
	for _, declaration := range file.Decls {
		switch value := declaration.(type) {
		case *ast.FuncDecl:
			if value.Recv == nil {
				if err := report(value.Name, "func"); err != nil {
					return nil, err
				}
			}
		case *ast.GenDecl:
			if value.Tok != token.TYPE {
				continue
			}
			for _, spec := range value.Specs {
				if err := report(spec.(*ast.TypeSpec).Name, "type"); err != nil {
					return nil, err
				}
			}
		}
	}
	return findings, nil
}

// stutteringName reports whether an exported name starts with the package
// name, in any letter case, followed by an upper-case letter or underscore,
// and returns the rest of the name.
func stutteringName(pkg, name string) (string, bool) {
	if !ast.IsExported(name) ||
		len(name) <= len(pkg) ||
		!strings.EqualFold(pkg, name[:len(pkg)]) {
		return "", false
	}
	remainder := name[len(pkg):]
	next, _ := utf8.DecodeRuneInString(remainder)
	return remainder, next == '_' || unicode.IsUpper(next)
}
