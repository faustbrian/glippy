// Package classifiedadaptererror reports errors that leave a configured
// adapter boundary without a go-retry outcome class.
//
// Use New with governed package patterns. In those packages, outside _test.go
// files, every non-nil error returned from an exported function other than a
// New constructor, or an exported method of an exported type, must carry a
// class from the
// github.com/faustbrian/go-retry outcome package. A returned error is
// classified when it is:
//
//   - a call to a function of the outcome package that returns an error, such
//     as outcome.Classify or outcome.RateLimitedAfter;
//   - a call to a function or method of the current package whose own error
//     returns are all classified, decided by a fixed point over the package's
//     declarations;
//   - fmt.Errorf with a constant format whose every %w operand is classified;
//   - errors.Join with every operand classified;
//   - a local variable or named result whose every assignment in the function
//     is classified, or that is never assigned a non-nil value.
//
// A reasoned //analysis:classified marker on its own line directly above the
// return statement exempts it. outcome.ClassOf reads any unclassified error
// as Unknown, which callers keep retryable, so the rule asks for an explicit
// decision rather than guarding against a wrong one.
package classifiedadaptererror

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/typeutil"

	"github.com/faustbrian/glippy/internal/policy"
	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
)

const (
	ruleID = "resilience/classified-adapter-error"
	markerPrefix = "//analysis:classified"
	outcomeModule = "github.com/faustbrian/go-retry"
)

// Rule is the stable metadata for classified adapter error policy.
var Rule = shared.Rule{
	ID: ruleID,
	Category: shared.CategoryResilience,
	Severity: shared.SeverityError,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "An adapter error without an outcome class leaves its caller to guess whether " +
		"the external party acted, so retry, failure and reconciliation decisions drift " +
		"between adapters.",
	Remediation: "Return the error through outcome.Classify, or mark a deliberate exception " +
		"with //analysis:classified and a reason.",
	IntroducedVersion: "1.5.0",
}

// New validates governed package patterns and constructs the analyzer. With
// no patterns the analyzer reports nothing.
func New(packages []string) (*analysis.Analyzer, error) {
	patterns := make([]policy.PackagePattern, 0, len(packages))
	for _, value := range packages {
		pattern, err := policy.ParsePackagePattern(value)
		if err != nil {
			return nil, fmt.Errorf("classified adapter package %q: %w", value, err)
		}
		if pattern.Captures() || strings.Contains(value, "*") {
			return nil, fmt.Errorf(
				"classified adapter package %q must be an import path or a /... tree",
				value,
			)
		}
		patterns = append(patterns, pattern)
	}
	return &analysis.Analyzer{
		Name: "classifiedadaptererror",
		Doc: Rule.Rationale,
		Run: func(pass *analysis.Pass) (any, error) {
			for _, pattern := range patterns {
				if _, ok := pattern.Match(pass.Pkg.Path()); ok {
					run(pass)
					break
				}
			}
			return nil, nil
		},
	}, nil
}

type function struct {
	declaration *ast.FuncDecl
	object *types.Func
	file *ast.File
}

type checker struct {
	pass *analysis.Pass
	functions map[*types.Func]*function
	// classified holds the current assumption of the fixed point: a function
	// stays classified until one of its returns is shown not to be.
	classified map[*types.Func]bool
	markers map[*ast.File]map[int]marker
	// implicits holds the variables a type switch declares per clause. They
	// have no assignment to judge, so they are never classified.
	implicits map[types.Object]bool
}

type marker struct {
	reason string
	position token.Pos
}

func run(pass *analysis.Pass) {
	check := checker{
		pass: pass,
		functions: make(map[*types.Func]*function),
		classified: make(map[*types.Func]bool),
		markers: make(map[*ast.File]map[int]marker),
		implicits: make(map[types.Object]bool),
	}
	for _, object := range pass.TypesInfo.Implicits {
		check.implicits[object] = true
	}
	var order []*function
	for _, file := range pass.Files {
		if strings.HasSuffix(pass.Fset.Position(file.Pos()).Filename, "_test.go") {
			continue
		}
		check.markers[file] = markersByLine(pass.Fset, file)
		for _, annotation := range check.markers[file] {
			if annotation.reason == "" {
				pass.Reportf(
					annotation.position,
					"%s: an %s marker needs a reason",
					ruleID,
					markerPrefix,
				)
			}
		}
		for _, declaration := range file.Decls {
			declaration, ok := declaration.(*ast.FuncDecl)
			if !ok || declaration.Body == nil {
				continue
			}
			object, ok := pass.TypesInfo.Defs[declaration.Name].(*types.Func)
			if !ok || !returnsError(object) {
				continue
			}
			current := &function{declaration: declaration, object: object, file: file}
			check.functions[object] = current
			check.classified[object] = true
			order = append(order, current)
		}
	}
	for changed := true; changed; {
		changed = false
		for _, current := range order {
			if check.classified[current.object] &&
				len(check.unclassified(current)) > 0 {
				check.classified[current.object] = false
				changed = true
			}
		}
	}
	for _, current := range order {
		if boundary(current.object) {
			check.report(current)
		}
	}
}

// returnsError reports whether function has an error result.
func returnsError(function *types.Func) bool {
	results := function.Signature().Results()
	for index := range results.Len() {
		if isError(results.At(index).Type()) {
			return true
		}
	}
	return false
}

func isError(type_ types.Type) bool {
	return types.Identical(type_, types.Universe.Lookup("error").Type())
}

// boundary reports whether function is exported from the package: an
// exported function, or an exported method of an exported type. Constructors
// are not: a function named New or New followed by an upper-case letter that
// takes no context.Context. Their errors are configuration failures raised
// before any call to the external party, which no outcome class describes; a
// constructor that takes a context may call the party and stays a boundary.
func boundary(function *types.Func) bool {
	if !function.Exported() {
		return false
	}
	receiver := function.Signature().Recv()
	if receiver == nil {
		return !constructor(function)
	}
	type_ := receiver.Type()
	if pointer, ok := type_.(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	named, ok := types.Unalias(type_).(*types.Named)
	return ok && named.Obj().Exported()
}

func constructor(function *types.Func) bool {
	rest, ok := strings.CutPrefix(function.Name(), "New")
	if !ok {
		return false
	}
	if first, _ := utf8.DecodeRuneInString(rest); rest != "" && !unicode.IsUpper(first) {
		return false
	}
	parameters := function.Signature().Params()
	for index := range parameters.Len() {
		if contextType(parameters.At(index).Type()) {
			return false
		}
	}
	return true
}

func contextType(type_ types.Type) bool {
	named, ok := types.Unalias(type_).(*types.Named)
	return ok &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "context" &&
		named.Obj().Name() == "Context"
}

// unclassified returns the error operands of current's return statements that
// are not classified and not exempted by a marker.
func (check *checker) unclassified(current *function) []ast.Node {
	var found []ast.Node
	results := current.object.Signature().Results()
	ast.Inspect(
		current.declaration.Body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				if check.marked(current, node) {
					return false
				}
				found = append(
					found,
					check.unclassifiedReturn(current, results, node)...,
				)
			}
			return true
		},
	)
	return found
}

// marked reports whether a marker stands directly above statement. A marker
// without a reason still exempts the return; run reports the missing reason
// instead, so one site never gets two diagnostics.
func (check *checker) marked(current *function, statement *ast.ReturnStmt) bool {
	_, ok := check.markers[current.file][check.pass.Fset.Position(statement.Pos()).Line - 1]
	return ok
}

func (check *checker) unclassifiedReturn(
	current *function,
	results *types.Tuple,
	statement *ast.ReturnStmt,
) []ast.Node {
	var found []ast.Node
	switch {
	case len(statement.Results) == 0:
		// One report per bare return, however many error results it leaves
		// unclassified.
		for index := range results.Len() {
			result := results.At(index)
			if isError(result.Type()) &&
				!check.variableClassified(
					current,
					result,
					map[types.Object]bool{},
				) {
				return []ast.Node{statement}
			}
		}
	case len(statement.Results) == 1 && results.Len() > 1:
		if !check.callClassified(statement.Results[0]) {
			found = append(found, statement.Results[0])
		}
	default:
		for index, value := range statement.Results {
			if isError(results.At(index).Type()) &&
				!check.expressionClassified(
					current,
					value,
					map[types.Object]bool{},
				) {
				found = append(found, value)
			}
		}
	}
	return found
}

// expressionClassified reports whether value, an error expression, carries a
// class on every path. seen breaks cycles between variables.
func (check *checker) expressionClassified(
	current *function,
	value ast.Expr,
	seen map[types.Object]bool,
) bool {
	value = ast.Unparen(value)
	if check.pass.TypesInfo.Types[value].IsNil() {
		return true
	}
	switch value := value.(type) {
	case *ast.Ident:
		variable, ok := check.pass.TypesInfo.Uses[value].(*types.Var)
		return ok && check.variableClassified(current, variable, seen)
	case *ast.CallExpr:
		if conversion := check.pass.TypesInfo.Types[value.Fun]; conversion.IsType() {
			// A conversion to an interface keeps the operand. A conversion to a
			// concrete type, such as (*E)(nil), makes a value that a class
			// never reaches, and a typed nil in an error is not nil.
			return types.IsInterface(conversion.Type) &&
				check.expressionClassified(current, value.Args[0], seen)
		}
		callee := typeutil.StaticCallee(check.pass.TypesInfo, value)
		if callee == nil || callee.Pkg() == nil {
			return false
		}
		switch {
		case callee.Pkg().Path() == "fmt" && callee.Name() == "Errorf":
			return check.wrappedClassified(current, value, seen)
		case callee.Pkg().Path() == "errors" && callee.Name() == "Join":
			if value.Ellipsis.IsValid() || len(value.Args) == 0 {
				return false
			}
			for _, argument := range value.Args {
				if !check.expressionClassified(current, argument, seen) {
					return false
				}
			}
			return true
		}
		return check.functionClassified(callee)
	}
	return false
}

// callClassified reports whether call, the single operand of a multi-result
// return, is a call to a classified function.
func (check *checker) callClassified(value ast.Expr) bool {
	call, ok := ast.Unparen(value).(*ast.CallExpr)
	if !ok {
		return false
	}
	callee := typeutil.StaticCallee(check.pass.TypesInfo, call)
	return callee != nil && callee.Pkg() != nil && check.functionClassified(callee)
}

// functionClassified reports whether every error a call to callee returns is
// classified: an outcome package function, or a function of the current
// package classified by the fixed point. Policy rules use no analysis facts,
// so a function of another package is unclassified.
func (check *checker) functionClassified(callee *types.Func) bool {
	return outcomePackage(callee.Pkg().Path()) || check.classified[callee.Origin()]
}

// wrappedClassified reports whether a fmt.Errorf call wraps only classified
// operands. The format must be constant and wrap at least one operand; a
// format with explicit argument indexes or * widths is not interpreted.
func (check *checker) wrappedClassified(
	current *function,
	call *ast.CallExpr,
	seen map[types.Object]bool,
) bool {
	if call.Ellipsis.IsValid() {
		return false
	}
	format := check.pass.TypesInfo.Types[call.Args[0]].Value
	if format == nil || format.Kind() != constant.String {
		return false
	}
	verbs, ok := formatVerbs(constant.StringVal(format))
	if !ok || len(verbs) != len(call.Args) - 1 {
		return false
	}
	wrapped := false
	for index, verb := range verbs {
		if verb != 'w' {
			continue
		}
		wrapped = true
		if !check.expressionClassified(current, call.Args[index + 1], seen) {
			return false
		}
	}
	return wrapped
}

// formatVerbs returns the verb of each operand a format consumes. It reports
// false for explicit argument indexes and * widths or precisions, whose
// operand order it does not model.
func formatVerbs(format string) ([]byte, bool) {
	var verbs []byte
	for index := 0; index < len(format); index++ {
		if format[index] != '%' {
			continue
		}
		index++
		for index < len(format) &&
			strings.IndexByte("+-# 0123456789.", format[index]) >= 0 {
			index++
		}
		if index == len(format) {
			return verbs, true
		}
		switch format[index] {
		case '%':
			continue
		case '[', '*':
			return nil, false
		}
		verbs = append(verbs, format[index])
	}
	return verbs, true
}

// variableClassified reports whether every value assigned to variable in
// current's body, including inside closures, is classified. An error variable
// that is never assigned holds nil. Parameters, variables declared outside the
// function, type switch variables, variables whose address is taken, as for
// an errors.As target, and variables of a concrete type, whose nil is a typed
// nil, are not classified.
func (check *checker) variableClassified(
	current *function,
	variable types.Object,
	seen map[types.Object]bool,
) bool {
	body := current.declaration.Body
	if variable.Pos() < current.declaration.Pos() ||
		variable.Pos() > body.End() ||
		parameter(current, variable) ||
		check.implicits[variable] ||
		!types.IsInterface(variable.Type()) ||
		check.addressTaken(body, variable) {
		return false
	}
	if seen[variable] {
		return true
	}
	seen[variable] = true
	classified := true
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if !classified {
				return false
			}
			switch node := node.(type) {
			case *ast.AssignStmt:
				classified = check.assignmentClassified(
					current,
					variable,
					node.Lhs,
					node.Rhs,
					seen,
				)
			case *ast.ValueSpec:
				left := make([]ast.Expr, len(node.Names))
				for index, name := range node.Names {
					left[index] = name
				}
				classified = check.assignmentClassified(
					current,
					variable,
					left,
					node.Values,
					seen,
				)
			case *ast.RangeStmt:
				classified = !check.names(node.Key, variable) &&
					!check.names(node.Value, variable)
			}
			return true
		},
	)
	return classified
}

// addressTaken reports whether body takes variable's address, so a call can
// assign it, as errors.As does with its target.
func (check *checker) addressTaken(body *ast.BlockStmt, variable types.Object) bool {
	taken := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if unary, ok := node.(*ast.UnaryExpr);
				ok && unary.Op == token.AND && check.names(unary.X, variable) {
				taken = true
			}
			return !taken
		},
	)
	return taken
}

func parameter(current *function, variable types.Object) bool {
	parameters := current.object.Signature().Params()
	for index := range parameters.Len() {
		if parameters.At(index) == variable {
			return true
		}
	}
	receiver := current.object.Signature().Recv()
	return receiver != nil && receiver == variable
}

func (check *checker) names(expression ast.Expr, variable types.Object) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	return ok && check.pass.TypesInfo.ObjectOf(identifier) == variable
}

// assignmentClassified reports whether an assignment leaves variable
// classified, or does not assign it.
func (check *checker) assignmentClassified(
	current *function,
	variable types.Object,
	left []ast.Expr,
	right []ast.Expr,
	seen map[types.Object]bool,
) bool {
	for index, target := range left {
		if !check.names(target, variable) {
			continue
		}
		switch {
		case len(right) == 0:
			return true
		case len(right) == len(left):
			return check.expressionClassified(current, right[index], seen)
		case len(right) == 1:
			return check.callClassified(right[0])
		}
	}
	return true
}

// outcomePackage matches the outcome package of go-retry at any major
// version, such as github.com/faustbrian/go-retry/v3/outcome.
func outcomePackage(packagePath string) bool {
	rest, ok := strings.CutPrefix(packagePath, outcomeModule + "/")
	if !ok {
		return false
	}
	if version, after, found := strings.Cut(rest, "/"); found && majorVersion(version) {
		rest = after
	}
	return rest == "outcome"
}

// majorVersion reports whether element is a module major version suffix of
// v2 or later.
func majorVersion(element string) bool {
	digits, ok := strings.CutPrefix(element, "v")
	return ok &&
		digits != "" &&
		digits[0] != '0' &&
		digits != "1" &&
		strings.Trim(digits, "0123456789") == ""
}

func (check *checker) report(current *function) {
	for _, value := range check.unclassified(current) {
		check.pass.Reportf(
			value.Pos(),
			"%s: %s returns an error without an outcome class; classify it with " +
				"outcome.Classify or mark the return with %s <reason>",
			ruleID,
			current.object.Name(),
			markerPrefix,
		)
	}
}

// markersByLine indexes classified markers by their own line. Only a marker on
// a line without code counts, so a trailing comment never applies to the
// following return.
func markersByLine(fset *token.FileSet, file *ast.File) map[int]marker {
	code := make(map[int]struct{})
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch node.(type) {
			case nil, *ast.CommentGroup, *ast.Comment:
				return false
			}
			code[fset.Position(node.Pos()).Line] = struct{}{}
			code[fset.Position(node.End()).Line] = struct{}{}
			return true
		},
	)
	markers := make(map[int]marker)
	for _, group := range file.Comments {
		for _, comment := range group.List {
			rest, ok := strings.CutPrefix(comment.Text, markerPrefix)
			if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\t') {
				continue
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
