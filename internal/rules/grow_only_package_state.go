package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
	"strings"
)

type growOnlyPackageStateRule struct{}

type growOnlyVariable struct {
	object *types.Var
	identifier *ast.Ident
	grows bool
	shrinks bool
	escapes bool
}

type growOnlyPackageState struct {
	variables map[*types.Var]*growOnlyVariable
}

// NewGrowOnlyPackageStateRule constructs the rule for package-level maps,
// slices and sync.Map values that are only ever added to.
func NewGrowOnlyPackageStateRule() Rule {
	return growOnlyPackageStateRule{}
}

func (growOnlyPackageStateRule) Metadata() Metadata {
	return Metadata{
		ID: "grow-only-package-state",
		Summary: "detects package-level maps, slices and sync.Maps that are only ever added to",
		Documentation: "A package-level map, slice or sync.Map that code adds to while the program runs, and that nothing in the package ever deletes from, clears or replaces, grows for the life of the process. Keyed by request, user or message, it is a memory leak that passes every test and runs the process out of memory under real traffic. The rule reports an unexported package variable when a function other than init inserts into it, appends to it or stores in it, no code in the package deletes, clears or reassigns it, and it never leaves the package's direct uses.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySafety, CategoryPerformance},
		KnownLimitations: []string{
			"Only unexported package variables whose type is a map, a slice, sync.Map or *sync.Map are checked; exported variables may be cleared by other packages.",
			"Growth is m[key] = value or an assignment operator or ++ on a map element, v = append(v, ...), and sync.Map Store, LoadOrStore and Swap. Shrinking is delete, clear, a range statement that assigns to the variable, any other assignment to the variable, such as v = nil or v = v[:0], and sync.Map Delete, LoadAndDelete, CompareAndDelete and Clear, anywhere in the package's non-test files, including package-level initializers.",
			"Growth at startup is a registry filled once and is not reported: in init functions, in package-level initializers, and in unexported functions whose every reference is a direct call from startup code or from a package-level initializer. A function literal that is not called in place, such as a handler registered in init, and a function started with go, run later and are not startup. Growth through exported functions such as Register is still reported.",
			"Assigning make(...), new(...), a composite literal or its address is initialization, not a shrink, at startup and under an if v == nil or nil == v guard; elsewhere it replaces the contents and counts as a shrink.",
			"A function that compares len(v) with <, <=, > or >= is treated as bounding the growth it makes.",
			"A variable that is passed to a function, assigned to another variable, returned, stored in a composite literal, has its address taken or is used as a method value is not reported, because code the rule does not see may shrink it.",
			"A map whose keys come from a small fixed set, such as an enum, grows only to that size; the rule cannot tell, which is why it is a restriction rule.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Evict entries from a package cache",
				Incorrect: "var sessions = map[string]Session{}\n\nfunc login(id string, session Session) { sessions[id] = session }",
				Correct: "var sessions = map[string]Session{}\n\nfunc login(id string, session Session) { sessions[id] = session }\n\nfunc logout(id string) { delete(sessions, id) }",
			},
		},
	}
}

func (growOnlyPackageStateRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, _ := node.(*ast.File)
	if ctx == nil || ctx.Info() == nil || file == nil {
		return nil, fmt.Errorf(
			"grow-only-package-state requires a file and type information",
		)
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	state := growOnlyStateFor(ctx)
	findings := make([]Finding, 0)
	for _, variable := range state.sortedFor(file) {
		if !variable.grows || variable.shrinks || variable.escapes {
			continue
		}
		range_, err := ctx.Range(variable.identifier)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "grow-only-package-state",
				Message: fmt.Sprintf(
					"package variable %q is added to at run time but never deleted from, cleared or replaced",
					variable.identifier.Name,
				),
				Range: range_,
				Help: "evict entries when they are no longer needed, check the size before adding, or move the state into an owned value with a lifetime",
			},
		)
	}
	return findings, nil
}

func (state growOnlyPackageState) sortedFor(file *ast.File) []*growOnlyVariable {
	result := make([]*growOnlyVariable, 0)
	for _, variable := range state.variables {
		if variable.identifier.Pos() >= file.Pos() &&
			variable.identifier.Pos() <= file.End() {
			result = append(result, variable)
		}
	}
	sort.Slice(
		result,
		func(left, right int) bool {
			return result[left].identifier.Pos() < result[right].identifier.Pos()
		},
	)
	return result
}

func growOnlyStateFor(ctx *TypesContext) growOnlyPackageState {
	build := func() any {
		files := make([]*ast.File, 0)
		syntax := ctx.PackageSyntax()
		for index := range syntax.Len() {
			files = append(files, syntax.At(index))
		}
		if len(files) == 0 {
			files = append(files, ctx.Syntax())
		}
		return buildGrowOnlyState(ctx, files)
	}
	if ctx.PackageSyntax() != nil {
		return ctx.PackageSyntax().memoized(
			"grow-only-package-state",
			build,
		).(growOnlyPackageState)
	}
	return ctx.memoized("grow-only-package-state", build).(growOnlyPackageState)
}

func buildGrowOnlyState(ctx *TypesContext, files []*ast.File) growOnlyPackageState {
	info := ctx.Info()
	state := growOnlyPackageState{variables: make(map[*types.Var]*growOnlyVariable)}
	production := make([]*ast.File, 0, len(files))
	for _, file := range files {
		if file == nil {
			continue
		}
		if position := ctx.fileSet.Position(file.Pos());
			strings.HasSuffix(position.Filename, "_test.go") {
			continue
		}
		production = append(production, file)
		for _, declaration := range file.Decls {
			general, _ := declaration.(*ast.GenDecl)
			if general == nil || general.Tok != token.VAR {
				continue
			}
			for _, spec := range general.Specs {
				for _, name := range spec.(*ast.ValueSpec).Names {
					object, _ := info.Defs[name].(*types.Var)
					if object == nil ||
						object.Exported() ||
						name.Name == "_" ||
						!growableType(object.Type()) {
						continue
					}
					state.variables[object] = &growOnlyVariable{
						object: object,
						identifier: name,
					}
				}
			}
		}
	}
	if len(state.variables) == 0 {
		return state
	}
	startupFunctions := startupFunctionSet(info, production)
	for _, file := range production {
		for _, declaration := range file.Decls {
			switch value := declaration.(type) {
			case *ast.FuncDecl:
				if value.Body == nil {
					continue
				}
				object, _ := info.Defs[value.Name].(*types.Func)
				classifyGrowOnlyUses(
					info,
					value.Body,
					state,
					startupFunctions[object],
				)
			case *ast.GenDecl:
				if value.Tok != token.VAR {
					continue
				}
				for _, spec := range value.Specs {
					for _, initializer := range spec.(*ast.ValueSpec).Values {
						classifyGrowOnlyUses(info, initializer, state, true)
					}
				}
			}
		}
	}
	return state
}

// packageInitializer stands for package-level variable initializers as a
// caller, which run at startup.
var packageInitializer = types.NewFunc(
	token.NoPos,
	nil,
	"package initializer",
	types.NewSignatureType(nil, nil, nil, nil, nil, false),
)

// startupFunctionSet returns the functions that run only at startup: init
// functions, and unexported package functions whose every reference is a
// call from a function already in the set, never a function value.
func startupFunctionSet(info *types.Info, files []*ast.File) map[*types.Func]bool {
	startup := map[*types.Func]bool{packageInitializer: true}
	candidates := make(map[*types.Func]bool)
	for _, file := range files {
		for _, declaration := range file.Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function == nil || function.Recv != nil {
				continue
			}
			object, _ := info.Defs[function.Name].(*types.Func)
			if object == nil {
				continue
			}
			if function.Name.Name == "init" {
				startup[object] = true
			} else if !object.Exported() {
				candidates[object] = true
			}
		}
	}
	// callers maps each candidate to the functions that call it, with a nil
	// entry for any reference that is not a direct call or not inside a
	// function declaration.
	callers := make(map[*types.Func][]*types.Func)
	for _, file := range files {
		var stack []ast.Node
		var current []*types.Func
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				if node == nil {
					popped := stack[len(stack) - 1]
					stack = stack[:len(stack) - 1]
					if _, ok := popped.(*ast.FuncDecl); ok {
						current = current[:len(current) - 1]
					}
					return true
				}
				stack = append(stack, node)
				if declaration, ok := node.(*ast.FuncDecl); ok {
					object, _ := info.Defs[declaration.Name].(*types.Func)
					current = append(current, object)
					return true
				}
				identifier, _ := node.(*ast.Ident)
				if identifier == nil {
					return true
				}
				object, _ := info.Uses[identifier].(*types.Func)
				if object == nil || !candidates[object] {
					return true
				}
				var caller *types.Func
				if len(stack) >= 2 {
					if call, ok := stack[len(stack) - 2].(*ast.CallExpr);
						ok && ast.Unparen(call.Fun) == identifier {
						// A direct call in a package-level initializer runs at
						// startup, like a call from init.
						caller = packageInitializer
						if len(current) > 0 {
							caller = current[len(current) - 1]
						}
						if len(stack) >= 3 {
							if launch, ok := stack[len(stack) -
								3].(*ast.GoStmt);
								ok && launch.Call == call {
								caller = nil
							}
						}
						for _, enclosing := range stack {
							if literal, ok := enclosing.(*ast.FuncLit);
								ok &&
									!immediatelyCalled(
										stack,
										literal,
									) {
								caller = nil
							}
						}
					}
				}
				callers[object] = append(callers[object], caller)
				return true
			},
		)
	}
	for changed := true; changed; {
		changed = false
		for candidate := range candidates {
			if startup[candidate] || len(callers[candidate]) == 0 {
				continue
			}
			all := true
			for _, caller := range callers[candidate] {
				if caller == nil || !startup[caller] {
					all = false
					break
				}
			}
			if all {
				startup[candidate] = true
				changed = true
			}
		}
	}
	return startup
}

// immediatelyCalled reports whether a function literal on the stack is the
// function of the call that encloses it, as in func() { ... }(), and is not
// launched as a goroutine.
func immediatelyCalled(stack []ast.Node, literal *ast.FuncLit) bool {
	for index, node := range stack {
		if node != literal || index == 0 {
			continue
		}
		call, ok := stack[index - 1].(*ast.CallExpr)
		if !ok || ast.Unparen(call.Fun) != literal {
			return false
		}
		if index > 1 {
			if _, launched := stack[index - 2].(*ast.GoStmt); launched {
				return false
			}
		}
		return true
	}
	return false
}

func growableType(type_ types.Type) bool {
	switch types.Unalias(type_).Underlying().(type) {
	case *types.Map, *types.Slice:
		return true
	}
	return namedReceiver(type_, "sync", "Map")
}

// classifyGrowOnlyUses walks a function body or a package initializer with
// a parent stack and classifies every use of a tracked variable. Growth at
// startup, outside function literals that are not called in place, and
// growth in a function that compares the variable's length, are not
// counted.
func classifyGrowOnlyUses(
	info *types.Info,
	root ast.Node,
	state growOnlyPackageState,
	startup bool,
) {
	bounded := lengthComparedVariables(info, root, state)
	var stack []ast.Node
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			stack = append(stack, node)
			identifier, _ := node.(*ast.Ident)
			if identifier == nil {
				return true
			}
			object, _ := info.Uses[identifier].(*types.Var)
			variable := state.variables[object]
			if variable == nil {
				return true
			}
			atStartup := startup
			for _, enclosing := range stack {
				if literal, ok := enclosing.(*ast.FuncLit);
					ok && !immediatelyCalled(stack, literal) {
					atStartup = false
				}
			}
			switch growOnlyUse(info, identifier, stack) {
			case growOnlyGrow:
				if !atStartup && !bounded[object] {
					variable.grows = true
				}
			case growOnlyShrink:
				variable.shrinks = true
			case growOnlyInitialize:
				if !atStartup && !nilGuarded(info, stack, object) {
					variable.shrinks = true
				}
			case growOnlyEscape:
				variable.escapes = true
			}
			return true
		},
	)
}

// lengthComparedVariables returns the tracked variables whose length the
// node compares with <, <=, > or >=, which bounds growth in that function.
func lengthComparedVariables(
	info *types.Info,
	root ast.Node,
	state growOnlyPackageState,
) map[*types.Var]bool {
	result := make(map[*types.Var]bool)
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			comparison, _ := node.(*ast.BinaryExpr)
			if comparison == nil {
				return true
			}
			switch comparison.Op {
			case token.LSS, token.LEQ, token.GTR, token.GEQ:
			default:
				return true
			}
			for _, operand := range []ast.Expr{comparison.X, comparison.Y} {
				call, _ := ast.Unparen(operand).(*ast.CallExpr)
				if call == nil || len(call.Args) != 1 {
					continue
				}
				builtin, _ := ast.Unparen(call.Fun).(*ast.Ident)
				if builtin == nil || builtin.Name != "len" {
					continue
				}
				if _, ok := info.Uses[builtin].(*types.Builtin); !ok {
					continue
				}
				if identifier, ok := ast.Unparen(call.Args[0]).(*ast.Ident); ok {
					if object, ok := info.Uses[identifier].(*types.Var);
						ok && state.variables[object] != nil {
						result[object] = true
					}
				}
			}
			return true
		},
	)
	return result
}

// nilGuarded reports whether the use sits in the body of an if statement
// whose condition is variable == nil, the lazy initialization pattern.
func nilGuarded(info *types.Info, stack []ast.Node, object *types.Var) bool {
	for index, node := range stack {
		statement, ok := node.(*ast.IfStmt)
		if !ok || index + 1 >= len(stack) || stack[index + 1] != statement.Body {
			continue
		}
		comparison, _ := ast.Unparen(statement.Cond).(*ast.BinaryExpr)
		if comparison == nil || comparison.Op != token.EQL {
			continue
		}
		left, _ := ast.Unparen(comparison.X).(*ast.Ident)
		right, _ := ast.Unparen(comparison.Y).(*ast.Ident)
		if left != nil &&
			right != nil &&
			(info.Uses[left] == object && right.Name == "nil" ||
				info.Uses[right] == object && left.Name == "nil") {
			return true
		}
	}
	return false
}

type growOnlyUseKind uint8

const (
	growOnlyRead growOnlyUseKind = iota
	growOnlyGrow
	growOnlyShrink
	growOnlyInitialize
	growOnlyEscape
)

// growOnlyUse classifies the use of a tracked variable at the top of the
// stack.
func growOnlyUse(info *types.Info, identifier *ast.Ident, stack []ast.Node) growOnlyUseKind {
	var child ast.Node = identifier
	for index := len(stack) - 2; index >= 0; index-- {
		parent := stack[index]
		switch value := parent.(type) {
		case *ast.ParenExpr:
			child = value
			continue
		case *ast.IndexExpr:
			if value.X != child {
				return growOnlyRead
			}
			if index > 0 {
				if assignment, ok := stack[index - 1].(*ast.AssignStmt);
					ok && assignedTarget(assignment, value) {
					if _, isMap := types.
						Unalias(info.TypeOf(value.X)).
						Underlying().(*types.Map);
						isMap {
						return growOnlyGrow
					}
					return growOnlyRead
				}
				if increment, ok := stack[index - 1].(*ast.IncDecStmt);
					ok && increment.X == value {
					if _, isMap := types.
						Unalias(info.TypeOf(value.X)).
						Underlying().(*types.Map);
						isMap {
						return growOnlyGrow
					}
				}
			}
			return growOnlyRead
		case *ast.SliceExpr:
			return growOnlyRead
		case *ast.RangeStmt:
			if value.Tok == token.ASSIGN &&
				(value.Key == child || value.Value == child) {
				return growOnlyShrink
			}
			return growOnlyRead
		case *ast.SelectorExpr:
			if value.X != child {
				return growOnlyRead
			}
			if index > 0 && namedReceiver(info.TypeOf(value.X), "sync", "Map") {
				if call, ok := stack[index - 1].(*ast.CallExpr);
					ok && call.Fun == value {
					switch value.Sel.Name {
					case "Store", "LoadOrStore", "Swap":
						return growOnlyGrow
					case "Delete", "LoadAndDelete", "CompareAndDelete", "Clear":
						return growOnlyShrink
					case "Load", "Range", "CompareAndSwap":
						return growOnlyRead
					}
				}
			}
			return growOnlyEscape
		case *ast.CallExpr:
			builtin, _ := ast.Unparen(value.Fun).(*ast.Ident)
			if builtin != nil {
				if _, ok := info.Uses[builtin].(*types.Builtin); ok {
					switch builtin.Name {
					case "delete", "clear":
						return growOnlyShrink
					case "len", "cap":
						return growOnlyRead
					case "append":
						if len(value.Args) > 0 &&
							value.Args[0] == child &&
							index > 0 {
							if assignment, ok := stack[index -
								1].(*ast.AssignStmt);
								ok &&
									len(assignment.Lhs) == 1 &&
									len(assignment.Rhs) == 1 &&
									assignment.Rhs[0] ==
										value &&
									sameIdentifierObject(
										info,
										assignment.Lhs[0],
										identifier,
									) {
								return growOnlyGrow
							}
						}
						return growOnlyEscape
					}
				}
			}
			return growOnlyEscape
		case *ast.AssignStmt:
			if !assignedTarget(value, child) {
				return growOnlyEscape
			}
			if len(value.Lhs) == 1 &&
				len(value.Rhs) == 1 &&
				selfAppend(info, value.Rhs[0], identifier) {
				return growOnlyRead
			}
			if len(value.Lhs) == len(value.Rhs) {
				for position, target := range value.Lhs {
					if target == child &&
						freshCollection(info, value.Rhs[position]) {
						return growOnlyInitialize
					}
				}
			}
			return growOnlyShrink
		case *ast.BinaryExpr:
			return growOnlyRead
		default:
			return growOnlyEscape
		}
	}
	return growOnlyEscape
}

func assignedTarget(assignment *ast.AssignStmt, target ast.Node) bool {
	for _, left := range assignment.Lhs {
		if left == target {
			return true
		}
	}
	return false
}

func sameIdentifierObject(info *types.Info, expression ast.Expr, identifier *ast.Ident) bool {
	other, _ := ast.Unparen(expression).(*ast.Ident)
	return other != nil && info.Uses[other] == info.Uses[identifier]
}

// selfAppend reports whether an expression is append called with the
// identifier's variable as its first argument.
func selfAppend(info *types.Info, expression ast.Expr, identifier *ast.Ident) bool {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) == 0 {
		return false
	}
	builtin, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if builtin == nil || builtin.Name != "append" {
		return false
	}
	if _, ok := info.Uses[builtin].(*types.Builtin); !ok {
		return false
	}
	return sameIdentifierObject(info, call.Args[0], identifier)
}

// freshCollection reports whether an expression makes a new map or slice:
// a make call or a composite literal.
func freshCollection(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if unary, ok := expression.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		expression = ast.Unparen(unary.X)
	}
	switch value := expression.(type) {
	case *ast.CompositeLit:
		return true
	case *ast.CallExpr:
		builtin, _ := ast.Unparen(value.Fun).(*ast.Ident)
		if builtin == nil || (builtin.Name != "make" && builtin.Name != "new") {
			return false
		}
		_, ok := info.Uses[builtin].(*types.Builtin)
		return ok
	}
	return false
}
