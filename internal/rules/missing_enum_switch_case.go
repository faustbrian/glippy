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
	return Metadata{
		ID: "missing-enum-switch-case",
		Summary: "detects switch statements that do not name every member of an enum",
		Documentation: "Go has no enum declaration, so a new constant of a defined type silently falls through every switch that predates it. This restriction rule treats a defined integer, float, or string type with constants declared in its own scope as an enum and requires a switch on it to name every member, so adding a member fails each switch that does not handle it. A default clause does not count unless default-signifies-exhaustive is enabled. It follows nishanths/exhaustive v0.13.0 and honors its //exhaustive:ignore and //exhaustive:enforce-default-case-required directives.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategoryMaintainability},
		Options: append(
			[]OptionMetadata{
				{
					Name: "default-signifies-exhaustive",
					Summary: "treat a switch with a default clause as exhaustive",
					Kind: OptionBoolean,
					Default: &defaultSignifiesExhaustive,
				},
			},
			enumIgnoreOptions()...,
		),
		KnownLimitations: []string{
			"Only constant identifiers and package-qualified constants in case clauses count; literals and calls do not, as upstream.",
			"Members of an enum declared in another package come from its type information, so an //exhaustive:ignore on that package's declarations is not visible; use ignore-enum-types or ignore-enum-members instead.",
			"Unexported members are required only for enums declared in the switch's own package.",
			"The explicit-exhaustive, default-case-required, and package-scope-only modes of the upstream analyzer are not provided.",
			"Generated files and packages with type errors are excluded.",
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
	ignoreTypes, ignoreMembers, err := enumIgnorePatterns(ctx, "missing-enum-switch-case")
	if err != nil {
		return nil, err
	}
	defaultSignifiesExhaustive, _ := ctx.BooleanOption("default-signifies-exhaustive")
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
			if directives & enumIgnore != 0 || statement.Tag == nil || walkErr != nil {
				return walkErr == nil
			}
			tag := ctx.Info().Types[statement.Tag]
			if !tag.IsValue() {
				return true
			}
			entries, ok := composingEnumTypes(ctx, tag.Type)
			if !ok || len(entries) == 0 {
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
			case !hasDefault && directives & enumEnforceDefaultRequired != 0:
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
	return findings, nil
}
