package rules

import (
	"fmt"
	"go/ast"
	"go/token"
)

// NewMissingEnumSwitchCaseRule describes the enum switch exhaustiveness
// restriction rule.
func NewMissingEnumSwitchCaseRule() EnumRule {
	return newEnumRule(missingEnumSwitchCaseMetadata(), checkMissingEnumSwitchCases)
}

func missingEnumSwitchCaseMetadata() Metadata {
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
			"An //exhaustive:ignore on a type or constant declared in another package counts only as the doc comment of that declaration in a file the build compiles; a trailing or detached comment does not, as upstream.",
			"Unexported members are required only for enums declared in the switch's own package.",
			"The three modes apply to this rule only; missing-enum-map-key has no explicit-exhaustive-map or package-scope-only option.",
			"An //exhaustive: directive above a labeled switch attaches to the label, not the switch, so it is not seen, as upstream.",
			"Findings in generated files and packages with type errors are excluded. Declarations in generated files still count, including those of a package made only of generated files.",
			"A dependency with type errors exports no fact, so its //exhaustive:ignore declarations do not apply in importing packages.",
			"An //exhaustive:ignore in a file that uses cgo is not exported, so it applies only within its own package.",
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

func checkMissingEnumSwitchCases(
	ctx *enumPass,
	file *ast.File,
	options enumOptions,
	report enumReport,
) {
	defaultSignifiesExhaustive, _ := options.values.Boolean("default-signifies-exhaustive")
	explicitOnly, _ := options.values.Boolean("explicit-exhaustive-switch")
	defaultCaseRequired, _ := options.values.Boolean("default-case-required")
	packageScopeOnly, _ := options.values.Boolean("package-scope-only")
	reportSwitch := func(statement *ast.SwitchStmt, key, message string) {
		report(
			statement.Switch,
			statement.Switch + token.Pos(len(token.SWITCH.String())),
			key,
			message,
		)
	}
	for _, directiveError := range enumsOfPackage(ctx).errors {
		if directiveError.group.Pos() < file.FileStart ||
			directiveError.group.End() > file.FileEnd {
			continue
		}
		report(
			directiveError.group.Pos(),
			directiveError.group.End(),
			"invalid-directive",
			directiveError.message,
		)
	}
	comments := ast.NewCommentMap(ctx.fileSet, file, file.Comments)
	ast.Inspect(
		file,
		func(current ast.Node) bool {
			statement, isSwitch := current.(*ast.SwitchStmt)
			if !isSwitch {
				return true
			}
			directives, err := parseEnumDirectives(comments[statement])
			if err != nil {
				reportSwitch(
					statement,
					"invalid-directive",
					invalidEnumDirectiveMessage(err),
				)
			}
			if directives & enumIgnore != 0 ||
				explicitOnly && directives & enumEnforce == 0 ||
				statement.Tag == nil {
				return true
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
			checklist := newEnumChecklist(
				ctx,
				entries,
				options.ignoreTypes,
				options.ignoreMembers,
			)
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
				reportSwitch(
					statement,
					"missing-default-case",
					"missing default case in switch of type " +
						checklist.typeList(),
				)
			case len(checklist.remaining) == 0:
			case hasDefault && defaultSignifiesExhaustive:
			default:
				reportSwitch(
					statement,
					"missing-cases",
					fmt.Sprintf(
						"missing cases in switch of type %s: %s",
						checklist.typeList(),
						checklist.missingList(),
					),
				)
			}
			return true
		},
	)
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
