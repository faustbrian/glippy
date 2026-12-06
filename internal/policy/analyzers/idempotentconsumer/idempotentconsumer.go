// Package idempotentconsumer reports queue consumer handlers that are
// registered without checking redelivered messages through go-idempotency.
//
// Use New with governed package trees. In those packages, outside _test.go
// files, every argument passed to a parameter of a queue consumer handler
// type is a registration: a go-queue run function, which is any
// func(context.Context, core.TaskMessage) error such as a WithRunFunc
// argument, a go-rabbitmq-queues DeliveryHandler, or a go-kafka Handler,
// HandlerFunc, BatchHandler or BatchHandlerFunc. Queues deliver at least
// once, so every registered handler is presumed to have effects.
//
// A registration passes when its handler expression refers to a
// go-idempotency routing entry point (Middleware.Handler, Middleware.Call,
// Middleware.Handle, Runner.Run, Processor.Handle or Service.Begin), directly
// or one hop into the body of a function or method the current package
// declares, or when a reasoned //analysis:idempotent marker stands on its own
// line directly above the registering call. A function parameter forwarded
// to a handler parameter, and nil, are not registrations: the caller that
// passes the handler is. Nor are the arguments of a function that returns a
// consumer handler, such as a telemetry wrapper: its result is registered
// where it is passed on.
package idempotentconsumer

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"strings"

	"golang.org/x/tools/go/analysis"

	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
)

const (
	ruleID = "resilience/idempotent-consumer"
	markerPrefix = "//analysis:idempotent"
	idempotencyModule = "github.com/faustbrian/go-idempotency"
	queueModule = "github.com/faustbrian/go-queue"
	rabbitmqModule = "github.com/faustbrian/go-rabbitmq-queues"
	kafkaModule = "github.com/faustbrian/go-kafka"
)

// entryPoints are the go-idempotency methods, by receiver type, that run a
// handler under an acquired idempotency key.
var entryPoints = map[string]map[string]struct{}{
	"Middleware": {"Handler": {}, "Call": {}, "Handle": {}},
	"Runner": {"Run": {}},
	"Processor": {"Handle": {}},
	"Service": {"Begin": {}},
}

// kafkaHandlerTypes are the go-kafka types that receive consumed records.
var kafkaHandlerTypes = map[string]struct{}{
	"Handler": {},
	"HandlerFunc": {},
	"BatchHandler": {},
	"BatchHandlerFunc": {},
}

// Rule is the stable metadata for idempotent consumer policy.
var Rule = shared.Rule{
	ID: ruleID,
	Category: shared.CategoryResilience,
	Severity: shared.SeverityError,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "Queues deliver at least once; a consumer that does not check redelivered " +
		"messages through go-idempotency applies their effects twice.",
	Remediation: "Run the handler through go-idempotency, or mark a naturally idempotent " +
		"consumer with //analysis:idempotent and a reason.",
	IntroducedVersion: "1.4.0",
}

// New validates governed package patterns and constructs the analyzer.
// Patterns are exact import paths or trailing /... trees; overlapping
// patterns are rejected.
func New(packages []string) (*analysis.Analyzer, error) {
	patterns := make([]packagePattern, 0, len(packages))
	for _, value := range packages {
		pattern, err := compilePattern(value)
		if err != nil {
			return nil, fmt.Errorf("idempotent consumer package %q: %w", value, err)
		}
		for _, existing := range patterns {
			if pattern.overlaps(existing) {
				return nil, fmt.Errorf(
					"idempotent consumer package %q overlaps another entry",
					value,
				)
			}
		}
		patterns = append(patterns, pattern)
	}
	return &analysis.Analyzer{
		Name: "idempotentconsumer",
		Doc: Rule.Rationale,
		Run: func(pass *analysis.Pass) (any, error) {
			for _, pattern := range patterns {
				if pattern.matches(pass.Pkg.Path()) {
					run(pass)
					break
				}
			}
			return nil, nil
		},
	}, nil
}

type registration struct {
	call *ast.CallExpr
	handler ast.Expr
	description string
}

type checker struct {
	pass *analysis.Pass
	declarations map[*types.Func]*ast.FuncDecl
}

func run(pass *analysis.Pass) {
	check := checker{pass: pass, declarations: make(map[*types.Func]*ast.FuncDecl)}
	type fileRegistrations struct {
		file *ast.File
		registrations []registration
	}
	var governed []fileRegistrations
	for _, file := range pass.Files {
		if strings.HasSuffix(pass.Fset.Position(file.Pos()).Filename, "_test.go") {
			continue
		}
		parameters := make(map[types.Object]struct{})
		current := fileRegistrations{file: file}
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.FuncDecl:
					if object, ok := pass.
						TypesInfo.
						Defs[node.Name].(*types.Func);
						ok && node.Body != nil {
						check.declarations[object] = node
					}
					recordParameters(pass, node.Type, parameters)
				case *ast.FuncLit:
					recordParameters(pass, node.Type, parameters)
				case *ast.CallExpr:
					current.registrations = append(
						current.registrations,
						registrations(pass, node, parameters)...,
					)
				}
				return true
			},
		)
		governed = append(governed, current)
	}
	// Handlers may be declared in any file, so reporting waits until every
	// declaration is indexed.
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

// recordParameters records a function's parameters, which a registration
// only forwards.
func recordParameters(pass *analysis.Pass, function *ast.FuncType, into map[types.Object]struct{}) {
	for _, field := range function.Params.List {
		for _, name := range field.Names {
			into[pass.TypesInfo.Defs[name]] = struct{}{}
		}
	}
}

// registrations returns the arguments of a call that a consumer handler
// parameter receives, other than forwarded parameters and nil.
func registrations(
	pass *analysis.Pass,
	call *ast.CallExpr,
	parameters map[types.Object]struct{},
) []registration {
	signature, ok := pass.TypesInfo.TypeOf(call.Fun).(*types.Signature)
	if !ok || call.Ellipsis.IsValid() || wrapsHandler(signature) {
		return nil
	}
	var found []registration
	for index, argument := range call.Args {
		description := handlerDescription(parameterType(signature, index))
		if description == "" {
			continue
		}
		if identifier, ok := ast.Unparen(argument).(*ast.Ident); ok {
			object := pass.TypesInfo.Uses[identifier]
			if _, forwarded := parameters[object]; forwarded {
				continue
			}
			if _, isNil := object.(*types.Nil); isNil {
				continue
			}
		}
		found = append(
			found,
			registration{call: call, handler: argument, description: description},
		)
	}
	return found
}

// wrapsHandler reports whether a function returns a consumer handler, as a
// decorator such as a telemetry wrapper does. The handler it returns is
// registered where that result is passed on, so its arguments are not
// registrations themselves.
func wrapsHandler(signature *types.Signature) bool {
	for index := range signature.Results().Len() {
		if handlerDescription(signature.Results().At(index).Type()) != "" {
			return true
		}
	}
	return false
}

// parameterType returns the type of the parameter an argument at the index
// is assigned to. A type-checked call has no argument beyond its parameters
// unless the last one is variadic.
func parameterType(signature *types.Signature, index int) types.Type {
	parameters := signature.Params()
	if signature.Variadic() && index >= parameters.Len() - 1 {
		return parameters.At(parameters.Len() - 1).Type().(*types.Slice).Elem()
	}
	return parameters.At(index).Type()
}

// handlerDescription names the consumer handler a parameter type receives,
// or returns "".
func handlerDescription(type_ types.Type) string {
	if named, ok := types.Unalias(type_).(*types.Named); ok && named.Obj().Pkg() != nil {
		path := named.Obj().Pkg().Path()
		name := named.Obj().Name()
		if modulePackage(path, rabbitmqModule) && name == "DeliveryHandler" {
			return "go-rabbitmq-queues DeliveryHandler"
		}
		if _, handler := kafkaHandlerTypes[name];
			handler && modulePackage(path, kafkaModule) {
			return "go-kafka " + name
		}
	}
	if queueRunFunction(type_) {
		return "go-queue run function"
	}
	return ""
}

// queueRunFunction reports whether a type is a function from a context and a
// go-queue core.TaskMessage to an error.
func queueRunFunction(type_ types.Type) bool {
	signature, ok := type_.Underlying().(*types.Signature)
	if !ok || signature.Params().Len() != 2 || signature.Results().Len() != 1 {
		return false
	}
	message, ok := types.Unalias(signature.Params().At(1).Type()).(*types.Named)
	if !ok || message.Obj().Name() != "TaskMessage" || message.Obj().Pkg() == nil {
		return false
	}
	packagePath := message.Obj().Pkg().Path()
	return inModule(packagePath, queueModule) && path.Base(packagePath) == "core"
}

func (check *checker) report(found registration, markers map[int]marker) {
	if check.routesThroughIdempotency(found.handler) {
		return
	}
	line := check.pass.Fset.Position(found.call.Pos()).Line
	if annotation, ok := markers[line - 1]; ok {
		if annotation.reason != "" {
			return
		}
		check.pass.Reportf(
			found.handler.Pos(),
			"%s: %s has an %s marker without a reason",
			ruleID,
			found.description,
			markerPrefix,
		)
		return
	}
	check.pass.Reportf(
		found.handler.Pos(),
		"%s: %s is registered without go-idempotency; check redelivered messages through " +
			"go-idempotency or mark a naturally idempotent consumer with %s <reason>",
		ruleID,
		found.description,
		markerPrefix,
	)
}

// routesThroughIdempotency inspects the expression and, one hop deep, the
// bodies of current-package functions and methods it names.
func (check *checker) routesThroughIdempotency(expression ast.Expr) bool {
	if identifier, ok := ast.Unparen(expression).(*ast.Ident); ok {
		if value := check.singleDefinition(identifier); value != nil {
			expression = value
		}
	}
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

// singleDefinition returns the value assigned to a local variable when the
// package assigns it exactly once, as in h, err := wrap(w.handle), so a
// handler held in a variable is judged by the expression that built it.
func (check *checker) singleDefinition(identifier *ast.Ident) ast.Expr {
	variable, ok := check.pass.TypesInfo.Uses[identifier].(*types.Var)
	if !ok || variable.Parent() == check.pass.Pkg.Scope() {
		return nil
	}
	var value ast.Expr
	count := 0
	record := func(names, values []ast.Expr) {
		for index, name := range names {
			target, ok := name.(*ast.Ident)
			if !ok || check.pass.TypesInfo.ObjectOf(target) != variable {
				continue
			}
			count++
			if len(values) == len(names) {
				value = values[index]
			} else if len(values) == 1 {
				value = values[0]
			}
		}
	}
	for _, file := range check.pass.Files {
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.AssignStmt:
					record(node.Lhs, node.Rhs)
				case *ast.ValueSpec:
					names := make([]ast.Expr, len(node.Names))
					for index, name := range node.Names {
						names[index] = name
					}
					record(names, node.Values)
				}
				return true
			},
		)
	}
	if count != 1 {
		return nil
	}
	return value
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
			function, ok := check.pass.TypesInfo.Uses[identifier].(*types.Func)
			if !ok || function.Pkg() == nil {
				return true
			}
			if entryPoint(function.Origin()) {
				found = true
				return false
			}
			if visit != nil && function.Pkg() == check.pass.Pkg {
				visit(function.Origin())
			}
			return true
		},
	)
	return found
}

// entryPoint reports whether function runs a handler under go-idempotency.
func entryPoint(function *types.Func) bool {
	if !inModule(function.Pkg().Path(), idempotencyModule) {
		return false
	}
	signature := function.Type().(*types.Signature)
	if signature.Recv() == nil {
		return false
	}
	receiver := signature.Recv().Type()
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = pointer.Elem()
	}
	name := ""
	if named, ok := receiver.(*types.Named); ok {
		name = named.Obj().Name()
	}
	methods, ok := entryPoints[name]
	if !ok {
		return false
	}
	_, ok = methods[function.Name()]
	return ok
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
	if !ok || digits == "" || digits[0] == '0' || digits == "1" {
		return false
	}
	for _, digit := range digits {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

type packagePattern struct {
	prefix string
	tree bool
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
