package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

type pathTraversalRule struct{}

// NewPathTraversalRule constructs the rule for file paths built from request
// input or archive entry names without a containment check.
func NewPathTraversalRule() Rule {
	return pathTraversalRule{}
}

func (pathTraversalRule) Metadata() Metadata {
	return securityMetadata(
		"path-traversal",
		"detects file paths built from request input or archive entry names without a containment check",
		"A path taken from an HTTP request, or the name of a zip or tar entry, can contain .. elements or be absolute, so joining it to a base directory can still name any file on the machine: the request reads or deletes files outside the base, and an archive writes outside its extraction directory (zip slip). filepath.Join and filepath.Clean do not prevent this. Check the name with filepath.IsLocal or filepath.Localize, check the joined path against the base with filepath.Rel or strings.HasPrefix, keep only filepath.Base of it, or open it through an os.Root, which confines every path to one directory. gosec reports these as G304 and G305.",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"Request input is read only from the *http.Request parameters of the function or of function literals inside it; a request passed through a struct, a helper, or a context value is not followed.",
			"Values are followed through assignments, range statements, concatenation, conversions, selectors, methods called on them, and the string functions of fmt, strings, path, path/filepath, and net/url, within one function declaration; values returned from other functions are not.",
			"A variable passed anywhere in the function to filepath.IsLocal, filepath.Localize, filepath.Rel, filepath.IsAbs, strings.HasPrefix, or strings.Contains counts as checked, whether or not the check guards the file call; an archive entry's Name or Linkname counts as checked when it is passed to one of them or assigned into a checked variable.",
			"The file calls are os.Open, OpenFile, Create, ReadFile, WriteFile, ReadDir, Remove, RemoveAll, Mkdir, MkdirAll, Rename, Symlink, Link, Chmod, Chtimes, and Truncate, and the name argument of net/http ServeFile; os.Root methods are not reported.",
			"Test files and function literals outside a function declaration are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Confine the name to the base directory",
			Incorrect: "data, err := os.ReadFile(filepath.Join(base, r.URL.Query().Get(\"file\")))",
			Correct: "root, err := os.OpenRoot(base)\nif err != nil {\n\treturn err\n}\ndefer root.Close()\nfile, err := root.Open(r.URL.Query().Get(\"file\"))",
		},
	)
}

var pathTraversalSinks = map[string]bool{
	"Open": true,
	"OpenFile": true,
	"Create": true,
	"ReadFile": true,
	"WriteFile": true,
	"ReadDir": true,
	"Remove": true,
	"RemoveAll": true,
	"Mkdir": true,
	"MkdirAll": true,
	"Rename": true,
	"Symlink": true,
	"Link": true,
	"Chmod": true,
	"Chtimes": true,
	"Truncate": true,
}

func (pathTraversalRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"path-traversal requires a function declaration and type information",
		)
	}
	if declaration.Body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	input := newUntrustedInput(info, declaration.Type.Params, declaration.Body, isPathValidator)
	if len(input.requests) == 0 && !mentionsArchiveEntries(info, declaration.Body) {
		return nil, nil
	}
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || failure != nil {
				return failure == nil
			}
			for _, argument := range pathTraversalArguments(info, call) {
				kind := input.kind(argument)
				if kind == 0 {
					continue
				}
				range_, err := ctx.Range(argument)
				if err != nil {
					failure = err
					return false
				}
				finding := Finding{
					MessageKey: "request-path",
					Message: "a file path is built from request input without checking that it stays inside its directory",
					Range: range_,
					Help: "check the name with filepath.IsLocal, or open it through an os.Root",
				}
				if kind & taintRequest == 0 {
					finding.MessageKey = "archive-path"
					finding.Message = "a file path is built from an archive entry name without checking that it stays inside the extraction directory"
					finding.Help = "reject names that fail filepath.IsLocal, or extract through an os.Root"
				}
				findings = append(findings, finding)
			}
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// pathTraversalArguments returns the path arguments of a recognized file call.
func pathTraversalArguments(info *types.Info, call *ast.CallExpr) []ast.Expr {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return nil
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || signature.Recv() != nil {
		return nil
	}
	switch function.Pkg().Path() {
	case "os":
		if !pathTraversalSinks[function.Name()] {
			return nil
		}
		arguments := make([]ast.Expr, 0, 2)
		for index := 0;
			index < signature.Params().Len() && index < len(call.Args);
			index++ {
			basic, _ := signature.Params().At(index).Type().(*types.Basic)
			if basic != nil && basic.Kind() == types.String {
				arguments = append(arguments, call.Args[index])
			}
		}
		return arguments
	case "net/http":
		if function.Name() == "ServeFile" && len(call.Args) == 3 {
			return call.Args[2:]
		}
	}
	return nil
}

func isPathValidator(function *types.Func) bool {
	if function.Pkg() == nil {
		return false
	}
	switch function.Pkg().Path() {
	case "path/filepath":
		return function.Name() == "IsLocal" ||
			function.Name() == "Localize" ||
			function.Name() == "Rel" ||
			function.Name() == "IsAbs"
	case "strings":
		return function.Name() == "HasPrefix" || function.Name() == "Contains"
	}
	return false
}

func mentionsArchiveEntries(info *types.Info, body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if selector, ok := node.(*ast.SelectorExpr);
				ok && isArchiveEntryName(info, selector) {
				found = true
			}
			return !found
		},
	)
	return found
}
