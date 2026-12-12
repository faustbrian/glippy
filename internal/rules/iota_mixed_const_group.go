package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

const iotaMixedConstGroupID = "iota-mixed-const-group"

type iotaMixedConstGroupRule struct{}

// NewIotaMixedConstGroupRule constructs the rule for constants with explicit
// values in a const group that counts with iota.
func NewIotaMixedConstGroupRule() Rule {
	return iotaMixedConstGroupRule{}
}

func (iotaMixedConstGroupRule) Metadata() Metadata {
	return Metadata{
		ID: iotaMixedConstGroupID,
		Summary: "detects constants with explicit values in a const group that counts with iota",
		Documentation: "A const group that counts with iota reads as a sequence, but a constant in it with an explicit value that does not use iota breaks the sequence, and every constant after it without a value repeats that explicit value instead of counting: in const ( A = iota; B = 5; C ), C is 5, not 6. Even when no constant follows, the explicit value hides among the counted ones. This is golangci-lint's iotamixing check. The rule reports, in a parenthesized const group in which some constant's value uses the predeclared iota, each constant specification with a value that does not use iota.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeGenDecl},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"Only parenthesized const groups are checked, since iota restarts in each declaration.",
			"A value built only from other constants of the group, and conversions, such as a mask of counted flags or an alias of a counted value, belongs to the sequence and is not reported.",
			"A specification that names several constants is reported once, at its first name.",
			"No fix is offered, because whether the constant belongs in its own block or should count is a design decision.",
		},
		Examples: []Example{
			{
				Title: "Keep explicit constants out of an iota group",
				Incorrect: "const (\n\tRed = iota\n\tGreen\n\tMaxColors = 8\n)",
				Correct: "const (\n\tRed = iota\n\tGreen\n)\n\nconst MaxColors = 8",
			},
		},
	}
}

func (iotaMixedConstGroupRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, _ := node.(*ast.GenDecl)
	if declaration == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a declaration and type information",
			iotaMixedConstGroupID,
		)
	}
	if declaration.Tok != token.CONST || !declaration.Lparen.IsValid() {
		return nil, nil
	}
	info := ctx.Info()
	counted := false
	for _, spec := range declaration.Specs {
		counted = counted || usesIota(info, spec.(*ast.ValueSpec))
	}
	findings := make([]Finding, 0)
	if !counted {
		return findings, nil
	}
	members := make(map[types.Object]bool)
	for _, spec := range declaration.Specs {
		for _, name := range spec.(*ast.ValueSpec).Names {
			members[info.Defs[name]] = true
		}
	}
	for index, spec := range declaration.Specs {
		value := spec.(*ast.ValueSpec)
		if len(value.Values) == 0 ||
			usesIota(info, value) ||
			derivedFromMembers(info, value, members) {
			continue
		}
		range_, err := ctx.Range(value.Names[0])
		if err != nil {
			return nil, err
		}
		message := fmt.Sprintf(
			"%s has an explicit value in a const group that counts with iota",
			value.Names[0].Name,
		)
		if index + 1 < len(declaration.Specs) &&
			len(declaration.Specs[index + 1].(*ast.ValueSpec).Values) == 0 {
			message += ", so the constants after it repeat that value instead of counting"
		}
		findings = append(
			findings,
			Finding{
				MessageKey: iotaMixedConstGroupID,
				Message: message,
				Range: range_,
				Help: "move the constants with explicit values to their own const block, or derive the value from iota",
			},
		)
	}
	return findings, nil
}

// derivedFromMembers reports whether every value of a specification is
// built from other constants of its group, such as a mask of counted flags
// or an alias of a counted value, which belongs to the sequence.
func derivedFromMembers(info *types.Info, spec *ast.ValueSpec, members map[types.Object]bool) bool {
	for _, value := range spec.Values {
		named, foreign := false, false
		ast.Inspect(
			value,
			func(node ast.Node) bool {
				identifier, _ := node.(*ast.Ident)
				if identifier == nil {
					return true
				}
				switch object := info.Uses[identifier].(type) {
				case *types.Const:
					named = named || members[object]
					foreign = foreign || !members[object]
				case *types.TypeName:
				default:
					foreign = true
				}
				return true
			},
		)
		if !named || foreign {
			return false
		}
	}
	return true
}

// usesIota reports whether a constant specification's values use the
// predeclared iota.
func usesIota(info *types.Info, spec *ast.ValueSpec) bool {
	found := false
	for _, value := range spec.Values {
		ast.Inspect(
			value,
			func(node ast.Node) bool {
				identifier, _ := node.(*ast.Ident)
				if identifier != nil && identifier.Name == "iota" {
					object, _ := info.Uses[identifier].(*types.Const)
					found = found || object != nil && object.Pkg() == nil
				}
				return !found
			},
		)
	}
	return found
}
