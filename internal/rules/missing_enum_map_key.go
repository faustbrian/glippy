package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type missingEnumMapKeyRule struct{}

// NewMissingEnumMapKeyRule constructs the enum-keyed map literal
// exhaustiveness restriction rule.
func NewMissingEnumMapKeyRule() Rule {
	return missingEnumMapKeyRule{}
}

func (missingEnumMapKeyRule) Metadata() Metadata {
	return Metadata{
		ID: "missing-enum-map-key",
		Summary: "detects map literals keyed by an enum that omit some members",
		Documentation: "A map literal keyed by an enum-like defined type often serves as a lookup table for every member. This restriction rule requires a non-empty literal of such a map to list every member as a key, so adding a member fails each table that does not cover it. It shares the enum definition of missing-enum-switch-case, follows nishanths/exhaustive v0.13.0, and honors its //exhaustive:ignore directive on the literal, an enclosing composite literal, return, assignment, call, index, or unary expression, or an enclosing var or const declaration; comments on other statements, including expression statements and struct field keys, are not read.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		ReadsImportSource: true,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategoryMaintainability},
		Options: enumIgnoreOptions(),
		KnownLimitations: []string{
			"Empty map literals and nested literals whose map type is elided are not checked, as upstream.",
			"Only constant identifiers and package-qualified constants used as keys count.",
			"An //exhaustive:ignore on a type or constant declared in another package counts only as the doc comment of a top-level declaration in a file the build compiles; a trailing, detached or block comment does not, as upstream.",
			"An enum whose package the analyzed package reaches only through another package's export data takes its members from that package's compiled const declarations, so the same members count whichever packages are selected; there, a member whose value needs a variable, a function, a composite type or unsafe is left out unless that export data carries it.",
			"Members declared on one line list by value, then name, rather than by column as upstream, so the order is the same whether the enum's package was type-checked from source or read from export data.",
			"Directive errors on type and const declarations are reported by missing-enum-switch-case only.",
			"Findings in generated files and packages with type errors are excluded. Declarations in generated files still count, including those of a package made only of generated files.",
		},
		Examples: []Example{
			{
				Title: "List every member in an enum lookup table",
				Incorrect: "names := map[Direction]string{North: \"north\", South: \"south\"}",
				Correct: "names := map[Direction]string{North: \"north\", South: \"south\", East: \"east\", West: \"west\"}",
			},
		},
	}
}

func (missingEnumMapKeyRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Syntax() != file {
		return nil, fmt.Errorf("missing-enum-map-key requires a typed file")
	}
	ignoreTypes, ignoreMembers, err := enumIgnorePatterns(ctx)
	if err != nil {
		return nil, err
	}
	comments := ast.NewCommentMap(ctx.fileSet, file, file.Comments)
	var findings []Finding
	var walkErr error
	report := func(literal *ast.CompositeLit, key string, message string) {
		range_, err := ctx.Range(literal.Type)
		if err != nil {
			walkErr = err
			return
		}
		findings = append(
			findings,
			Finding{MessageKey: key, Message: message, Range: range_},
		)
	}
	var stack []ast.Node
	ast.Inspect(
		file,
		func(current ast.Node) bool {
			if current == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			if walkErr != nil {
				return false
			}
			stack = append(stack, current)
			literal, isLiteral := current.(*ast.CompositeLit)
			if !isLiteral || literal.Type == nil {
				return true
			}
			literalType := ctx.Info().TypeOf(literal.Type)
			if literalType == nil {
				return true
			}
			mapType, isMap := types.Unalias(literalType).Underlying().(*types.Map)
			if !isMap {
				return true
			}
			if len(literal.Elts) == 0 {
				// Upstream does not descend into an empty map literal.
				stack = stack[:len(stack) - 1]
				return false
			}
			var related []*ast.CommentGroup
			for index := len(stack) - 1; index >= 0; index-- {
				switch stack[index].(type) {
				case *ast.CompositeLit,
					*ast.ReturnStmt,
					*ast.IndexExpr,
					*ast.CallExpr,
					*ast.UnaryExpr,
					*ast.AssignStmt,
					*ast.DeclStmt,
					*ast.GenDecl,
					*ast.ValueSpec:
					related = append(related, comments[stack[index]]...)
				}
			}
			directives, err := parseEnumDirectives(related)
			if err != nil {
				report(
					literal,
					"invalid-directive",
					invalidEnumDirectiveMessage(err),
				)
			}
			if directives & enumIgnore != 0 || walkErr != nil {
				return walkErr == nil
			}
			entries, ok := composingEnumTypes(ctx, mapType.Key())
			if !ok || len(entries) == 0 {
				return true
			}
			checklist := newEnumChecklist(ctx, entries, ignoreTypes, ignoreMembers)
			for _, element := range literal.Elts {
				if pair, isPair := element.(*ast.KeyValueExpr); isPair {
					if value, ok := enumConstantValue(ctx.Info(), pair.Key);
						ok {
						checklist.found(value)
					}
				}
			}
			if len(checklist.remaining) > 0 {
				report(
					literal,
					"missing-keys",
					fmt.Sprintf(
						"missing keys in map of key type %s: %s",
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
