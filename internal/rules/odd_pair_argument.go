package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"sync"

	"golang.org/x/tools/go/types/typeutil"
)

type oddPairArgumentRule struct{}

// NewOddPairArgumentRule constructs the rule for odd-length slices passed to
// parameters whose function panics unless they hold pairs.
func NewOddPairArgumentRule() Rule {
	return oddPairArgumentRule{}
}

func (oddPairArgumentRule) Metadata() Metadata {
	return Metadata{
		ID: "odd-pair-argument",
		Summary: "detects odd-length slices passed to parameters that must hold pairs",
		Documentation: "Some functions take a slice of alternating keys and values, such as strings.NewReplacer's old and new strings, and panic when the slice has an odd number of elements. The rule learns which parameters need pairs from functions that panic when len(p)%2 != 0 on every path, or that pass the parameter on to such a function, in the analyzed packages and their dependencies, then reports calls whose argument has a statically known odd length. Staticcheck reports the same mistake as SA5012.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresDependencySyntax: true,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"A parameter needs pairs only when a top-level if statement of the function body, reached before any return or goto, tests len(p)%2 != 0 or len(p)%2 == 1 and its body ends in panic, or a top-level statement passes the unchanged parameter straight to another parameter that needs pairs; checks behind a helper variable, in a loop or a nested block, or on a parameter the function reassigns are not learned.",
			"The length is known for variadic arguments, slice literals, make with a constant length, slices of arrays, and slice expressions with constant bounds, followed through a local variable that is defined once and never reassigned or addressed; any other length is assumed even.",
			"Only static calls are checked; calls through interfaces or function values are not.",
			"Unlike Staticcheck, slicing a package-level array, or a local captured by a closure, also counts as a known length.",
		},
		Examples: []Example{
			{
				Title: "Pass replacements as pairs",
				Incorrect: "strings.NewReplacer(\"a\", \"b\", \"c\")",
				Correct: "strings.NewReplacer(\"a\", \"b\", \"c\", \"d\")",
			},
		},
	}
}

func (oddPairArgumentRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("odd-pair-argument requires type information")
	}
	value, err := ctx.ProgramValue(
		"odd-pair-argument",
		func() (any, error) {
			return &pairFactStore{
				facts: make(map[string]map[int]bool),
				done: make(map[string]bool),
			}, nil
		},
	)
	if err != nil {
		return nil, err
	}
	store := value.(*pairFactStore)
	store.lock.Lock()
	for _, dependency := range ctx.Dependencies() {
		if store.done[dependency.PackageID()] || dependency.Info() == nil {
			continue
		}
		store.done[dependency.PackageID()] = true
		syntax := make([]*ast.File, 0, len(dependency.Files()))
		for _, file := range dependency.Files() {
			syntax = append(syntax, file.Syntax())
		}
		if err := store.learn(ctx, dependency.Info(), syntax); err != nil {
			store.lock.Unlock()
			return nil, err
		}
	}
	syntax := make([]*ast.File, 0, len(ctx.Files()))
	for _, file := range ctx.Files() {
		syntax = append(syntax, file.Syntax())
	}
	// Learning is idempotent, so a package that is also a dependency of an
	// earlier one only repeats what the store already holds.
	if err := store.learn(ctx, ctx.Info(), syntax); err != nil {
		store.lock.Unlock()
		return nil, err
	}
	facts := store.snapshot()
	store.lock.Unlock()

	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !file.Target() || file.Syntax() == nil {
			continue
		}
		locals := newPairLocals(ctx.Info(), file.Syntax())
		var failure error
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || failure != nil {
					return failure == nil
				}
				for _, report := range
					oddPairCall(ctx.Info(), call, facts, locals) {
					range_, err := file.Range(report.node)
					if err != nil {
						failure = err
						return false
					}
					findings = append(
						findings,
						PackageFinding{
							File: file,
							Finding: Finding{
								MessageKey: "odd-pair-argument",
								Message: report.message,
								Range: range_,
								Help: "pass an even number of elements; the function treats them as pairs",
							},
						},
					)
				}
				return true
			},
		)
		if failure != nil {
			return nil, failure
		}
	}
	return findings, nil
}

// pairFactStore holds, for every function learned so far, the indices of the
// parameters that must have an even length. Functions are keyed by their
// full name so facts from a dependency's syntax apply to the objects an
// importer sees.
type pairFactStore struct {
	lock sync.Mutex
	facts map[string]map[int]bool
	done map[string]bool
}

func (s *pairFactStore) snapshot() map[string]map[int]bool {
	copied := make(map[string]map[int]bool, len(s.facts))
	for key, indices := range s.facts {
		copied[key] = indices
	}
	return copied
}

func pairFunctionKey(function *types.Func) string {
	return function.Origin().FullName()
}

// learn records the pair parameters of one package's functions, repeating
// until calls between its own functions add nothing new.
func (s *pairFactStore) learn(ctx *PackageContext, info *types.Info, files []*ast.File) error {
	declarations := make([]*ast.FuncDecl, 0)
	for _, file := range files {
		if file == nil {
			continue
		}
		for _, declaration := range file.Decls {
			if function, ok := declaration.(*ast.FuncDecl); ok && function.Body != nil {
				declarations = append(declarations, function)
			}
		}
	}
	for changed := true; changed; {
		if err := ctx.Err(); err != nil {
			return err
		}
		changed = false
		for _, declaration := range declarations {
			function, ok := info.Defs[declaration.Name].(*types.Func)
			if !ok {
				continue
			}
			for _, index := range pairParameters(info, declaration, s.facts) {
				key := pairFunctionKey(function)
				if s.facts[key] == nil {
					s.facts[key] = make(map[int]bool)
				}
				if !s.facts[key][index] {
					s.facts[key][index] = true
					changed = true
				}
			}
		}
	}
	return nil
}

// pairParameters returns the indices of the declaration's slice parameters
// that every path to a return checks for an even length, directly or by
// passing them on to a parameter known to need pairs.
func pairParameters(
	info *types.Info,
	declaration *ast.FuncDecl,
	facts map[string]map[int]bool,
) []int {
	parameters := make(map[*types.Var]int)
	index := 0
	for _, field := range declaration.Type.Params.List {
		if len(field.Names) == 0 {
			index++
			continue
		}
		for _, name := range field.Names {
			if variable, ok := info.Defs[name].(*types.Var); ok {
				if _, slice := variable.Type().Underlying().(*types.Slice); slice {
					parameters[variable] = index
				}
			}
			index++
		}
	}
	if len(parameters) == 0 {
		return nil
	}
	for variable := range pairReassigned(info, declaration.Body) {
		delete(parameters, variable)
	}
	parameter := func(expression ast.Expr) (int, bool) {
		identifier, ok := ast.Unparen(expression).(*ast.Ident)
		if !ok {
			return 0, false
		}
		variable, ok := info.Uses[identifier].(*types.Var)
		if !ok {
			return 0, false
		}
		index, found := parameters[variable]
		return index, found
	}
	found := make([]int, 0)
	for _, statement := range declaration.Body.List {
		if branch, ok := statement.(*ast.IfStmt); ok {
			if index, ok := pairLengthCheck(info, branch.Cond, parameter);
				ok && pairPanics(info, branch.Body) {
				found = append(found, index)
			}
		}
		for _, call := range pairDominatingCalls(statement) {
			callee := typeutil.StaticCallee(info, call)
			if callee == nil {
				continue
			}
			indices := facts[pairFunctionKey(callee)]
			arguments := pairArguments(info, call)
			for position, argument := range arguments {
				if !indices[position] {
					continue
				}
				if index, ok := parameter(argument); ok {
					found = append(found, index)
				}
			}
		}
		if pairLeaves(statement) {
			break
		}
	}
	return found
}

// pairLengthCheck matches len(p)%2 != 0 and len(p)%2 == 1, in either order.
func pairLengthCheck(
	info *types.Info,
	condition ast.Expr,
	parameter func(ast.Expr) (int, bool),
) (int, bool) {
	comparison, ok := ast.Unparen(condition).(*ast.BinaryExpr)
	if !ok {
		return 0, false
	}
	var needle int64
	switch comparison.Op {
	case token.NEQ:
		needle = 0
	case token.EQL:
		needle = 1
	default:
		return 0, false
	}
	remainder, constant_ := comparison.X, comparison.Y
	if _, ok := pairConstant(info, constant_); !ok {
		remainder, constant_ = comparison.Y, comparison.X
	}
	if value, ok := pairConstant(info, constant_); !ok || value != needle {
		return 0, false
	}
	modulo, ok := ast.Unparen(remainder).(*ast.BinaryExpr)
	if !ok || modulo.Op != token.REM {
		return 0, false
	}
	if value, ok := pairConstant(info, modulo.Y); !ok || value != 2 {
		return 0, false
	}
	length, ok := ast.Unparen(modulo.X).(*ast.CallExpr)
	if !ok || len(length.Args) != 1 || !pairBuiltin(info, length, "len") {
		return 0, false
	}
	return parameter(length.Args[0])
}

// pairPanics reports whether a block runs straight through to a panic call.
func pairPanics(info *types.Info, body *ast.BlockStmt) bool {
	if body == nil || len(body.List) == 0 {
		return false
	}
	for _, statement := range body.List[:len(body.List) - 1] {
		switch statement.(type) {
		case *ast.ExprStmt, *ast.AssignStmt, *ast.DeclStmt, *ast.IncDecStmt:
		default:
			return false
		}
	}
	last, ok := body.List[len(body.List) - 1].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := ast.Unparen(last.X).(*ast.CallExpr)
	return ok && pairBuiltin(info, call, "panic")
}

func pairBuiltin(info *types.Info, call *ast.CallExpr, name string) bool {
	identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok {
		return false
	}
	builtin, ok := info.Uses[identifier].(*types.Builtin)
	return ok && builtin.Name() == name
}

func pairConstant(info *types.Info, expression ast.Expr) (int64, bool) {
	value := info.Types[expression].Value
	if value == nil || value.Kind() != constant.Int {
		return 0, false
	}
	return constant.Int64Val(value)
}

// pairDominatingCalls returns the calls a top-level statement makes before
// any branch: everything in a simple statement, and the init and condition
// or tag of an if or switch. Calls in function literals and on the right of
// && and || may not run.
func pairDominatingCalls(statement ast.Stmt) []*ast.CallExpr {
	nodes := make([]ast.Node, 0, 2)
	switch statement := statement.(type) {
	case *ast.ExprStmt,
		*ast.AssignStmt,
		*ast.DeclStmt,
		*ast.ReturnStmt,
		*ast.IncDecStmt,
		*ast.SendStmt:
		nodes = append(nodes, statement)
	case *ast.IfStmt:
		nodes = append(nodes, statement.Init, statement.Cond)
	case *ast.SwitchStmt:
		nodes = append(nodes, statement.Init, statement.Tag)
	}
	calls := make([]*ast.CallExpr, 0)
	for _, node := range nodes {
		if node == nil {
			continue
		}
		ast.Inspect(
			node,
			func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.FuncLit:
					return false
				case *ast.BinaryExpr:
					if node.Op == token.LAND || node.Op == token.LOR {
						ast.Inspect(
							node.X,
							func(inner ast.Node) bool {
								if _, ok := inner.(*ast.FuncLit);
									ok {
									return false
								}
								if call, ok := inner.(*ast.CallExpr);
									ok {
									calls = append(calls, call)
								}
								return true
							},
						)
						return false
					}
				case *ast.CallExpr:
					calls = append(calls, node)
				}
				return true
			},
		)
	}
	return calls
}

// pairLeaves reports whether a statement may return or jump, so later
// statements no longer run on every path.
func pairLeaves(statement ast.Stmt) bool {
	leaves := false
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				leaves = true
			case *ast.BranchStmt:
				if node.Tok == token.GOTO {
					leaves = true
				}
			case *ast.LabeledStmt:
				leaves = true
			}
			return !leaves
		},
	)
	return leaves
}

// pairReassigned returns the variables a body assigns or takes the address
// of anywhere.
func pairReassigned(info *types.Info, body ast.Node) map[*types.Var]bool {
	assigned := make(map[*types.Var]bool)
	mark := func(expression ast.Expr) {
		identifier, ok := ast.Unparen(expression).(*ast.Ident)
		if !ok {
			return
		}
		if variable, ok := info.Uses[identifier].(*types.Var); ok {
			assigned[variable] = true
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, left := range node.Lhs {
					mark(left)
				}
			case *ast.RangeStmt:
				if node.Tok == token.ASSIGN {
					mark(node.Key)
					mark(node.Value)
				}
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					mark(node.X)
				}
			case *ast.SelectorExpr:
				// A pointer-receiver method called on an addressable
				// value takes its address implicitly.
				selection := info.Selections[node]
				if selection == nil || selection.Kind() != types.MethodVal {
					return true
				}
				signature, ok := selection.Obj().Type().(*types.Signature)
				if !ok || signature.Recv() == nil {
					return true
				}
				_, pointerReceiver := signature.Recv().Type().Underlying().(*types.Pointer)
				_, pointerValue := selection.Recv().Underlying().(*types.Pointer)
				if pointerReceiver && !pointerValue {
					mark(node.X)
				}
			}
			return true
		},
	)
	return assigned
}

// pairArguments maps each parameter index of a call's static callee to the
// argument expression bound to it. A method expression's first argument is
// the receiver. Variadic elements are not included.
func pairArguments(info *types.Info, call *ast.CallExpr) map[int]ast.Expr {
	arguments := call.Args
	if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		if selection := info.Selections[selector];
			selection != nil && selection.Kind() == types.MethodExpr {
			if len(arguments) == 0 {
				return nil
			}
			arguments = arguments[1:]
		}
	}
	signature, ok := info.TypeOf(call.Fun).Underlying().(*types.Signature)
	if !ok {
		return nil
	}
	if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		if selection := info.Selections[selector];
			selection != nil && selection.Kind() == types.MethodExpr {
			// The method expression's type lists the receiver first.
			signature = types.NewSignatureType(
				nil,
				nil,
				nil,
				pairTupleTail(signature.Params()),
				signature.Results(),
				signature.Variadic(),
			)
		}
	}
	mapped := make(map[int]ast.Expr)
	count := signature.Params().Len()
	for index, argument := range arguments {
		if index >= count {
			break
		}
		if index == count - 1 && signature.Variadic() && !call.Ellipsis.IsValid() {
			break
		}
		mapped[index] = argument
	}
	return mapped
}

func pairTupleTail(tuple *types.Tuple) *types.Tuple {
	variables := make([]*types.Var, 0, tuple.Len())
	for index := 1; index < tuple.Len(); index++ {
		variables = append(variables, tuple.At(index))
	}
	return types.NewTuple(variables...)
}

type pairReport struct {
	node ast.Node
	message string
}

// oddPairCall reports each pair parameter of a call's static callee whose
// argument has a known odd length.
func oddPairCall(
	info *types.Info,
	call *ast.CallExpr,
	facts map[string]map[int]bool,
	locals pairLocals,
) []pairReport {
	callee := typeutil.StaticCallee(info, call)
	if callee == nil {
		return nil
	}
	indices := facts[pairFunctionKey(callee)]
	if len(indices) == 0 {
		return nil
	}
	signature := callee.Origin().Type().(*types.Signature)
	count := signature.Params().Len()
	arguments := call.Args
	if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		if selection := info.Selections[selector];
			selection != nil &&
				selection.Kind() == types.MethodExpr &&
				len(arguments) > 0 {
			arguments = arguments[1:]
		}
	}
	if len(call.Args) == 1 {
		if _, tuple := info.TypeOf(call.Args[0]).(*types.Tuple); tuple {
			return nil
		}
	}
	reports := make([]pairReport, 0)
	for index := range count {
		if !indices[index] || index >= len(arguments) {
			continue
		}
		label := "argument"
		variadic := index == count - 1 && signature.Variadic()
		length := -1
		if variadic {
			label = "variadic argument"
			if call.Ellipsis.IsValid() {
				length = locals.length(arguments[index])
			} else {
				length = len(arguments) - index
			}
		} else {
			length = locals.length(arguments[index])
		}
		if length < 0 || length % 2 == 0 {
			continue
		}
		reports = append(
			reports,
			pairReport{
				node: arguments[index],
				message: fmt.Sprintf(
					"%s %q of %s needs an even number of elements, but has %d",
					label,
					signature.Params().At(index).Name(),
					pairCalleeName(callee),
					length,
				),
			},
		)
	}
	return reports
}

func pairCalleeName(function *types.Func) string {
	function = function.Origin()
	signature := function.Type().(*types.Signature)
	if receiver := signature.Recv(); receiver != nil {
		type_ := receiver.Type()
		if pointer, ok := type_.(*types.Pointer); ok {
			type_ = pointer.Elem()
		}
		if named, ok := type_.(*types.Named); ok {
			return named.Obj().Name() + "." + function.Name()
		}
		return function.Name()
	}
	if function.Pkg() == nil {
		return function.Name()
	}
	return function.Pkg().Name() + "." + function.Name()
}

// pairLocals resolves local variables that are defined once, from one
// expression, and never assigned or addressed afterwards.
type pairLocals struct {
	info *types.Info
	values map[*types.Var]ast.Expr
	assigned map[*types.Var]bool
}

func newPairLocals(info *types.Info, file *ast.File) pairLocals {
	locals := pairLocals{
		info: info,
		values: make(map[*types.Var]ast.Expr),
		assigned: pairReassigned(info, file),
	}
	define := func(names []*ast.Ident, values []ast.Expr) {
		if len(names) != len(values) {
			return
		}
		for index, name := range names {
			if variable, ok := info.Defs[name].(*types.Var);
				ok && variable.Parent() != variable.Pkg().Scope() {
				locals.values[variable] = values[index]
			}
		}
	}
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				if node.Tok != token.DEFINE {
					return true
				}
				names := make([]*ast.Ident, 0, len(node.Lhs))
				for _, left := range node.Lhs {
					identifier, ok := left.(*ast.Ident)
					if !ok {
						return true
					}
					names = append(names, identifier)
				}
				define(names, node.Rhs)
			case *ast.ValueSpec:
				define(node.Names, node.Values)
			}
			return true
		},
	)
	return locals
}

// length returns the statically known length of a slice expression, or -1.
func (l pairLocals) length(expression ast.Expr) int {
	return l.lengthDepth(expression, 0)
}

func (l pairLocals) lengthDepth(expression ast.Expr, depth int) int {
	if depth > 16 {
		return -1
	}
	expression = ast.Unparen(expression)
	if _, ok := l.info.TypeOf(expression).Underlying().(*types.Slice); !ok {
		return -1
	}
	switch expression := expression.(type) {
	case *ast.CompositeLit:
		length, next := 0, 0
		for _, element := range expression.Elts {
			if pair, ok := element.(*ast.KeyValueExpr); ok {
				key, ok := pairConstant(l.info, pair.Key)
				if !ok {
					return -1
				}
				next = int(key)
			}
			next++
			length = max(length, next)
		}
		return length
	case *ast.CallExpr:
		if !pairBuiltin(l.info, expression, "make") || len(expression.Args) < 2 {
			return -1
		}
		size, ok := pairConstant(l.info, expression.Args[1])
		if !ok {
			return -1
		}
		return int(size)
	case *ast.SliceExpr:
		low := 0
		if expression.Low != nil {
			value, ok := pairConstant(l.info, expression.Low)
			if !ok {
				return -1
			}
			low = int(value)
		}
		high := -1
		if expression.High != nil {
			value, ok := pairConstant(l.info, expression.High)
			if !ok {
				return -1
			}
			high = int(value)
		} else {
			type_ := l.info.TypeOf(expression.X).Underlying()
			if pointer, ok := type_.(*types.Pointer); ok {
				type_ = pointer.Elem().Underlying()
			}
			switch type_ := type_.(type) {
			case *types.Array:
				high = int(type_.Len())
			case *types.Slice:
				high = l.lengthDepth(expression.X, depth + 1)
			}
		}
		if high < 0 {
			return -1
		}
		return high - low
	case *ast.Ident:
		variable, ok := l.info.Uses[expression].(*types.Var)
		if !ok || l.assigned[variable] {
			return -1
		}
		value, found := l.values[variable]
		if !found {
			return -1
		}
		return l.lengthDepth(value, depth + 1)
	}
	return -1
}
