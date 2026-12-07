package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"net"
	"regexp"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

// packageFunction returns the package path and name of the package-level
// function call invokes, or "" when it calls something else.
func packageFunction(info *types.Info, call *ast.CallExpr) (string, string) {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return "", ""
	}
	if signature, _ := function.Type().(*types.Signature);
		signature == nil || signature.Recv() != nil {
		return "", ""
	}
	return function.Pkg().Path(), function.Name()
}

// listenFunctions maps each listen function to the index of its address
// argument.
var listenFunctions = map[string]map[string]int{
	"net": {"Listen": 1},
	"crypto/tls": {"Listen": 1},
	"net/http": {"ListenAndServe": 0, "ListenAndServeTLS": 0},
}

type listenAllInterfacesRule struct{}

// NewListenAllInterfacesRule constructs the restriction rule for listeners
// bound to every network interface.
func NewListenAllInterfacesRule() Rule {
	return listenAllInterfacesRule{}
}

func (listenAllInterfacesRule) Metadata() Metadata {
	metadata := securityMetadata(
		"listen-all-interfaces",
		"detects listeners bound to every network interface",
		"An address with an empty host, 0.0.0.0, or :: accepts connections on every interface of the machine, including public ones, so a service meant for a private network or for the host alone is reachable from anywhere its ports are routed. Containers need it to accept traffic from outside their network namespace, which is why this is a restriction rule: it lets a codebase review each such listener and suppress the ones that must be reachable, as gosec does with G102. It reports a constant address passed to net.Listen, tls.Listen, http.ListenAndServe, or http.ListenAndServeTLS, or set as the Addr of an http.Server literal, whose host is empty or an unspecified IP address such as 0.0.0.0 or ::.",
		[]NodeKind{NodeCallExpr, NodeCompositeLit},
		[]string{
			"Only a constant address, including a named constant, is checked; an address built at run time or read from configuration is not.",
			"gosec G102 checks only net.Listen and tls.Listen and matches the address text against ^(0.0.0.0|:), which also reports hosts such as 0a0b0c0d; this rule parses the host, so it also reports [::] and other spellings of the unspecified addresses, and adds the net/http listeners.",
			"An empty address listens on every interface and is reported. An http.Server without an Addr also listens on \":http\", every interface, but the rule reports only an Addr that the literal sets.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Bind to the interface the service needs",
			Incorrect: "listener, err := net.Listen(\"tcp\", \":8080\")",
			Correct: "listener, err := net.Listen(\"tcp\", \"127.0.0.1:8080\")",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (listenAllInterfacesRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || node == nil {
		return nil, fmt.Errorf(
			"listen-all-interfaces requires a call or composite literal and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	var argument ast.Expr
	switch node := node.(type) {
	case *ast.CallExpr:
		path, name := packageFunction(info, node)
		if index, found := listenFunctions[path][name]; found && index < len(node.Args) {
			argument = node.Args[index]
		}
	case *ast.CompositeLit:
		if !isNamedReceiver(info.TypeOf(node), "net/http", "Server") {
			return nil, nil
		}
		// http.Server has unexported fields, so its literals are keyed.
		for _, element := range node.Elts {
			pair := element.(*ast.KeyValueExpr)
			if pair.Key.(*ast.Ident).Name == "Addr" {
				argument = pair.Value
			}
		}
	}
	if argument == nil {
		return nil, nil
	}
	address, ok := constantString(info, argument)
	if !ok || !listensOnAllInterfaces(address) {
		return nil, nil
	}
	range_, err := ctx.Range(argument)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "listen-all-interfaces",
			Message: fmt.Sprintf(
				"the listener on %q accepts connections on every network interface",
				address,
			),
			Range: range_,
			Help: "bind to the interface the service needs, or suppress with why it must be reachable everywhere",
		},
	}, nil
}

// listensOnAllInterfaces reports whether an address is empty, which the
// listeners treat as every interface, or has an empty host or an
// unspecified IP address, such as 0.0.0.0, ::, or [::0].
func listensOnAllInterfaces(address string) bool {
	if address == "" {
		return true
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return host == "" || ip != nil && ip.IsUnspecified()
}

type httpDirRootRule struct{}

// NewHTTPDirRootRule constructs the restriction rule for file servers rooted
// at the file system root.
func NewHTTPDirRootRule() Rule {
	return httpDirRootRule{}
}

func (httpDirRootRule) Metadata() Metadata {
	metadata := securityMetadata(
		"http-dir-root",
		"detects http.Dir file systems rooted at /",
		"http.Dir(\"/\") hands the whole file system to whatever serves it, so http.FileServer(http.Dir(\"/\")) lets any client read /etc/passwd, private keys, and every other file the process can read. Root the file system at the directory that holds the public files. This restriction rule reports a conversion of the constant \"/\" to http.Dir, as gosec does with G111.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"Only the constant root path is reported, including a named constant; another directory, or one chosen at run time, is not.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Serve only the public directory",
			Incorrect: "handler := http.FileServer(http.Dir(\"/\"))",
			Correct: "handler := http.FileServer(http.Dir(\"/srv/public\"))",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (httpDirRootRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"http-dir-root requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) || len(call.Args) != 1 {
		return nil, nil
	}
	info := ctx.Info()
	conversion := info.Types[call.Fun]
	named, _ := types.Unalias(conversion.Type).(*types.Named)
	if !conversion.IsType() ||
		named == nil ||
		named.Obj().Pkg() == nil ||
		named.Obj().Pkg().Path() != "net/http" ||
		named.Obj().Name() != "Dir" {
		return nil, nil
	}
	if root, ok := constantString(info, call.Args[0]); !ok || root != "/" {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "http-dir-root",
			Message: "the file system is rooted at /, so serving it exposes every file the process can read",
			Range: range_,
			Help: "root http.Dir at the directory that holds the files to serve",
		},
	}, nil
}

// sharedTempPath matches the shared temporary directories gosec G303 checks.
var sharedTempPath = regexp.MustCompile(`^(/(usr|var))?/tmp(/.*)?$`)

// tempFileCreators maps each file-creating function to the index of its path
// argument.
var tempFileCreators = map[string]map[string]int{
	"os": {"Create": 0, "WriteFile": 0},
	"io/ioutil": {"WriteFile": 0},
}

type predictableTempFileRule struct{}

// NewPredictableTempFileRule constructs the restriction rule for files
// created at predictable paths in a shared temporary directory.
func NewPredictableTempFileRule() Rule {
	return predictableTempFileRule{}
}

func (predictableTempFileRule) Metadata() Metadata {
	metadata := securityMetadata(
		"predictable-temp-file",
		"detects files created at predictable paths in a shared temporary directory",
		"Every user on a machine can write to /tmp, so another user can create a file or a symbolic link at a predictable path there before the program does. os.Create and os.WriteFile then write into the attacker's file, or through the link into any file the program may write. os.CreateTemp and os.MkdirTemp choose an unpredictable name and fail if it exists. This restriction rule reports os.Create, os.WriteFile, and ioutil.WriteFile with a path in /tmp, /var/tmp, or /usr/tmp: a constant path, os.TempDir(), a concatenation that starts with one, or a path.Join or filepath.Join whose first element is one, as gosec does with G303.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"Only the forms listed are recognized; a path built in a variable first, or by fmt.Sprintf, is not.",
			"A program that runs in a container with a private /tmp is still reported, because the analysis cannot see the deployment; suppress with that reason.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Let the runtime pick the name",
			Incorrect: "file, err := os.Create(\"/tmp/report.csv\")",
			Correct: "file, err := os.CreateTemp(\"\", \"report-*.csv\")",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (predictableTempFileRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"predictable-temp-file requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	path, name := packageFunction(info, call)
	index, found := tempFileCreators[path][name]
	if !found || index >= len(call.Args) || !isSharedTempPath(info, call.Args[index]) {
		return nil, nil
	}
	range_, err := ctx.Range(call.Args[index])
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "predictable-temp-file",
			Message: "the file is created at a predictable path in a shared temporary directory, where another user can plant a file or link first",
			Range: range_,
			Help: "create it with os.CreateTemp, or in a directory from os.MkdirTemp",
		},
	}, nil
}

// isSharedTempPath reports whether expression names a path in a shared
// temporary directory, in one of the forms gosec G303 recognizes.
func isSharedTempPath(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if text, ok := constantString(info, expression); ok {
		return sharedTempPath.MatchString(text)
	}
	switch expression := expression.(type) {
	case *ast.BinaryExpr:
		return isSharedTempPath(info, leftmostOperand(expression))
	case *ast.CallExpr:
		path, name := packageFunction(info, expression)
		switch {
		case path == "os" && name == "TempDir":
			return true
		case (path == "path" || path == "path/filepath") &&
			name == "Join" &&
			len(expression.Args) > 0 &&
			!expression.Ellipsis.IsValid():
			return isSharedTempPath(info, expression.Args[0])
		}
	}
	return false
}

// leftmostOperand returns the first operand of a chain of binary
// expressions.
func leftmostOperand(expression *ast.BinaryExpr) ast.Expr {
	left := ast.Unparen(expression.X)
	for {
		binary, ok := left.(*ast.BinaryExpr)
		if !ok {
			return left
		}
		left = ast.Unparen(binary.X)
	}
}

// walkFunctions maps each tree-walking function to the index of its
// callback argument.
var walkFunctions = map[string]map[string]int{
	"path/filepath": {"Walk": 1, "WalkDir": 1},
	"io/fs": {"WalkDir": 2},
}

// pathSinks maps each os file system function to the indexes of its path
// arguments.
var pathSinks = map[string]map[string][]int{
	"os": {
		"Open": {0},
		"OpenFile": {0},
		"Create": {0},
		"WriteFile": {0},
		"ReadFile": {0},
		"Remove": {0},
		"RemoveAll": {0},
		"Mkdir": {0},
		"MkdirAll": {0},
		"Chmod": {0},
		"Chown": {0},
		"Lchown": {0},
		"Chtimes": {0},
		"Rename": {0, 1},
		"Symlink": {0, 1},
		"Link": {0, 1},
	},
	"io/ioutil": {"ReadFile": {0}, "WriteFile": {0}},
}

type walkPathRaceRule struct{}

// NewWalkPathRaceRule constructs the restriction rule for file system calls
// on paths that a tree walk reported.
func NewWalkPathRaceRule() Rule {
	return walkPathRaceRule{}
}

func (walkPathRaceRule) Metadata() Metadata {
	metadata := securityMetadata(
		"walk-path-race",
		"detects file system calls on paths that a tree walk reported",
		"filepath.Walk, filepath.WalkDir, and fs.WalkDir report a path after reading its directory, and the callback acts on it later. Anyone who can write to the tree can replace a directory with a symbolic link in between, so os.Open, os.Remove, os.Chmod, and the like follow the link out of the tree: a cleanup job then deletes files elsewhere, or a reader serves them. os.Root, from Go 1.24, keeps every operation inside the tree. This restriction rule reports a call to one of those os or ioutil functions inside a function literal passed to a walk, when a path argument uses the callback's path parameter or a local variable derived from it, as gosec does with G122.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"Only a function literal passed directly to the walk is checked; a named callback is not, while gosec G122 resolves it through SSA.",
			"A path derived through a variable is followed only for variables declared with := or var inside the callback from an expression that uses the path.",
			"Trees that no other user can write to have no race; suppress with that reason.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Walk inside an os.Root",
			Incorrect: "filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {\n\treturn os.Remove(path)\n})",
			Correct: "root, err := os.OpenRoot(dir)\n// walk root.FS() and remove with root.Remove(path)",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (walkPathRaceRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"walk-path-race requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	path, name := packageFunction(info, call)
	index, found := walkFunctions[path][name]
	if !found || index >= len(call.Args) {
		return nil, nil
	}
	callback, ok := ast.Unparen(call.Args[index]).(*ast.FuncLit)
	if !ok ||
		len(callback.Type.Params.List) == 0 ||
		len(callback.Type.Params.List[0].Names) == 0 {
		return nil, nil
	}
	// A blank path parameter is never used, so nothing derives from it.
	parameter, _ := info.Defs[callback.Type.Params.List[0].Names[0]].(*types.Var)
	derived := map[*types.Var]bool{parameter: true}
	type sink struct {
		call *ast.CallExpr
		name string
	}
	var sinks []sink
	ast.Inspect(
		callback.Body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.AssignStmt:
				recordDerivedPaths(info, node.Lhs, node.Rhs, derived)
			case *ast.ValueSpec:
				names := make([]ast.Expr, len(node.Names))
				for position, identifier := range node.Names {
					names[position] = identifier
				}
				recordDerivedPaths(info, names, node.Values, derived)
			case *ast.CallExpr:
				sinkPath, sinkName := packageFunction(info, node)
				for _, argument := range pathSinks[sinkPath][sinkName] {
					if argument < len(node.Args) &&
						usesDerivedPath(
							info,
							node.Args[argument],
							derived,
						) {
						sinks = append(
							sinks,
							sink{
								node,
								sinkPath[strings.LastIndex(
									sinkPath,
									"/",
								) +
									1:] +
									"." +
									sinkName,
							},
						)
						break
					}
				}
			}
			return true
		},
	)
	findings := make([]Finding, 0, len(sinks))
	for _, found := range sinks {
		range_, err := ctx.Range(found.call)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "walk-path-race",
				Message: found.name +
					" acts on a path the walk reported, which a symbolic link can redirect out of the tree",
				Range: range_,
				Help: "open the tree with os.OpenRoot and use the os.Root methods, or suppress if no other user can write to the tree",
			},
		)
	}
	return findings, nil
}

// recordDerivedPaths marks the variables defined from values that use a
// derived path. An assignment to an existing variable does not mark it.
func recordDerivedPaths(info *types.Info, names, values []ast.Expr, derived map[*types.Var]bool) {
	if len(values) == 0 {
		return
	}
	for index, name := range names {
		// A single call with several results, such as filepath.Split(path),
		// derives every result from its arguments.
		value := values[0]
		if len(values) == len(names) {
			value = values[index]
		}
		identifier, ok := name.(*ast.Ident)
		if !ok || !usesDerivedPath(info, value, derived) {
			continue
		}
		if variable, _ := info.Defs[identifier].(*types.Var); variable != nil {
			derived[variable] = true
		}
	}
}

// usesDerivedPath reports whether expression mentions a derived path
// variable outside nested function literals.
func usesDerivedPath(info *types.Info, expression ast.Expr, derived map[*types.Var]bool) bool {
	uses := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			if uses {
				return false
			}
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.Ident:
				variable, _ := info.Uses[node].(*types.Var)
				uses = variable != nil && derived[variable]
			}
			return true
		},
	)
	return uses
}
