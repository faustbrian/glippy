package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
)

type constantOrUnreadParameterRule struct{}

// NewConstantOrUnreadParameterRule constructs the rule for parameters of
// unexported functions and methods that are never read or always receive
// one constant, results that no caller uses, and unread parameters of
// exported functions.
func NewConstantOrUnreadParameterRule() Rule {
	return constantOrUnreadParameterRule{}
}

func (constantOrUnreadParameterRule) Metadata() Metadata {
	return Metadata{
		ID: "constant-or-unread-parameter",
		Summary: "detects parameters of unexported functions and methods that are never read or always receive one constant, results no caller uses, and unread parameters of exported functions",
		Documentation: "An unexported function or method is called only from its own package and its tests, so those call sites are all the callers it will ever have. A parameter the body never reads, a parameter every call passes the same constant to, or a result every caller ignores is dead weight in the signature: callers must still supply or receive it, and readers assume it matters. This is the Go form of the unparam linter, limited to functions and methods whose every reference is a direct call. An unexported method is checked only when no interface of its package has a method of that name, since such a method can satisfy only an interface declared in its own package. An exported function's callers may live in other packages, so for it only a parameter its body never reads is reported, as revive's unused-parameter rule does; in package main every function is checked in full, as in unparam.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryMaintainability},
		TargetMatrix: TargetMatrixMerge{Intersect: true},
		KnownLimitations: []string{
			"An interface declared only in a file the build selection excludes, such as file_windows.go on Linux, is not seen, so a method it requires may be reported unless analysis.targets adds that platform.",
			"Exported methods, and unexported methods whose name any interface of the package has, are not checked, because they may need their signature to satisfy an interface; unparam instead looks for the interfaces values of the type are converted to, and revive's unused-parameter checks every method.",
			"An exported function outside package main is checked only for unread parameters, and not when it is declared in a test file, where test, benchmark, fuzz, and example functions have fixed signatures; revive's unused-parameter also reports exported functions used as values and test functions.",
			"A function or method used as a value, such as a callback, a method value, a method expression, or a variable's initializer, keeps its signature and is not checked.",
			"As in unparam, a constant parameter needs at least four call sites passing the same constant of the same type, an ignored result needs at least two ignoring call sites, and ignored error results are left to error-handling rules.",
			"Functions in build-constrained files, which may have other implementations, functions named by go:linkname or exported to cgo, stub bodies that only panic, and zero-sized or underscore-named parameters are not checked, and packages that use cgo are skipped because calls in cgo files are invisible.",
			"Callers that Go cannot see, such as assembly or another package's go:linkname pull, are not counted.",
			"A parameter passed only to the function's own recursive call counts as read.",
			"Calls in files the build selection excludes are not seen, so a parameter or result used only there is reported unless analysis.targets adds a target that compiles them; a target matrix reports only what every target compiling the file reports.",
			"No fix is offered because changing a signature changes every call site and may be part of a larger design.",
		},
		Examples: []Example{
			{
				Title: "Drop a parameter every caller sets to the same value",
				Incorrect: "func render(name string, pretty bool) string { ... }\nrender(\"a\", true)\nrender(\"b\", true)",
				Correct: "func render(name string) string { ... }\nrender(\"a\")\nrender(\"b\")",
			},
		},
	}
}

func (constantOrUnreadParameterRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("constant-or-unread-parameter requires type information")
	}
	// The typed syntax omits cgo files, so their calls are invisible.
	if cgoPackage(ctx.Package()) {
		return []PackageFinding{}, nil
	}
	fileSet, info, files := ctx.FileSet(), ctx.Info(), ctx.Files()
	// The in-package test variant also sees the calls made from tests.
	if variant, found := ctx.TestVariant(); found {
		if variant.IllTyped() || variant.Info() == nil {
			return []PackageFinding{}, nil
		}
		fileSet, info, files = variant.FileSet(), variant.Info(), variant.Files()
	}
	targets := make(map[string]PackageFile)
	for _, file := range ctx.Files() {
		if file.Target() && file.Source() != nil {
			targets[file.Source().Path()] = file
		}
	}
	analysis := newParameterAnalysis(info, files, ctx.Package().Name() == "main")
	findings := make([]PackageFinding, 0)
	for _, candidate := range analysis.candidates {
		usage := analysis.usage[candidate.object]
		// Callers of an exported function may live in other packages, so it
		// needs no caller here.
		if usage.escapes || !candidate.exported && !usage.externalCaller {
			continue
		}
		position := fileSet.PositionFor(candidate.declaration.Pos(), false)
		file, found := targets[position.Filename]
		if !found {
			continue
		}
		report := func(node ast.Node, message, help string) error {
			start := fileSet.PositionFor(node.Pos(), false)
			end := fileSet.PositionFor(node.End(), false)
			tokenFile := ctx.FileSet().File(file.Syntax().Pos())
			if tokenFile == nil {
				return fmt.Errorf(
					"constant-or-unread-parameter target file has no position mapping",
				)
			}
			range_, err := file.PositionRange(
				tokenFile.Pos(start.Offset),
				tokenFile.Pos(end.Offset),
			)
			if err != nil {
				return err
			}
			findings = append(
				findings,
				PackageFinding{
					File: file,
					Finding: Finding{
						MessageKey: "constant-or-unread-parameter",
						Message: message,
						Range: range_,
						Help: help,
					},
				},
			)
			return nil
		}
		if err := analysis.reportParameters(candidate, usage, report); err != nil {
			return nil, err
		}
		if candidate.exported {
			continue
		}
		if err := analysis.reportResults(candidate, usage, report); err != nil {
			return nil, err
		}
	}
	return findings, nil
}

type parameterCandidate struct {
	object *types.Func
	declaration *ast.FuncDecl
	// exported marks an exported function of an importable package, whose
	// callers in other packages are unknown, so only its unread parameters
	// are reported.
	exported bool
}

type parameterCall struct {
	call *ast.CallExpr
	// usedResults records, per result index, whether this call site uses it.
	usedResults []bool
}

type parameterUsage struct {
	escapes bool
	// externalCaller is set when a call comes from outside the function's
	// own body, so a function only its recursion calls is left to
	// unused-identifier.
	externalCaller bool
	calls []parameterCall
}

type parameterAnalysis struct {
	info *types.Info
	candidates []parameterCandidate
	usage map[*types.Func]*parameterUsage
}

func newParameterAnalysis(
	info *types.Info,
	files []PackageFile,
	mainPackage bool,
) *parameterAnalysis {
	analysis := &parameterAnalysis{info: info, usage: make(map[*types.Func]*parameterUsage)}
	linked := linknamedNames(files)
	required := interfaceMethodNames(info)
	for _, file := range files {
		syntax := file.Syntax()
		// A function in a build-constrained file may have other
		// implementations for other platforms that read what this one
		// ignores, so its signature is not this file's to judge.
		if syntax == nil ||
			file.Source() == nil ||
			buildConstrainedFile(file.Source().Path(), syntax) {
			continue
		}
		test := isTestFilePath(file.Source().Path())
		for _, declaration := range syntax.Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function == nil ||
				!parameterCandidateShape(function, required, test) ||
				function.Name.Name == "init" ||
				function.Name.Name == "main" ||
				function.Name.Name == "_" ||
				linked[function.Name.Name] ||
				exportedByDirective(function) {
				continue
			}
			object, _ := info.Defs[function.Name].(*types.Func)
			if object == nil {
				continue
			}
			analysis.candidates = append(
				analysis.candidates,
				parameterCandidate{
					object: object,
					declaration: function,
					exported: function.Name.IsExported() && !mainPackage,
				},
			)
			analysis.usage[object] = &parameterUsage{}
		}
	}
	for _, file := range files {
		if file.Syntax() != nil {
			analysis.collectCalls(file.Syntax())
		}
	}
	return analysis
}

// parameterCandidateShape reports whether a declaration's signature is the
// package's to change: a function with a body that is unexported or
// declared outside a test file, where test functions have fixed
// signatures; or an unexported method whose name no interface of the
// package has, since an unexported method can satisfy only an interface
// declared in its own package.
func parameterCandidateShape(function *ast.FuncDecl, required map[string]bool, test bool) bool {
	if function.Recv != nil {
		return function.Body != nil &&
			!function.Name.IsExported() &&
			!required[function.Name.Name]
	}
	return function.Body != nil && (!function.Name.IsExported() || !test)
}

// interfaceMethodNames returns the method names of every interface the
// package's syntax declares or uses, including type parameter constraints
// and embedded interfaces.
func interfaceMethodNames(info *types.Info) map[string]bool {
	names := make(map[string]bool)
	add := func(type_ types.Type) {
		if iface, ok := type_.Underlying().(*types.Interface); ok {
			for method := range iface.Methods() {
				names[method.Name()] = true
			}
		}
	}
	for _, typeAndValue := range info.Types {
		if typeAndValue.Type != nil {
			add(typeAndValue.Type)
		}
	}
	for _, object := range info.Defs {
		if name, ok := object.(*types.TypeName); ok {
			add(name.Type())
		}
	}
	return names
}

// exportedByDirective reports whether a doc comment exports the function to
// cgo, which fixes its signature for code outside Go.
func exportedByDirective(function *ast.FuncDecl) bool {
	if function.Doc == nil {
		return false
	}
	for _, comment := range function.Doc.List {
		if strings.HasPrefix(comment.Text, "//export ") ||
			strings.HasPrefix(comment.Text, "//go:cgo_export_") {
			return true
		}
	}
	return false
}

// linknamedNames returns the local names any go:linkname directive in the
// package names, wherever the comment sits.
func linknamedNames(files []PackageFile) map[string]bool {
	names := make(map[string]bool)
	for _, file := range files {
		if file.Syntax() == nil {
			continue
		}
		for _, group := range file.Syntax().Comments {
			for _, comment := range group.List {
				fields := strings.Fields(comment.Text)
				if len(fields) >= 2 && fields[0] == "//go:linkname" {
					names[fields[1]] = true
				}
			}
		}
	}
	return names
}

// buildConstrainedFile reports whether a file builds only under some
// configurations: it has a //go:build or // +build line before its package
// clause, or a GOOS or GOARCH file-name suffix.
func buildConstrainedFile(path string, file *ast.File) bool {
	for _, group := range file.Comments {
		if group.Pos() >= file.Package {
			break
		}
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:build ") ||
				strings.HasPrefix(comment.Text, "// +build ") {
				return true
			}
		}
	}
	// Like go/build, only the last underscore-separated part of the name,
	// after its first part, constrains GOOS or GOARCH; a GOOS before a final
	// GOARCH changes nothing here, since the GOARCH already constrains.
	name := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(path), ".go"), "_test")
	parts := strings.Split(name, "_")
	if len(parts) < 2 {
		return false
	}
	last := parts[len(parts) - 1]
	return knownOperatingSystems[last] || knownArchitectures[last]
}

var knownOperatingSystems = map[string]bool{
	"aix": true,
	"android": true,
	"darwin": true,
	"dragonfly": true,
	"freebsd": true,
	"hurd": true,
	"illumos": true,
	"ios": true,
	"js": true,
	"linux": true,
	"nacl": true,
	"netbsd": true,
	"openbsd": true,
	"plan9": true,
	"solaris": true,
	"wasip1": true,
	"windows": true,
	"zos": true,
}

var knownArchitectures = map[string]bool{
	"386": true,
	"amd64": true,
	"arm": true,
	"arm64": true,
	"loong64": true,
	"mips": true,
	"mipsle": true,
	"mips64": true,
	"mips64le": true,
	"ppc64": true,
	"ppc64le": true,
	"riscv64": true,
	"s390x": true,
	"wasm": true,
	"sparc64": true,
}

var errorType = types.Universe.Lookup("error").Type()

// zeroSized reports whether a type holds no data, such as struct{}, which
// parameters often carry only to select an overload-like behavior.
func zeroSized(type_ types.Type) bool {
	switch value := type_.Underlying().(type) {
	case *types.Struct:
		for field := range value.Fields() {
			if !zeroSized(field.Type()) {
				return false
			}
		}
		return true
	case *types.Array:
		return value.Len() == 0 || zeroSized(value.Elem())
	}
	return false
}

// dummyBody reports whether a function body only panics, which marks a stub
// whose parameters say nothing about the real implementation.
func dummyBody(body *ast.BlockStmt) bool {
	if len(body.List) != 1 {
		return false
	}
	statement, ok := body.List[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := statement.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	identifier, ok := call.Fun.(*ast.Ident)
	return ok && identifier.Name == "panic"
}

// collectCalls records every reference to a candidate: a direct call with
// the results its context uses, or an escape when the function is used as a
// value.
func (a *parameterAnalysis) collectCalls(file *ast.File) {
	stack := make([]ast.Node, 0, 32)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			stack = append(stack, node)
			identifier, ok := node.(*ast.Ident)
			if !ok {
				return true
			}
			object, _ := a.info.Uses[identifier].(*types.Func)
			if object == nil {
				return true
			}
			usage := a.usage[object.Origin()]
			if usage == nil {
				return true
			}
			call, outer := directCall(stack)
			if selector, ok := stack[len(stack) - 2].(*ast.SelectorExpr);
				ok &&
					a.info.Selections[selector] != nil &&
					a.info.Selections[selector].Kind() == types.MethodExpr {
				// T.method(receiver, ...) shifts the arguments by one.
				call = nil
			}
			if call == nil {
				usage.escapes = true
				return true
			}
			if !selfCall(a.info, stack, object.Origin()) {
				usage.externalCaller = true
			}
			results := object.Type().(*types.Signature).Results().Len()
			usage.calls = append(
				usage.calls,
				parameterCall{call, usedResults(outer, call, results)},
			)
			return true
		},
	)
}

// selfCall reports whether the stack lies inside the declaration of the
// function itself.
func selfCall(info *types.Info, stack []ast.Node, function *types.Func) bool {
	for _, node := range stack {
		if declaration, ok := node.(*ast.FuncDecl); ok {
			return info.Defs[declaration.Name] == function
		}
	}
	return false
}

// directCall returns the call whose callee is the identifier on top of the
// stack, allowing parentheses and explicit instantiation, and the node that
// contains that call.
func directCall(stack []ast.Node) (*ast.CallExpr, ast.Node) {
	child := stack[len(stack) - 1]
	for index := len(stack) - 2; index >= 0; index-- {
		switch parent := stack[index].(type) {
		case *ast.ParenExpr:
			child = parent
			continue
		case *ast.SelectorExpr:
			if parent.Sel == child {
				child = parent
				continue
			}
		case *ast.IndexExpr:
			if parent.X == child {
				child = parent
				continue
			}
		case *ast.IndexListExpr:
			if parent.X == child {
				child = parent
				continue
			}
		case *ast.CallExpr:
			if parent.Fun == child {
				var outer ast.Node
				for up := index - 1; up >= 0; up-- {
					if _, paren := stack[up].(*ast.ParenExpr); !paren {
						outer = stack[up]
						break
					}
				}
				return parent, outer
			}
		}
		return nil, nil
	}
	return nil, nil
}

// usedResults reports, per result, whether the call's context uses it.
func usedResults(outer ast.Node, call *ast.CallExpr, count int) []bool {
	used := make([]bool, count)
	switch statement := outer.(type) {
	case *ast.ExprStmt, *ast.GoStmt, *ast.DeferStmt:
		return used
	case *ast.AssignStmt:
		if len(statement.Rhs) == 1 && len(statement.Lhs) == count && count > 1 {
			for index, target := range statement.Lhs {
				used[index] = !isBlank(target)
			}
			return used
		}
		if len(statement.Rhs) == len(statement.Lhs) && count == 1 {
			for index, value := range statement.Rhs {
				if ast.Unparen(value) == call {
					used[0] = !isBlank(statement.Lhs[index])
					return used
				}
			}
		}
	case *ast.ValueSpec:
		if len(statement.Values) == 1 && len(statement.Names) == count && count > 1 {
			for index, name := range statement.Names {
				used[index] = name.Name != "_"
			}
			return used
		}
		if len(statement.Values) == len(statement.Names) && count == 1 {
			for index, value := range statement.Values {
				if ast.Unparen(value) == call {
					used[0] = statement.Names[index].Name != "_"
					return used
				}
			}
		}
	}
	for index := range used {
		used[index] = true
	}
	return used
}

func isBlank(expression ast.Expr) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	return ok && identifier.Name == "_"
}

func (a *parameterAnalysis) reportParameters(
	candidate parameterCandidate,
	usage *parameterUsage,
	report func(ast.Node, string, string) error,
) error {
	signature := candidate.object.Type().(*types.Signature)
	read := make(map[types.Object]bool)
	ast.Inspect(
		candidate.declaration.Body,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident); ok {
				if object := a.info.Uses[identifier]; object != nil {
					read[object] = true
				}
			}
			return true
		},
	)
	index := 0
	for _, field := range candidate.declaration.Type.Params.List {
		names := field.Names
		if len(names) == 0 {
			index++
			continue
		}
		for _, name := range names {
			parameterIndex := index
			index++
			object := a.info.Defs[name]
			if object == nil ||
				strings.HasPrefix(name.Name, "_") ||
				zeroSized(object.Type()) {
				continue
			}
			if !read[object] {
				if dummyBody(candidate.declaration.Body) {
					continue
				}
				if err := report(
					name,
					fmt.Sprintf(
						"parameter %s of %s is never read",
						name.Name,
						candidate.object.Name(),
					),
					"remove the parameter, or rename it to _ when the signature must stay",
				);
					err != nil {
					return err
				}
				continue
			}
			// A variadic parameter, or one whose type depends on a type
			// parameter, cannot be replaced by one constant.
			if candidate.exported ||
				(signature.Variadic() &&
					parameterIndex == signature.Params().Len() - 1) ||
				unusedMentionsTypeParameter(object.Type(), 0) {
				continue
			}
			if value, constant_ := a.constantArgument(usage, parameterIndex);
				constant_ {
				if err := report(
					name,
					fmt.Sprintf(
						"parameter %s of %s always receives %s",
						name.Name,
						candidate.object.Name(),
						value,
					),
					"remove the parameter and use the value directly in the function",
				);
					err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// minimumConstantCalls is the number of call sites that must pass one
// constant before it counts as fixed, as in unparam: fewer calls agree by
// coincidence too often.
const minimumConstantCalls = 4

// constantArgument returns the constant every call passes at the index, when
// there are enough calls, none spreads a slice, and every argument has the
// same constant value and type.
func (a *parameterAnalysis) constantArgument(usage *parameterUsage, index int) (string, bool) {
	if len(usage.calls) < minimumConstantCalls {
		return "", false
	}
	var first constant.Value
	var firstType types.Type
	for _, call := range usage.calls {
		if call.call.Ellipsis.IsValid() || index >= len(call.call.Args) {
			return "", false
		}
		argument := a.info.Types[call.call.Args[index]]
		if argument.Value == nil || argument.Type == nil {
			return "", false
		}
		if first == nil {
			first, firstType = argument.Value, argument.Type
		} else if first.Kind() != argument.Value.Kind() ||
			!constant.Compare(first, token.EQL, argument.Value) ||
			!types.Identical(firstType, argument.Type) {
			return "", false
		}
	}
	return first.ExactString(), true
}

func (a *parameterAnalysis) reportResults(
	candidate parameterCandidate,
	usage *parameterUsage,
	report func(ast.Node, string, string) error,
) error {
	results := candidate.declaration.Type.Results
	if results == nil {
		return nil
	}
	index := 0
	for _, field := range results.List {
		count := max(len(field.Names), 1)
		for offset := range count {
			resultIndex := index + offset
			// An ignored error is the business of error-handling rules such as
			// blank-error-discard, which ask callers to handle it instead.
			if types.Identical(
				candidate.object.Type().(*types.Signature).
					Results().
					At(resultIndex).
					Type(),
				errorType,
			) {
				continue
			}
			used, ignoring := false, 0
			for _, call := range usage.calls {
				if resultIndex < len(call.usedResults) &&
					call.usedResults[resultIndex] {
					used = true
					break
				}
				ignoring++
			}
			// As in unparam, one ignoring caller is not enough evidence.
			if used || ignoring < 2 {
				continue
			}
			var node ast.Node = field.Type
			if len(field.Names) != 0 {
				node = field.Names[offset]
			}
			if err := report(
				node,
				fmt.Sprintf(
					"result %d of %s is never used by its callers",
					resultIndex,
					candidate.object.Name(),
				),
				"remove the result, or use it at the call sites",
			);
				err != nil {
				return err
			}
		}
		index += count
	}
	return nil
}
