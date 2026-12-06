// Package constructoronly reports values of governed domain types that are
// built outside their declaring package without going through a constructor.
//
// Use New with the governed types, written as import/path.Name, and governed
// package patterns, each meaning every exported named type that package
// declares. Interfaces are never governed. Outside the declaring package,
// outside _test.go files and outside allowed packages, the analyzer reports:
//
//   - a composite literal of a governed type, including &T{}, literals whose
//     type is elided inside another literal, and generic instantiations;
//   - a conversion T(x) to a governed type from any other type, including
//     another governed type;
//   - a var declaration of a governed type without an initializer;
//   - new(T) of a governed type;
//   - an untyped constant that becomes a governed value in a declaration,
//     assignment, composite literal element, call argument, return or send.
//
// The exact zero value returned beside a non-nil error or a false ok result
// is not reported, because callers discard it by convention: an empty
// literal T{}, or a local variable declared without an initializer and read
// only in such returns. A zero constant such as "" is still reported.
//
// Constructor and other function calls, method calls, type assertions,
// comparisons with constants and struct fields of a governed type are not
// constructions. A reasoned //analysis:constructor-bypass marker on its own
// line directly above a site exempts it. A marker without a reason is
// reported and exempts nothing.
package constructoronly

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
	// discardedReads holds the identifiers read only as a discarded result,
	// collected on first need.
	discardedReads map[*ast.Ident]bool
}

type marker struct {
	reason string
	position token.Pos
}

func run(pass *analysis.Pass, configured config) {
	for _, file := range pass.Files {
		if strings.HasSuffix(pass.Fset.Position(file.Pos()).Filename, "_test.go") {
			continue
		}
		check := checker{
			pass: pass,
			config: configured,
			file: file,
			markers: markersByLine(pass.Fset, file),
		}
		for _, annotation := range check.markers {
			if annotation.reason == "" {
				pass.Reportf(
					annotation.position,
					"%s: an %s marker needs a reason",
					ruleID,
					markerPrefix,
				)
			}
		}
		check.inspect(file)
	}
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
		object := check.governed(check.pass.TypesInfo.TypeOf(node))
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
		check.valueSpec(node)
	case ast.Expr:
		check.constant(node, stack)
	}
}

// discarded reports whether an expression is a result of the return statement
// on top of stack and that return is a failure path.
func (check *checker) discarded(expression ast.Expr, stack []ast.Node) bool {
	statement, ok := stack[len(stack) - 1].(*ast.ReturnStmt)
	return ok && check.failureResult(statement, expression)
}

// failureResult reports whether expression is a result other than the last of
// a return statement whose last result is a non-nil error or the constant
// false. Callers discard the other results on such a path by convention.
func (check *checker) failureResult(statement *ast.ReturnStmt, expression ast.Expr) bool {
	last := statement.Results[len(statement.Results) - 1]
	if last == expression {
		return false
	}
	result := check.pass.TypesInfo.Types[last]
	if result.Value != nil {
		return result.Value.Kind() == constant.Bool && !constant.BoolVal(result.Value)
	}
	return !result.IsNil() && types.Implements(result.Type, errorInterface)
}

var errorInterface = types.Universe.Lookup("error").Type().Underlying().(*types.Interface)

// onlyDiscarded reports whether a local variable is read only as a discarded
// result of failure returns, so its zero value never reaches a caller.
func (check *checker) onlyDiscarded(name *ast.Ident) bool {
	object := check.pass.TypesInfo.Defs[name]
	if object.Parent() == check.pass.Pkg.Scope() {
		return false
	}
	if check.discardedReads == nil {
		check.discardedReads = make(map[*ast.Ident]bool)
		ast.Inspect(
			check.file,
			func(node ast.Node) bool {
				if statement, ok := node.(*ast.ReturnStmt); ok {
					for _, result := range statement.Results {
						identifier, ok := ast.Unparen(result).(*ast.Ident)
						if ok && check.failureResult(statement, result) {
							check.discardedReads[identifier] = true
						}
					}
				}
				return true
			},
		)
	}
	read := false
	for identifier, used := range check.pass.TypesInfo.Uses {
		if used == object {
			if !check.discardedReads[identifier] {
				return false
			}
			read = true
		}
	}
	return read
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

func (check *checker) valueSpec(spec *ast.ValueSpec) {
	if spec.Type == nil || len(spec.Values) != 0 {
		return
	}
	object := check.governed(check.pass.TypesInfo.TypeOf(spec.Type))
	if object == nil {
		return
	}
	for _, name := range spec.Names {
		if name.Name != "_" && !check.onlyDiscarded(name) {
			check.report(
				name.Pos(),
				object,
				"zero %s declaration bypasses its constructor",
			)
		}
	}
}

// constant reports an untyped constant expression that becomes a governed
// value where a value is stored or passed on. Comparisons, switch cases,
// arithmetic and index expressions only use the constant.
func (check *checker) constant(expression ast.Expr, stack []ast.Node) {
	value, ok := check.pass.TypesInfo.Types[expression]
	if !ok || value.Value == nil || !check.untyped(expression) {
		return
	}
	object := check.governed(value.Type)
	if object == nil || !check.storedValue(stack) {
		return
	}
	check.report(expression.Pos(), object, "constant converted to %s bypasses its constructor")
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
// literals and untyped constants, so its governed type comes from the context.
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
		return untypedConstant(check.pass.TypesInfo.Uses[expression])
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

// markersByLine indexes constructor-bypass markers by their own line. Only a
// marker on a line without code counts, so a trailing comment never applies
// to the following line.
func markersByLine(fset *token.FileSet, file *ast.File) map[int]marker {
	markers := make(map[int]marker)
	var code map[int]struct{}
	for _, group := range file.Comments {
		for _, comment := range group.List {
			rest, ok := strings.CutPrefix(comment.Text, markerPrefix)
			if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\t') {
				continue
			}
			// Most files carry no marker, so code lines are indexed lazily.
			if code == nil {
				code = codeLines(fset, file)
			}
			line := fset.Position(comment.Slash).Line
			if _, shared := code[line]; !shared {
				markers[line] = marker{
					reason: strings.TrimSpace(rest),
					position: comment.Slash,
				}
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
