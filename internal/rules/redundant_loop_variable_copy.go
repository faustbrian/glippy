package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"go/version"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
)

type redundantLoopVariableCopyRule struct{}

const redundantLoopVariableCopyFix = "remove-loop-variable-copy"

// NewRedundantLoopVariableCopyRule constructs the rule for x := x copies of
// loop variables that Go 1.22 already makes per-iteration.
func NewRedundantLoopVariableCopyRule() Rule {
	return redundantLoopVariableCopyRule{}
}

func (redundantLoopVariableCopyRule) Metadata() Metadata {
	return Metadata{
		ID: "redundant-loop-variable-copy",
		Summary: "detects x := x copies of loop variables that are already per-iteration since Go 1.22",
		Documentation: "Before Go 1.22 every iteration of a loop shared one variable, so code that captured it in a closure or goroutine copied it first with x := x, as the Go wiki's common mistakes page advised. Since Go 1.22 each iteration declares its own variables, so the copy does nothing except add noise and suggest a hazard that no longer exists. The rule reports a copy that is the first statement of a loop body in a file whose language version is Go 1.22 or later.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt, NodeRangeStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: redundantLoopVariableCopyFix,
				Description: "remove the copy statement",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only a copy that is the first statement of the loop body, and copies every name to itself, is reported; a copy later in the body or inside a closure is not.",
			"In a three-clause for loop the copy is reported only when the body never writes to it, takes its address, or uses it as a selector base, because writing to the loop variable itself would change the loop.",
			"Files whose language version is before Go 1.22, through a //go:build constraint, are not reported.",
			"A diagnostic has no automatic fix when a comment shares a line with the copy.",
		},
		Examples: []Example{
			{
				Title: "Use the per-iteration variable directly",
				Incorrect: "for _, item := range items { item := item; go handle(item) }",
				Correct: "for _, item := range items { go handle(item) }",
			},
		},
	}
}

func (redundantLoopVariableCopyRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("redundant-loop-variable-copy requires type information")
	}
	info := ctx.Info()
	var body *ast.BlockStmt
	var loopVariables []ast.Expr
	threeClause := false
	switch value := node.(type) {
	case *ast.RangeStmt:
		if value.Tok != token.DEFINE {
			return nil, nil
		}
		body = value.Body
		loopVariables = []ast.Expr{value.Key, value.Value}
	case *ast.ForStmt:
		initializer, _ := value.Init.(*ast.AssignStmt)
		if initializer == nil || initializer.Tok != token.DEFINE {
			return nil, nil
		}
		body = value.Body
		loopVariables = initializer.Lhs
		threeClause = true
	default:
		return nil, fmt.Errorf(
			"redundant-loop-variable-copy requires a for or range statement",
		)
	}
	if body == nil || len(body.List) == 0 || !perIterationLoopVariables(ctx) {
		return nil, nil
	}
	declared := make(map[types.Object]bool)
	for _, expression := range loopVariables {
		identifier, _ := expression.(*ast.Ident)
		if identifier != nil && info.Defs[identifier] != nil {
			declared[info.Defs[identifier]] = true
		}
	}
	copy_, _ := body.List[0].(*ast.AssignStmt)
	if copy_ == nil || copy_.Tok != token.DEFINE || len(copy_.Lhs) != len(copy_.Rhs) {
		return nil, nil
	}
	names := make([]string, 0, len(copy_.Lhs))
	for index, target := range copy_.Lhs {
		left, _ := target.(*ast.Ident)
		right, _ := copy_.Rhs[index].(*ast.Ident)
		if left == nil ||
			right == nil ||
			left.Name != right.Name ||
			!declared[info.Uses[right]] {
			return nil, nil
		}
		copied := info.Defs[left]
		if copied == nil || threeClause && loopCopyWritten(info, body, copied) {
			return nil, nil
		}
		names = append(names, left.Name)
	}
	statementRange, err := ctx.Range(copy_)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "redundant-loop-variable-copy",
		Message: fmt.Sprintf(
			"copying loop variable %s is redundant since Go 1.22 gives each iteration its own variable",
			strings.Join(names, ", "),
		),
		Range: statementRange,
		Help: "remove the copy",
	}
	shared, err := commentSharesStatementLine(ctx.File(), statementRange)
	if err != nil {
		return nil, err
	}
	if shared {
		finding.WithheldFixes = commentWithheldFix(
			redundantLoopVariableCopyFix,
			"removing the copy would leave its comment behind",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: redundantLoopVariableCopyFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: statementRange, NewText: ""}},
		},
	}
	return []Finding{finding}, nil
}

// perIterationLoopVariables reports whether the file's language version
// gives loop variables per-iteration identity.
func perIterationLoopVariables(ctx *TypesContext) bool {
	fileVersion := ctx.Info().FileVersions[ctx.Syntax()]
	if fileVersion == "" && ctx.Package() != nil {
		fileVersion = ctx.Package().GoVersion()
	}
	return fileVersion != "" && version.Compare(fileVersion, "go1.22") >= 0
}

// loopCopyWritten reports whether the body may change the copied variable:
// an assignment or increment rooted at it, its address, or any selector on
// it, which covers field writes and pointer-receiver method calls.
func loopCopyWritten(info *types.Info, body *ast.BlockStmt, object types.Object) bool {
	written := false
	rooted := func(expression ast.Expr) bool {
		for {
			switch value := ast.Unparen(expression).(type) {
			case *ast.Ident:
				return info.Uses[value] == object
			case *ast.IndexExpr:
				expression = value.X
			case *ast.SelectorExpr:
				expression = value.X
			case *ast.StarExpr:
				expression = value.X
			default:
				return false
			}
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.AssignStmt:
				if value.Tok != token.DEFINE {
					for _, target := range value.Lhs {
						written = written || rooted(target)
					}
				}
			case *ast.IncDecStmt:
				written = written || rooted(value.X)
			case *ast.UnaryExpr:
				written = written || value.Op == token.AND && rooted(value.X)
			case *ast.SelectorExpr:
				written = written || rooted(value.X)
			case *ast.RangeStmt:
				if value.Tok == token.ASSIGN {
					written = written ||
						value.Key != nil && rooted(value.Key) ||
						value.Value != nil && rooted(value.Value)
				}
			}
			return !written
		},
	)
	return written
}

// commentSharesStatementLine reports whether a comment starts inside the
// statement or on the line where it ends, which deleting the statement
// would orphan.
func commentSharesStatementLine(file *source.File, statement source.Range) (bool, error) {
	end, found := file.Position(statement.End)
	if !found {
		return false, fmt.Errorf(
			"redundant-loop-variable-copy statement has an invalid source range",
		)
	}
	for _, comment := range file.Comments() {
		if comment.Range.Start < statement.Start {
			continue
		}
		position, found := file.Position(comment.Range.Start)
		if !found {
			return false, fmt.Errorf(
				"redundant-loop-variable-copy comment has an invalid source range",
			)
		}
		if comment.Range.Start < statement.End || position.Line == end.Line {
			return true, nil
		}
	}
	return false, nil
}
