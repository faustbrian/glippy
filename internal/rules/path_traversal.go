package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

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
		"A path taken from an HTTP request, or the name of a zip or tar entry, can contain .. elements or be absolute, so joining it to a base directory can still name any file on the machine: the request reads or deletes files outside the base, and an archive writes outside its extraction directory (zip slip). filepath.Join and filepath.Clean do not prevent this. Check the name with filepath.IsLocal, filepath.Localize, or fs.ValidPath, check the joined and cleaned path against the base with strings.HasPrefix, keep only filepath.Base of it, or open it through an os.Root, which confines every path to one directory. gosec reports these as G304 and G305.",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"Request input is read only from the *http.Request parameters of the function or of function literals inside it; a request passed through a struct, a helper, or a context value is not followed, nor are router parameters such as gorilla mux.Vars or chi.URLParam. Body and Method are not treated as path input.",
			"Values are followed through assignments, range statements, concatenation, conversions, selectors, methods called on them, and the string functions of fmt, strings, path, path/filepath, and net/url, within one function declaration; values stored in struct fields or returned from other functions are not. An assignment takes effect at the end of its statement, so name = strings.TrimSpace(name) keeps the taint. At a use, the last assignment whose block encloses the use counts, together with every later assignment in a nested block that does not end in return, a branch statement, or panic: an assignment inside an if adds to the taint, one in an early-return branch does not reach code after it, and loops are not followed back to their start. Numeric and boolean values carry no taint, nor do range keys over a slice, array, string, or integer.",
			"A check counts when it sits in a condition, or its result is assigned to a variable a condition reads: filepath.IsLocal, filepath.Localize, fs.ValidPath, filepath.Base or path.Base of a variable compared with == or != to the same variable, strings.Contains with a constant containing .., and strings.HasPrefix on a value built by Join, Clean, Rel, Abs, or EvalSymlinks. filepath.Rel alone does not count, since it succeeds for paths outside the base, and neither does strings.HasPrefix of an uncleaned name with \"..\", since a/../../x passes it. It covers the checked variable and the variables it was built from everywhere in the function, whether or not the check guards the file call. filepath.IsAbs alone does not count; for a tar Linkname it counts together with a check on a variable built from it.",
			"filepath.Base and path.Base end the chain, and so does path.Clean or filepath.Clean of a concatenation whose leading constant is exactly / or \\ when the result, possibly through FromSlash or ToSlash, is joined onto an untainted base, the http.Dir idiom; Clean(\"/srv/files/\"+name) and a bare Clean(\"/\"+name) are reported. multipart.FileHeader.Filename and (*multipart.Part).FileName are already base names and are not tracked. Base and the multipart names can still be \"..\" or \".\", which names the base directory's parent or the base itself; the rule accepts that, so a caller that must not touch the parent still has to reject those names.",
			"The file calls are os.Open, OpenFile, Create, ReadFile, WriteFile, ReadDir, Remove, RemoveAll, Mkdir, MkdirAll, Rename, Symlink, Link, Chmod, Chown, Lchown, Chtimes, and Truncate, io/ioutil ReadFile, WriteFile, and ReadDir, and the name argument of net/http ServeFile. ServeFile rejects .. in the request's URL path itself, so a name joined onto a constant or untainted base from the URL path or PathValue is not reported there, while ServeFile(w, r, r.URL.Path) is. os.Root methods are not reported, and an untrusted root passed to os.DirFS or http.Dir is not seen.",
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
	"Chown": true,
	"Lchown": true,
	"Chtimes": true,
	"Truncate": true,
}

var pathTraversalPolicy = taintPolicy{ends: endsPathChain, checks: pathChecks}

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
	if !hasUntrustedSources(info, declaration.Type.Params, declaration.Body) {
		return nil, nil
	}
	input := newUntrustedInput(
		info,
		declaration.Type.Params,
		declaration.Body,
		pathTraversalPolicy,
	)
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || failure != nil {
				return failure == nil
			}
			arguments, serveFile := pathTraversalArguments(info, call)
			for _, argument := range arguments {
				kind := input.kind(argument)
				if serveFile &&
					kind &^ taintRequestPath == 0 &&
					joinedOntoBase(input, argument) {
					kind = 0
				}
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
				if kind & (taintRequest | taintRequestPath) == 0 {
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

// pathTraversalArguments returns the path arguments of a recognized file
// call, and whether the call is http.ServeFile.
func pathTraversalArguments(info *types.Info, call *ast.CallExpr) ([]ast.Expr, bool) {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return nil, false
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || signature.Recv() != nil {
		return nil, false
	}
	switch function.Pkg().Path() {
	case "os", "io/ioutil":
		if !pathTraversalSinks[function.Name()] {
			return nil, false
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
		return arguments, false
	case "net/http":
		if function.Name() == "ServeFile" && len(call.Args) == 3 {
			return call.Args[2:], true
		}
	}
	return nil, false
}

// joinedOntoBase reports whether a ServeFile name is built by joining
// request path text onto an untainted leading element: a Join whose first
// argument, a concatenation whose first operand, or a Sprintf whose first
// formatted argument carries no taint, directly or through the variable's
// last assignment.
func joinedOntoBase(input *untrustedInput, name ast.Expr) bool {
	expression := ast.Unparen(name)
	if identifier, ok := expression.(*ast.Ident); ok {
		list := input.assignments[input.info.Uses[identifier]]
		for index := len(list) - 1; index >= 0; index-- {
			if list[index].position <= identifier.Pos() &&
				list[index].value != nil &&
				!list[index].add {
				expression = ast.Unparen(list[index].value)
				break
			}
		}
	}
	switch current := expression.(type) {
	case *ast.BinaryExpr:
		operands := concatenationOperands(current)
		return len(operands) > 1 && input.kind(operands[0]) == 0
	case *ast.CallExpr:
		function, _ := typeutil.Callee(input.info, current).(*types.Func)
		if function == nil || function.Pkg() == nil || len(current.Args) < 2 {
			return false
		}
		switch function.Pkg().Path() + "." + function.Name() {
		case "path.Join", "path/filepath.Join":
			return input.kind(current.Args[0]) == 0
		case "fmt.Sprintf":
			return input.kind(current.Args[1]) == 0
		}
	}
	return false
}

func concatenationOperands(expression *ast.BinaryExpr) []ast.Expr {
	operands := make([]ast.Expr, 0, 4)
	var walk func(ast.Expr)
	walk = func(current ast.Expr) {
		if binary, ok := ast.Unparen(current).(*ast.BinaryExpr);
			ok && binary.Op == token.ADD {
			walk(binary.X)
			walk(binary.Y)
			return
		}
		operands = append(operands, current)
	}
	walk(expression)
	return operands
}

// endsPathChain reports whether a call's result is a single path element or
// a path confined under a base: filepath.Base and path.Base, and Clean of a
// concatenation whose leading constant is exactly / or \, the http.Dir idiom,
// when the cleaned result is joined onto a base.
func endsPathChain(t *untrustedInput, call *ast.CallExpr, function *types.Func) bool {
	if function.Pkg() == nil {
		return false
	}
	path := function.Pkg().Path()
	if path != "path" && path != "path/filepath" {
		return false
	}
	switch function.Name() {
	case "Base":
		return true
	case "Clean":
		if len(call.Args) != 1 {
			return false
		}
		binary, ok := ast.Unparen(call.Args[0]).(*ast.BinaryExpr)
		if !ok || binary.Op != token.ADD {
			return false
		}
		value := t.info.Types[concatenationOperands(binary)[0]].Value
		if value == nil || value.Kind() != constant.String {
			return false
		}
		text := constant.StringVal(value)
		return (text == "/" || text == `\`) && cleanedOntoBase(t, call)
	}
	return false
}

// cleanedOntoBase reports whether a Clean call's result, possibly through
// filepath.FromSlash or ToSlash, is a later argument of a Join or a later
// operand of a concatenation whose leading element carries no taint.
func cleanedOntoBase(t *untrustedInput, call *ast.CallExpr) bool {
	var child ast.Node = call
	for {
		parent := t.parent(child)
		switch current := parent.(type) {
		case *ast.ParenExpr:
			child = current
			continue
		case *ast.CallExpr:
			function, _ := typeutil.Callee(t.info, current).(*types.Func)
			if function == nil || function.Pkg() == nil {
				return false
			}
			switch function.Pkg().Path() + "." + function.Name() {
			case "path/filepath.FromSlash", "path/filepath.ToSlash":
				child = current
				continue
			case "path.Join", "path/filepath.Join":
				return len(current.Args) > 1 &&
					current.Args[0] != child &&
					t.kind(current.Args[0]) == 0
			}
			return false
		case *ast.BinaryExpr:
			if current.Op != token.ADD {
				return false
			}
			for t.parent(current) != nil {
				outer, ok := t.parent(current).(*ast.BinaryExpr)
				if !ok || outer.Op != token.ADD {
					break
				}
				current = outer
			}
			operands := concatenationOperands(current)
			return len(operands) > 1 && operands[0] != child && t.kind(operands[0]) == 0
		}
		return false
	}
}

// pathChecks returns the arguments a call checks for containment.
func pathChecks(t *untrustedInput, call *ast.CallExpr, function *types.Func) []ast.Expr {
	if function.Pkg() == nil {
		return nil
	}
	switch function.Pkg().Path() + "." + function.Name() {
	case "path/filepath.IsLocal", "path/filepath.Localize", "io/fs.ValidPath":
		if len(call.Args) == 1 {
			return call.Args
		}
	case "path/filepath.Base", "path.Base":
		if len(call.Args) == 1 && comparedWithArgument(t, call) {
			return call.Args
		}
	case "strings.Contains":
		if len(call.Args) == 2 && constantContains(t.info, call.Args[1], "..") {
			return call.Args[:1]
		}
	case "strings.HasPrefix":
		if len(call.Args) != 2 {
			return nil
		}
		if builtByPathFunction(t, call.Args[0]) {
			return call.Args[:1]
		}
	}
	return nil
}

// comparedWithArgument reports whether a Base call is compared with == or !=
// against the same variable it was given, as in filepath.Base(name) != name,
// which holds only when name is a single element.
func comparedWithArgument(t *untrustedInput, call *ast.CallExpr) bool {
	argument, ok := ast.Unparen(call.Args[0]).(*ast.Ident)
	if !ok {
		return false
	}
	var child ast.Node = call
	parent := t.parent(child)
	for {
		paren, ok := parent.(*ast.ParenExpr)
		if !ok {
			break
		}
		child = paren
		parent = t.parent(paren)
	}
	binary, ok := parent.(*ast.BinaryExpr)
	if !ok || binary.Op != token.EQL && binary.Op != token.NEQ {
		return false
	}
	other := binary.X
	if other == child {
		other = binary.Y
	}
	identifier, ok := ast.Unparen(other).(*ast.Ident)
	return ok &&
		t.info.Uses[identifier] != nil &&
		t.info.Uses[identifier] == t.info.Uses[argument]
}

func constantContains(info *types.Info, expression ast.Expr, text string) bool {
	value := info.Types[expression].Value
	return value != nil &&
		value.Kind() == constant.String &&
		strings.Contains(constant.StringVal(value), text)
}

// builtByPathFunction reports whether expression is, or is a variable last
// assigned from, filepath or path Join, Clean, Rel, Abs, or EvalSymlinks.
func builtByPathFunction(t *untrustedInput, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if identifier, ok := expression.(*ast.Ident); ok {
		list := t.assignments[t.info.Uses[identifier]]
		for index := len(list) - 1; index >= 0; index-- {
			if list[index].position <= identifier.Pos() && list[index].value != nil {
				expression = ast.Unparen(list[index].value)
				break
			}
		}
	}
	call, ok := expression.(*ast.CallExpr)
	if !ok {
		return false
	}
	function, _ := typeutil.Callee(t.info, call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return false
	}
	switch function.Pkg().Path() + "." + function.Name() {
	case "path/filepath.Join",
		"path/filepath.Clean",
		"path/filepath.Rel",
		"path/filepath.Abs",
		"path/filepath.EvalSymlinks",
		"path.Join",
		"path.Clean":
		return true
	}
	return false
}
