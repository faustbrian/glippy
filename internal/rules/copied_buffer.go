package rules

import (
	"fmt"
	"go/ast"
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
		Documentation: "A strings.Builder records its own address on first use and panics when a copy of it is written to. A bytes.Buffer is not documented as unsafe to copy, but a copy shares its backing array with the original, so when both are used afterwards, writes through one can overwrite or truncate what the other holds. go vet's copylocks check, which Glippy adapts as copied-lock, covers sync types and noCopy values but not these two. The rule reports these copy sites, including through structs and arrays that hold one by value: the right-hand side of an assignment or declaration to a non-blank target, call arguments except to builtins other than append and to conversions, returns except a local bytes.Buffer returned as a move, sends, composite literal elements, range values, and value receivers and parameters. Pass and store a pointer instead.",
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
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncDecl:
				fields(value.Recv, "this receiver")
				fields(value.Type.Params, "this parameter")
			case *ast.FuncLit:
				fields(value.Type.Params, "this parameter")
			case *ast.AssignStmt:
				if len(value.Lhs) == len(value.Rhs) {
					for index, right := range value.Rhs {
						if !copiedBufferBlank(value.Lhs[index]) {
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
					if copiedBufferLocal(info, result) &&
						copiedBufferHeld(
							info.TypeOf(result),
							make(map[types.Type]bool),
						) ==
							"bytes.Buffer" {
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

// copiedBufferBlank reports whether an assignment target is the blank
// identifier, which discards the value without keeping a copy.
func copiedBufferBlank(target ast.Expr) bool {
	identifier, ok := ast.Unparen(target).(*ast.Ident)
	return ok && identifier.Name == "_"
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

// copiedBufferLocal reports whether an expression is a variable declared in a
// function, a local or a parameter.
func copiedBufferLocal(info *types.Info, expression ast.Expr) bool {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if identifier == nil {
		return false
	}
	variable, _ := info.Uses[identifier].(*types.Var)
	return variable != nil &&
		!variable.IsField() &&
		variable.Pkg() != nil &&
		variable.Parent() != variable.Pkg().Scope()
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
