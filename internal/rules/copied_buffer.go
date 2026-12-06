package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type copiedBufferRule struct{}

// NewCopiedBufferRule constructs the rule for strings.Builder and bytes.Buffer
// values copied by value.
func NewCopiedBufferRule() Rule {
	return copiedBufferRule{}
}

func (copiedBufferRule) Metadata() Metadata {
	return Metadata{
		ID: "copied-buffer",
		Summary: "detects strings.Builder and bytes.Buffer values copied by value",
		Documentation: "A strings.Builder records its own address on first use and panics when a copy of it is written to. A bytes.Buffer is not documented as unsafe to copy, but a copy shares its backing array with the original, so when both are used afterwards, writes through one can overwrite or truncate what the other holds. go vet's copylocks check, which Glippy adapts as copied-lock, covers sync types and noCopy values but not these two. The rule reports these copy sites, including through structs and arrays that hold one by value: the right-hand side of an assignment or declaration to a non-blank target, call arguments except to builtins other than append and to conversions, returns except a move: a value holding only a bytes.Buffer returned from the function's own local or parameter, whose address the function doesn't take (with &, by slicing an array, or through a pointer-receiver method value or a call to one other than a bytes.Buffer method, on a part that holds the buffer and is not reached through a pointer) and which no function literal in it uses, sends, composite literal elements, range values, variables a three-clause for loop declares, which Go 1.22 copies on every iteration, and value receivers and parameters. Pass and store a pointer instead.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Like copylocks, every copy of an existing value is reported, including a copy of a builder or buffer that was never written to, which is harmless; a composite literal or a function call result is a new value and is not reported.",
			"A conversion, such as T(value), is not treated as a copy site.",
			"Fields reached only through pointers, maps, slices, channels or interfaces are not followed, because copying those does not copy the builder or buffer.",
		},
		Examples: []Example{
			{
				Title: "Pass a builder by pointer",
				Incorrect: "func render(out strings.Builder) {\n\tout.WriteString(\"x\")\n}",
				Correct: "func render(out *strings.Builder) {\n\tout.WriteString(\"x\")\n}",
			},
		},
	}
}

func (copiedBufferRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("copied-buffer requires a file and type information")
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var walkErr error
	report := func(at ast.Node, type_ types.Type, verb string) {
		if walkErr != nil {
			return
		}
		held := copiedBufferHeld(type_, make(map[types.Type]bool))
		if held == "" {
			return
		}
		range_, err := ctx.Range(at)
		if err != nil {
			walkErr = err
			return
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "copied-buffer",
				Message: fmt.Sprintf(
					"%s copies a %s by value: %s",
					verb,
					held,
					copiedBufferEffect(held),
				),
				Range: range_,
				Help: "use a pointer so every use shares one " + held,
			},
		)
	}
	copied := func(expression ast.Expr, verb string) {
		if expression == nil || !copiedBufferSource(expression) {
			return
		}
		report(expression, info.TypeOf(expression), verb)
	}
	fields := func(list *ast.FieldList, verb string) {
		if list == nil {
			return
		}
		for _, field := range list.List {
			report(field.Type, info.TypeOf(field.Type), verb)
		}
	}
	functions := make([]ast.Node, 0)
	stack := make([]ast.Node, 0)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if node == nil {
				popped := stack[len(stack) - 1]
				stack = stack[:len(stack) - 1]
				if len(functions) != 0 && functions[len(functions) - 1] == popped {
					functions = functions[:len(functions) - 1]
				}
				return true
			}
			stack = append(stack, node)
			switch node.(type) {
			case *ast.FuncDecl, *ast.FuncLit:
				functions = append(functions, node)
			}
			switch value := node.(type) {
			case *ast.ForStmt:
				// Since Go 1.22 each iteration gets its own copy of a
				// variable the loop's init statement declares.
				if init, ok := value.Init.(*ast.AssignStmt);
					ok && init.Tok == token.DEFINE {
					for _, target := range init.Lhs {
						if !isBlank(target) {
							report(
								target,
								info.TypeOf(target),
								"this loop variable, copied on every iteration,",
							)
						}
					}
				}
			case *ast.FuncDecl:
				fields(value.Recv, "this receiver")
				fields(value.Type.Params, "this parameter")
			case *ast.FuncLit:
				fields(value.Type.Params, "this parameter")
			case *ast.AssignStmt:
				if len(value.Lhs) == len(value.Rhs) {
					for index, right := range value.Rhs {
						if !isBlank(value.Lhs[index]) {
							copied(right, "this assignment")
						}
					}
				}
			case *ast.ValueSpec:
				for index, initializer := range value.Values {
					if index >= len(value.Names) ||
						value.Names[index].Name != "_" {
						copied(initializer, "this declaration")
					}
				}
			case *ast.CallExpr:
				if tv, found := info.Types[value.Fun]; found && tv.IsType() {
					return true
				}
				if copiedBufferBuiltin(info, value) {
					return true
				}
				for _, argument := range value.Args {
					copied(argument, "this call")
				}
			case *ast.ReturnStmt:
				for _, result := range value.Results {
					// Returning a local bytes.Buffer moves it: the function's
					// copy is not used again, so nothing shares its array.
					if len(functions) != 0 &&
						copiedBufferLocal(
							info,
							result,
							functions[len(functions) - 1],
						) &&
						!copiedBufferHolds(
							info.TypeOf(result),
							"strings.Builder",
							make(map[types.Type]bool),
						) {
						continue
					}
					copied(result, "this return")
				}
			case *ast.SendStmt:
				copied(value.Value, "this send")
			case *ast.CompositeLit:
				for _, element := range value.Elts {
					if pair, ok := element.(*ast.KeyValueExpr); ok {
						element = pair.Value
					}
					copied(element, "this composite literal")
				}
			case *ast.RangeStmt:
				if value.Value != nil {
					if identifier, ok := value.Value.(*ast.Ident);
						!ok || identifier.Name != "_" {
						report(
							value.Value,
							info.TypeOf(value.Value),
							"this range",
						)
					}
				}
			}
			return true
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// copiedBufferSource reports whether evaluating an expression copies an
// existing value rather than producing a new one.
func copiedBufferSource(expression ast.Expr) bool {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.IndexListExpr:
		return true
	case *ast.StarExpr:
		// *newBuffer() dereferences a value nothing else holds yet.
		_, call := ast.Unparen(value.X).(*ast.CallExpr)
		return !call
	}
	return false
}

// copiedBufferLocal reports whether an expression is a variable of the
// function itself, a local or a parameter, not one captured from an
// enclosing function, whose address the function doesn't take and which no
// function literal in it uses.
func copiedBufferLocal(info *types.Info, expression ast.Expr, function ast.Node) bool {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if identifier == nil {
		return false
	}
	variable, _ := info.Uses[identifier].(*types.Var)
	if variable == nil || variable.IsField() {
		return false
	}
	var signature *ast.FuncType
	switch value := function.(type) {
	case *ast.FuncDecl:
		signature = value.Type
	case *ast.FuncLit:
		signature = value.Type
	}
	own := info.Scopes[signature]
	for scope := variable.Parent(); scope != nil; scope = scope.Parent() {
		if scope == own {
			return !copiedBufferShared(info, function, variable)
		}
	}
	return false
}

// copiedBufferShared reports whether a function takes a variable's address
// or uses it inside a function literal, so a returned copy may still share
// its array with a value that lives on.
func copiedBufferShared(info *types.Info, function ast.Node, variable *types.Var) bool {
	shared := false
	called := make(map[*ast.SelectorExpr]bool)
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
					called[selector] = true
				}
			}
			return true
		},
	)
	// An address shares the variable's buffers only when the addressed
	// storage, the variable or a part of it, holds one.
	addressed := func(expression ast.Expr) bool {
		return copiedBufferRoot(info, expression) == variable &&
			copiedBufferHolds(
				info.TypeOf(expression),
				"bytes.Buffer",
				make(map[types.Type]bool),
			)
	}
	var visit func(node ast.Node, nested bool) bool
	visit = func(node ast.Node, nested bool) bool {
		if shared {
			return false
		}
		switch value := node.(type) {
		case *ast.FuncLit:
			if node != function {
				ast.Inspect(
					value.Body,
					func(inner ast.Node) bool {
						return visit(inner, true)
					},
				)
				return false
			}
		case *ast.UnaryExpr:
			if value.Op == token.AND && addressed(value.X) {
				shared = true
			}
		case *ast.SliceExpr:
			// Slicing an array takes its address.
			if _, array := copiedBufferUnderlying(info, value.X).(*types.Array);
				array && addressed(value.X) {
				shared = true
			}
		case *ast.SelectorExpr:
			// A pointer-receiver method value or call binds the variable's
			// address. Calling a bytes.Buffer method doesn't keep it.
			selection := info.Selections[value]
			if selection != nil &&
				selection.Kind() == types.MethodVal &&
				!selection.Indirect() &&
				copiedBufferPointerMethod(selection) &&
				!(called[value] && copiedBufferBufferMethod(selection)) &&
				copiedBufferRoot(info, value.X) == variable &&
				copiedBufferHolds(
					copiedBufferReceiverPart(info.TypeOf(value.X), selection),
					"bytes.Buffer",
					make(map[types.Type]bool),
				) {
				shared = true
			}
		case *ast.Ident:
			if nested && info.Uses[value] == variable {
				shared = true
			}
		}
		return !shared
	}
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			return visit(node, false)
		},
	)
	return shared
}

// copiedBufferRoot returns the variable whose storage an expression
// addresses: through parentheses, direct field selections and indexes of
// arrays. It returns nil for anything reached through a pointer, slice or
// map.
func copiedBufferRoot(info *types.Info, expression ast.Expr) *types.Var {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident:
		variable, _ := info.Uses[value].(*types.Var)
		return variable
	case *ast.SelectorExpr:
		selection := info.Selections[value]
		if selection == nil || selection.Kind() != types.FieldVal || selection.Indirect() {
			return nil
		}
		return copiedBufferRoot(info, value.X)
	case *ast.IndexExpr:
		if _, array := copiedBufferUnderlying(info, value.X).(*types.Array); array {
			return copiedBufferRoot(info, value.X)
		}
	}
	return nil
}

// copiedBufferPointerMethod reports whether a method selection has a
// pointer receiver.
func copiedBufferPointerMethod(selection *types.Selection) bool {
	function, ok := selection.Obj().(*types.Func)
	if !ok {
		return false
	}
	signature, ok := function.Type().(*types.Signature)
	if !ok || signature.Recv() == nil {
		return false
	}
	_, pointer := signature.Recv().Type().(*types.Pointer)
	return pointer
}

// copiedBufferReceiverPart returns the type of the part of a value a
// promoted method's receiver points to: the embedded field the selection
// reaches, or the value itself for a method declared on its own type. It
// returns nil when the path leaves a struct.
func copiedBufferReceiverPart(type_ types.Type, selection *types.Selection) types.Type {
	path := selection.Index()
	for _, index := range path[:len(path) - 1] {
		structure, ok := type_.Underlying().(*types.Struct)
		if !ok {
			return nil
		}
		type_ = structure.Field(index).Type()
	}
	return type_
}

// copiedBufferBufferMethod reports whether a method selection calls a
// bytes.Buffer method, directly or promoted through an embedded field.
func copiedBufferBufferMethod(selection *types.Selection) bool {
	function := selection.Obj().(*types.Func)
	return function.Pkg() != nil &&
		function.Pkg().Path() == "bytes" &&
		copiedBufferHolds(
			function.Signature().Recv().Type().(*types.Pointer).Elem(),
			"bytes.Buffer",
			make(map[types.Type]bool),
		)
}

// copiedBufferUnderlying returns the underlying type of an expression, or nil.
func copiedBufferUnderlying(info *types.Info, expression ast.Expr) types.Type {
	if kind := info.TypeOf(expression); kind != nil {
		return kind.Underlying()
	}
	return nil
}

// copiedBufferHolds reports whether a value of the type holds the named
// type by value anywhere, through struct fields and array elements.
func copiedBufferHolds(type_ types.Type, name string, seen map[types.Type]bool) bool {
	if type_ == nil || seen[type_] {
		return false
	}
	seen[type_] = true
	if named, ok := types.Unalias(type_).(*types.Named);
		ok &&
			named.Obj().Pkg() != nil &&
			named.Obj().Pkg().Path() + "." + named.Obj().Name() == name {
		return true
	}
	switch underlying := type_.Underlying().(type) {
	case *types.Struct:
		for index := range underlying.NumFields() {
			if copiedBufferHolds(underlying.Field(index).Type(), name, seen) {
				return true
			}
		}
	case *types.Array:
		return underlying.Len() > 0 && copiedBufferHolds(underlying.Elem(), name, seen)
	}
	return false
}

// copiedBufferBuiltin reports calls of builtins that take their operands
// without copying a builder or buffer, such as len or new.
func copiedBufferBuiltin(info *types.Info, call *ast.CallExpr) bool {
	var identifier *ast.Ident
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		identifier = fun
	case *ast.SelectorExpr:
		// unsafe.Sizeof, Offsetof and Alignof only inspect their operand.
		identifier = fun.Sel
	default:
		return false
	}
	_, builtin := info.Uses[identifier].(*types.Builtin)
	return builtin && identifier.Name != "append"
}

// copiedBufferHeld returns "strings.Builder" or "bytes.Buffer" when a value of
// the type holds one by value, directly or through struct fields and array
// elements.
func copiedBufferHeld(type_ types.Type, seen map[types.Type]bool) string {
	if type_ == nil || seen[type_] {
		return ""
	}
	seen[type_] = true
	if named, ok := types.Unalias(type_).(*types.Named); ok {
		object := named.Obj()
		if object.Pkg() != nil {
			switch object.Pkg().Path() + "." + object.Name() {
			case "strings.Builder":
				return "strings.Builder"
			case "bytes.Buffer":
				return "bytes.Buffer"
			}
		}
	}
	switch underlying := type_.Underlying().(type) {
	case *types.Struct:
		for index := range underlying.NumFields() {
			if held := copiedBufferHeld(underlying.Field(index).Type(), seen);
				held != "" {
				return held
			}
		}
	case *types.Array:
		if underlying.Len() > 0 {
			return copiedBufferHeld(underlying.Elem(), seen)
		}
	}
	return ""
}

func copiedBufferEffect(held string) string {
	if held == "strings.Builder" {
		return "writing to the copy panics once the original has been used"
	}
	return "the copy shares its contents with the original"
}
