// Package idempotentmutation reports retryable mutating handlers that are
// registered without routing through go-idempotency.
//
// Use New with governed package trees. In those packages, outside _test.go
// files, the analyzer inspects three registration forms:
//
//   - go-jsonrpc Registry.Register calls. go-jsonrpc carries no read or write
//     flag, so the method name is the declaration, as the method is for HTTP:
//     a constant name whose operation, the part after its last '.' or '/',
//     starts with a read verb (get, list, query, search, find, fetch, lookup,
//     retrieve, read, count, describe, show or suggest) and has no later "or"
//     or "and" word declares a read and is not inspected. Every
//     other method, including one with a non-constant name, is presumed to
//     mutate state unless it is shown to route through go-idempotency or
//     carries a reasoned //analysis:idempotent marker. RegisterSystem is not
//     inspected.
//   - net/http ServeMux.Handle and HandleFunc calls, and the package-level
//     http.Handle and http.HandleFunc, whose constant pattern starts with the
//     POST, PUT, PATCH or DELETE method.
//   - go-router Builder.Register calls whose Route composite literal lists one
//     of those methods as a constant in Methods.
//
// Patterns and routes without a constant mutating method are not inspected,
// nor is a registration whose arguments come from one multi-value call. An
// HTTP registration whose handler expression, or a go-router registration
// whose Handler field, holds a go-jsonrpc HTTPHandler outside function
// literals mounts the dispatcher; it only routes to methods that are checked
// where they are registered in a governed package, so it is not inspected.
//
// A registration routes through go-idempotency only when its handler
// expression refers to a go-idempotency routing entry point:
// Middleware.Handler, Middleware.Call or Middleware.Handle, Runner.Run,
// Processor.Handle or Service.Begin. The reference may be a call that wraps
// the handler, a method value passed as middleware, a call inside a function
// literal, or a call inside the body of a function, method or local handler
// type's ServeHTTP that the expression names and the current package declares.
// Only that one hop is followed. Constants, error types, keys and other
// go-idempotency declarations are not routing. A go-jsonrpc registry is also
// covered when the package passes it to jsonrpc.NewDispatcher with a
// jsonrpc.WithMiddleware option that routes, a go-router builder is covered
// when it is assigned from router.New with a router.WithMiddleware option that
// routes, and a mux or registry variable or field is covered when the package
// passes it directly to a routing entry point. Idempotency implemented behind
// an application interface, in another package, in go-router groups, or
// without go-idempotency is not recognized and needs the marker or migration.
//
// The //analysis:idempotent marker must stand on its own line immediately
// above the registration; a trailing comment on another statement never
// applies to the next line.
//
// Analyzer descriptors and Rule metadata are exported mutable records. Configure
// before execution and do not mutate descriptors or shared metadata concurrently.
// Checks use supplied syntax/types; package loading and policy enforcement belong
// to the caller or driver, not this package.
package idempotentmutation

import (
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path"
	"strings"
	"unicode"

	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
	"golang.org/x/tools/go/analysis"
)

const (
	ruleID = "resilience/idempotent-mutation"
	markerPrefix = "//analysis:idempotent"
	idempotencyModule = "github.com/faustbrian/go-idempotency"
	jsonrpcModule = "github.com/faustbrian/go-jsonrpc"
	routerModule = "github.com/faustbrian/go-router"
)

// entryPoints are the go-idempotency methods, by receiver type, that run a
// handler under an acquired idempotency key.
var entryPoints = map[string]map[string]struct{}{
	"Middleware": {"Handler": {}, "Call": {}, "Handle": {}},
	"Runner": {"Run": {}},
	"Processor": {"Handle": {}},
	"Service": {"Begin": {}},
}

// Options configures the package trees whose handler registrations are governed.
type Options struct {
	// Packages lists exact import paths or trailing /... package trees; nil
	// leaves the analyzer inactive.
	Packages []string
}

// Rule is the stable metadata for idempotent mutation policy.
var Rule = shared.Rule{
	ID: ruleID,
	Category: shared.CategoryResilience,
	Severity: shared.SeverityError,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "Callers retry mutating requests after timeouts; without an idempotency key " +
		"checked through go-idempotency a retry can apply the mutation twice.",
	Remediation: "Route the handler through go-idempotency, or mark a naturally idempotent " +
		"registration with //analysis:idempotent and a reason.",
	IntroducedVersion: "1.3.0",
	Configuration: shared.ConfigurationSchema{
		Properties: map[string]shared.ConfigurationProperty{
			"idempotent_mutation_packages": {
				Type: shared.ConfigurationArray,
				Description: "Exact packages or trailing /... trees whose handler registrations are governed.",
			},
		},
	},
}

// Analyzer is inactive until package trees are explicitly configured.
var Analyzer, _ = New(Options{})

var mutatingMethods = map[string]struct{}{"POST": {}, "PUT": {}, "PATCH": {}, "DELETE": {}}

// readVerbs start the operation of a JSON-RPC method name that declares a read.
var readVerbs = map[string]struct{}{
	"get": {},
	"list": {},
	"query": {},
	"search": {},
	"find": {},
	"fetch": {},
	"lookup": {},
	"retrieve": {},
	"read": {},
	"count": {},
	"describe": {},
	"show": {},
	"suggest": {},
}

type packagePattern struct {
	prefix string
	tree bool
}

// New validates governed package patterns and constructs an analyzer.
// Configuration collections are copied into the analyzer; pass syntax/type data
// is borrowed for each run. No caller collection is mutated.
func New(options Options) (*analysis.Analyzer, error) {
	packages := make([]packagePattern, 0, len(options.Packages))
	for _, value := range options.Packages {
		pattern, err := compilePattern(value)
		if err != nil {
			return nil, fmt.Errorf("idempotent mutation package %q: %w", value, err)
		}
		for _, existing := range packages {
			if pattern.overlaps(existing) {
				return nil, fmt.Errorf(
					"idempotent mutation package %q overlaps another entry",
					value,
				)
			}
		}
		packages = append(packages, pattern)
	}

	return &analysis.Analyzer{
		Name: "idempotentmutation",
		Doc: Rule.Rationale,
		Run: func(pass *analysis.Pass) (any, error) {
			if governs(packages, pass.Pkg.Path()) {
				run(pass)
			}
			return nil, nil
		},
	}, nil
}

type registration struct {
	call *ast.CallExpr
	receiver types.Object
	handler ast.Expr
	description string
}

type checker struct {
	pass *analysis.Pass
	declarations map[*types.Func]*ast.FuncDecl
	covered map[types.Object]struct{}
}

func run(pass *analysis.Pass) {
	check := checker{
		pass: pass,
		declarations: make(map[*types.Func]*ast.FuncDecl),
		covered: make(map[types.Object]struct{}),
	}
	type fileRegistrations struct {
		file *ast.File
		registrations []registration
	}
	var governed []fileRegistrations
	for _, file := range pass.Files {
		if strings.HasSuffix(pass.Fset.Position(file.Pos()).Filename, "_test.go") {
			continue
		}
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Body == nil {
				continue
			}
			if object, ok := pass.TypesInfo.Defs[function.Name].(*types.Func); ok {
				check.declarations[object] = function
			}
		}
		current := fileRegistrations{file: file}
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.AssignStmt:
					check.recordBuilderCoverage(node.Lhs, node.Rhs)
				case *ast.ValueSpec:
					names := make([]ast.Expr, 0, len(node.Names))
					for _, name := range node.Names {
						names = append(names, name)
					}
					check.recordBuilderCoverage(names, node.Values)
				case *ast.CallExpr:
					check.recordCoverage(node)
					if found, ok := check.registration(node); ok {
						current.registrations = append(
							current.registrations,
							found,
						)
					}
				}
				return true
			},
		)
		governed = append(governed, current)
	}
	// Coverage is package-wide, so reporting waits until every file is indexed.
	for _, entry := range governed {
		if len(entry.registrations) == 0 {
			continue
		}
		markers := markersByLine(pass.Fset, entry.file, codeLines(pass.Fset, entry.file))
		for _, found := range entry.registrations {
			check.report(found, markers)
		}
	}
}

// registration recognizes the governed handler registration forms.
func (check *checker) registration(call *ast.CallExpr) (registration, bool) {
	function, ok := calledFunction(check.pass, call.Fun)
	if !ok {
		return registration{}, false
	}
	// A single multi-value call argument, such as Register(route()), has fewer
	// syntactic arguments than the signature. That tuple form names no
	// inspectable handler expression and is not inspected.
	switch {
	case jsonrpcRegistration(function):
		if len(call.Args) != 2 {
			return registration{}, false
		}
		description := "JSON-RPC method"
		if name, ok := constantString(check.pass, call.Args[0]); ok {
			if readMethod(name) {
				return registration{}, false
			}
			description += fmt.Sprintf(" %q", name)
		}
		return check.newRegistration(call, call.Args[1], description), true
	case httpRegistration(function):
		if len(call.Args) != 2 {
			return registration{}, false
		}
		pattern, ok := constantString(check.pass, call.Args[0])
		if !ok || !mutatingPattern(pattern) || check.mountsDispatcher(call.Args[1]) {
			return registration{}, false
		}
		return check.newRegistration(
			call,
			call.Args[1],
			fmt.Sprintf("HTTP route %q", pattern),
		), true
	case routerRegistration(function):
		// Register has one parameter, so it always has exactly one argument.
		description, ok := check.routerRoute(call.Args[0])
		if !ok || check.mountsDispatcher(check.routeHandler(call.Args[0])) {
			return registration{}, false
		}
		// The whole Route literal is the handler: its Handler and Middleware
		// fields both decide routing.
		return check.newRegistration(call, call.Args[0], description), true
	default:
		return registration{}, false
	}
}

func (check *checker) newRegistration(
	call *ast.CallExpr,
	handler ast.Expr,
	description string,
) registration {
	return registration{
		call: call,
		receiver: receiverObject(check.pass, call.Fun),
		handler: handler,
		description: description,
	}
}

// routerRoute describes a go-router Route literal with a constant mutating
// method in Methods.
func (check *checker) routerRoute(expression ast.Expr) (string, bool) {
	literal, ok := ast.Unparen(expression).(*ast.CompositeLit)
	if !ok {
		return "", false
	}
	route := check.pass.TypesInfo.TypeOf(literal).Underlying().(*types.Struct)
	method, path := "", ""
	for index, element := range literal.Elts {
		// Struct literals are either keyed by field identifiers or list every
		// field in declaration order.
		name, value := route.Field(index).Name(), element
		if field, keyed := element.(*ast.KeyValueExpr); keyed {
			name, value = field.Key.(*ast.Ident).Name, field.Value
		}
		switch name {
		case "Methods":
			method = check.mutatingMethod(value)
		case "Path":
			path, _ = constantString(check.pass, value)
		}
	}
	if method == "" {
		return "", false
	}
	return fmt.Sprintf("HTTP route %q", strings.TrimSpace(method + " " + path)), true
}

// mutatingMethod returns the first constant mutating method in a slice literal.
func (check *checker) mutatingMethod(expression ast.Expr) string {
	literal, ok := ast.Unparen(expression).(*ast.CompositeLit)
	if !ok {
		return ""
	}
	for _, element := range literal.Elts {
		method, ok := constantString(check.pass, element)
		if !ok {
			continue
		}
		if _, mutating := mutatingMethods[method]; mutating {
			return method
		}
	}
	return ""
}

// readMethod reports whether a JSON-RPC method name declares a read: its
// operation, the part after the last '.' or '/', starts with a read verb and
// has no later "or" or "and" word.
func readMethod(name string) bool {
	words := nameWords(name[strings.LastIndexAny(name, "./") + 1:])
	if len(words) == 0 {
		return false
	}
	if _, read := readVerbs[words[0]]; !read {
		return false
	}
	for _, word := range words[1:] {
		if word == "or" || word == "and" {
			return false
		}
	}
	return true
}

// nameWords splits snake, kebab and camel case into lower-case words.
func nameWords(name string) []string {
	var words []string
	start := 0
	for index, character := range name {
		switch {
		case character == '_' || character == '-':
			words = appendWord(words, name[start:index])
			start = index + 1
		case unicode.IsUpper(character):
			words = appendWord(words, name[start:index])
			start = index
		}
	}
	return appendWord(words, name[start:])
}

func appendWord(words []string, word string) []string {
	if word == "" {
		return words
	}
	return append(words, strings.ToLower(word))
}

// routeHandler returns the Handler field of a go-router Route literal, or nil
// when the literal sets none.
func (check *checker) routeHandler(expression ast.Expr) ast.Expr {
	literal := ast.Unparen(expression).(*ast.CompositeLit)
	route := check.pass.TypesInfo.TypeOf(literal).Underlying().(*types.Struct)
	for index, element := range literal.Elts {
		name, value := route.Field(index).Name(), element
		if field, keyed := element.(*ast.KeyValueExpr); keyed {
			name, value = field.Key.(*ast.Ident).Name, field.Value
		}
		if name == "Handler" {
			return value
		}
	}
	return nil
}

// mountsDispatcher reports whether a handler expression holds a go-jsonrpc
// HTTPHandler outside function literals, whose bodies are handlers of their
// own. A Dispatcher is not an http.Handler, so one passed to another
// constructor builds a different handler.
func (check *checker) mountsDispatcher(expression ast.Expr) bool {
	if expression == nil {
		return false
	}
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			if found {
				return false
			}
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case ast.Expr:
				found = httpHandlerType(check.pass.TypesInfo.TypeOf(node))
			}
			return !found
		},
	)
	return found
}

func httpHandlerType(value types.Type) bool {
	if pointer, ok := value.(*types.Pointer); ok {
		value = pointer.Elem()
	}
	named, ok := value.(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return false
	}
	return named.Obj().Name() == "HTTPHandler" &&
		modulePackage(named.Obj().Pkg().Path(), jsonrpcModule)
}

func routerRegistration(function *types.Func) bool {
	if function.Name() != "Register" {
		return false
	}
	if receiverName(function) != "Builder" {
		return false
	}
	return modulePackage(function.Pkg().Path(), routerModule)
}

func jsonrpcRegistration(function *types.Func) bool {
	if function.Name() != "Register" || receiverName(function) != "Registry" {
		return false
	}
	return modulePackage(function.Pkg().Path(), jsonrpcModule)
}

func httpRegistration(function *types.Func) bool {
	if function.Pkg().Path() != "net/http" {
		return false
	}
	if name := function.Name(); name != "Handle" && name != "HandleFunc" {
		return false
	}
	receiver := receiverName(function)
	return receiver == "" || receiver == "ServeMux"
}

// recordCoverage marks registries and muxes whose every registration is
// wrapped by go-idempotency at the dispatcher or server boundary.
func (check *checker) recordCoverage(call *ast.CallExpr) {
	function, ok := calledFunction(check.pass, call.Fun)
	if !ok {
		return
	}
	// NewDispatcher always has its registry argument; options follow it.
	if packageFunction(function, jsonrpcModule, "NewDispatcher") {
		if check.routingOption(call.Args[1:], jsonrpcModule) {
			check.cover(call.Args[0])
		}
		return
	}
	if !entryPoint(function) {
		return
	}
	for _, argument := range call.Args {
		check.cover(argument)
	}
}

// recordBuilderCoverage marks go-router builders assigned from router.New with
// a routing router.WithMiddleware option.
func (check *checker) recordBuilderCoverage(targets, values []ast.Expr) {
	if len(targets) != len(values) {
		return
	}
	for index, value := range values {
		call, ok := ast.Unparen(value).(*ast.CallExpr)
		if !ok {
			continue
		}
		function, ok := calledFunction(check.pass, call.Fun)
		if !ok || !packageFunction(function, routerModule, "New") {
			continue
		}
		if check.routingOption(call.Args, routerModule) {
			check.cover(targets[index])
		}
	}
}

// routingOption reports whether an option list contains module.WithMiddleware
// whose middleware routes through go-idempotency.
func (check *checker) routingOption(options []ast.Expr, module string) bool {
	for _, option := range options {
		call, ok := ast.Unparen(option).(*ast.CallExpr)
		if !ok {
			continue
		}
		function, ok := calledFunction(check.pass, call.Fun)
		if !ok || !packageFunction(function, module, "WithMiddleware") {
			continue
		}
		for _, argument := range call.Args {
			if check.routesThroughIdempotency(argument) {
				return true
			}
		}
	}
	return false
}

func packageFunction(function *types.Func, module, name string) bool {
	return function.Name() == name &&
		receiverName(function) == "" &&
		modulePackage(function.Pkg().Path(), module)
}

// entryPoint reports whether function runs a handler under go-idempotency.
func entryPoint(function *types.Func) bool {
	if !inModule(function.Pkg().Path(), idempotencyModule) {
		return false
	}
	methods, ok := entryPoints[receiverName(function)]
	if !ok {
		return false
	}
	_, ok = methods[function.Name()]
	return ok
}

func (check *checker) cover(expression ast.Expr) {
	if object := referencedObject(check.pass, expression); object != nil {
		check.covered[object] = struct{}{}
	}
}

func (check *checker) report(found registration, markers map[int]marker) {
	if found.receiver != nil {
		if _, covered := check.covered[found.receiver]; covered {
			return
		}
	}
	if check.routesThroughIdempotency(found.handler) {
		return
	}
	line := check.pass.Fset.Position(found.call.Pos()).Line
	if annotation, ok := markers[line - 1]; ok {
		if annotation.reason != "" {
			return
		}
		check.pass.Reportf(
			found.call.Pos(),
			"%s: %s has an %s marker without a reason",
			ruleID,
			found.description,
			markerPrefix,
		)
		return
	}
	check.pass.Reportf(
		found.call.Pos(),
		"%s: %s is registered without go-idempotency; route it through go-idempotency " +
			"or mark a naturally idempotent operation with %s <reason>",
		ruleID,
		found.description,
		markerPrefix,
	)
}

// routesThroughIdempotency inspects the expression and, one hop deep, the
// bodies of current-package functions and methods it names.
func (check *checker) routesThroughIdempotency(expression ast.Expr) bool {
	var named []*ast.FuncDecl
	if check.referencesEntryPoint(
		expression,
		func(function *types.Func) {
			if declaration, ok := check.declarations[function]; ok {
				named = append(named, declaration)
			}
		},
	) {
		return true
	}
	for _, declaration := range named {
		if check.referencesEntryPoint(declaration.Body, nil) {
			return true
		}
	}
	return false
}

func (check *checker) referencesEntryPoint(node ast.Node, visit func(*types.Func)) bool {
	found := false
	ast.Inspect(
		node,
		func(node ast.Node) bool {
			if found {
				return false
			}
			identifier, ok := node.(*ast.Ident)
			if !ok {
				return true
			}
			object := check.pass.TypesInfo.Uses[identifier]
			if object == nil || object.Pkg() == nil {
				return true
			}
			if function, ok := object.(*types.Func);
				ok && entryPoint(function.Origin()) {
				found = true
				return false
			}
			if visit == nil || object.Pkg() != check.pass.Pkg {
				return true
			}
			switch object := object.(type) {
			case *types.Func:
				visit(object.Origin())
			case *types.TypeName:
				// A handler value of a locally declared type is served by its
				// ServeHTTP method.
				serve, _, _ := types.LookupFieldOrMethod(
					types.NewPointer(object.Type()),
					false,
					object.Pkg(),
					"ServeHTTP",
				)
				if method, ok := serve.(*types.Func); ok {
					visit(method.Origin())
				}
			}
			return true
		},
	)
	return found
}

type marker struct {
	reason string
}

// markersByLine indexes idempotent markers by their own line. Only a marker
// on a line without code counts, so a trailing comment never applies to the
// following registration.
func markersByLine(fset *token.FileSet, file *ast.File, code map[int]struct{}) map[int]marker {
	markers := make(map[int]marker)
	for _, group := range file.Comments {
		for _, comment := range group.List {
			rest, ok := strings.CutPrefix(comment.Text, markerPrefix)
			if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\t') {
				continue
			}
			line := fset.Position(comment.Slash).Line
			if _, shared := code[line]; !shared {
				markers[line] = marker{reason: strings.TrimSpace(rest)}
			}
		}
	}
	return markers
}

// codeLines records every line on which a syntax node starts or ends.
func codeLines(fset *token.FileSet, file *ast.File) map[int]struct{} {
	lines := make(map[int]struct{})
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch node.(type) {
			case nil, *ast.CommentGroup, *ast.Comment:
				return false
			}
			lines[fset.Position(node.Pos()).Line] = struct{}{}
			lines[fset.Position(node.End()).Line] = struct{}{}
			return true
		},
	)
	return lines
}

func calledFunction(pass *analysis.Pass, expression ast.Expr) (*types.Func, bool) {
	var identifier *ast.Ident
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		identifier = expression
	case *ast.SelectorExpr:
		identifier = expression.Sel
	default:
		return nil, false
	}
	function, ok := pass.TypesInfo.Uses[identifier].(*types.Func)
	if !ok || function.Pkg() == nil {
		return nil, false
	}
	return function.Origin(), true
}

func receiverName(function *types.Func) string {
	receiver := function.Type().(*types.Signature).Recv()
	if receiver == nil {
		return ""
	}
	receiverType := receiver.Type()
	if pointer, ok := receiverType.(*types.Pointer); ok {
		receiverType = pointer.Elem()
	}
	if named, ok := receiverType.(*types.Named); ok {
		return named.Obj().Name()
	}
	return ""
}

// receiverObject resolves the variable or field a method is called on.
func receiverObject(pass *analysis.Pass, function ast.Expr) types.Object {
	selector, ok := ast.Unparen(function).(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	if _, method := pass.TypesInfo.Selections[selector]; !method {
		return nil
	}
	return referencedObject(pass, selector.X)
}

func referencedObject(pass *analysis.Pass, expression ast.Expr) types.Object {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		if variable, ok := pass.TypesInfo.ObjectOf(expression).(*types.Var); ok {
			return variable
		}
	case *ast.SelectorExpr:
		if variable, ok := pass.TypesInfo.ObjectOf(expression.Sel).(*types.Var); ok {
			return variable
		}
	case *ast.UnaryExpr:
		if expression.Op == token.AND {
			return referencedObject(pass, expression.X)
		}
	}
	return nil
}

func constantString(pass *analysis.Pass, expression ast.Expr) (string, bool) {
	value := pass.TypesInfo.Types[expression].Value
	if value == nil || value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(value), true
}

// mutatingPattern reads the optional method of a net/http 1.22 pattern.
func mutatingPattern(pattern string) bool {
	fields := strings.Fields(pattern)
	if len(fields) < 2 {
		return false
	}
	_, mutating := mutatingMethods[fields[0]]
	return mutating
}

// modulePackage matches the root package of module at any major version.
func modulePackage(packagePath, module string) bool {
	rest, ok := strings.CutPrefix(packagePath, module)
	if !ok {
		return false
	}
	if rest == "" {
		return true
	}
	major, ok := strings.CutPrefix(rest, "/")
	return ok && majorVersion(major)
}

func inModule(packagePath, module string) bool {
	return packagePath == module || strings.HasPrefix(packagePath, module + "/")
}

func majorVersion(element string) bool {
	digits, ok := strings.CutPrefix(element, "v")
	if !ok || digits == "" || digits[0] == '0' {
		return false
	}
	for _, digit := range digits {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	// Go module paths carry no /v1 or /v0 suffix.
	return digits != "1"
}

func governs(packages []packagePattern, packagePath string) bool {
	for _, pattern := range packages {
		if pattern.matches(packagePath) {
			return true
		}
	}
	return false
}

func compilePattern(value string) (packagePattern, error) {
	if value == "" || strings.Contains(value, "*") {
		return packagePattern{}, errors.New(
			"pattern must be exact or use a package-tree suffix",
		)
	}
	tree := strings.HasSuffix(value, "/...")
	prefix := strings.TrimSuffix(value, "/...")
	if strings.Contains(prefix, "...") ||
		path.Clean(prefix) != prefix ||
		strings.HasPrefix(prefix, "/") ||
		prefix == "." {
		return packagePattern{}, errors.New("pattern must be a clean import path")
	}

	return packagePattern{prefix: prefix, tree: tree}, nil
}

func (pattern packagePattern) matches(value string) bool {
	return value == pattern.prefix ||
		(pattern.tree && strings.HasPrefix(value, pattern.prefix + "/"))
}

func (pattern packagePattern) overlaps(other packagePattern) bool {
	return pattern.matches(other.prefix) || other.matches(pattern.prefix)
}
