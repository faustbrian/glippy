package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
)

type redundantJumpRule struct{}

const (
	redundantBreakFix = "remove-break"
	redundantReturnFix = "remove-return"
)

// NewRedundantJumpRule constructs the rule for a break that ends a switch case
// and a return that ends a function without results.
func NewRedundantJumpRule() Rule {
	return redundantJumpRule{}
}

func (redundantJumpRule) Metadata() Metadata {
	return Metadata{
		ID: "redundant-jump",
		Summary: "detects a break at the end of a switch case or a return at the end of a function without results",
		Documentation: "A Go switch case never falls through into the next case, so an unlabeled break as its last statement does nothing. A function without results returns when its body ends, so a bare return as its last statement does nothing. Both suggest to readers that control flow would otherwise continue. This is Staticcheck's S1023.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: redundantBreakFix,
				Description: "remove the break statement",
				Safety: FixSafe,
			},
			{
				Name: redundantReturnFix,
				Description: "remove the return statement",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"As in Staticcheck, a break is reported only as the last statement of an expression or type switch case with at least one other statement; a case that holds only a break, a labeled break, a break nested in another statement, and a select case are not reported.",
			"Unlike Staticcheck, a break that ends a case of an expression switch written directly in a loop body is left to ineffective-break, because it more likely means to leave the loop and removing it would hide that.",
			"As in Staticcheck, a return is reported only as the last statement of the body of a function declaration or literal whose signature has no result list; a labeled return is not reported.",
			"A diagnostic has no automatic fix when a comment sits on its own line before the statement or on the same line after it, because removing the statement would remove or move that comment.",
		},
		Examples: []Example{
			{
				Title: "End a switch case without break",
				Incorrect: "case 1:\n\tprintln()\n\tbreak",
				Correct: "case 1:\n\tprintln()",
			},
			{
				Title: "End a function without return",
				Incorrect: "func run() {\n\tprintln()\n\treturn\n}",
				Correct: "func run() {\n\tprintln()\n}",
			},
		},
	}
}

func (redundantJumpRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	if ctx == nil {
		return nil, fmt.Errorf("redundant-jump requires a syntax context")
	}
	var signature *ast.FuncType
	var body *ast.BlockStmt
	switch value := node.(type) {
	case *ast.FuncDecl:
		signature, body = value.Type, value.Body
	case *ast.FuncLit:
		signature, body = value.Type, value.Body
	default:
		return nil, fmt.Errorf("redundant-jump requires a function declaration or literal")
	}
	if body == nil {
		return nil, nil
	}
	jumps := redundantBreaks(body)
	if jump, found := redundantReturn(signature, body); found {
		jumps = append(jumps, jump)
	}
	findings := make([]Finding, 0, len(jumps))
	for _, jump := range jumps {
		finding, err := redundantJumpFinding(ctx, jump)
		if err != nil {
			return nil, err
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

func redundantJumpFinding(ctx *Context, jump redundantJump) (Finding, error) {
	region, err := ctx.PositionRange(jump.after, jump.statement.End())
	if err != nil {
		return Finding{}, err
	}
	statementStart := region.End - int(jump.statement.End() - jump.statement.Pos())
	finding := Finding{
		MessageKey: jump.messageKey,
		Message: jump.message,
		Range: source.Range{Start: statementStart, End: region.End},
		Help: "remove the " + jump.keyword + " statement",
	}
	removed, removable := jumpRemovalRange(ctx.File(), region, statementStart)
	if !removable {
		finding.WithheldFixes = commentWithheldFix(
			jump.fix,
			"removing the " +
				jump.keyword +
				" statement would remove or move a comment",
		)
		return finding, nil
	}
	finding.Fixes = []Fix{
		{Name: jump.fix, Safety: FixSafe, Edits: []Edit{{Range: removed, NewText: ""}}},
	}
	return finding, nil
}

// redundantJump is a final statement that transfers control where control
// would go anyway.
type redundantJump struct {
	// after is the end of the statement before the jump, or the position just
	// after the token that opens the body.
	after token.Pos
	statement ast.Stmt
	keyword string
	messageKey string
	message string
	fix string
}

// redundantBreaks returns the final unlabeled breaks of switch cases in the
// function body, outside nested function literals, which the rule visits
// separately. A case of an expression switch that is a direct statement of a
// loop body is left to ineffective-break, because its break more likely means
// to leave the loop.
func redundantBreaks(body *ast.BlockStmt) []redundantJump {
	loopOwned := make(map[*ast.CaseClause]bool)
	jumps := make([]redundantJump, 0)
	ast.Inspect(
		body,
		func(current ast.Node) bool {
			switch value := current.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ForStmt, *ast.RangeStmt:
				loop, _ := loopBody(value)
				for _, statement := range loop.List {
					if switchStatement, isSwitch := statement.(*ast.SwitchStmt);
						isSwitch {
						for _, item := range switchStatement.Body.List {
							clause, _ := item.(*ast.CaseClause)
							loopOwned[clause] = true
						}
					}
				}
			case *ast.CaseClause:
				if jump, found := redundantBreak(value);
					found && !loopOwned[value] {
					jumps = append(jumps, jump)
				}
			}
			return true
		},
	)
	return jumps
}

func redundantBreak(clause *ast.CaseClause) (redundantJump, bool) {
	if len(clause.Body) < 2 {
		return redundantJump{}, false
	}
	last, _ := clause.Body[len(clause.Body) - 1].(*ast.BranchStmt)
	if last == nil || last.Tok != token.BREAK || last.Label != nil {
		return redundantJump{}, false
	}
	return redundantJump{
		after: clause.Body[len(clause.Body) - 2].End(),
		statement: last,
		keyword: "break",
		messageKey: "redundant-break",
		message: "break at the end of a switch case is redundant",
		fix: redundantBreakFix,
	}, true
}

func redundantReturn(signature *ast.FuncType, body *ast.BlockStmt) (redundantJump, bool) {
	if signature.Results != nil || len(body.List) == 0 {
		return redundantJump{}, false
	}
	last, _ := body.List[len(body.List) - 1].(*ast.ReturnStmt)
	if last == nil {
		return redundantJump{}, false
	}
	after := body.Lbrace + 1
	if len(body.List) > 1 {
		after = body.List[len(body.List) - 2].End()
	}
	return redundantJump{
		after: after,
		statement: last,
		keyword: "return",
		messageKey: "redundant-return",
		message: "return at the end of a function without results is redundant",
		fix: redundantReturnFix,
	}, true
}

// jumpRemovalRange returns the range that removes the statement ending the
// region together with the separator before it. Comments that trail the
// previous statement on its line are kept. A comment on its own line before
// the statement, or after the statement on its line, makes the removal unsafe.
func jumpRemovalRange(
	file *source.File,
	region source.Range,
	statementStart int,
) (source.Range, bool) {
	// The region and the rest of its last line are valid physical source.
	text, _ := file.Slice(source.Range{Start: region.Start, End: int(file.ByteSize())})
	lineEnd := region.End
	if newline := strings.IndexByte(text[region.End - region.Start:], '\n'); newline >= 0 {
		lineEnd = region.End + newline
	}
	start := region.Start
	for _, comment := range file.Comments() {
		switch {
		case comment.Range.Start >= region.End && comment.Range.Start < lineEnd:
			return source.Range{}, false
		case comment.Range.Start < region.Start || comment.Range.Start >= statementStart:
			continue
		case strings.Contains(text[:comment.Range.Start - region.Start], "\n"):
			return source.Range{}, false
		default:
			start = max(start, comment.Range.End)
		}
	}
	return source.Range{Start: start, End: region.End}, true
}
