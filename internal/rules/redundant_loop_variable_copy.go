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
		Documentation: "Before Go 1.22 every iteration of a loop shared one variable, so code that captured it in a closure or goroutine copied it first with x := x, as the Go wiki's common mistakes page advised. Since Go 1.22 each iteration declares its own variables, so the copy does nothing except add noise and suggest a hazard that no longer exists. The rule reports a copy that is a statement of the loop body, wherever it sits in the body, in a file whose language version is Go 1.22 or later, as copyloopvar does.",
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
			"Only a copy that is a statement of the loop body itself, and copies every name to itself, is reported; a copy inside a nested block or closure, or a statement such as item, extra := item, 1 that also declares other names, is not, though copyloopvar reports the latter.",
			"A copy after other statements is not reported when one of them takes a loop variable's address, slices it, uses a method value or calls a method on it, or contains a function literal, because that alias would then share the variable the copy keeps apart, or when one of them is labeled, because a backward goto would run the copy again.",
			"A copy that a later short variable declaration in the body block reuses, as in v, err := f(v), is not reported, because removing the copy would turn that assignment into a new declaration.",
			"In a three-clause for loop the copy is reported only when the body never writes to it, takes its address, slices it, or uses it as a selector base, and the condition and post statement never take a loop variable's address, slice it, use it as a selector base, or contain a function literal, because writing to the loop variable itself would change the loop.",
			"Files whose language version is before Go 1.22, through a //go:build constraint, are not reported.",
			"A diagnostic has no automatic fix when a comment shares a line with the copy or ends on the line above it.",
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
	var header []ast.Node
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
		header = []ast.Node{value.Cond, value.Post}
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
	if threeClause && loopHeaderAliases(info, header, declared) {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for index, statement := range body.List {
		names, redundant := redundantLoopCopy(info, body, index, declared, threeClause)
		if !redundant {
			continue
		}
		finding, err := redundantLoopCopyFinding(ctx, statement, names)
		if err != nil {
			return nil, err
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

// redundantLoopCopy reports whether the statement at the index of the loop
// body copies loop variables to themselves and nothing else, and removing
// it cannot change what the body observes, and returns the copied names.
func redundantLoopCopy(
	info *types.Info,
	body *ast.BlockStmt,
	index int,
	declared map[types.Object]bool,
	threeClause bool,
) ([]string, bool) {
	copy_, _ := body.List[index].(*ast.AssignStmt)
	if copy_ == nil || copy_.Tok != token.DEFINE || len(copy_.Lhs) != len(copy_.Rhs) {
		return nil, false
	}
	names := make([]string, 0, len(copy_.Lhs))
	loopVariables := make(map[types.Object]bool, len(copy_.Lhs))
	for position, target := range copy_.Lhs {
		left, _ := target.(*ast.Ident)
		right, _ := copy_.Rhs[position].(*ast.Ident)
		if left == nil ||
			right == nil ||
			left.Name != right.Name ||
			!declared[info.Uses[right]] {
			return nil, false
		}
		copied := info.Defs[left]
		if copied == nil ||
			loopCopyRedeclared(info, body.List[index + 1:], copied) ||
			threeClause && loopCopyWritten(info, body, copied) {
			return nil, false
		}
		loopVariables[info.Uses[right]] = true
		names = append(names, left.Name)
	}
	// Statements before the copy may alias the loop variable, through its
	// address or a closure, and that alias would see writes and reads that
	// the copy now keeps apart. A label before the copy lets a backward goto
	// run the copy again in the same iteration, where it copies the loop
	// variable's current value rather than its first.
	if index > 0 &&
		(loopStatementsLabeled(body.List[:index]) ||
			loopStatementsAlias(info, body.List[:index], loopVariables)) {
		return nil, false
	}
	return names, true
}

func redundantLoopCopyFinding(
	ctx *TypesContext,
	statement ast.Stmt,
	names []string,
) (Finding, error) {
	statementRange, err := ctx.Range(statement)
	if err != nil {
		return Finding{}, err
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
		return Finding{}, err
	}
	if shared {
		finding.WithheldFixes = commentWithheldFix(
			redundantLoopVariableCopyFix,
			"removing the copy would leave its comment behind",
		)
		return finding, nil
	}
	finding.Fixes = []Fix{
		{
			Name: redundantLoopVariableCopyFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: statementRange, NewText: ""}},
		},
	}
	return finding, nil
}

// loopStatementsLabeled reports whether any of the statements is labeled.
func loopStatementsLabeled(statements []ast.Stmt) bool {
	for _, statement := range statements {
		if _, labeled := statement.(*ast.LabeledStmt); labeled {
			return true
		}
	}
	return false
}

// loopStatementsAlias reports whether statements before a copy can reach a
// loop variable other than by value: through its address, a slice of it, a
// method value or call on it, which may take its address, or a function
// literal. Reading a field is a read by value.
func loopStatementsAlias(
	info *types.Info,
	statements []ast.Stmt,
	loopVariables map[types.Object]bool,
) bool {
	aliased := false
	for _, statement := range statements {
		ast.Inspect(
			statement,
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.FuncLit:
					aliased = true
				case *ast.UnaryExpr:
					aliased = aliased ||
						value.Op == token.AND &&
							loopRooted(info, value.X, loopVariables)
				case *ast.SliceExpr:
					aliased = aliased ||
						loopRooted(info, value.X, loopVariables)
				case *ast.SelectorExpr:
					selection := info.Selections[value]
					aliased = aliased ||
						selection != nil &&
							selection.Kind() != types.FieldVal &&
							loopRooted(info, value.X, loopVariables)
				}
				return !aliased
			},
		)
	}
	return aliased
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

// loopCopyRedeclared reports whether a short variable declaration after the
// copy in the body block reuses the copy. With the copy, that statement assigns to
// it; without the copy, it would declare a new variable, because the loop
// variable lives in the loop's own scope rather than the body block.
func loopCopyRedeclared(info *types.Info, following []ast.Stmt, object types.Object) bool {
	for _, statement := range following {
		assignment, _ := statement.(*ast.AssignStmt)
		if assignment == nil || assignment.Tok != token.DEFINE {
			continue
		}
		for _, target := range assignment.Lhs {
			if identifier, _ := target.(*ast.Ident);
				identifier != nil && info.Uses[identifier] == object {
				return true
			}
		}
	}
	return false
}

// loopHeaderAliases reports whether a three-clause loop's condition or post
// statement can reach a loop variable other than by value: through its
// address, a slice of it, a selector on it, or a function literal. The post
// statement runs on the next iteration's variable, so such an alias would let
// the body observe a write that the copy hides.
func loopHeaderAliases(info *types.Info, header []ast.Node, declared map[types.Object]bool) bool {
	aliased := false
	for _, node := range header {
		if node == nil {
			continue
		}
		ast.Inspect(
			node,
			func(inner ast.Node) bool {
				switch value := inner.(type) {
				case *ast.FuncLit:
					aliased = true
				case *ast.UnaryExpr:
					aliased = aliased ||
						value.Op == token.AND &&
							loopRooted(info, value.X, declared)
				case *ast.SliceExpr:
					aliased = aliased || loopRooted(info, value.X, declared)
				case *ast.SelectorExpr:
					aliased = aliased || loopRooted(info, value.X, declared)
				}
				return !aliased
			},
		)
	}
	return aliased
}

// loopRooted reports whether the expression is a variable in the set, or an
// index, selector, or dereference rooted at one.
func loopRooted(info *types.Info, expression ast.Expr, objects map[types.Object]bool) bool {
	for {
		switch value := ast.Unparen(expression).(type) {
		case *ast.Ident:
			return objects[info.Uses[value]]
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

// loopCopyWritten reports whether the body may change the copied variable:
// an assignment or increment rooted at it, its address, a slice of it, or
// any selector on it, which covers field writes and pointer-receiver method
// calls.
func loopCopyWritten(info *types.Info, body *ast.BlockStmt, object types.Object) bool {
	written := false
	objects := map[types.Object]bool{object: true}
	rooted := func(expression ast.Expr) bool {
		return loopRooted(info, expression, objects)
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.AssignStmt:
				for _, target := range value.Lhs {
					written = written || rooted(target)
				}
			case *ast.IncDecStmt:
				written = written || rooted(value.X)
			case *ast.UnaryExpr:
				written = written || value.Op == token.AND && rooted(value.X)
			case *ast.SliceExpr:
				written = written || rooted(value.X)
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
// statement or on the line where it ends, or ends on the line above or the
// line where it starts, which deleting the statement would orphan.
func commentSharesStatementLine(file *source.File, statement source.Range) (bool, error) {
	end, found := file.Position(statement.End)
	start, startFound := file.Position(statement.Start)
	if !found || !startFound {
		return false, fmt.Errorf(
			"redundant-loop-variable-copy statement has an invalid source range",
		)
	}
	for _, comment := range file.Comments() {
		if comment.Range.Start < statement.Start {
			commentEnd, found := file.Position(comment.Range.End)
			if !found {
				return false, fmt.Errorf(
					"redundant-loop-variable-copy comment has an invalid source range",
				)
			}
			if commentEnd.Line == start.Line - 1 || commentEnd.Line == start.Line {
				return true, nil
			}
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
