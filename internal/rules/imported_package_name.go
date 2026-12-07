package rules

import (
	"go/ast"
	"go/token"
	"go/types"
	"strconv"
)

// importedPackageName returns the name under which the file imports, or would
// import as name, the package at path, and whether that name refers to the
// package at the position, so a fix that calls into it compiles there.
func importedPackageName(
	ctx *TypesContext,
	file *ast.File,
	position token.Pos,
	path string,
	name string,
) (string, bool) {
	for _, spec := range file.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return "", false
		}
		local := ""
		if spec.Name != nil {
			local = spec.Name.Name
		}
		switch {
		case imported == path && (local == "_" || local == "."):
			return "", false
		case imported == path && local != "":
			name = local
		case imported != path && local == name:
			return "", false
		}
	}
	if ctx.Package() == nil {
		return "", false
	}
	scope := ctx.Package().Scope().Innermost(position)
	if scope == nil {
		return "", false
	}
	_, object := scope.LookupParent(name, position)
	if object == nil {
		return name, true
	}
	imported, ok := object.(*types.PkgName)
	return name, ok && imported.Imported().Path() == path
}
