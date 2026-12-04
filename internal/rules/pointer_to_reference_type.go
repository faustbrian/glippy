package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type pointerToReferenceTypeRule struct{}

// NewPointerToReferenceTypeRule constructs the rule for parameters that
// point to an interface, map, channel, or function only to read it.
func NewPointerToReferenceTypeRule() Rule {
	return pointerToReferenceTypeRule{}
}

func (pointerToReferenceTypeRule) Metadata() Metadata {
	return Metadata{
		ID: "pointer-to-reference-type",
		Summary: "detects parameters that point to an interface, map, channel, or function but only read through the pointer",
		Documentation: "Interface, map, channel, and function values already refer to their underlying data, so passing a pointer to one adds an indirection, a possible nil dereference, and a misleading hint that the callee replaces the value. The Uber style guide says a pointer to an interface is almost never needed, and Code Review Comments and Ardan Labs recommend passing these types by value. A pointer is needed only when the callee assigns a new value through it, such as a decode target or an error out-parameter, so a parameter is reported only when every use in the body reads through the pointer.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only parameters of functions and function literals with a body are checked; interface methods, function types, results, receivers, and struct fields are not.",
			"A parameter is not reported when the body assigns through it, takes its address, passes the pointer itself on, or compares it with anything but nil.",
			"A function or method that a defer statement in the same package calls, and a deferred function literal, are not reported, because a deferred call reads a changing value, such as a named error result, through a pointer; a function deferred only from another package is still reported.",
			"Pointers to type parameters are not reported, even when every type in the constraint is a reference type.",
			"No fix is offered because removing the pointer changes the signature for every caller.",
		},
		Examples: []Example{
			{
				Title: "Pass the map by value",
				Incorrect: "func count(seen *map[string]int, key string) int { return (*seen)[key] }",
				Correct: "func count(seen map[string]int, key string) int { return seen[key] }",
			},
		},
	}
}

func (pointerToReferenceTypeRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("pointer-to-reference-type requires type information")
	}
	info := ctx.Info()
	deferred := deferredFunctions(ctx.PackageSyntax(), info)
	var function *ast.FuncType
	var body *ast.BlockStmt
	switch value := node.(type) {
	case *ast.FuncDecl:
		if deferred.objects[info.Defs[value.Name]] {
			return nil, nil
		}
		function, body = value.Type, value.Body
	case *ast.FuncLit:
		if deferred.literals[value] {
			return nil, nil
		}
		function, body = value.Type, value.Body
	default:
		return nil, fmt.Errorf(
			"pointer-to-reference-type requires a function declaration or literal",
		)
	}
	if body == nil || function.Params == nil {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, field := range function.Params.List {
		star, _ := field.Type.(*ast.StarExpr)
		if star == nil {
			continue
		}
		kind := referenceTypeKind(info.TypeOf(star.X))
		if kind == "" {
			continue
		}
		for _, name := range field.Names {
			object := info.Defs[name]
			if object == nil ||
				name.Name == "_" ||
				!onlyReadThroughPointer(info, body, object) {
				continue
			}
			range_, err := ctx.Range(field.Type)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "pointer-to-reference-type",
					Message: fmt.Sprintf(
						"parameter %s is a pointer to %s, which is already a reference",
						name.Name,
						kind,
					),
					Range: range_,
					Help: "pass the " + referenceTypeNoun(kind) + " by value",
				},
			)
		}
	}
	return findings, nil
}

// deferredFunctionSet holds the functions and function literals that a
// defer statement in the package calls. A deferred call evaluates its
// arguments when the defer runs, so a pointer is how it reads a value, such
// as a named error result, that changes before the function returns.
type deferredFunctionSet struct {
	objects map[types.Object]bool
	literals map[*ast.FuncLit]bool
}

func deferredFunctions(syntax *PackageSyntax, info *types.Info) deferredFunctionSet {
	build := func() any {
		set := deferredFunctionSet{
			objects: make(map[types.Object]bool),
			literals: make(map[*ast.FuncLit]bool),
		}
		for index := range syntax.Len() {
			ast.Inspect(
				syntax.At(index),
				func(node ast.Node) bool {
					statement, _ := node.(*ast.DeferStmt)
					if statement == nil {
						return true
					}
					if literal, ok := ast.Unparen(
						statement.Call.Fun,
					).(*ast.FuncLit);
						ok {
						set.literals[literal] = true
					} else if object := restrictionCallObject(
						info,
						statement.Call,
					);
						object != nil {
						set.objects[object] = true
					}
					return true
				},
			)
		}
		return set
	}
	if syntax == nil {
		return build().(deferredFunctionSet)
	}
	return syntax.memoized("pointer-to-reference-type/deferred", build).(deferredFunctionSet)
}

// referenceTypeKind names the reference kind of the pointed-to type, or
// returns an empty string for other types and for type parameters.
func referenceTypeKind(type_ types.Type) string {
	if type_ == nil {
		return ""
	}
	if _, isTypeParameter := types.Unalias(type_).(*types.TypeParam); isTypeParameter {
		return ""
	}
	switch type_.Underlying().(type) {
	case *types.Interface:
		return "an interface"
	case *types.Map:
		return "a map"
	case *types.Chan:
		return "a channel"
	case *types.Signature:
		return "a function"
	default:
		return ""
	}
}

func referenceTypeNoun(kind string) string {
	switch kind {
	case "an interface":
		return "interface"
	case "a map":
		return "map"
	case "a channel":
		return "channel"
	default:
		return "function"
	}
}

// onlyReadThroughPointer reports whether every use of the parameter in the
// body is a dereference that is read, or a comparison with nil.
func onlyReadThroughPointer(info *types.Info, body *ast.BlockStmt, object types.Object) bool {
	allowed := make(map[*ast.Ident]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.StarExpr:
				if identifier := pointerParameterUse(info, value.X, object);
					identifier != nil {
					allowed[identifier] = true
				}
			case *ast.BinaryExpr:
				if value.Op != token.EQL && value.Op != token.NEQ {
					return true
				}
				if identifier := pointerParameterUse(info, value.X, object);
					identifier != nil && info.Types[value.Y].IsNil() {
					allowed[identifier] = true
				}
				if identifier := pointerParameterUse(info, value.Y, object);
					identifier != nil && info.Types[value.X].IsNil() {
					allowed[identifier] = true
				}
			}
			return true
		},
	)
	writes := make(map[*ast.Ident]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.AssignStmt:
				for _, target := range value.Lhs {
					markDereferenceWrite(info, target, object, writes)
				}
			case *ast.IncDecStmt:
				markDereferenceWrite(info, value.X, object, writes)
			case *ast.UnaryExpr:
				if value.Op == token.AND {
					markDereferenceWrite(info, value.X, object, writes)
				}
			case *ast.RangeStmt:
				if value.Key != nil {
					markDereferenceWrite(info, value.Key, object, writes)
				}
				if value.Value != nil {
					markDereferenceWrite(info, value.Value, object, writes)
				}
			}
			return true
		},
	)
	clean := true
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			identifier, _ := node.(*ast.Ident)
			if identifier == nil || info.Uses[identifier] != object {
				return true
			}
			if !allowed[identifier] || writes[identifier] {
				clean = false
			}
			return clean
		},
	)
	return clean
}

func pointerParameterUse(info *types.Info, expression ast.Expr, object types.Object) *ast.Ident {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if identifier == nil || info.Uses[identifier] != object {
		return nil
	}
	return identifier
}

// markDereferenceWrite records the parameter when the target replaces the
// pointed-to value, as in *p = v or &*p.
func markDereferenceWrite(
	info *types.Info,
	target ast.Expr,
	object types.Object,
	writes map[*ast.Ident]bool,
) {
	star, _ := ast.Unparen(target).(*ast.StarExpr)
	if star == nil {
		return
	}
	if identifier := pointerParameterUse(info, star.X, object); identifier != nil {
		writes[identifier] = true
	}
}
