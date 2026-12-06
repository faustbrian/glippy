package rules

import "go/ast"

// enclosingFunctionBody returns the body of the innermost function
// declaration or literal in file that contains node.
func enclosingFunctionBody(file *ast.File, node ast.Node) *ast.BlockStmt {
	if file == nil {
		return nil
	}
	var body *ast.BlockStmt
	ast.Inspect(
		file,
		func(candidate ast.Node) bool {
			if candidate == nil ||
				candidate.Pos() > node.Pos() ||
				candidate.End() < node.End() {
				return false
			}
			switch function := candidate.(type) {
			case *ast.FuncDecl:
				body = function.Body
			case *ast.FuncLit:
				body = function.Body
			}
			return true
		},
	)
	return body
}
