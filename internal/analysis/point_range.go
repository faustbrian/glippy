package analysis

import (
	"go/ast"
	"go/token"

	"github.com/faustbrian/glippy/internal/source"
)

// pointNodeEnd returns the end of the code an upstream analyzer meant when it
// reported a diagnostic at position alone, so the diagnostic underlines the
// code at fault. The start never moves, so suppressions and baseline
// fingerprints that read it keep matching.
//
// The end is that of the outermost expression or simple statement that starts
// at position. That node can still span several lines: a function literal, or
// a go, defer or assignment statement whose call takes one, is underlined to
// the literal's closing brace, and a function declaration's func keyword
// starts its signature, which is underlined up to the results. Blocks, if,
// for, switch, select, case and labeled statements are never chosen, so a
// position at their keyword keeps its point. The keyword of a package-level
// declaration such as var or type is underlined alone, while a declaration
// inside a function is a statement and is underlined whole. A comment that
// starts at position is underlined whole. A position inside an expression
// that starts no node, such as a call's opening parenthesis or a binary
// operator, extends to the end of that expression. Any other position keeps
// its point.
func pointNodeEnd(file *ast.File, position token.Pos) token.Pos {
	if file == nil || position < file.FileStart || position > file.FileEnd {
		return position
	}
	end := position
	var innermost ast.Node
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if node == nil || end != position {
				return false
			}
			if node.Pos() > position || node.End() <= position {
				return false
			}
			if declaration, ok := node.(*ast.GenDecl);
				ok && declaration.TokPos == position {
				end = position + token.Pos(len(declaration.Tok.String()))
				return false
			}
			if node.Pos() == position && pointWidenable(node) {
				end = node.End()
				return false
			}
			innermost = node
			return true
		},
	)
	if end != position {
		return end
	}
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if comment.Pos() == position {
				return comment.End()
			}
		}
	}
	if _, expression := innermost.(ast.Expr); expression {
		return innermost.End()
	}
	return position
}

// pointNodeEndInFiles applies pointNodeEnd to the file that holds position.
func pointNodeEndInFiles(files []*ast.File, position token.Pos) token.Pos {
	for _, file := range files {
		if file != nil && file.FileStart <= position && position <= file.FileEnd {
			return pointNodeEnd(file, position)
		}
	}
	return position
}

// pointSyntax is one source file's syntax, parsed once for every zero-width
// diagnostic in it.
type pointSyntax struct {
	tokenFile *token.File
	syntax *ast.File
}

// pointSyntaxes parses each source file at most once, on first use.
type pointSyntaxes map[*source.File]*pointSyntax

// widen widens a zero-width physical range in file as pointNodeEnd does and
// reports whether it did. Any other range, and a range in a file that does not
// parse, is returned unchanged.
func (s pointSyntaxes) widen(file *source.File, sourceRange source.Range) (source.Range, bool) {
	if sourceRange.Start != sourceRange.End {
		return sourceRange, false
	}
	parsed, found := s[file]
	if !found {
		_ = file.ReadSyntaxView(
			func(fileSet *token.FileSet, syntax *ast.File) error {
				parsed = &pointSyntax{
					tokenFile: fileSet.File(syntax.Pos()),
					syntax: syntax,
				}
				return nil
			},
		)
		s[file] = parsed
	}
	if parsed == nil {
		return sourceRange, false
	}
	position := parsed.tokenFile.Pos(sourceRange.Start)
	sourceRange.End = widenedPhysicalEnd(
		file,
		parsed.tokenFile.Offset(pointNodeEnd(parsed.syntax, position)),
	)
	return sourceRange, sourceRange.End != sourceRange.Start
}

// widenedPhysicalEnd moves the end pointNodeEnd chose to the physical end
// of the token it falls inside. ast.Comment.End counts the comment text,
// from which the scanner strips carriage returns, so a widened point at a
// block comment spanning CRLF line endings would otherwise end short. It
// applies only to ends glippy widened itself, never to an analyzer's own
// span, which may legitimately end inside a token.
func widenedPhysicalEnd(file *source.File, end int) int {
	return file.NodeEnd(end)
}

func pointWidenable(node ast.Node) bool {
	switch node.(type) {
	case *ast.BlockStmt,
		*ast.IfStmt,
		*ast.ForStmt,
		*ast.RangeStmt,
		*ast.SwitchStmt,
		*ast.TypeSwitchStmt,
		*ast.SelectStmt,
		*ast.CaseClause,
		*ast.CommClause,
		*ast.LabeledStmt:
		return false
	case ast.Expr, ast.Stmt:
		return true
	default:
		return false
	}
}
