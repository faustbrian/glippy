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
			"Growth is m[key] = value or an assignment operator on a map element, v = append(v, ...), and sync.Map Store, LoadOrStore and Swap. Shrinking is delete, clear, any other assignment to the variable, and sync.Map Delete, LoadAndDelete, CompareAndDelete and Clear, anywhere in the package's non-test files.",
			"Growth inside init functions or package-level initializers is a registry filled once at startup and is not reported.",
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
				Help: "evict entries when they are no longer needed, bound the size, or move the state into an owned value with a lifetime",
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
	for _, file := range production {
		for _, declaration := range file.Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function == nil || function.Body == nil {
				continue
			}
			startup := function.Recv == nil && function.Name.Name == "init"
			classifyGrowOnlyUses(info, function.Body, state, startup)
		}
	}
	return state
}

func growableType(type_ types.Type) bool {
	switch types.Unalias(type_).Underlying().(type) {
	case *types.Map, *types.Slice:
		return true
	}
	return namedReceiver(type_, "sync", "Map")
}

// classifyGrowOnlyUses walks one function body with a parent stack and
// classifies every use of a tracked variable.
func classifyGrowOnlyUses(
	info *types.Info,
	body *ast.BlockStmt,
	state growOnlyPackageState,
	startup bool,
) {
	var stack []ast.Node
	ast.Inspect(
		body,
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
			switch growOnlyUse(info, identifier, stack) {
			case growOnlyGrow:
				if !startup {
					variable.grows = true
				}
			case growOnlyShrink:
				variable.shrinks = true
			case growOnlyEscape:
				variable.escapes = true
			}
			return true
		},
	)
}

type growOnlyUseKind uint8

const (
	growOnlyRead growOnlyUseKind = iota
	growOnlyGrow
	growOnlyShrink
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
		case *ast.SliceExpr, *ast.RangeStmt:
			return growOnlyRead
		case *ast.SelectorExpr:
			if value.X != child {
				return growOnlyRead
			}
			if index > 0 {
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
