package rules

import (
	"go/ast"
	"strings"
)

// isGoDirective reports whether a // comment is a directive as go/ast's
// CommentGroup.Text defines it: //line, //extern and //export followed by a
// space, or //x:y with a lower-case or digit word before the colon and a
// lower-case letter or digit right after it.
func isGoDirective(text string) bool {
	body, line := strings.CutPrefix(text, "//")
	if !line {
		return false
	}
	if strings.HasPrefix(body, "line ") ||
		strings.HasPrefix(body, "extern ") ||
		strings.HasPrefix(body, "export ") {
		return true
	}
	colon := strings.Index(body, ":")
	if colon <= 0 || colon + 1 >= len(body) {
		return false
	}
	for index := 0; index <= colon + 1; index++ {
		character := body[index]
		if index != colon &&
			!('a' <= character && character <= 'z' ||
				'0' <= character && character <= '9') {
			return false
		}
	}
	return true
}

// textBearingCommentGroups returns the comment groups whose text a tool
// reads as data: an example's Output: or Unordered output: group, whose text
// go test compares with the output, and the doc of an import "C"
// declaration or spec, which cgo compiles as C.
func textBearingCommentGroups(file *ast.File) map[*ast.CommentGroup]bool {
	groups := make(map[*ast.CommentGroup]bool)
	for _, group := range file.Comments {
		first := strings.TrimSpace(strings.TrimPrefix(group.List[0].Text, "//"))
		if strings.HasPrefix(first, "Output:") ||
			strings.HasPrefix(first, "Unordered output:") {
			groups[group] = true
		}
	}
	for _, declaration := range file.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range general.Specs {
			imported, ok := spec.(*ast.ImportSpec)
			if !ok || imported.Path.Value != `"C"` {
				continue
			}
			if general.Doc != nil {
				groups[general.Doc] = true
			}
			if imported.Doc != nil {
				groups[imported.Doc] = true
			}
		}
	}
	return groups
}
