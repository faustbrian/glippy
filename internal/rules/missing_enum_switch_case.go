package rules

import (
	"fmt"
	"go/ast"

	"github.com/faustbrian/glippy/internal/source"
)

type missingEnumSwitchCaseRule struct{}

// NewMissingEnumSwitchCaseRule constructs the enum switch exhaustiveness
// restriction rule.
func NewMissingEnumSwitchCaseRule() Rule {
	return missingEnumSwitchCaseRule{}
}

func (missingEnumSwitchCaseRule) Metadata() Metadata {
	defaultSignifiesExhaustive := BooleanOption(false)
	explicitExhaustiveSwitch := BooleanOption(false)
	defaultCaseRequired := BooleanOption(false)
	packageScopeOnly := BooleanOption(false)
	return Metadata{
		ID: "missing-enum-switch-case",
		Summary: "detects switch statements that do not name every member of an enum",
		Documentation: "Go has no enum declaration, so a new constant of a defined type silently falls through every switch that predates it. This restriction rule treats a defined integer, float, or string type with constants declared in its own scope as an enum and requires a switch on it to name every member, so adding a member fails each switch that does not handle it. A default clause does not count unless default-signifies-exhaustive is enabled. It follows nishanths/exhaustive v0.13.0 and honors its //exhaustive:ignore, //exhaustive:enforce, //exhaustive:enforce-default-case-required and //exhaustive:ignore-default-case-required directives. Three opt-in modes match the upstream flags of the same names: explicit-exhaustive-switch checks only switches marked //exhaustive:enforce, default-case-required also requires a default clause in every checked switch unless it is marked //exhaustive:ignore-default-case-required, and package-scope-only treats only types declared at package scope as enums.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		ReadsImportSource: true,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategoryMaintainability},
		Options: append(
			append(
				[]OptionMetadata{
					{
						Name: "default-case-required",
						Summary: "require a default clause in every checked switch unless it is marked //exhaustive:ignore-default-case-required",
						Kind: OptionBoolean,
						Default: &defaultCaseRequired,
					},
					{
						Name: "default-signifies-exhaustive",
						Summary: "treat a switch with a default clause as exhaustive",
						Kind: OptionBoolean,
						Default: &defaultSignifiesExhaustive,
					},
					{
						Name: "explicit-exhaustive-switch",
						Summary: "check only switches marked with an //exhaustive:enforce comment",
						Kind: OptionBoolean,
						Default: &explicitExhaustiveSwitch,
					},
				},
				enumIgnoreOptions()...,
			),
			OptionMetadata{
				Name: "package-scope-only",
				Summary: "treat only types declared at package scope as enums, not types declared inside functions",
				Kind: OptionBoolean,
				Default: &packageScopeOnly,
			},
		),
		KnownLimitations: []string{
			"Only constant identifiers and package-qualified constants in case clauses count; literals and calls do not, as upstream.",
			"An //exhaustive:ignore on a type or constant declared in another package counts only as the doc comment of a top-level declaration in a file the build compiles; a trailing, detached or block comment does not, as upstream.",
			"An enum whose package the analyzed package reaches only through another package's export data takes its members from that package's compiled const declarations, so the same members count whichever packages are selected; there, a member whose value needs a variable, a function, a composite type or unsafe is left out unless that export data carries it.",
			"Members declared on one line list by value, then name, rather than by column as upstream, so the order is the same whether the enum's package was type-checked from source or read from export data.",
			"Unexported members are required only for enums declared in the switch's own package.",
			"The three modes apply to this rule only; missing-enum-map-key has no explicit-exhaustive-map or package-scope-only option.",
			"An //exhaustive: directive above a labeled switch attaches to the label, not the switch, so it is not seen, as upstream.",
			"Findings in generated files and packages with type errors are excluded. Declarations in generated files still count, including those of a package made only of generated files.",
		},
		Examples: []Example{
			{
				Title: "Name every member instead of relying on default",
				Incorrect: "switch direction {\ncase North, South:\ndefault:\n}",
				Correct: "switch direction {\ncase North, South:\ncase East, West:\n}",
			},
		},
	}
}

func (missingEnumSwitchCaseRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Syntax() != file {
		return nil, fmt.Errorf("missing-enum-switch-case requires a typed file")
	}
	ignoreTypes, ignoreMembers, err := enumIgnorePatterns(ctx)
	if err != nil {
		return nil, err
	}
	defaultSignifiesExhaustive, _ := ctx.BooleanOption("default-signifies-exhaustive")
	explicitOnly, _ := ctx.BooleanOption("explicit-exhaustive-switch")
	defaultCaseRequired, _ := ctx.BooleanOption("default-case-required")
	packageScopeOnly, _ := ctx.BooleanOption("package-scope-only")
	var findings []Finding
	report := func(node ast.Node, key string, message string) error {
		var range_ source.Range
		var err error
		if statement, isSwitch := node.(*ast.SwitchStmt); isSwitch {
			range_, err = ctx.TokenRange(statement.Switch)
		} else {
			range_, err = ctx.Range(node)
		}
		if err != nil {
			return err
		}
		findings = append(
			findings,
			Finding{MessageKey: key, Message: message, Range: range_},
		)
		return nil
	}
	for _, directiveError := range enumsOfPackage(ctx).errors {
		if directiveError.group.Pos() < file.FileStart ||
			directiveError.group.End() > file.FileEnd {
			continue
		}
		if err := report(directiveError.group, "invalid-directive", directiveError.message);
			err != nil {
			return nil, err
		}
	}
	comments := ast.NewCommentMap(ctx.fileSet, file, file.Comments)
	var walkErr error
	ast.Inspect(
		file,
		func(current ast.Node) bool {
			statement, isSwitch := current.(*ast.SwitchStmt)
			if !isSwitch || walkErr != nil {
				return walkErr == nil
			}
			directives, err := parseEnumDirectives(comments[statement])
			if err != nil {
				walkErr = report(
					statement,
					"invalid-directive",
					invalidEnumDirectiveMessage(err),
				)
			}
			if directives & enumIgnore != 0 ||
				explicitOnly && directives & enumEnforce == 0 ||
				statement.Tag == nil ||
				walkErr != nil {
				return walkErr == nil
			}
			tag := ctx.Info().Types[statement.Tag]
			if !tag.IsValue() {
				return true
			}
			entries, ok := composingEnumTypes(ctx, tag.Type)
			if !ok ||
				len(entries) == 0 ||
				packageScopeOnly && !packageScopeEnums(entries) {
				return true
			}
			checklist := newEnumChecklist(ctx, entries, ignoreTypes, ignoreMembers)
			hasDefault := false
			for _, clause := range statement.Body.List {
				caseClause := clause.(*ast.CaseClause)
				if caseClause.List == nil {
					hasDefault = true
				}
				for _, expression := range caseClause.List {
					if value, ok := enumConstantValue(ctx.Info(), expression);
						ok {
						checklist.found(value)
					}
				}
			}
			switch {
			case !hasDefault &&
				(directives & enumEnforceDefaultRequired != 0 ||
					defaultCaseRequired &&
						directives & enumIgnoreDefaultRequired == 0):
				walkErr = report(
					statement,
					"missing-default-case",
					"missing default case in switch of type " +
						checklist.typeList(),
				)
			case len(checklist.remaining) == 0:
			case hasDefault && defaultSignifiesExhaustive:
			default:
				walkErr = report(
					statement,
					"missing-cases",
					fmt.Sprintf(
						"missing cases in switch of type %s: %s",
						checklist.typeList(),
						checklist.missingList(),
					),
				)
			}
			return walkErr == nil
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	if err := importedEnumError(ctx); err != nil {
		return nil, err
	}
	return findings, nil
}

// packageScopeEnums reports whether every enum type is declared at its
// package's scope rather than inside a function.
func packageScopeEnums(entries []enumTypeMembers) bool {
	for _, entry := range entries {
		if entry.typeName.Parent() != entry.typeName.Pkg().Scope() {
			return false
		}
	}
	return true
}
