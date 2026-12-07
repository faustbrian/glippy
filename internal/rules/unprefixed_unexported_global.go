package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
	"unicode"
	"unicode/utf8"
)

const unprefixedUnexportedGlobalID = "unprefixed-unexported-global"

type unprefixedUnexportedGlobalRule struct{}

// NewUnprefixedUnexportedGlobalRule constructs the restriction rule for
// unexported package-level variables and constants without a _ prefix.
func NewUnprefixedUnexportedGlobalRule() Rule {
	return unprefixedUnexportedGlobalRule{}
}

func (unprefixedUnexportedGlobalRule) Metadata() Metadata {
	return Metadata{
		ID: unprefixedUnexportedGlobalID,
		Summary: "detects unexported package-level variables and constants not prefixed with _",
		Documentation: "Package-level names are visible in every file of the package, so a local variable or parameter can silently take the name of one, and a reader cannot tell from a use which it is. The Uber style guide prefixes unexported package-level variables and constants with _, as in _defaultPort, so a use names its scope, and lets unexported error values use the err prefix instead. The Google style guide asks for no underscores in names, which is why this is an opt-in restriction rule. The rule reports an unexported package-level variable or constant whose name does not start with _, unless the name starts with err followed by an upper-case letter or nothing and its type implements error.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Test files are checked too, because their package-level names share the package scope.",
			"Exported names, the blank identifier, functions and types are not reported, as in the Uber style guide.",
			"identifier-naming allows a leading underscore, so the two rules can be enabled together.",
			"No fix is offered because renaming touches every use in the package.",
		},
		Examples: []Example{
			{
				Title: "Prefix unexported globals with _",
				Incorrect: "const defaultPort = 8080",
				Correct: "const _defaultPort = 8080",
			},
		},
	}
}

func (unprefixedUnexportedGlobalRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a file and type information",
			unprefixedUnexportedGlobalID,
		)
	}
	findings := []Finding{}
	for _, declaration := range file.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok || general.Tok != token.VAR && general.Tok != token.CONST {
			continue
		}
		kind := "variable"
		if general.Tok == token.CONST {
			kind = "constant"
		}
		for _, spec := range general.Specs {
			for _, name := range spec.(*ast.ValueSpec).Names {
				if ast.IsExported(name.Name) ||
					strings.HasPrefix(name.Name, "_") ||
					errorValueName(ctx.Info(), name) {
					continue
				}
				range_, err := ctx.Range(name)
				if err != nil {
					return nil, err
				}
				findings = append(
					findings,
					Finding{
						MessageKey: unprefixedUnexportedGlobalID,
						Message: fmt.Sprintf(
							"unexported package-level %s %s should be prefixed with _, as in _%s",
							kind,
							name.Name,
							name.Name,
						),
						Range: range_,
						Help: "rename it with a leading _ so its uses show it is package-level",
					},
				)
			}
		}
	}
	return findings, nil
}

// errorValueName reports whether name is spelled err or errX and declares a
// value whose type implements error, which the Uber guide exempts.
func errorValueName(info *types.Info, name *ast.Ident) bool {
	rest, found := strings.CutPrefix(name.Name, "err")
	if !found {
		return false
	}
	if next, _ := utf8.DecodeRuneInString(rest); rest != "" && !unicode.IsUpper(next) {
		return false
	}
	object := info.Defs[name]
	return object != nil &&
		types.Implements(
			object.Type(),
			errorInterfaceType().Underlying().(*types.Interface),
		)
}
