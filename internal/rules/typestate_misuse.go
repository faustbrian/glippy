package rules

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

type typestateSite struct {
	node ast.Node
	message string
}

// produced reports whether some transition returns the state, so only
// transitions may build it. A produced state matches when each phantom
// argument is identical or a type parameter, which a generic transition can
// return as any state.
func (m *typestateModel) produced(state *types.Named) bool {
	if _, found := m.directives.produced[state.Origin().Obj()]; found {
		return true
	}
	origin := m.stateOrigin(state.Origin())
	if origin == nil {
		return false
	}
	for _, produced := range origin.produced {
		matches := true
		for _, index := range origin.phantom {
			argument := produced.TypeArgs().At(index)
			_, parameter := argument.(*types.TypeParam)
			matches = matches &&
				(parameter || types.Identical(argument, state.TypeArgs().At(index)))
		}
		if matches {
			return true
		}
	}
	return false
}

func (m *typestateModel) currentFunction() (*types.Func, *ast.FuncType) {
	switch function := m.ctx.Function().(type) {
	case *ast.FuncDecl:
		method, _ := m.ctx.Info().Defs[function.Name].(*types.Func)
		return method, function.Type
	case *ast.FuncLit:
		// A literal takes the exemption of the declaration around it.
		for _, declaration := range m.ctx.typesContext.Syntax().Decls {
			enclosing, _ := declaration.(*ast.FuncDecl)
			if enclosing != nil &&
				enclosing.Pos() <= function.Pos() &&
				function.End() <= enclosing.End() {
				method, _ := m.ctx.Info().Defs[enclosing.Name].(*types.Func)
				return method, function.Type
			}
		}
		return nil, function.Type
	}
	return nil, nil
}

// constructs reports whether the current function may build a value of the
// state type, declared in the type's package: a transition, or a constructor
// returning a state that no transition produces, alone or in a pointer, slice, array, map or channel.
func (m *typestateModel) constructs(state *types.Named) bool {
	method, _ := m.currentFunction()
	if method == nil || method.Pkg() != state.Obj().Pkg() {
		return false
	}
	if _, ok := m.transition(method); ok {
		return true
	}
	if m.produced(state) {
		return false
	}
	if returnsState(method.Signature().Results(), state) {
		return true
	}
	literal, _ := m.ctx.Function().(*ast.FuncLit)
	signature, _ := m.ctx.Info().TypeOf(literal).(*types.Signature)
	return signature != nil && returnsState(signature.Results(), state)
}

// returnsState reports a result that is the state, or a pointer, slice,
// array, map or channel of it.
func returnsState(results *types.Tuple, state *types.Named) bool {
	for index := range results.Len() {
		result := results.At(index).Type()
		for {
			if container, ok := types.Unalias(result).(interface {
				Elem() types.Type
			});
				ok {
				result = container.Elem()
				continue
			}
			break
		}
		if types.Identical(result, state) {
			return true
		}
	}
	return false
}

func (m *typestateModel) pointerToState(type_ types.Type) bool {
	pointer, _ := types.Unalias(type_).(*types.Pointer)
	return pointer != nil && m.stateType(pointer.Elem())
}

// misuses finds stray constructions and pointers to state values in the
// current function.
func (m *typestateModel) misuses() []typestateSite {
	info := m.ctx.Info()
	result := make([]typestateSite, 0)
	placeholders := make(map[*ast.CompositeLit]struct{})
	_, signature := m.currentFunction()
	for _, list := range []*ast.FieldList{signature.Params, signature.Results} {
		if list == nil || signature == nil {
			continue
		}
		for _, field := range list.List {
			if m.pointerToState(info.TypeOf(field.Type)) {
				result = append(
					result,
					typestateSite{
						node: field.Type,
						message: "a typestate value is passed by pointer",
					},
				)
			}
		}
	}
	ast.Inspect(
		m.ctx.Body(),
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				// An empty literal returned beside a non-nil error is the
				// placeholder callers discard, not a state.
				last := len(node.Results) - 1
				if last > 0 &&
					!isNilIdentifier(info, node.Results[last]) &&
					isErrorType(info.TypeOf(node.Results[last])) {
					for _, value := range node.Results[:last] {
						if literal, ok := ast.Unparen(
							value,
						).(*ast.CompositeLit);
							ok && len(literal.Elts) == 0 {
							placeholders[literal] = struct{}{}
						}
					}
				}
			case *ast.CompositeLit:
				_, placeholder := placeholders[node]
				if state := namedValue(info.TypeOf(node));
					state != nil &&
						!placeholder &&
						m.stateType(state) &&
						!m.constructs(state) {
					result = append(
						result,
						typestateSite{
							node: node,
							message: "a typestate value is built without its transition",
						},
					)
				}
				for _, element := range node.Elts {
					if pair, ok := element.(*ast.KeyValueExpr);
						ok && m.pointerToState(info.TypeOf(pair.Value)) {
						result = append(
							result,
							typestateSite{
								node: pair.Value,
								message: "a pointer to a typestate value is stored",
							},
						)
					}
				}
			case *ast.UnaryExpr:
				if node.Op == token.AND && m.stateType(info.TypeOf(node.X)) {
					result = append(
						result,
						typestateSite{
							node: node,
							message: "a typestate value is taken by pointer",
						},
					)
				}
			case *ast.CallExpr:
				if builtin, ok := typeutil.Callee(info, node).(*types.Builtin);
					ok &&
						builtin.Name() == "new" &&
						m.pointerToState(info.TypeOf(node)) {
					result = append(
						result,
						typestateSite{
							node: node,
							message: "a typestate value is taken by pointer",
						},
					)
				}
			case *ast.ValueSpec:
				if node.Type != nil && m.pointerToState(info.TypeOf(node.Type)) {
					result = append(
						result,
						typestateSite{
							node: node.Type,
							message: "a typestate value is held by pointer",
						},
					)
				}
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					if selector, ok := ast.Unparen(target).(*ast.SelectorExpr);
						ok && m.pointerToState(info.TypeOf(selector)) {
						result = append(
							result,
							typestateSite{
								node: target,
								message: "a pointer to a typestate value is stored",
							},
						)
					}
				}
			}
			return true
		},
	)
	return result
}
