package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"reflect"
	"strings"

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
			"Only an error result assigned to anything other than _ is reported; a returned error or one passed straight to a function is the caller's choice.",
			"A type with a MarshalJSON, MarshalText, MarshalJSONTo or AppendText method, or a candidate field, including one a dominant field hides, whose tag has an option other than omitempty, string and omitzero or a name the legacy encoder rejects, counts as able to fail, covering the encoding/json/v2-based build that Go 1.27 uses by default; a string-kind map key with a MarshalText method, which the default build ignores, counts as able to fail as well.",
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
	if active[t.typ] || jsonMarshalsItself(t) {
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
		if !jsonLegacyTags(t, map[types.Type]bool{}) {
			return false
		}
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
			!jsonMarshalsItself(key) &&
			jsonErrorFree(t.elem(), active)
	case *types.Slice:
		element := t.elem()
		basic, ok := element.underlying().(*types.Basic)
		pointer := marshalType{typ: types.NewPointer(element.typ)}
		if ok && basic.Kind() == types.Uint8 && !jsonMarshalsItself(pointer) {
			return true
		}
		return jsonErrorFree(element, active)
	case *types.Array, *types.Pointer:
		return jsonErrorFree(t.elem(), active)
	}
	return false
}

var (
	// jsonV2Marshaler and appendTexter are the methods encoding/json calls
	// when it is built on encoding/json/v2 with GOEXPERIMENT=jsonv2.
	jsonV2Marshaler = marshalMethod{
		name: "MarshalJSONTo",
		parameters: []func(
			types.Type,
		) bool{
			func(types.Type) bool {
				return true
			},
		},
		results: []func(types.Type) bool{identicalTo(errorInterface)},
	}
	appendTexter = marshalMethod{
		name: "AppendText",
		parameters: []func(types.Type) bool{identicalTo(byteSliceType)},
		results: []func(
			types.Type,
		) bool{identicalTo(byteSliceType), identicalTo(errorInterface)},
	}
)

// jsonMarshalsItself reports whether encoding/json, in either build, calls
// a method of the type that can return an error.
func jsonMarshalsItself(t marshalType) bool {
	return t.marshals(jsonMarshaler) ||
		t.marshals(textMarshaler) ||
		t.marshals(jsonV2Marshaler) ||
		t.marshals(appendTexter)
}

// jsonLegacyTags reports whether every candidate field of a struct, one
// that is exported or an embedded struct and not tagged "-", has a tag
// that encoding/json has always accepted: a valid or empty name and only
// the omitempty, string and omitzero options. The encoding/json/v2-based
// build reads the tags of every candidate, including fields a dominant
// field hides, and options such as format, inline or embed, or a name the
// legacy encoder would ignore, change or break its output.
func jsonLegacyTags(t marshalType, visiting map[types.Type]bool) bool {
	if visiting[t.typ] {
		return true
	}
	visiting[t.typ] = true
	for index := range t.underlying().(*types.Struct).NumFields() {
		field, tag, fieldType := t.field(index)
		embedded := fieldType
		if embedded.isPointer() {
			embedded = embedded.elem()
		}
		if !field.Exported() && (!field.Anonymous() || !embedded.isStruct()) {
			continue
		}
		value := reflect.StructTag(tag).Get("json")
		if value == "-" {
			continue
		}
		name, options, _ := strings.Cut(value, ",")
		if name != "" && !validJSONName(name) {
			return false
		}
		for option := range strings.SplitSeq(options, ",") {
			if option != "" &&
				option != "omitempty" &&
				option != "string" &&
				option != "omitzero" {
				return false
			}
		}
		if field.Anonymous() && embedded.isStruct() && !jsonLegacyTags(embedded, visiting) {
			return false
		}
	}
	return true
}
