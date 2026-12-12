package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

const jsonErrorCheckUnneededID = "json-error-check-unneeded"

type jsonErrorCheckUnneededRule struct{}

// NewJSONErrorCheckUnneededRule constructs the rule for checked errors of
// json.Marshal calls whose argument cannot fail to encode.
func NewJSONErrorCheckUnneededRule() Rule {
	return jsonErrorCheckUnneededRule{}
}

func (jsonErrorCheckUnneededRule) Metadata() Metadata {
	return Metadata{
		ID: jsonErrorCheckUnneededID,
		Summary: "detects checked errors of json.Marshal calls whose argument cannot fail to encode",
		Documentation: "json.Marshal and json.MarshalIndent fail only for values they cannot encode: floats that are NaN or infinite, invalid json.Number strings, cyclic values, unsupported types, and marshal methods that return an error. When the argument's static type reaches none of these, the error is always nil, and a branch that handles it is dead code. The rule is adapted from golangci-lint's errchkjson with check-error-free-encoding, and reports a call whose error result is assigned to a variable while the argument's type is error-free: booleans, integers and strings other than json.Number, byte slices, and arrays, slices, pointers, structs and maps with string or integer keys made only of such types, without any marshal method and without recursion, following the fields encoding/json encodes, embedded structs included.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeAssignStmt, NodeValueSpec},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only json.Marshal and json.MarshalIndent are checked; an Encoder's Encode can still fail when it writes.",
			"Unlike errchkjson, a recursive type counts as able to fail, because encoding/json rejects cyclic values, and fields promoted from unexported embedded structs are followed, because encoding/json encodes them.",
			"An argument of interface or type parameter type counts as able to fail, since its dynamic type is unknown.",
			"Only an error result assigned to a named variable is reported; a returned error or one passed straight to a function is the caller's choice.",
		},
		Examples: []Example{
			{
				Title: "Drop the dead error branch",
				Incorrect: "body, err := json.Marshal(Point{X: 1, Y: 2})\nif err != nil {\n\treturn err\n}",
				Correct: "body, _ := json.Marshal(Point{X: 1, Y: 2})",
			},
		},
	}
}

func (jsonErrorCheckUnneededRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("%s requires type information", jsonErrorCheckUnneededID)
	}
	var targets, values []ast.Expr
	switch statement := node.(type) {
	case *ast.AssignStmt:
		targets, values = statement.Lhs, statement.Rhs
	case *ast.ValueSpec:
		for _, name := range statement.Names {
			targets = append(targets, name)
		}
		values = statement.Values
	default:
		return nil, fmt.Errorf(
			"%s requires an assignment or value spec",
			jsonErrorCheckUnneededID,
		)
	}
	if len(targets) != 2 || len(values) != 1 {
		return nil, nil
	}
	call, ok := ast.Unparen(values[0]).(*ast.CallExpr)
	if !ok || len(call.Args) == 0 {
		return nil, nil
	}
	function, ok := typeutil.Callee(ctx.Info(), call).(*types.Func)
	if !ok ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "encoding/json" ||
		function.Type().(*types.Signature).Recv() != nil ||
		function.Name() != "Marshal" && function.Name() != "MarshalIndent" {
		return nil, nil
	}
	if target, ok := targets[1].(*ast.Ident); ok && target.Name == "_" {
		return nil, nil
	}
	argument := ctx.Info().TypeOf(call.Args[0])
	if !jsonErrorFree(marshalType{typ: argument}, map[types.Type]bool{}) {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: jsonErrorCheckUnneededID,
			Message: fmt.Sprintf(
				"json.%s cannot fail for %s, so checking its error is unneeded",
				function.Name(),
				types.TypeString(argument, types.RelativeTo(ctx.Package())),
			),
			Range: range_,
			Help: "drop the error result, or keep it if the type may later gain a field that can fail",
		},
	}, nil
}

// jsonErrorFree reports whether encoding/json can encode every value of the
// type without an error. A type already on the path, active, makes cyclic
// values possible, which encoding/json rejects.
func jsonErrorFree(t marshalType, active map[types.Type]bool) bool {
	if active[t.typ] || t.marshals(jsonMarshaler) || t.marshals(textMarshaler) {
		return false
	}
	active[t.typ] = true
	defer delete(active, t.typ)
	switch underlying := t.underlying().(type) {
	case *types.Basic:
		info := underlying.Info()
		return info & (types.IsBoolean | types.IsInteger | types.IsString) != 0 &&
			namedPath(t.typ) != "encoding/json.Number" ||
			underlying.Kind() == types.UntypedNil
	case *types.Struct:
		for _, field := range jsonEncodedFields(t) {
			fieldType, _ := fieldByIndex(t, field.index)
			if !jsonErrorFree(fieldType, active) {
				return false
			}
		}
		return true
	case *types.Map:
		key := marshalType{typ: underlying.Key()}
		basic, ok := key.underlying().(*types.Basic)
		return ok &&
			basic.Info() & (types.IsInteger | types.IsString) != 0 &&
			!key.marshals(textMarshaler) &&
			jsonErrorFree(t.elem(), active)
	case *types.Slice:
		element := t.elem()
		basic, ok := element.underlying().(*types.Basic)
		pointer := marshalType{typ: types.NewPointer(element.typ)}
		if ok &&
			basic.Kind() == types.Uint8 &&
			!pointer.marshals(jsonMarshaler) &&
			!pointer.marshals(textMarshaler) {
			return true
		}
		return jsonErrorFree(element, active)
	case *types.Array, *types.Pointer:
		return jsonErrorFree(t.elem(), active)
	}
	return false
}
