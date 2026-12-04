package rules

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

type commentedOutCodeRule struct{}

// NewCommentedOutCodeRule constructs the rule for comment blocks that parse
// as Go statements or declarations.
func NewCommentedOutCodeRule() Rule {
	return commentedOutCodeRule{}
}

func (commentedOutCodeRule) Metadata() Metadata {
	return Metadata{
		ID: "commented-out-code",
		Summary: "detects comment blocks that are commented-out Go code",
		Documentation: "Code kept in comments is dead: the compiler never checks it, so it drifts from the code around it, and readers cannot tell whether it is a reminder, an alternative, or an accident. Version control already keeps old code. A comment block whose text parses as Go statements or declarations that do something, such as calls, assignments, control flow, or declarations, is reported.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"Doc comments are not inspected, because their indented blocks are deliberate examples; nor are comments that share a line with code, directive comments, the cgo preamble, or example output.",
			"A block counts as code only when all of it parses as Go and it contains a call, assignment, increment, send, declaration, or control-flow statement; bare identifiers and labeled prose such as TODO: notes do not count.",
			"No fix is offered because the block may be a deliberate note that only needs rewording.",
		},
		Examples: []Example{
			{
				Title: "Delete commented-out code",
				Incorrect: "func run() {\n\t// legacyCleanup(ctx)\n\tcleanup(ctx)\n}",
				Correct: "func run() {\n\tcleanup(ctx)\n}",
			},
		},
	}
}

func (commentedOutCodeRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf("commented-out-code requires a file and source context")
	}
	excluded := make(map[*ast.CommentGroup]bool)
	ast.Inspect(
		file,
		func(current ast.Node) bool {
			if group := documentationGroup(current); group != nil {
				excluded[group] = true
			}
			if declaration, ok := current.(*ast.GenDecl);
				ok && declaration.Tok == token.IMPORT {
				for _, spec := range declaration.Specs {
					// The comment above import "C" is the cgo preamble.
					if imported, ok := spec.(*ast.ImportSpec);
						ok && imported.Path.Value == `"C"` {
						excluded[declaration.Doc] = true
						excluded[imported.Doc] = true
					}
				}
			}
			return true
		},
	)
	excluded[file.Doc] = true
	source := ctx.File().Bytes()
	findings := make([]Finding, 0)
	for _, group := range file.Comments {
		if excluded[group] {
			continue
		}
		for _, run := range commentRuns(group) {
			range_, err := ctx.PositionRange(run[0].Pos(), run[len(run) - 1].End())
			if err != nil {
				return nil, err
			}
			if !startsLine(source, range_.Start) {
				continue
			}
			text, ok := commentText(run)
			if !ok || !parsesAsCode(text) {
				continue
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "commented-out-code",
					Message: "comment block is commented-out Go code",
					Range: range_,
					Help: "delete the code, which version control keeps, or explain the intent in prose",
				},
			)
		}
	}
	return findings, nil
}

// commentRuns splits a comment group at directive comments, which are never
// code to remove and may suppress the comments after them.
func commentRuns(group *ast.CommentGroup) [][]*ast.Comment {
	runs := make([][]*ast.Comment, 0, 1)
	current := make([]*ast.Comment, 0, len(group.List))
	for _, comment := range group.List {
		if strings.HasPrefix(comment.Text, "//") &&
			directiveComment(strings.TrimPrefix(comment.Text, "//")) {
			if len(current) != 0 {
				runs = append(runs, current)
			}
			current = make([]*ast.Comment, 0, len(group.List))
			continue
		}
		current = append(current, comment)
	}
	if len(current) != 0 {
		runs = append(runs, current)
	}
	return runs
}

// startsLine reports whether only spaces and tabs precede the offset on its
// line, so the comment does not trail code.
func startsLine(source []byte, offset int) bool {
	for index := offset - 1; index >= 0; index-- {
		switch source[index] {
		case '\n':
			return true
		case ' ', '\t':
			continue
		default:
			return false
		}
	}
	return true
}

// commentText returns a run's text without comment markers, or false when
// the run is example output, which is never code to remove.
func commentText(run []*ast.Comment) (string, bool) {
	lines := make([]string, 0, len(run))
	for _, comment := range run {
		text := comment.Text
		if strings.HasPrefix(text, "/*") {
			lines = append(
				lines,
				strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/"),
			)
			continue
		}
		lines = append(lines, strings.TrimPrefix(strings.TrimPrefix(text, "//"), " "))
	}
	joined := strings.Join(lines, "\n")
	first := strings.TrimSpace(joined)
	if strings.HasPrefix(first, "Output:") || strings.HasPrefix(first, "Unordered output:") {
		return "", false
	}
	return joined, strings.TrimSpace(joined) != ""
}

func directiveComment(body string) bool {
	if body == "" || body[0] == ' ' || body[0] == '\t' {
		return strings.HasPrefix(strings.TrimSpace(body), "+build")
	}
	for _, prefix := range
		[]string{
			"go:",
			"line ",
			"export ",
			"extern ",
			"glippy:",
			"nolint",
			"lint:",
			"#",
			"+build",
		} {
		if strings.HasPrefix(body, prefix) {
			return true
		}
	}
	return false
}

// parsesAsCode reports whether text parses as a Go statement list or as Go
// declarations and does something a reader would run.
func parsesAsCode(text string) bool {
	fileSet := token.NewFileSet()
	if file, err := parser.ParseFile(
		fileSet,
		"",
		"package p\nfunc _() {\n" + text + "\n}\n",
		parser.SkipObjectResolution,
	);
		err == nil && len(file.Decls) == 1 {
		if function, ok := file.Decls[0].(*ast.FuncDecl); ok && function.Body != nil {
			for _, statement := range function.Body.List {
				if codeStatement(statement) {
					return true
				}
			}
		}
		return false
	}
	file, err := parser.ParseFile(
		fileSet,
		"",
		"package p\n" + text + "\n",
		parser.SkipObjectResolution,
	)
	return err == nil && len(file.Decls) != 0
}

func codeStatement(statement ast.Stmt) bool {
	switch value := statement.(type) {
	case *ast.AssignStmt:
		// Prose such as "2 * x = y" parses but assigns to no variable.
		for _, target := range value.Lhs {
			if !assignableShape(target) {
				return false
			}
		}
		return true
	case *ast.IncDecStmt:
		return assignableShape(value.X)
	case *ast.DeclStmt,
		*ast.GoStmt,
		*ast.DeferStmt,
		*ast.IfStmt,
		*ast.ForStmt,
		*ast.RangeStmt,
		*ast.SwitchStmt,
		*ast.TypeSwitchStmt,
		*ast.SelectStmt,
		*ast.SendStmt:
		return true
	case *ast.ReturnStmt:
		return len(value.Results) != 0
	case *ast.ExprStmt:
		switch expression := ast.Unparen(value.X).(type) {
		case *ast.CallExpr:
			return true
		case *ast.UnaryExpr:
			return expression.Op == token.ARROW
		}
	case *ast.LabeledStmt:
		// A labeled loop is code; "TODO: fix(x)" is prose that parses.
		switch value.Stmt.(type) {
		case *ast.ForStmt,
			*ast.RangeStmt,
			*ast.SwitchStmt,
			*ast.TypeSwitchStmt,
			*ast.SelectStmt:
			return true
		}
	case *ast.BlockStmt:
		for _, nested := range value.List {
			if codeStatement(nested) {
				return true
			}
		}
	}
	return false
}

// assignableShape reports whether an expression has the shape of a variable,
// field, element, or pointer target.
func assignableShape(expression ast.Expr) bool {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return assignableShape(value.X)
	case *ast.IndexExpr:
		return assignableShape(value.X)
	case *ast.StarExpr:
		return assignableShape(value.X)
	}
	return false
}
