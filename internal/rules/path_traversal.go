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

type pathTraversalRule struct {
	// flow selects path-traversal-flow, which follows variables assigned
	// more than once and reports only what path-traversal leaves out.
	flow bool
}

// NewPathTraversalRule constructs the rule for file paths built from request
// input or archive entry names, through values assigned once, without a
// containment check.
func NewPathTraversalRule() Rule {
	return pathTraversalRule{}
}

// NewPathTraversalFlowRule constructs the opt-in rule that follows
// variables assigned more than once through branches, and reports the file
// paths path-traversal skips for that reason.
func NewPathTraversalFlowRule() Rule {
	return pathTraversalRule{flow: true}
}

const pathTraversalDocumentation = "A path taken from an HTTP request, or the name of a zip or tar entry, can contain .. elements or be absolute, so joining it to a base directory can still name any file on the machine: the request reads or deletes files outside the base, and an archive writes outside its extraction directory (zip slip). filepath.Join and filepath.Clean do not prevent this. Check the name with filepath.IsLocal, filepath.Localize, or fs.ValidPath, check the joined and cleaned path against the base with strings.HasPrefix, keep only filepath.Base of it, or open it through an os.Root, which confines every path to one directory. gosec reports these as G304 and G305."

var pathTraversalSharedLimitations = []string{
	"Request input is read only from the *http.Request parameters of the function or of function literals inside it; a request passed through a struct, a helper, or a context value is not followed, nor are router parameters such as gorilla mux.Vars or chi.URLParam. Body and Method are not treated as path input.",
	"A check counts when it sits in a condition, or its result is assigned to a variable a condition reads: filepath.IsLocal, filepath.Localize, fs.ValidPath, filepath.Base or path.Base of a variable compared with == or != to the same variable, strings.Contains with a constant containing .., strings.HasPrefix of a filepath.Rel result with a constant prefix starting with \"..\", and strings.HasPrefix of a Join, Clean, Abs, or EvalSymlinks result with a prefix that carries no request input and does not start with \"..\". filepath.Rel alone does not count, since it succeeds for paths outside the base, and neither does strings.HasPrefix of an uncleaned name. It covers the checked variable and the variables it was built from everywhere in the function, whether or not the check guards the file call. filepath.IsAbs alone does not count; for a tar Linkname it counts together with a check on a variable built from it.",
	"filepath.Base and path.Base end the chain, and so does path.Clean or filepath.Clean of a concatenation whose leading constant is exactly / when the result, possibly through FromSlash or ToSlash, or through a local assigned only that result, is joined onto an untainted base, the http.Dir idiom; Clean(\"/srv/files/\"+name), a bare Clean(\"/\"+name), and a leading \\, which is not a separator on Unix, are reported. multipart.FileHeader.Filename and (*multipart.Part).FileName are already base names and are not tracked. Base and the multipart names can still be \"..\" or \".\", which names the base directory's parent or the base itself; the rule accepts that, so a caller that must not touch the parent still has to reject those names.",
	"The file calls are os.Open, OpenFile, Create, ReadFile, WriteFile, ReadDir, Remove, RemoveAll, Mkdir, MkdirAll, Rename, Symlink, Link, Chmod, Chown, Lchown, Chtimes, and Truncate, io/ioutil ReadFile, WriteFile, and ReadDir, and the name argument of net/http ServeFile. ServeFile rejects .. in the request's URL path itself, so a name joined onto a constant or untainted base from the URL path or PathValue is not reported there, while ServeFile(w, r, r.URL.Path) is. os.Root methods are not reported, and an untrusted root passed to os.DirFS or http.Dir is not seen.",
	"Test files and function literals outside a function declaration are not reported.",
	"Generated files and packages with type errors are excluded.",
}

func (rule pathTraversalRule) Metadata() Metadata {
	if !rule.flow {
		return securityMetadata(
			"path-traversal",
			"detects file paths built from request input or archive entry names without a containment check",
			pathTraversalDocumentation +
				" This rule follows only variables assigned once in the function, so it needs no flow reasoning; path-traversal-flow covers variables assigned more than once.",
			[]NodeKind{NodeFuncDecl},
			append(
				[]string{
					"Values are followed through assignments, range statements, concatenation, conversions, selectors, methods called on them, and the string functions of fmt, strings, path, path/filepath, and net/url, within one function declaration; values stored in struct fields or returned from other functions are not. A local variable is followed only when the function assigns it exactly once, counting its declaration; a variable assigned two or more times, such as name = strings.TrimSpace(name) or a fallback set in an if, is not followed, so such paths are left to path-traversal-flow. Numeric and boolean values carry no taint, nor do range keys over a slice, array, string, or integer.",
				},
				pathTraversalSharedLimitations...,
			),
			Example{
				Title: "Confine the name to the base directory",
				Incorrect: "data, err := os.ReadFile(filepath.Join(base, r.URL.Query().Get(\"file\")))",
				Correct: "root, err := os.OpenRoot(base)\nif err != nil {\n\treturn err\n}\ndefer root.Close()\nfile, err := root.Open(r.URL.Query().Get(\"file\"))",
			},
		)
	}
	metadata := securityMetadata(
		"path-traversal-flow",
		"detects file paths built from request input or archive entry names through variables assigned more than once",
		pathTraversalDocumentation +
			" This opt-in rule follows variables assigned more than once in source order and reports only the file paths that path-traversal skips because such a variable carries the input, so enabling both reports each path once.",
		[]NodeKind{NodeFuncDecl},
		append(
			[]string{
				"Values are followed through assignments, range statements, concatenation, conversions, selectors, methods called on them, and the string functions of fmt, strings, path, path/filepath, and net/url, within one function declaration; values stored in struct fields or returned from other functions are not. An assignment takes effect at the end of its statement, so name = strings.TrimSpace(name) keeps the taint. At a use, the last assignment whose block encloses the use counts, together with every later assignment in a nested block, unless that block ends in a return or panic of the same function, or in a break or continue whose loop or switch holds the use. Loops are not followed back to their start.",
				"The flow model reads source order, not control flow. An if/else or a switch whose every branch assigns a safe value still carries the earlier input, so the allowlist idiom is reported. An assignment in a case clause that ends in return is treated as reaching code after the switch, unlike the same code in an if block. A path that only some branches join onto a base is judged by its last assignment, so ServeFile of a request path joined in one branch only is not reported.",
			},
			pathTraversalSharedLimitations...,
		),
		Example{
			Title: "Reject the name before any branch reuses it",
			Incorrect: "name := \"index.html\"\nif r.FormValue(\"f\") != \"\" {\n\tname = r.FormValue(\"f\")\n}\ndata, err := os.ReadFile(filepath.Join(base, name))",
			Correct: "name := \"index.html\"\nif r.FormValue(\"f\") != \"\" {\n\tname = r.FormValue(\"f\")\n}\nif !filepath.IsLocal(name) {\n\treturn errBadName\n}\ndata, err := os.ReadFile(filepath.Join(base, name))",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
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

var (
	pathTraversalPolicy = taintPolicy{
		ends: endsPathChain,
		checks: pathChecks,
		endsAt: cleanedLocalOntoBase,
		singleAssignment: true,
	}
	pathTraversalFlowPolicy = taintPolicy{
		ends: endsPathChain,
		checks: pathChecks,
		endsAt: cleanedLocalOntoBase,
	}
)

func (rule pathTraversalRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			rule.Metadata().ID,
		)
	}
	if declaration.Body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	if !hasUntrustedSources(info, declaration.Type.Params, declaration.Body) {
		return nil, nil
	}
	single := newUntrustedInput(
		info,
		declaration.Type.Params,
		declaration.Body,
		pathTraversalPolicy,
	)
	var flow *untrustedInput
	if rule.flow {
		flow = newUntrustedInput(
			info,
			declaration.Type.Params,
			declaration.Body,
			pathTraversalFlowPolicy,
		)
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
			arguments, serveFile := pathTraversalArguments(info, call)
			for _, argument := range arguments {
				kind := pathTraversalKind(single, argument, serveFile)
				if flow != nil {
					if kind != 0 {
						continue
					}
					kind = pathTraversalKind(flow, argument, serveFile)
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

// pathTraversalKind returns the untrusted sources a file call's path
// argument carries, treating a ServeFile name joined onto a base from the
// request path as safe.
func pathTraversalKind(input *untrustedInput, argument ast.Expr, serveFile bool) taintKind {
	kind := input.kind(argument)
	if serveFile && kind &^ taintRequestPath == 0 && joinedOntoBase(input, argument) {
		return 0
	}
	return kind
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
// concatenation whose leading constant is exactly /, the http.Dir idiom,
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
		return rootedClean(t, call) && cleanedOntoBase(t, call)
	}
	return false
}

// rootedClean reports whether call is path.Clean or filepath.Clean of a
// concatenation whose leading constant is exactly /, so no .. element of
// the result can climb above its root.
func rootedClean(t *untrustedInput, call *ast.CallExpr) bool {
	function, _ := typeutil.Callee(t.info, call).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Name() != "Clean" ||
		function.Pkg().Path() != "path" && function.Pkg().Path() != "path/filepath" ||
		len(call.Args) != 1 {
		return false
	}
	binary, ok := ast.Unparen(call.Args[0]).(*ast.BinaryExpr)
	if !ok || binary.Op != token.ADD {
		return false
	}
	value := t.info.Types[concatenationOperands(binary)[0]].Value
	return value != nil && value.Kind() == constant.String && constant.StringVal(value) == "/"
}

// cleanedLocalOntoBase reports whether a use of a local whose only
// assignment is a confining Clean, as endsPathChain accepts it, is joined
// onto a base at that use.
func cleanedLocalOntoBase(t *untrustedInput, use *ast.Ident, value ast.Expr) bool {
	call, ok := ast.Unparen(value).(*ast.CallExpr)
	if !ok || !rootedClean(t, call) {
		return false
	}
	return cleanedOntoBase(t, use)
}

// cleanedOntoBase reports whether a cleaned value, possibly through
// filepath.FromSlash or ToSlash, is a later argument of a Join or a later
// operand of a concatenation whose leading element carries no taint.
func cleanedOntoBase(t *untrustedInput, cleaned ast.Expr) bool {
	var child ast.Node = cleaned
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
		dots := constantHasPrefix(t.info, call.Args[1], "..")
		builder, built := pathBuilder(t, call.Args[0])
		switch builder {
		case "Rel":
			if dots {
				return call.Args[:1]
			}
		case "Join", "Clean", "Abs", "EvalSymlinks":
			if dots && !absolutePath(t.info, built) ||
				!dots && t.kind(call.Args[1]) == 0 {
				return call.Args[:1]
			}
		}
	}
	return nil
}

// absolutePath reports whether a path built by Join, Clean, Abs, or
// EvalSymlinks is absolute by construction: an Abs result, or a leading
// element that is a constant starting with / or itself such a result. A
// ".." prefix test can never be true for such a path.
func absolutePath(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if constantHasPrefix(info, expression, "/") {
		return true
	}
	call, ok := expression.(*ast.CallExpr)
	if !ok || len(call.Args) == 0 {
		return false
	}
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return false
	}
	switch function.Pkg().Path() + "." + function.Name() {
	case "path/filepath.Abs":
		return true
	case "path/filepath.Join",
		"path/filepath.Clean",
		"path/filepath.EvalSymlinks",
		"path.Join",
		"path.Clean":
		return absolutePath(info, call.Args[0])
	}
	return false
}

func constantHasPrefix(info *types.Info, expression ast.Expr, prefix string) bool {
	value := info.Types[expression].Value
	return value != nil &&
		value.Kind() == constant.String &&
		strings.HasPrefix(constant.StringVal(value), prefix)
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

// pathBuilder returns the name of the filepath or path function, Join,
// Clean, Rel, Abs, or EvalSymlinks, that built expression directly or as
// the last assignment of its variable, and that call, or "" and nil.
func pathBuilder(t *untrustedInput, expression ast.Expr) (string, *ast.CallExpr) {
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
		return "", nil
	}
	function, _ := typeutil.Callee(t.info, call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return "", nil
	}
	switch function.Pkg().Path() + "." + function.Name() {
	case "path/filepath.Join",
		"path/filepath.Clean",
		"path/filepath.Rel",
		"path/filepath.Abs",
		"path/filepath.EvalSymlinks",
		"path.Join",
		"path.Clean":
		return function.Name(), call
	}
	return "", nil
}
