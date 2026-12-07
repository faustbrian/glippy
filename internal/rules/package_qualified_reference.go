package rules

import (
	"go/ast"
	"go/types"
	"path/filepath"
	"strings"
)

// packageQualifiedObject returns the package-level object a selector such
// as flag.Parse names through an import, or nil when the selector is a
// field or method selection.
func packageQualifiedObject(info *types.Info, selector *ast.SelectorExpr) types.Object {
	qualifier, _ := ast.Unparen(selector.X).(*ast.Ident)
	if qualifier == nil {
		return nil
	}
	if _, imported := info.Uses[qualifier].(*types.PkgName); !imported {
		return nil
	}
	return info.Uses[selector.Sel]
}

// libraryFile reports whether a file belongs to a package other than main
// and is not a _test.go file.
func libraryFile(ctx *TypesContext) bool {
	return ctx.Package().Name() != "main" &&
		!strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go")
}
