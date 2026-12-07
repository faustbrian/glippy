package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/ast/astutil"
)

type stringConcatInLoopRule struct{}

const useStringsBuilderFix = "use-strings-builder"

// NewStringConcatInLoopRule constructs the rule that reports a string
// variable that a loop extends by concatenation on every iteration.
func NewStringConcatInLoopRule() Rule {
	return stringConcatInLoopRule{}
}

func (stringConcatInLoopRule) Metadata() Metadata {
	return Metadata{
		ID: "string-concat-in-loop",
		Summary: "detects strings built by concatenation in a loop",
		Documentation: "Go strings are immutable, so s += part allocates a new string and copies everything accumulated so far. Repeated in a loop, building a string of n parts copies O(n²) bytes and allocates once per iteration. A strings.Builder grows its buffer geometrically and copies each part once. The rule reports a variable of type string, declared outside a for or range loop, that the loop extends with s += part or s = s + part and does not otherwise read, following perfsprint v0.10.1's concat-loop check. Statements in nested blocks, if and else branches, and switch and select clauses count; statements in a nested loop belong to that loop.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPerformance},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt, NodeRangeStmt},
		Categories: []Category{CategoryPerformance},
		Fixes: []FixMetadata{
			{
				Name: useStringsBuilderFix,
				Description: "collect the parts in a strings.Builder declared before the loop and append its contents after the loop",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"Only local or package variables of the predeclared string type are reported; struct fields, defined string types and assignments to several variables at once are left alone.",
			"A variable the loop reads anywhere other than the concatenations, including in a nested loop or a function literal, is left alone, because a builder would change what that read sees.",
			"Loops that run few times are reported too; the rule does not estimate iteration counts.",
			"The fix is offered only for a variable declared in the function that holds the loop that is not a named result, is never captured by a function literal and never has its address taken there, since otherwise code could read the variable while the loop runs; a package variable gets none.",
			"The fix is also withheld for a labeled loop, a loop that contains a return or a labeled break or continue, which could leave the loop without appending the builder, a function with a goto, which could jump over the inserted declaration, a loop that grows more than one reported variable, whose fixes would insert at the same place, when the builder name or the strings package name is taken, when the loop does not start its own line, and when it would remove comments, which it records as withheld.",
		},
		Examples: []Example{
			{
				Title: "Build the string with a strings.Builder",
				Incorrect: "out := \"\"\nfor _, part := range parts {\n\tout += part\n}",
				Correct: "var out strings.Builder\nfor _, part := range parts {\n\tout.WriteString(part)\n}",
			},
		},
	}
}

// loopConcatenation is one statement that appends to a string variable.
type loopConcatenation struct {
	statement *ast.AssignStmt
	// appended starts the appended text; the statement ends it.
	appended token.Pos
	// allowed are the identifiers of the variable the statement may contain.
	allowed []*ast.Ident
}

func (stringConcatInLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	var body *ast.BlockStmt
	switch loop := node.(type) {
	case *ast.ForStmt:
		body = loop.Body
	case *ast.RangeStmt:
		body = loop.Body
	default:
		return nil, fmt.Errorf("string-concat-in-loop requires a loop statement")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("string-concat-in-loop requires complete type information")
	}
	concatenations := make(map[*types.Var][]loopConcatenation)
	var order []*types.Var
	for _, statement := range loopBodyStatements(body.List) {
		assignment, ok := statement.(*ast.AssignStmt)
		if !ok {
			continue
		}
		variable, concatenation, found := stringConcatenation(ctx.Info(), node, assignment)
		if !found {
			continue
		}
		if concatenations[variable] == nil {
			order = append(order, variable)
		}
		concatenations[variable] = append(concatenations[variable], concatenation)
	}
	var reported []*types.Var
	for _, variable := range order {
		if !readOutsideConcatenations(
			ctx.Info(),
			node,
			variable,
			concatenations[variable],
		) {
			reported = append(reported, variable)
		}
	}
	var findings []Finding
	for _, variable := range reported {
		finding, err := stringConcatInLoopFinding(
			ctx,
			node,
			variable,
			concatenations[variable],
			len(reported) == 1,
		)
		if err != nil {
			return nil, err
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

// loopBodyStatements returns the statements of a loop body, including those
// in nested blocks, branches and clauses, but not those of nested loops.
func loopBodyStatements(list []ast.Stmt) []ast.Stmt {
	var statements []ast.Stmt
	for _, statement := range list {
		statements = append(statements, statement)
		switch statement := statement.(type) {
		case *ast.BlockStmt:
			statements = append(statements, loopBodyStatements(statement.List)...)
		case *ast.LabeledStmt:
			statements = append(
				statements,
				loopBodyStatements([]ast.Stmt{statement.Stmt})...,
			)
		case *ast.IfStmt:
			statements = append(statements, loopBodyStatements(statement.Body.List)...)
			if statement.Else != nil {
				statements = append(
					statements,
					loopBodyStatements([]ast.Stmt{statement.Else})...,
				)
			}
		case *ast.SwitchStmt:
			statements = append(statements, loopBodyStatements(statement.Body.List)...)
		case *ast.TypeSwitchStmt:
			statements = append(statements, loopBodyStatements(statement.Body.List)...)
		case *ast.SelectStmt:
			statements = append(statements, loopBodyStatements(statement.Body.List)...)
		case *ast.CaseClause:
			statements = append(statements, loopBodyStatements(statement.Body)...)
		case *ast.CommClause:
			statements = append(statements, loopBodyStatements(statement.Body)...)
		}
	}
	return statements
}

// stringConcatenation matches s += part and s = s + part, for a string
// variable s declared outside the loop.
func stringConcatenation(
	info *types.Info,
	loop ast.Node,
	assignment *ast.AssignStmt,
) (*types.Var, loopConcatenation, bool) {
	if len(assignment.Lhs) != 1 || len(assignment.Rhs) != 1 {
		return nil, loopConcatenation{}, false
	}
	target, ok := assignment.Lhs[0].(*ast.Ident)
	if !ok {
		return nil, loopConcatenation{}, false
	}
	variable, ok := info.ObjectOf(target).(*types.Var)
	if !ok ||
		!isPredeclared(variable.Type(), types.String) ||
		(variable.Pos() >= loop.Pos() && variable.Pos() < loop.End()) {
		return nil, loopConcatenation{}, false
	}
	concatenation := loopConcatenation{statement: assignment, allowed: []*ast.Ident{target}}
	if assignment.Tok == token.ADD_ASSIGN {
		concatenation.appended = assignment.Rhs[0].Pos()
		return variable, concatenation, true
	}
	sum, ok := ast.Unparen(assignment.Rhs[0]).(*ast.BinaryExpr)
	if assignment.Tok != token.ASSIGN || !ok || sum.Op != token.ADD {
		return nil, loopConcatenation{}, false
	}
	for {
		inner, ok := sum.X.(*ast.BinaryExpr)
		if !ok || inner.Op != token.ADD {
			break
		}
		sum = inner
	}
	first, ok := sum.X.(*ast.Ident)
	if !ok || info.Uses[first] != variable {
		return nil, loopConcatenation{}, false
	}
	concatenation.appended = sum.Y.Pos()
	concatenation.allowed = append(concatenation.allowed, first)
	return variable, concatenation, true
}

// readOutsideConcatenations reports whether the loop uses the variable
// anywhere other than as the target or first operand of a concatenation.
func readOutsideConcatenations(
	info *types.Info,
	loop ast.Node,
	variable *types.Var,
	concatenations []loopConcatenation,
) bool {
	allowed := make(map[*ast.Ident]bool)
	for _, concatenation := range concatenations {
		for _, identifier := range concatenation.allowed {
			allowed[identifier] = true
		}
	}
	read := false
	ast.Inspect(
		loop,
		func(node ast.Node) bool {
			identifier, ok := node.(*ast.Ident)
			if ok && info.Uses[identifier] == variable && !allowed[identifier] {
				read = true
			}
			return !read
		},
	)
	return read
}

func stringConcatInLoopFinding(
	ctx *TypesContext,
	loop ast.Node,
	variable *types.Var,
	concatenations []loopConcatenation,
	alone bool,
) (Finding, error) {
	range_, err := ctx.Range(concatenations[0].statement)
	if err != nil {
		return Finding{}, err
	}
	keyword, err := ctx.PositionRange(loop.Pos(), loop.Pos() + token.Pos(len("for")))
	if err != nil {
		return Finding{}, err
	}
	finding := Finding{
		MessageKey: "string-concatenation-in-loop",
		Message: "string " +
			variable.Name() +
			" grows by concatenation in a loop, copying it on every iteration",
		Range: range_,
		Label: "concatenated here",
		Related: []Related{
			{
				Range: keyword,
				Message: "the loop repeats the concatenation",
				Label: "loop",
			},
		},
		Help: "collect the parts in a strings.Builder and read it after the loop",
	}
	if !alone || !builderFixPreservesReads(ctx, loop, variable) {
		return finding, nil
	}
	fix, commented, err := stringsBuilderFix(ctx, loop, variable, concatenations)
	if err != nil {
		return Finding{}, err
	}
	switch {
	case commented:
		finding.WithheldFixes = []WithheldFix{
			{
				Name: useStringsBuilderFix,
				Reason: FixWithheldComments,
				Message: "rewriting the concatenation would remove comments",
			},
		}
	case fix != nil:
		finding.Fixes = []Fix{*fix}
	}
	return finding, nil
}

// builderFixPreservesReads reports whether nothing can read the variable
// while the loop runs, so collecting the parts in a builder and appending
// them after the loop is not observable: the variable is declared in the
// function that holds the loop, is not one of its named results, is never
// captured by a function literal or has its address taken there, and the
// function has no goto, which could jump over the inserted declaration.
func builderFixPreservesReads(ctx *TypesContext, loop ast.Node, variable *types.Var) bool {
	path, _ := astutil.PathEnclosingInterval(ctx.Syntax(), loop.Pos(), loop.End())
	var function ast.Node
	var signature *ast.FuncType
	for _, node := range path {
		switch node := node.(type) {
		case *ast.FuncLit:
			function, signature = node, node.Type
		case *ast.FuncDecl:
			function, signature = node, node.Type
		}
		if function != nil {
			break
		}
	}
	if function == nil || variable.Pos() < function.Pos() || variable.Pos() >= function.End() {
		return false
	}
	if signature.Results != nil &&
		variable.Pos() >= signature.Results.Pos() &&
		variable.Pos() < signature.Results.End() {
		return false
	}
	info := ctx.Info()
	preserved := true
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				preserved = preserved &&
					(node == function || !usesVariable(info, node, variable))
			case *ast.UnaryExpr:
				identifier, ok := ast.Unparen(node.X).(*ast.Ident)
				preserved = preserved &&
					!(node.Op == token.AND &&
						ok &&
						info.Uses[identifier] == variable)
			case *ast.BranchStmt:
				preserved = preserved && node.Tok != token.GOTO
			}
			return preserved
		},
	)
	return preserved
}

// usesVariable reports whether node refers to variable.
func usesVariable(info *types.Info, node ast.Node, variable *types.Var) bool {
	used := false
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			identifier, ok := current.(*ast.Ident)
			used = used || (ok && info.Uses[identifier] == variable)
			return !used
		},
	)
	return used
}

// stringsBuilderFix declares a builder before the loop, writes each part to
// it, and appends its contents to the variable after the loop. It returns nil
// when the rewrite could change behavior or would not compile, and reports
// when a comment in the replaced text is what prevents it.
func stringsBuilderFix(
	ctx *TypesContext,
	loop ast.Node,
	variable *types.Var,
	concatenations []loopConcatenation,
) (*Fix, bool, error) {
	statement := loop.(ast.Stmt)
	if manualLoopLabeled(ctx, statement) || leavesLoopEarly(loop) {
		return nil, false, nil
	}
	builder := variable.Name() + "Builder"
	if nameTakenAround(ctx, loop, builder) {
		return nil, false, nil
	}
	packageName, bound := importedPackageName(
		ctx,
		ctx.Syntax(),
		loop.Pos(),
		"strings",
		"strings",
	)
	if !bound {
		return nil, false, nil
	}
	start, err := ctx.PositionRange(loop.Pos(), loop.Pos())
	if err != nil {
		return nil, false, err
	}
	text := ctx.File().Bytes()
	lineStart := strings.LastIndexByte(string(text[:start.Start]), '\n') + 1
	indent := string(text[lineStart:start.Start])
	if strings.TrimLeft(indent, " \t") != "" {
		return nil, false, nil
	}
	end, err := ctx.PositionRange(loop.End(), loop.End())
	if err != nil {
		return nil, false, err
	}
	edits := []Edit{
		{
			Range: start,
			NewText: "var " + builder + " " + packageName + ".Builder\n" + indent,
		},
	}
	for _, concatenation := range concatenations {
		prefix, err := ctx.PositionRange(
			concatenation.statement.Pos(),
			concatenation.appended,
		)
		if err != nil {
			return nil, false, err
		}
		for _, comment := range ctx.File().Comments() {
			if comment.Range.Start >= prefix.Start && comment.Range.End <= prefix.End {
				return nil, true, nil
			}
		}
		closing, err := ctx.PositionRange(
			concatenation.statement.End(),
			concatenation.statement.End(),
		)
		if err != nil {
			return nil, false, err
		}
		edits = append(
			edits,
			Edit{Range: prefix, NewText: builder + ".WriteString("},
			Edit{Range: closing, NewText: ")"},
		)
	}
	edits = append(
		edits,
		Edit{
			Range: end,
			NewText: "\n" + indent + variable.Name() + " += " + builder + ".String()",
		},
	)
	return &Fix{
		Name: useStringsBuilderFix,
		Safety: FixSuggestion,
		Edits: edits,
		RequiredImports: []ImportRequirement{{Path: "strings", Name: packageName}},
	}, false, nil
}

// leavesLoopEarly reports whether the loop contains a return, a goto or a
// labeled break or continue outside function literals, any of which can
// leave the loop without running the statement after it.
func leavesLoopEarly(loop ast.Node) bool {
	leaves := false
	ast.Inspect(
		loop,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				leaves = true
			case *ast.BranchStmt:
				leaves = leaves || node.Tok == token.GOTO || node.Label != nil
			}
			return !leaves
		},
	)
	return leaves
}

// nameTakenAround reports whether name is declared in the block that holds
// the loop, is visible before it, or is declared inside it, so a new
// declaration before the loop would conflict with or shadow it.
func nameTakenAround(ctx *TypesContext, loop ast.Node, name string) bool {
	position := loop.Pos() - 1
	scope := ctx.Package().Scope().Innermost(position)
	if scope == nil || scope.Lookup(name) != nil {
		return true
	}
	if _, object := scope.LookupParent(name, position); object != nil {
		return true
	}
	taken := false
	ast.Inspect(
		loop,
		func(node ast.Node) bool {
			identifier, ok := node.(*ast.Ident)
			taken = taken || (ok && identifier.Name == name)
			return !taken
		},
	)
	return taken
}
