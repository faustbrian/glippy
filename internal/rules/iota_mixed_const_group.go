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
		Documentation: "A const group that counts with iota reads as a sequence, but a constant in it with an explicit value that does not use iota breaks the sequence. Every constant after it without a value repeats that explicit value instead of counting: in const ( A = iota; B = 5; C ), C is 5, not 6. One placed before the counted constants shifts them, since iota counts every specification of the group. Even when neither happens, the explicit value hides among the counted ones. The rule is adapted from golangci-lint's iotamixing check. In a const group in which some constant's value uses the predeclared iota, anywhere in its expression, it reports each constant whose value does not use iota, at its name. A value built only from other constants of the group with operators, conversions and literals, such as a mask of counted flags, an alias or a count sentinel, belongs to the sequence and is not reported unless a constant after it repeats it or it comes before the first counted constant. Unlike iotamixing, it accepts expressions such as 1 << iota as counting, reports each constant rather than the group, and exempts such derived values.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeGenDecl},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"A value that names a constant of the group and adds a literal, such as FlagA + 100, counts as derived from the group and is not reported unless a constant after it repeats it or it comes before the first counted constant.",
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
	if declaration.Tok != token.CONST {
		return nil, nil
	}
	info := ctx.Info()
	firstCounted := -1
	members := make(map[types.Object]bool)
	for index, spec := range declaration.Specs {
		value := spec.(*ast.ValueSpec)
		for _, name := range value.Names {
			members[info.Defs[name]] = true
		}
		for _, expression := range value.Values {
			if firstCounted < 0 && usesIota(info, expression) {
				firstCounted = index
			}
		}
	}
	findings := make([]Finding, 0)
	if firstCounted < 0 {
		return findings, nil
	}
	for index, spec := range declaration.Specs {
		value := spec.(*ast.ValueSpec)
		// A constant after a value-less specification repeats this one.
		repeated := index + 1 < len(declaration.Specs) &&
			len(declaration.Specs[index + 1].(*ast.ValueSpec).Values) == 0
		for position, expression := range value.Values {
			// A derived value before the first counted one still shifts
			// the count.
			if usesIota(info, expression) ||
				!repeated &&
					index >= firstCounted &&
					derivedFromMembers(info, expression, members) {
				continue
			}
			name := value.Names[position]
			range_, err := ctx.Range(name)
			if err != nil {
				return nil, err
			}
			message := name.Name +
				" has an explicit value in a const group that counts with iota"
			switch {
			case repeated:
				message += ", so the constants after it repeat that value instead of counting"
			case index < firstCounted:
				message += ", and iota counts it, so the counted constants are shifted by one per constant before them"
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
	}
	return findings, nil
}

// derivedFromMembers reports whether a value is built from other constants
// of its group, with operators, conversions and literals, such as a mask of
// counted flags, an alias of a counted value or a count sentinel.
func derivedFromMembers(info *types.Info, value ast.Expr, members map[types.Object]bool) bool {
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
	return named && !foreign
}

// usesIota reports whether a constant value uses the predeclared iota.
func usesIota(info *types.Info, value ast.Expr) bool {
	found := false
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
	return found
}
