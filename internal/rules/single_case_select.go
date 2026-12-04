package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/tools/go/ast/astutil"
)

type singleCaseSelectRule struct{}

const singleCaseSelectFix = "use-plain-channel-operation"

// NewSingleCaseSelectRule constructs the rule for select statements with one
// communication case and no default.
func NewSingleCaseSelectRule() Rule {
	return singleCaseSelectRule{}
}

func (singleCaseSelectRule) Metadata() Metadata {
	return Metadata{
		ID: "single-case-select",
		Summary: "detects select statements with a single communication case",
		Documentation: "A select statement with one send or receive case and no default blocks until that operation can proceed, exactly like the plain send or receive. Writing the operation directly removes a level of nesting and does not suggest that other cases were meant to compete with it. A conditionless for loop whose only statement is such a select receiving one value is a for range loop over the channel, except that the range loop also stops when the channel is closed. This is Staticcheck's S1000.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBlockStmt, NodeCaseClause, NodeCommClause},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: singleCaseSelectFix,
				Description: "replace the select with its send or receive followed by the case body",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"A select whose only case receives from time.After is left to elaborate-sleep, so the two rules never report or fix the same statement.",
			"A select with only a default clause is not reported, although Staticcheck reports it.",
			"A conditionless for loop is reported as a for range candidate only when its receive assigns at most one value and the channel expression contains no call or receive; Staticcheck also suggests for range for two-value receives, which range cannot express, and for channel expressions that the loop evaluates again on every iteration. Those loops have their select reported instead.",
			"The for range form has no automatic fix, because the range loop stops when the channel is closed and an unlabeled break in the case then leaves the loop instead of the select.",
			"No fix is offered for a labeled select, for a case body with an unlabeled break that leaves the select, for a receive assigned to anything other than identifiers, or when the names the case declares would clash with or shadow names in the enclosing block or the function's named results.",
			"No fix is offered when code follows the select's closing brace on the same line.",
			"A diagnostic has no automatic fix when replacing the select would discard a comment outside the communication and the case body.",
			"A select whose case contains another single-case select gets no fix, so fixes never overlap; once the inner select is fixed, the next run fixes the outer one.",
		},
		Examples: []Example{
			{
				Title: "Receive directly",
				Incorrect: "select {\ncase value := <-results:\n\tprocess(value)\n}",
				Correct: "value := <-results\nprocess(value)",
			},
			{
				Title: "Range over the channel",
				Incorrect: "for {\n\tselect {\n\tcase job := <-jobs:\n\t\trun(job)\n\t}\n}",
				Correct: "for job := range jobs {\n\trun(job)\n}",
			},
		},
	}
}

func (singleCaseSelectRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("single-case-select requires type information")
	}
	statements, err := selectStatementList(node, "single-case-select")
	if err != nil {
		return nil, err
	}
	claimed := rangeLoopSelects(ctx)
	findings := make([]Finding, 0)
	for index, statement := range statements {
		labeled, isLabeled := statement.(*ast.LabeledStmt)
		target := statement
		if isLabeled {
			target = labeled.Stmt
		}
		if loop, isLoop := target.(*ast.ForStmt); isLoop {
			if selection := rangeLoopSelect(loop); selection != nil {
				finding, err := rangeLoopFinding(ctx, loop)
				if err != nil {
					return nil, err
				}
				findings = append(findings, finding)
			}
			continue
		}
		selection, isSelect := target.(*ast.SelectStmt)
		if !isSelect || claimed[selection] {
			continue
		}
		clause := singleCommClause(selection)
		if clause == nil || elaborateSleepCall(ctx.Info(), clause) != nil {
			continue
		}
		finding, err := singleCaseSelectFinding(
			ctx,
			selectInline{
				statements: statements,
				index: index,
				labeled: isLabeled,
				selection: selection,
				clause: clause,
				claimed: claimed,
			},
		)
		if err != nil {
			return nil, err
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

func singleCaseSelectFinding(ctx *TypesContext, inline selectInline) (Finding, error) {
	keyword, err := selectKeywordRange(ctx, inline.selection)
	if err != nil {
		return Finding{}, err
	}
	finding := Finding{
		MessageKey: "single-case-select",
		Message: "a select with a single case is a plain channel " +
			commOperation(inline.clause.Comm),
		Range: keyword,
		Help: "replace the select with its " +
			commOperation(inline.clause.Comm) +
			" followed by the case body",
	}
	commRange, err := ctx.Range(inline.clause.Comm)
	if err != nil {
		return Finding{}, err
	}
	commText, _ := ctx.File().Slice(commRange)
	return inline.attachFix(ctx, finding, singleCaseSelectFix, commText, commRange)
}

func commOperation(comm ast.Stmt) string {
	if _, isSend := comm.(*ast.SendStmt); isSend {
		return "send"
	}
	return "receive"
}

func rangeLoopFinding(ctx *TypesContext, loop *ast.ForStmt) (Finding, error) {
	keyword, err := ctx.PositionRange(loop.For, loop.For + token.Pos(len("for")))
	if err != nil {
		return Finding{}, err
	}
	return Finding{
		MessageKey: "for-select-range",
		Message: "a for loop around a single-case receive select is a for range loop over the channel",
		Range: keyword,
		Help: "use for range over the channel; it also stops when the channel is closed, and an unlabeled break then leaves the loop",
	}, nil
}

// selectStatementList returns the statements of a block, case clause, or
// communication clause.
func selectStatementList(node ast.Node, ruleID string) ([]ast.Stmt, error) {
	switch block := node.(type) {
	case *ast.BlockStmt:
		return block.List, nil
	case *ast.CaseClause:
		return block.Body, nil
	case *ast.CommClause:
		return block.Body, nil
	default:
		return nil, fmt.Errorf(
			"%s requires a block, case clause, or communication clause",
			ruleID,
		)
	}
}

func selectKeywordRange(ctx *TypesContext, selection *ast.SelectStmt) (source.Range, error) {
	return ctx.PositionRange(selection.Select, selection.Select + token.Pos(len("select")))
}

// singleCommClause returns the only clause of a select that has exactly one
// send or receive case and no default.
func singleCommClause(selection *ast.SelectStmt) *ast.CommClause {
	if len(selection.Body.List) != 1 {
		return nil
	}
	clause := selection.Body.List[0].(*ast.CommClause)
	if clause.Comm == nil {
		return nil
	}
	return clause
}

// rangeLoopSelects returns the selects that a reported for range loop owns,
// so the loop is reported instead of its select.
func rangeLoopSelects(ctx *TypesContext) map[*ast.SelectStmt]bool {
	return ctx.memoized(
		"single-case-select-range-loops",
		func() any {
			claimed := make(map[*ast.SelectStmt]bool)
			ast.Inspect(
				ctx.Syntax(),
				func(node ast.Node) bool {
					if loop, isLoop := node.(*ast.ForStmt); isLoop {
						if selection := rangeLoopSelect(loop);
							selection != nil {
							claimed[selection] = true
						}
					}
					return true
				},
			)
			return claimed
		},
	).(map[*ast.SelectStmt]bool)
}

// rangeLoopSelect returns the select of a conditionless for loop that only
// receives one value at a time from a channel expression the loop could
// evaluate once, which a for range loop expresses directly.
func rangeLoopSelect(loop *ast.ForStmt) *ast.SelectStmt {
	if loop.Init != nil || loop.Cond != nil || loop.Post != nil || len(loop.Body.List) != 1 {
		return nil
	}
	selection, isSelect := loop.Body.List[0].(*ast.SelectStmt)
	if !isSelect {
		return nil
	}
	clause := singleCommClause(selection)
	if clause == nil {
		return nil
	}
	var received ast.Expr
	switch comm := clause.Comm.(type) {
	case *ast.ExprStmt:
		received = comm.X
	case *ast.AssignStmt:
		if len(comm.Lhs) != 1 {
			return nil
		}
		received = comm.Rhs[0]
	default:
		return nil
	}
	receive, isReceive := ast.Unparen(received).(*ast.UnaryExpr)
	if !isReceive || receive.Op != token.ARROW || callOrReceive(receive.X) {
		return nil
	}
	return selection
}

// callOrReceive reports whether evaluating the expression calls a function
// or receives from a channel, so evaluating it once differs from evaluating
// it on every iteration.
func callOrReceive(expression ast.Expr) bool {
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CallExpr:
				found = true
			case *ast.UnaryExpr:
				found = node.Op == token.ARROW
			}
			return !found
		},
	)
	return found
}

// selectInline describes replacing a single-case select with a first
// statement followed by the statements of its case body.
type selectInline struct {
	statements []ast.Stmt
	index int
	labeled bool
	selection *ast.SelectStmt
	clause *ast.CommClause
	claimed map[*ast.SelectStmt]bool
}

// attachFix adds the fix that replaces the select with first followed by the
// case body, when that keeps behaviour, compiles, and keeps every comment
// outside the retained range of first.
func (inline selectInline) attachFix(
	ctx *TypesContext,
	finding Finding,
	name string,
	first string,
	firstRange source.Range,
) (Finding, error) {
	if !inline.behaviourPreserved(ctx) {
		return finding, nil
	}
	bodyRange, err := ctx.PositionRange(inline.clause.Colon + 1, inline.selection.Body.Rbrace)
	if err != nil {
		return Finding{}, err
	}
	selectionRange, err := ctx.Range(inline.selection)
	if err != nil {
		return Finding{}, err
	}
	if commentsOutsideRetainedRanges(
		ctx.File().Comments(),
		selectionRange,
		firstRange,
		bodyRange,
	) {
		finding.WithheldFixes = commentWithheldFix(
			name,
			"replacing the select would remove comments",
		)
		return finding, nil
	}
	if codeFollowsOnLine(ctx.File().Bytes()[selectionRange.End:]) {
		return finding, nil
	}
	body, _ := ctx.File().Slice(bodyRange)
	finding.Fixes = []Fix{
		{
			Name: name,
			Safety: FixSafe,
			Edits: []Edit{
				{Range: selectionRange, NewText: first + selectBodySuffix(body)},
			},
		},
	}
	return finding, nil
}

// codeFollowsOnLine reports whether code follows the select on its closing
// line, which a line comment at the end of the case body would then hide.
func codeFollowsOnLine(rest []byte) bool {
	line, _, _ := strings.Cut(string(rest), "\n")
	line = strings.TrimSpace(line)
	return line != "" && !strings.HasPrefix(line, "//")
}

// selectBodySuffix returns the case body to append after the first
// statement, starting on a new line unless the body begins with a line
// comment or a line break.
func selectBodySuffix(body string) string {
	body = strings.TrimRight(body, " \t\r\n")
	rest := strings.TrimLeft(body, " \t")
	if rest == "" ||
		strings.HasPrefix(rest, "\n") ||
		strings.HasPrefix(rest, "\r\n") ||
		strings.HasPrefix(rest, "//") {
		return body
	}
	return "\n" + rest
}

// behaviourPreserved reports whether the case body can run in the enclosing
// block in place of the select: the select has no label, no unlabeled break
// in the body leaves the select, no nested select in the body has its own
// fix, and the names the case declares neither clash with names in the
// enclosing block or in an earlier select that is inlined in the same run,
// nor capture later uses of outer names.
func (inline selectInline) behaviourPreserved(ctx *TypesContext) bool {
	if inline.labeled ||
		!assignsIdentifiersOnly(inline.clause.Comm) ||
		breaksSelect(inline.clause.Body) ||
		inline.containsFixableSelect() {
		return false
	}
	info := ctx.Info()
	clauseScope := info.Scopes[inline.clause]
	names := clauseScope.Names()
	if len(names) == 0 {
		return true
	}
	enclosing := clauseScope.Parent()
	following := inline.statements[inline.index + 1:]
	for _, statement := range following {
		if _, isLabeled := statement.(*ast.LabeledStmt); isLabeled {
			return false
		}
	}
	results := enclosingResultNames(ctx.Syntax(), inline.selection)
	for _, name := range names {
		if results[name] ||
			enclosing.Lookup(name) != nil ||
			inline.earlierSelectDeclares(info, name) ||
			capturesOuterUse(info, enclosing, following, name) {
			return false
		}
	}
	return true
}

// assignsIdentifiersOnly reports whether a receive assignment writes only
// to identifiers. A select evaluates the operands of other assignment
// targets after the receive, but a plain assignment evaluates them before
// it, so moving such an assignment out of the select reorders evaluation.
func assignsIdentifiersOnly(comm ast.Stmt) bool {
	assignment, isAssignment := comm.(*ast.AssignStmt)
	if !isAssignment {
		return true
	}
	for _, target := range assignment.Lhs {
		if _, isIdentifier := target.(*ast.Ident); !isIdentifier {
			return false
		}
	}
	return true
}

// enclosingResultNames returns the named results of the innermost function
// around the select. A declaration moved into the enclosing block with one of
// those names would hide the result from a later bare return.
func enclosingResultNames(file *ast.File, selection *ast.SelectStmt) map[string]bool {
	path, _ := astutil.PathEnclosingInterval(file, selection.Pos(), selection.End())
	var function *ast.FuncType
	for _, node := range path {
		if literal, isLiteral := node.(*ast.FuncLit); isLiteral {
			function = literal.Type
			break
		}
		if declaration, isDeclaration := node.(*ast.FuncDecl); isDeclaration {
			function = declaration.Type
			break
		}
	}
	names := make(map[string]bool)
	if function.Results == nil {
		return names
	}
	for _, field := range function.Results.List {
		for _, name := range field.Names {
			names[name.Name] = true
		}
	}
	return names
}

// earlierSelectDeclares reports whether an earlier single-case select in
// the same block declares name in its case, so its own fix would move that
// name into the enclosing block in the same run.
func (inline selectInline) earlierSelectDeclares(info *types.Info, name string) bool {
	for _, statement := range inline.statements[:inline.index] {
		if labeled, isLabeled := statement.(*ast.LabeledStmt); isLabeled {
			statement = labeled.Stmt
		}
		selection, isSelect := statement.(*ast.SelectStmt)
		if !isSelect {
			continue
		}
		clause := singleCommClause(selection)
		if clause != nil && info.Scopes[clause].Lookup(name) != nil {
			return true
		}
	}
	return false
}

// containsFixableSelect reports whether the case contains another
// single-case select that gets its own fix, whose edit would overlap.
func (inline selectInline) containsFixableSelect() bool {
	found := false
	ast.Inspect(
		inline.clause,
		func(node ast.Node) bool {
			if selection, isSelect := node.(*ast.SelectStmt);
				isSelect &&
					!inline.claimed[selection] &&
					singleCommClause(selection) != nil {
				found = true
			}
			return !found
		},
	)
	return found
}

// breaksSelect reports whether an unlabeled break in the statements leaves
// the enclosing select rather than a nested loop, switch, or select.
func breaksSelect(statements []ast.Stmt) bool {
	found := false
	for _, statement := range statements {
		ast.Inspect(
			statement,
			func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.FuncLit,
					*ast.ForStmt,
					*ast.RangeStmt,
					*ast.SwitchStmt,
					*ast.TypeSwitchStmt,
					*ast.SelectStmt:
					return false
				case *ast.BranchStmt:
					found = found ||
						node.Tok == token.BREAK && node.Label == nil
				}
				return !found
			},
		)
	}
	return found
}

// capturesOuterUse reports whether a later statement uses an object named
// name from the enclosing block or an outer scope, which a declaration moved
// into the enclosing block would capture.
func capturesOuterUse(
	info *types.Info,
	enclosing *types.Scope,
	following []ast.Stmt,
	name string,
) bool {
	found := false
	for _, statement := range following {
		ast.Inspect(
			statement,
			func(node ast.Node) bool {
				identifier, isIdentifier := node.(*ast.Ident)
				if !isIdentifier || identifier.Name != name {
					return !found
				}
				object := info.Uses[identifier]
				if object != nil && scopeEncloses(object.Parent(), enclosing) {
					found = true
				}
				return !found
			},
		)
	}
	return found
}

// scopeEncloses reports whether outer is scope or one of its parents.
func scopeEncloses(outer, scope *types.Scope) bool {
	if outer == nil {
		return false
	}
	for current := scope; current != nil; current = current.Parent() {
		if current == outer {
			return true
		}
	}
	return false
}
