package analysis

import (
	"go/ast"
	"go/token"

	"github.com/faustbrian/glippy/internal/source"
)

// pointNodeEnd returns the end of the outermost expression or statement that
// starts at position in file, so a diagnostic an upstream analyzer reported
// at a position alone underlines the code at fault. Blocks, statements with
// a body and declarations are never chosen, because they reach far beyond the
// reported construct; a position that starts no other expression or
// statement keeps its point. The start never moves, so suppressions and
// baseline fingerprints that read it keep matching.
func pointNodeEnd(file *ast.File, position token.Pos) token.Pos {
	end := position
	if file == nil || position < file.FileStart || position > file.FileEnd {
		return end
	}
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if node == nil || end != position {
				return false
			}
			if node.Pos() > position || node.End() <= position {
				return false
			}
			if node.Pos() == position && pointWidenable(node) {
				end = node.End()
				return false
			}
			return true
		},
	)
	return end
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

// pointSourceRange widens a zero-width physical range in file as pointNodeEnd
// does, reading the file's own syntax. Any other range, and a range in a file
// that does not parse, is returned unchanged.
func pointSourceRange(file *source.File, sourceRange source.Range) source.Range {
	if sourceRange.Start != sourceRange.End {
		return sourceRange
	}
	_ = file.ReadSyntaxView(
		func(fileSet *token.FileSet, syntax *ast.File) error {
			tokenFile := fileSet.File(syntax.Pos())
			position := tokenFile.Pos(sourceRange.Start)
			sourceRange.End = tokenFile.Offset(pointNodeEnd(syntax, position))
			return nil
		},
	)
	return sourceRange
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
