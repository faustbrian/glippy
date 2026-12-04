package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type splitDeclarationAssignmentRule struct{}

const splitDeclarationAssignmentFix = "merge-declaration-assignment"

// NewSplitDeclarationAssignmentRule constructs the rule for variable
// declarations directly followed by the variable's only assignment.
func NewSplitDeclarationAssignmentRule() Rule {
	return splitDeclarationAssignmentRule{}
}

func (splitDeclarationAssignmentRule) Metadata() Metadata {
	return Metadata{
		ID: "split-declaration-assignment",
		Summary: "detects a var declaration directly followed by the variable's only assignment",
		Documentation: "A variable declared without a value and assigned on the next statement can be declared with that value. Writing var x T = v keeps the declared type and states the initial value where the variable is introduced, so a reader does not have to look past a zero value that is never used. This is Staticcheck's S1021.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBlockStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: splitDeclarationAssignmentFix,
				Description: "move the assigned value into the declaration",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only a declaration of one variable with an explicit type and no value, directly followed in the same block by a plain assignment of one value to that variable, is reported.",
			"The pair is not reported when the assigned value refers to the variable, or when the block assigns the variable more than once, including inside closures.",
			"Statements in switch and select case clauses are not reported, matching Staticcheck, which inspects only blocks.",
			"A diagnostic has no automatic fix when merging the statements would discard a comment.",
			"When the assigned value is a closure whose body holds a reportable pair, the outer pair is reported without a fix until the inner pair is merged, so the two fixes never overlap.",
		},
		Examples: []Example{
			{
				Title: "Declare the variable with its value",
				Incorrect: "var timeout time.Duration\ntimeout = defaultTimeout",
				Correct: "var timeout time.Duration = defaultTimeout",
			},
		},
	}
}

func (splitDeclarationAssignmentRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	block, ok := node.(*ast.BlockStmt)
	if !ok {
		return nil, fmt.Errorf("split-declaration-assignment requires a block statement")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("split-declaration-assignment requires type information")
	}
	findings := make([]Finding, 0)
	for index := 1; index < len(block.List); index++ {
		declaration, specification, assignment, found := splitDeclarationAssignment(
			ctx.Info(),
			block,
			block.List[index - 1],
			block.List[index],
		)
		if !found {
			continue
		}
		finding, err := splitDeclarationAssignmentFinding(
			ctx,
			declaration,
			specification,
			assignment,
		)
		if err != nil {
			return nil, err
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

// splitDeclarationAssignment reports a declaration of one typed variable
// without a value that the next statement assigns, when the value does not
// refer to the variable and the block assigns the variable nowhere else.
func splitDeclarationAssignment(
	info *types.Info,
	block *ast.BlockStmt,
	first ast.Stmt,
	second ast.Stmt,
) (*ast.DeclStmt, *ast.ValueSpec, *ast.AssignStmt, bool) {
	declaration, isDeclaration := first.(*ast.DeclStmt)
	assignment, isAssignment := second.(*ast.AssignStmt)
	if !isDeclaration ||
		!isAssignment ||
		assignment.Tok != token.ASSIGN ||
		len(assignment.Lhs) != 1 ||
		len(assignment.Rhs) != 1 {
		return nil, nil, nil, false
	}
	general, _ := declaration.Decl.(*ast.GenDecl)
	if general == nil || general.Tok != token.VAR || len(general.Specs) != 1 {
		return nil, nil, nil, false
	}
	specification, _ := general.Specs[0].(*ast.ValueSpec)
	if specification == nil ||
		len(specification.Names) != 1 ||
		len(specification.Values) != 0 ||
		specification.Type == nil {
		return nil, nil, nil, false
	}
	target, isIdentifier := assignment.Lhs[0].(*ast.Ident)
	object := info.ObjectOf(specification.Names[0])
	if !isIdentifier ||
		object == nil ||
		info.ObjectOf(target) != object ||
		expressionUsesObject(info, assignment.Rhs[0], object) ||
		splitDeclarationAssignmentCount(info, block, object) > 1 {
		return nil, nil, nil, false
	}
	return declaration, specification, assignment, true
}

// splitDeclarationAssignmentNested reports whether a value, such as a
// closure, holds a block with a reportable pair. The outer pair then has no
// fix in this run, so the two fixes never overlap.
func splitDeclarationAssignmentNested(info *types.Info, value ast.Expr) bool {
	found := false
	ast.Inspect(
		value,
		func(node ast.Node) bool {
			block, isBlock := node.(*ast.BlockStmt)
			if found || !isBlock {
				return !found
			}
			for index := 1; index < len(block.List); index++ {
				_, _, _, pair := splitDeclarationAssignment(
					info,
					block,
					block.List[index - 1],
					block.List[index],
				)
				found = found || pair
			}
			return !found
		},
	)
	return found
}

// splitDeclarationAssignmentCount counts the assignment statements in the
// block, including closures, whose left side names the variable directly.
func splitDeclarationAssignmentCount(
	info *types.Info,
	block *ast.BlockStmt,
	object types.Object,
) int {
	count := 0
	ast.Inspect(
		block,
		func(node ast.Node) bool {
			assignment, ok := node.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for _, target := range assignment.Lhs {
				identifier, isIdentifier := target.(*ast.Ident)
				if isIdentifier && info.ObjectOf(identifier) == object {
					count++
				}
			}
			return true
		},
	)
	return count
}

func splitDeclarationAssignmentFinding(
	ctx *TypesContext,
	declaration *ast.DeclStmt,
	specification *ast.ValueSpec,
	assignment *ast.AssignStmt,
) (Finding, error) {
	merged, err := ctx.PositionRange(declaration.Pos(), assignment.End())
	if err != nil {
		return Finding{}, err
	}
	typeRange := nestedSourceRange(merged, declaration.Pos(), specification.Type)
	valueRange := nestedSourceRange(merged, declaration.Pos(), assignment.Rhs[0])
	name := specification.Names[0].Name
	finding := Finding{
		MessageKey: "split-declaration-assignment",
		Message: "declaration of " + name + " is directly followed by its only assignment",
		Range: merged,
		Help: "declare " + name + " with the assigned value",
	}
	if commentsOutsideRetainedRanges(ctx.File().Comments(), merged, typeRange, valueRange) {
		finding.WithheldFixes = commentWithheldFix(
			splitDeclarationAssignmentFix,
			"merging the declaration and the assignment would remove comments",
		)
		return finding, nil
	}
	if splitDeclarationAssignmentNested(ctx.Info(), assignment.Rhs[0]) {
		finding.Notes = []string{
			"the fix is offered once the declaration inside the assigned value is merged",
		}
		return finding, nil
	}
	typeSource, _ := ctx.File().Slice(typeRange)
	valueSource, _ := ctx.File().Slice(valueRange)
	finding.Fixes = []Fix{
		{
			Name: splitDeclarationAssignmentFix,
			Safety: FixSafe,
			Edits: []Edit{
				{
					Range: merged,
					NewText: "var " +
						name +
						" " +
						typeSource +
						" = " +
						valueSource,
				},
			},
		},
	}
	return finding, nil
}
