// Package constructoronly reports values of governed domain types that are
// built outside their declaring package without going through a constructor.
//
// Use New with the governed types, written as import/path.Name, and governed
// package patterns, each meaning every exported named type that package
// declares. Interfaces are never governed. Outside the declaring package,
// outside _test.go files and outside allowed packages, the analyzer reports:
//
//   - a composite literal of a governed type, including &T{}, literals whose
//     type is elided inside another literal, also as *T, and generic
//     instantiations;
//   - a conversion T(x) to a governed type from any other type, including
//     another governed type;
//   - a var declaration of a governed type without an initializer, unless
//     the variable is assigned before any read: the first statement after the
//     declaration in its block that mentions the variable assigns it without
//     reading it, or is an if with an else, also through else if, or a switch
//     or type switch with a default, whose every branch assigns it first by
//     the same rule, while its condition, tag and case expressions do not
//     mention it, and no goto, or break out of the switch, can skip that
//     assignment;
//   - new(T) of a governed type;
//   - an untyped constant, or the untyped nil, that becomes a governed value in
//     a declaration, assignment, composite literal element, call argument,
//     return or send.
//
// The exact zero value returned on a failure path is not reported, because
// callers discard it by convention: an empty literal T{}, or a local variable
// declared without an initializer and read only in such returns. A return is
// a failure path when another of its results is the constant false, in any
// position, as in (T, bool, error), and none is the constant true, or when the zero value is not its last
// result and that last result is a call returning an error, a package-level
// error variable such as a sentinel, a literal of an error type or its
// address, or an error variable whose enclosing if <variable> != nil holds
// the return. A zero constant such as "" or nil is still reported.
//
// A listed type that its package does not declare as a non-alias,
// non-interface type is reported at the import of that package, once per
// package, because it governs nothing.
//
// Constructor and other function calls, method calls, type assertions,
// comparisons with constants and struct fields of a governed type are not
// constructions. A reasoned //analysis:constructor-bypass marker on its own
// line directly above a site exempts it. A marker without a reason is
// reported wherever it stands and exempts nothing.
package constructoronly

import (
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/policy"
	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
)

const (
	ruleID = "domain/constructor-only"
	markerPrefix = "//analysis:constructor-bypass"
)

// Rule is the stable metadata for constructor-only domain types.
var Rule = shared.Rule{
	ID: ruleID,
	Category: shared.CategoryDomain,
	Severity: shared.SeverityWarning,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "A domain value built without its constructor skips the invariants the " +
		"constructor enforces, such as a valid currency or a non-empty identifier.",
	Remediation: "Build the value with a constructor of its package, or mark a reviewed site " +
		"with //analysis:constructor-bypass and a reason.",
	IntroducedVersion: "1.5.0",
}

// Options configures the governed types and the packages allowed to build
// them directly.
type Options struct {
	// Types lists governed types as import/path.Name.
	Types []string
	// Packages lists exact import paths or trailing /... trees; every exported
	// non-interface named type declared there is governed.
	Packages []string
	// AllowedPackages lists exact import paths or trailing /... trees, such as
	// generated code or wire mappers, whose constructions are not reported.
	AllowedPackages []string
}

type typeKey struct {
	packagePath string
	name string
}

type config struct {
	types map[typeKey]struct{}
	// typeOrder lists types in configured order, so checks of the list
	// report deterministically.
	typeOrder []typeKey
	packages []policy.PackagePattern
	allowed []policy.PackagePattern
}

// New validates the options and constructs the analyzer. With no governed
// types or packages the analyzer reports nothing.
func New(options Options) (*analysis.Analyzer, error) {
	packages, err := compilePatterns(options.Packages, "constructor-only package")
	if err != nil {
		return nil, err
	}
	allowed, err := compilePatterns(options.AllowedPackages, "constructor-only allowed package")
	if err != nil {
		return nil, err
	}
	configured := config{
		types: make(map[typeKey]struct{}, len(options.Types)),
		packages: packages,
		allowed: allowed,
	}
	for _, value := range options.Types {
		key, err := parseType(value)
		if err != nil {
			return nil, err
		}
		if _, duplicate := configured.types[key]; duplicate {
			return nil, fmt.Errorf("constructor-only type %q is listed twice", value)
		}
		for _, pattern := range packages {
			if _, ok := pattern.Match(key.packagePath); ok {
				return nil, fmt.Errorf(
					"constructor-only type %q is already governed by package %q",
					value,
					pattern.String(),
				)
			}
		}
		configured.types[key] = struct{}{}
		configured.typeOrder = append(configured.typeOrder, key)
	}
	if len(allowed) != 0 && len(configured.types) == 0 && len(packages) == 0 {
		return nil, errors.New(
			"constructor-only allowed packages need constructor-only types or packages",
		)
	}
	return &analysis.Analyzer{
		Name: "constructoronly",
		Doc: Rule.Rationale,
		Run: func(pass *analysis.Pass) (any, error) {
			if (len(configured.types) != 0 || len(configured.packages) != 0) &&
				!matchesAny(configured.allowed, pass.Pkg.Path()) {
				run(pass, configured)
			}
			return nil, nil
		},
	}, nil
}

func compilePatterns(values []string, label string) ([]policy.PackagePattern, error) {
	patterns := make([]policy.PackagePattern, 0, len(values))
	for _, value := range values {
		pattern, err := policy.ParsePackagePattern(value)
		if err != nil {
			return nil, fmt.Errorf("%s %q: %w", label, value, err)
		}
		if pattern.Captures() || strings.Contains(value, "*") {
			return nil, fmt.Errorf(
				"%s %q must be an import path or a /... tree",
				label,
				value,
			)
		}
		for _, existing := range patterns {
			if overlaps(existing, pattern) {
				return nil, fmt.Errorf(
					"%s %q overlaps %q",
					label,
					value,
					existing.String(),
				)
			}
		}
		patterns = append(patterns, pattern)
	}
	return patterns, nil
}

// overlaps reports whether one pattern matches the base package of the other.
func overlaps(first, second policy.PackagePattern) bool {
	_, firstMatches := first.Match(strings.TrimSuffix(second.String(), "/..."))
	_, secondMatches := second.Match(strings.TrimSuffix(first.String(), "/..."))
	return firstMatches || secondMatches
}

func matchesAny(patterns []policy.PackagePattern, packagePath string) bool {
	for _, pattern := range patterns {
		if _, ok := pattern.Match(packagePath); ok {
			return true
		}
	}
	return false
}

func parseType(value string) (typeKey, error) {
	dot := strings.LastIndex(value, ".")
	invalid := fmt.Errorf("constructor-only type %q must be written as import/path.Name", value)
	if dot <= 0 || dot < strings.LastIndex(value, "/") {
		return typeKey{}, invalid
	}
	key := typeKey{packagePath: value[:dot], name: value[dot + 1:]}
	if !token.IsIdentifier(key.name) ||
		path.Clean(key.packagePath) != key.packagePath ||
		strings.HasPrefix(key.packagePath, "/") ||
		strings.ContainsAny(key.packagePath, "*{}") ||
		strings.Contains(key.packagePath, "...") ||
		strings.ContainsFunc(
			key.packagePath,
			func(character rune) bool {
				return unicode.IsSpace(character) || character == '\\'
			},
		) {
		return typeKey{}, invalid
	}
	if !token.IsExported(key.name) {
		return typeKey{}, fmt.Errorf(
			"constructor-only type %q must name an exported type",
			value,
		)
	}
	return key, nil
}

type checker struct {
	pass *analysis.Pass
	config config
	file *ast.File
	markers map[int]marker
	// reads holds the identifiers that read each object in the file, and
	// discardedReads those read only as a discarded result; both are
	// collected on first need.
	reads map[types.Object][]*ast.Ident
	discardedReads map[*ast.Ident]bool
}

type marker struct {
	reason string
}

func run(pass *analysis.Pass, configured config) {
	checked := make(map[typeKey]bool)
	for _, file := range pass.Files {
		if strings.HasSuffix(pass.Fset.Position(file.Pos()).Filename, "_test.go") {
			continue
		}
		markers, unreasoned := markersByLine(pass.Fset, file)
		check := checker{pass: pass, config: configured, file: file, markers: markers}
		for _, position := range unreasoned {
			pass.Reportf(
				position,
				"%s: an %s marker needs a reason",
				ruleID,
				markerPrefix,
			)
		}
		check.listedTypes(checked)
		check.inspect(file)
	}
}

// listedTypes reports, once per package, a listed type that the imported
// package does not declare as a non-alias, non-interface type, so a typo or a
// renamed type does not silently govern nothing.
func (check *checker) listedTypes(checked map[typeKey]bool) {
	for _, spec := range check.file.Imports {
		// Every import of a type-checked file has a package name.
		imported := check.pass.TypesInfo.PkgNameOf(spec).Imported()
		for _, key := range check.config.typeOrder {
			if key.packagePath != imported.Path() || checked[key] {
				continue
			}
			checked[key] = true
			if problem := listedTypeProblem(imported.Scope().Lookup(key.name));
				problem != "" {
				check.pass.Reportf(
					spec.Path.Pos(),
					"%s: constructor-only type %s.%s %s, so it governs nothing",
					ruleID,
					key.packagePath,
					key.name,
					problem,
				)
			}
		}
	}
}

func listedTypeProblem(object types.Object) string {
	typeName, ok := object.(*types.TypeName)
	switch {
	case object == nil:
		return "is not declared"
	case !ok:
		return "is not a type"
	case typeName.IsAlias():
		return "is an alias; list the type it aliases"
	case types.IsInterface(typeName.Type()):
		return "is an interface"
	}
	return ""
}

func (check *checker) inspect(file *ast.File) {
	var stack []ast.Node
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			check.visit(node, stack)
			stack = append(stack, node)
			return true
		},
	)
}

func (check *checker) visit(node ast.Node, stack []ast.Node) {
	switch node := node.(type) {
	case *ast.CompositeLit:
		object := check.governed(check.literalType(node))
		if object != nil && (len(node.Elts) != 0 || !check.discarded(node, stack)) {
			check.report(
				node.Lbrace,
				object,
				"%s composite literal bypasses its constructor",
			)
		}
	case *ast.CallExpr:
		check.call(node)
	case *ast.ValueSpec:
		check.valueSpec(node, stack)
	case ast.Expr:
		check.constant(node, stack)
	}
}

// literalType returns the type a composite literal builds. An elided element
// literal of a pointer element type, as in []*T{{}}, has the pointer type and
// builds a T.
func (check *checker) literalType(literal *ast.CompositeLit) types.Type {
	built := check.pass.TypesInfo.TypeOf(literal)
	if pointer, ok := built.Underlying().(*types.Pointer); ok && literal.Type == nil {
		return pointer.Elem()
	}
	return built
}

// discarded reports whether an expression is a result of the return statement
// on top of stack and that return is a failure path.
func (check *checker) discarded(expression ast.Expr, stack []ast.Node) bool {
	statement, ok := stack[len(stack) - 1].(*ast.ReturnStmt)
	return ok && check.failureResult(statement, expression, stack[:len(stack) - 1])
}

// failureResult reports whether expression is a result of a return statement
// on a failure path: another result is the constant false, as in (T, bool),
// (T, bool, error) or (bool, T), and none is the constant true, or expression is not the last result and the
// last is a call returning an error, a package-level error variable, a
// literal of an error type or its address, or an error variable that an
// enclosing if <variable> != nil has checked. Callers discard the other
// results on such a path by convention. ancestors are the statement's
// enclosing nodes, outermost first.
func (check *checker) failureResult(
	statement *ast.ReturnStmt,
	expression ast.Expr,
	ancestors []ast.Node,
) bool {
	info := check.pass.TypesInfo
	// A constant true beside the false leaves no flag that reports a miss.
	flags := map[bool]bool{}
	for _, other := range statement.Results {
		value := info.Types[other].Value
		if other != expression && value != nil && value.Kind() == constant.Bool {
			flags[constant.BoolVal(value)] = true
		}
	}
	if flags[false] && !flags[true] {
		return true
	}
	last := statement.Results[len(statement.Results) - 1]
	if last == expression {
		return false
	}
	result := info.Types[last]
	if result.Value != nil || !types.Implements(result.Type, errorInterface) {
		return false
	}
	switch last := ast.Unparen(last).(type) {
	case *ast.CallExpr:
		return !info.Types[last.Fun].IsType()
	case *ast.Ident:
		return packageVariable(info.Uses[last]) ||
			check.checkedNonNil(info.Uses[last], ancestors, statement)
	case *ast.SelectorExpr:
		return packageVariable(info.Uses[last.Sel])
	case *ast.CompositeLit:
		// A literal of an error type, such as ErrNotFound{...}, is never nil.
		return true
	case *ast.UnaryExpr:
		_, literal := ast.Unparen(last.X).(*ast.CompositeLit)
		return last.Op == token.AND && literal
	}
	return false
}

// packageVariable reports whether object is a package-level variable, such as
// a sentinel error. Sentinels are trusted never to be nil.
func packageVariable(object types.Object) bool {
	variable, ok := object.(*types.Var)
	return ok && variable.Parent() == variable.Pkg().Scope()
}

// checkedNonNil reports whether an enclosing if statement whose condition is
// variable != nil holds the statement in its body.
func (check *checker) checkedNonNil(
	variable types.Object,
	ancestors []ast.Node,
	statement ast.Node,
) bool {
	for index, node := range ancestors {
		branch, ok := node.(*ast.IfStmt)
		if !ok {
			continue
		}
		child := statement
		if index + 1 < len(ancestors) {
			child = ancestors[index + 1]
		}
		if child == branch.Body && check.comparesNonNil(branch.Cond, variable) {
			return true
		}
	}
	return false
}

// comparesNonNil reports whether condition is variable != nil or
// nil != variable.
func (check *checker) comparesNonNil(condition ast.Expr, variable types.Object) bool {
	comparison, ok := ast.Unparen(condition).(*ast.BinaryExpr)
	if !ok || comparison.Op != token.NEQ {
		return false
	}
	return check.isVariable(comparison.X, variable) && check.isNil(comparison.Y) ||
		check.isNil(comparison.X) && check.isVariable(comparison.Y, variable)
}

func (check *checker) isVariable(expression ast.Expr, variable types.Object) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	return ok && check.pass.TypesInfo.Uses[identifier] == variable
}

func (check *checker) isNil(expression ast.Expr) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	if !ok {
		return false
	}
	_, isNil := check.pass.TypesInfo.Uses[identifier].(*types.Nil)
	return isNil
}

var errorInterface = types.Universe.Lookup("error").Type().Underlying().(*types.Interface)

// onlyDiscarded reports whether a local variable is read only as a discarded
// result of failure returns, so its zero value never reaches a caller.
func (check *checker) onlyDiscarded(name *ast.Ident) bool {
	object := check.pass.TypesInfo.Defs[name]
	if object.Parent() == check.pass.Pkg.Scope() {
		return false
	}
	if check.reads == nil {
		check.indexReads()
	}
	reads := check.reads[object]
	for _, identifier := range reads {
		if !check.discardedReads[identifier] {
			return false
		}
	}
	return len(reads) != 0
}

// indexReads collects, once per file, the identifiers that read each object
// and the identifiers read only as a discarded result of a failure return.
func (check *checker) indexReads() {
	info := check.pass.TypesInfo
	check.reads = make(map[types.Object][]*ast.Ident)
	check.discardedReads = make(map[*ast.Ident]bool)
	var stack []ast.Node
	ast.Inspect(
		check.file,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case nil:
				stack = stack[:len(stack) - 1]
				return true
			case *ast.Ident:
				if object := info.Uses[node]; object != nil {
					check.reads[object] = append(check.reads[object], node)
				}
			case *ast.ReturnStmt:
				for _, result := range node.Results {
					identifier, ok := ast.Unparen(result).(*ast.Ident)
					if ok && check.failureResult(node, result, stack) {
						check.discardedReads[identifier] = true
					}
				}
			}
			stack = append(stack, node)
			return true
		},
	)
}

func (check *checker) call(call *ast.CallExpr) {
	info := check.pass.TypesInfo
	if len(call.Args) != 1 {
		return
	}
	if target := info.Types[call.Fun]; target.IsType() {
		object := check.governed(target.Type)
		if object != nil &&
			(check.untyped(call.Args[0]) ||
				!types.Identical(info.TypeOf(call.Args[0]), target.Type)) {
			check.report(
				call.Pos(),
				object,
				"conversion to %s bypasses its constructor",
			)
		}
		return
	}
	identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok {
		return
	}
	builtin, ok := info.Uses[identifier].(*types.Builtin)
	if ok && builtin.Name() == "new" && info.Types[call.Args[0]].IsType() {
		if object := check.governed(info.TypeOf(call.Args[0])); object != nil {
			check.report(call.Pos(), object, "new(%s) bypasses its constructor")
		}
	}
}

func (check *checker) valueSpec(spec *ast.ValueSpec, stack []ast.Node) {
	if spec.Type == nil || len(spec.Values) != 0 {
		return
	}
	object := check.governed(check.pass.TypesInfo.TypeOf(spec.Type))
	if object == nil {
		return
	}
	for _, name := range spec.Names {
		if name.Name != "_" &&
			!check.onlyDiscarded(name) &&
			!check.assignedBeforeRead(spec, name, stack) {
			check.report(
				name.Pos(),
				object,
				"zero %s declaration bypasses its constructor",
			)
		}
	}
}

// assignedBeforeRead reports whether the local variable that name declares in
// spec is assigned before any read, so its zero value is never observed: the
// statements after the declaration in its statement list assign it first, as
// assignsFirst defines. A later spec of the same declaration could read the
// zero value, so it keeps the declaration reported.
func (check *checker) assignedBeforeRead(
	spec *ast.ValueSpec,
	name *ast.Ident,
	stack []ast.Node,
) bool {
	// A package-level declaration sits directly in its file.
	statement, ok := stack[len(stack) - 2].(*ast.DeclStmt)
	if !ok {
		return false
	}
	object := check.pass.TypesInfo.Defs[name]
	declaration := statement.Decl.(*ast.GenDecl)
	for _, later := range
		declaration.Specs[slices.Index(declaration.Specs, ast.Spec(spec)) + 1:] {
		if check.mentions(later, object) {
			return false
		}
	}
	var list []ast.Stmt
	switch parent := stack[len(stack) - 3].(type) {
	case *ast.BlockStmt:
		list = parent.List
	case *ast.CaseClause:
		list = parent.Body
	case *ast.CommClause:
		list = parent.Body
	default:
		return false
	}
	return check.assignsFirst(list[slices.Index(list, ast.Stmt(statement)) + 1:], object)
}

// assignsFirst reports whether the first statement of list that mentions
// object assigns it before any read, as assigns defines, and no goto ahead of
// that statement can skip it. A list that never mentions object leaves its
// zero value in place.
func (check *checker) assignsFirst(list []ast.Stmt, object types.Object) bool {
	for _, next := range list {
		if labeled, ok := next.(*ast.LabeledStmt); ok {
			next = labeled.Stmt
		}
		if check.mentions(next, object) {
			return check.assigns(next, object)
		}
		if containsGoto(next) {
			return false
		}
	}
	return false
}

// assigns reports whether statement, which mentions object, assigns it before
// any read on every path through it. That holds for an assignment x = f() or
// x, err := f() that reads x nowhere, for a block whose statements assign it
// first, for an if with an else, also through else if, and for a switch or
// type switch with a default, when every branch assigns it first, nothing
// evaluated before the branches mentions it and no goto, or break out of the
// switch, can skip an assignment. Any goto in such an if or switch keeps it
// reported, also one after the assignment. A loop, or a branch without else or
// default, may not run, so its zero value can escape and it stays reported.
func (check *checker) assigns(statement ast.Stmt, object types.Object) bool {
	switch statement := statement.(type) {
	case *ast.AssignStmt:
		if statement.Tok != token.ASSIGN && statement.Tok != token.DEFINE {
			return false
		}
		// The statement mentions the variable, so it is assigned unless a
		// mention reads it: on the right, or inside a target such as x.f.
		for _, target := range statement.Lhs {
			if !check.isVariable(target, object) && check.mentions(target, object) {
				return false
			}
		}
		return !slices.ContainsFunc(
			statement.Rhs,
			func(value ast.Expr) bool {
				return check.mentions(value, object)
			},
		)
	case *ast.BlockStmt:
		return check.assignsFirst(statement.List, object)
	case *ast.IfStmt:
		// Without an else, assigns(nil) is false.
		return !containsGoto(statement) &&
			!check.mentionsAny(object, statement.Init, statement.Cond) &&
			check.assignsFirst(statement.Body.List, object) &&
			check.assigns(statement.Else, object)
	case *ast.SwitchStmt:
		return check.everyClauseAssigns(
			statement.Body,
			object,
			statement.Init,
			statement.Tag,
		)
	case *ast.TypeSwitchStmt:
		return check.everyClauseAssigns(
			statement.Body,
			object,
			statement.Init,
			statement.Assign,
		)
	}
	return false
}

// everyClauseAssigns reports whether a switch with body, whose header nodes
// are evaluated before its clauses, has a default and assigns object first in
// every clause. The header and every case expression must not mention object,
// and no clause may hold a goto or a break that can leave the switch.
func (check *checker) everyClauseAssigns(
	body *ast.BlockStmt,
	object types.Object,
	header ...ast.Node,
) bool {
	if containsGoto(body) || check.mentionsAny(object, header...) {
		return false
	}
	hasDefault := false
	for _, statement := range body.List {
		clause := statement.(*ast.CaseClause)
		hasDefault = hasDefault || clause.List == nil
		for _, expression := range clause.List {
			if check.mentions(expression, object) {
				return false
			}
		}
		if slices.ContainsFunc(clause.Body, breaksOut) ||
			!check.assignsFirst(clause.Body, object) {
			return false
		}
	}
	return hasDefault
}

// mentionsAny reports whether any of nodes mentions object. An absent
// optional node, such as an if without an init statement, is nil.
func (check *checker) mentionsAny(object types.Object, nodes ...ast.Node) bool {
	return slices.ContainsFunc(
		nodes,
		func(node ast.Node) bool {
			return node != nil && check.mentions(node, object)
		},
	)
}

// breaksOut reports whether statement holds a break that can leave the switch
// whose clause holds it: any labeled break, or an unlabeled break outside a
// nested loop, switch, select or function literal.
func breaksOut(statement ast.Stmt) bool {
	found := false
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ForStmt,
				*ast.RangeStmt,
				*ast.SwitchStmt,
				*ast.TypeSwitchStmt,
				*ast.SelectStmt:
				// Only a labeled break inside can leave the outer switch.
				found = found || containsLabeledBreak(node)
				return false
			case *ast.BranchStmt:
				found = found || node.Tok == token.BREAK
			}
			return !found
		},
	)
	return found
}

// containsLabeledBreak reports whether node holds a labeled break outside
// function literals.
func containsLabeledBreak(node ast.Node) bool {
	found := false
	ast.Inspect(
		node,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.BranchStmt:
				found = found || node.Tok == token.BREAK && node.Label != nil
			}
			return !found
		},
	)
	return found
}

// mentions reports whether node refers to object anywhere, including inside
// a function literal.
func (check *checker) mentions(node ast.Node, object types.Object) bool {
	found := false
	ast.Inspect(
		node,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident);
				ok && check.pass.TypesInfo.Uses[identifier] == object {
				found = true
			}
			return !found
		},
	)
	return found
}

// containsGoto reports whether node holds a goto statement outside function
// literals.
func containsGoto(node ast.Node) bool {
	found := false
	ast.Inspect(
		node,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.BranchStmt:
				found = found || node.Tok == token.GOTO
			}
			return !found
		},
	)
	return found
}

// constant reports an untyped constant expression that becomes a governed
// value where a value is stored or passed on. Comparisons, switch cases,
// arithmetic and index expressions only use the constant.
func (check *checker) constant(expression ast.Expr, stack []ast.Node) {
	value, ok := check.pass.TypesInfo.Types[expression]
	if !ok || (value.Value == nil && !value.IsNil()) || !check.untyped(expression) {
		return
	}
	target := value.Type
	if value.IsNil() {
		// The untyped nil keeps its untyped type; take the type it becomes
		// from the position it is stored in.
		target = check.expectedType(expression, stack)
	}
	object := check.governed(target)
	if object == nil || !check.storedValue(stack) {
		return
	}
	check.report(expression.Pos(), object, "constant converted to %s bypasses its constructor")
}

// expectedType returns the type a value stored at expression must have, or
// nil when the position does not give one.
func (check *checker) expectedType(expression ast.Expr, stack []ast.Node) types.Type {
	info := check.pass.TypesInfo
	switch parent := stack[len(stack) - 1].(type) {
	case *ast.ValueSpec:
		return info.TypeOf(parent.Type)
	case *ast.AssignStmt:
		return info.TypeOf(parent.Lhs[slices.Index(parent.Rhs, expression)])
	case *ast.CallExpr:
		if info.Types[parent.Fun].IsType() {
			// A conversion such as context.CancelFunc(nil) has no parameters.
			return nil
		}
		if signature, ok := info.TypeOf(parent.Fun).Underlying().(*types.Signature); ok {
			return parameterType(
				signature,
				slices.Index(parent.Args, expression),
				parent,
			)
		}
	case *ast.ReturnStmt:
		if results := check.enclosingResults(stack); results.Len() == len(parent.Results) {
			return results.At(slices.Index(parent.Results, expression)).Type()
		}
	case *ast.SendStmt:
		return elementType(info.TypeOf(parent.Chan), 0)
	case *ast.CompositeLit:
		return elementType(check.literalType(parent), slices.Index(parent.Elts, expression))
	case *ast.KeyValueExpr:
		literal := check.literalType(stack[len(stack) - 2].(*ast.CompositeLit))
		switch underlying := literal.Underlying().(type) {
		case *types.Map:
			if parent.Key == expression {
				return underlying.Key()
			}
		case *types.Struct:
			name := parent.Key.(*ast.Ident).Name
			for field := range underlying.Fields() {
				if field.Name() == name {
					return field.Type()
				}
			}
		}
		return elementType(literal, 0)
	}
	return nil
}

// parameterType returns the type of the argument at index, following a
// variadic parameter.
func parameterType(signature *types.Signature, index int, call *ast.CallExpr) types.Type {
	parameters := signature.Params()
	last := parameters.Len() - 1
	switch {
	case signature.Variadic() && index >= last && !call.Ellipsis.IsValid():
		return parameters.At(last).Type().(*types.Slice).Elem()
	case index < parameters.Len():
		return parameters.At(index).Type()
	}
	return nil
}

// elementType returns the type of a keyless element of a composite literal:
// the struct field at index or the element of a slice, array, map or
// channel. A type parameter gives none.
func elementType(literal types.Type, index int) types.Type {
	switch literal := literal.Underlying().(type) {
	case *types.Struct:
		return literal.Field(index).Type()
	case interface {
		Elem() types.Type
	}:
		return literal.Elem()
	}
	return nil
}

// enclosingResults returns the results of the innermost function enclosing
// stack; a return statement always has one.
func (check *checker) enclosingResults(stack []ast.Node) *types.Tuple {
	for index := len(stack) - 1; ; index-- {
		switch function := stack[index].(type) {
		case *ast.FuncLit:
			return check.pass.TypesInfo.TypeOf(function).(*types.Signature).Results()
		case *ast.FuncDecl:
			return check.pass.TypesInfo.Defs[function.Name].Type().(*types.Signature).Results()
		}
	}
}

// storedValue reports whether the expression on top of stack is a value
// position of its parent. A parenthesized constant is judged once, at its
// outermost parentheses.
func (check *checker) storedValue(stack []ast.Node) bool {
	switch parent := stack[len(stack) - 1].(type) {
	case *ast.AssignStmt:
		// Only a right-hand side can be constant.
		return parent.Tok == token.ASSIGN || parent.Tok == token.DEFINE
	case *ast.ValueSpec, *ast.CompositeLit, *ast.KeyValueExpr, *ast.ReturnStmt, *ast.SendStmt:
		// Only a value of a spec can be constant, a key-value pair only
		// appears inside a composite literal, and a constant is never the
		// channel of a send.
		return true
	case *ast.CallExpr:
		// Only an argument can be constant; a conversion is reported as one.
		return !check.pass.TypesInfo.Types[parent.Fun].IsType()
	}
	return false
}

// untyped reports whether a constant expression is built only from untyped
// literals and untyped constants, or is the untyped nil, so its governed type
// comes from the context.
func (check *checker) untyped(expression ast.Expr) bool {
	switch expression := expression.(type) {
	case *ast.BasicLit:
		return true
	case *ast.ParenExpr:
		return check.untyped(expression.X)
	case *ast.UnaryExpr:
		return check.untyped(expression.X)
	case *ast.BinaryExpr:
		return check.untyped(expression.X) && check.untyped(expression.Y)
	case *ast.Ident:
		return check.isNil(expression) ||
			untypedConstant(check.pass.TypesInfo.Uses[expression])
	case *ast.SelectorExpr:
		return untypedConstant(check.pass.TypesInfo.Uses[expression.Sel])
	}
	return false
}

func untypedConstant(object types.Object) bool {
	constant, ok := object.(*types.Const)
	if !ok {
		return false
	}
	basic, ok := constant.Type().(*types.Basic)
	return ok && basic.Info() & types.IsUntyped != 0
}

// governed returns the type name of a governed type declared outside the
// current package, or nil.
func (check *checker) governed(value types.Type) *types.TypeName {
	named, ok := types.Unalias(value).(*types.Named)
	if !ok {
		return nil
	}
	object := named.Origin().Obj()
	if object.Pkg() == nil ||
		object.Pkg() == check.pass.Pkg ||
		!object.Exported() ||
		types.IsInterface(named) {
		return nil
	}
	key := typeKey{packagePath: object.Pkg().Path(), name: object.Name()}
	if _, ok := check.config.types[key]; ok {
		return object
	}
	if matchesAny(check.config.packages, key.packagePath) &&
		object.Parent() == object.Pkg().Scope() {
		return object
	}
	return nil
}

func (check *checker) report(position token.Pos, object *types.TypeName, format string) {
	line := check.pass.Fset.Position(position).Line
	if annotation, ok := check.markers[line - 1]; ok && annotation.reason != "" {
		return
	}
	check.pass.Reportf(
		position,
		"%s: " +
			format +
			"; build it with a constructor from %s or mark the site with %s <reason>",
		ruleID,
		object.Pkg().Name() + "." + object.Name(),
		object.Pkg().Path(),
		markerPrefix,
	)
}

// markersByLine indexes constructor-bypass markers that stand on a line of
// their own, so a trailing comment never applies to the following line. It
// also returns the position of every marker without a reason, wherever it
// stands, because such a marker exempts nothing.
func markersByLine(fset *token.FileSet, file *ast.File) (map[int]marker, []token.Pos) {
	markers := make(map[int]marker)
	var unreasoned []token.Pos
	var code map[int]struct{}
	for _, group := range file.Comments {
		for _, comment := range group.List {
			rest, ok := strings.CutPrefix(comment.Text, markerPrefix)
			if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\t') {
				continue
			}
			reason := strings.TrimSpace(rest)
			if reason == "" {
				unreasoned = append(unreasoned, comment.Slash)
			}
			// Most files carry no marker, so code lines are indexed lazily.
			if code == nil {
				code = codeLines(fset, file)
			}
			line := fset.Position(comment.Slash).Line
			if _, shared := code[line]; !shared {
				markers[line] = marker{reason: reason}
			}
		}
	}
	return markers, unreasoned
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
