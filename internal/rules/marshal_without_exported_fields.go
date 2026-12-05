package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

type marshalWithoutExportedFieldsRule struct{}

// NewMarshalWithoutExportedFieldsRule constructs the rule for json and xml
// encoding or decoding of structs whose fields the codec cannot see.
func NewMarshalWithoutExportedFieldsRule() Rule {
	return marshalWithoutExportedFieldsRule{}
}

func (marshalWithoutExportedFieldsRule) Metadata() Metadata {
	return Metadata{
		ID: "marshal-without-exported-fields",
		Summary: "detects json and xml encoding or decoding of structs that have only unexported fields and no custom marshaling",
		Documentation: "encoding/json and encoding/xml read and write only exported struct fields. Encoding a struct whose fields are all unexported, directly or through embedded structs, produces an empty object, and decoding into one silently discards the input, unless the type provides its own marshaling methods. Staticcheck reports the same mistake as SA9005.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only direct calls to json.Marshal, json.MarshalIndent, json.Unmarshal, xml.Marshal, xml.MarshalIndent, xml.Unmarshal, and the Encode and Decode methods of the json and xml Encoder and Decoder are checked, on the static type of the argument.",
			"An argument of interface type is not checked, because its dynamic type is unknown, except for an explicit conversion such as json.Marshal(any(v)); Staticcheck also follows a local interface variable back to the struct assigned to it.",
			"Structs with no fields at all are not reported, and a struct counts as handled when its method set has the codec's Marshal, Unmarshal, or Text method by name; go vet checks the signatures.",
			"As in Staticcheck, the xml.Marshal and xml.MarshalIndent checks still report a struct whose element name alone is the intended output.",
		},
		Examples: []Example{
			{
				Title: "Export the fields the codec should see",
				Incorrect: "type event struct {\n\tname string\n}\njson.Marshal(event{name: \"start\"}) // {}",
				Correct: "type event struct {\n\tName string `json:\"name\"`\n}\njson.Marshal(event{Name: \"start\"})",
			},
		},
	}
}

func (marshalWithoutExportedFieldsRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf(
			"marshal-without-exported-fields requires a call expression and type information",
		)
	}
	codec, found := marshalCodecCall(ctx.Info(), call)
	if !found || len(call.Args) == 0 {
		return nil, nil
	}
	// A single multi-value call, such as json.MarshalIndent(values()),
	// supplies every argument.
	expression := call.Args[0]
	var argument types.Type
	if tuple, ok := ctx.Info().TypeOf(expression).(*types.Tuple); ok && len(call.Args) == 1 {
		if codec.argument >= tuple.Len() {
			return nil, nil
		}
		argument = tuple.At(codec.argument).Type()
	} else if codec.argument < len(call.Args) {
		expression = call.Args[codec.argument]
		argument = ctx.Info().TypeOf(expression)
		// An explicit conversion to an interface, such as any(v), still
		// passes v's dynamic type.
		if conversion, ok := ast.Unparen(expression).(*ast.CallExpr);
			ok &&
				len(conversion.Args) == 1 &&
				ctx.Info().Types[conversion.Fun].IsType() &&
				types.IsInterface(argument) {
			argument = ctx.Info().TypeOf(conversion.Args[0])
		}
	}
	if argument == nil {
		return nil, nil
	}
	structure, ok := marshalDereference(argument).Underlying().(*types.Struct)
	if !ok || structure.NumFields() == 0 {
		return nil, nil
	}
	for _, field := range flattenMarshalFields(structure, map[*types.Struct]bool{}) {
		if field.Exported() {
			return nil, nil
		}
	}
	methods := types.NewMethodSet(argument)
	for _, method := range codec.methods {
		if methods.Lookup(nil, method) != nil {
			return nil, nil
		}
	}
	range_, err := ctx.Range(expression)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "marshal-without-exported-fields",
			Message: fmt.Sprintf(
				"struct type %s has no exported fields and no %s method, so %s %s",
				types.TypeString(
					marshalDereference(argument),
					types.RelativeTo(ctx.Package()),
				),
				strings.Join(codec.methods, " or "),
				codec.name,
				codec.effect,
			),
			Range: range_,
			Help: "export the fields the codec should see, or give the type " +
				strings.Join(codec.methods, " or ") +
				" methods",
		},
	}, nil
}

type marshalCodec struct {
	name string
	argument int
	methods []string
	effect string
}

// marshalCodecCall identifies the json and xml entry points SA9005 checks
// and the argument whose struct the codec reads or fills.
func marshalCodecCall(info *types.Info, call *ast.CallExpr) (marshalCodec, bool) {
	function, ok := typeutil.Callee(info, call).(*types.Func)
	if !ok || function.Pkg() == nil {
		return marshalCodec{}, false
	}
	format := map[string]string{
		"encoding/json": "json",
		"encoding/xml": "xml",
	}[function.Pkg().Path()]
	if format == "" {
		return marshalCodec{}, false
	}
	upper := strings.ToUpper(format)
	encode := marshalCodec{
		methods: []string{"Marshal" + upper, "MarshalText"},
		effect: "encodes none of its contents",
	}
	decode := marshalCodec{
		methods: []string{"Unmarshal" + upper, "UnmarshalText"},
		effect: "decodes into none of its fields",
	}
	signature := function.Type().(*types.Signature)
	if signature.Recv() == nil {
		switch function.Name() {
		case "Marshal", "MarshalIndent":
			encode.name = format + "." + function.Name()
			return encode, true
		case "Unmarshal":
			decode.name = format + ".Unmarshal"
			decode.argument = 1
			return decode, true
		}
		return marshalCodec{}, false
	}
	pointer, ok := signature.Recv().Type().(*types.Pointer)
	if !ok {
		return marshalCodec{}, false
	}
	named, ok := pointer.Elem().(*types.Named)
	if !ok {
		return marshalCodec{}, false
	}
	// A method expression, such as (*json.Encoder).Encode(enc, v), passes
	// the receiver as its first argument.
	if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		if selection := info.Selections[selector];
			selection != nil && selection.Kind() == types.MethodExpr {
			encode.argument++
			decode.argument++
		}
	}
	switch named.Obj().Name() + "." + function.Name() {
	case "Encoder.Encode":
		encode.name = format + ".Encoder.Encode"
		return encode, true
	case "Decoder.Decode":
		decode.name = format + ".Decoder.Decode"
		return decode, true
	}
	return marshalCodec{}, false
}

func marshalDereference(type_ types.Type) types.Type {
	if pointer, ok := type_.Underlying().(*types.Pointer); ok {
		return pointer.Elem()
	}
	return type_
}

// flattenMarshalFields returns the fields of a struct with embedded structs,
// or pointers to them, replaced by their own fields, as Staticcheck's
// FlattenFields does. An embedded struct already being expanded contributes
// nothing.
func flattenMarshalFields(structure *types.Struct, seen map[*types.Struct]bool) []*types.Var {
	if seen[structure] {
		return nil
	}
	seen[structure] = true
	fields := make([]*types.Var, 0, structure.NumFields())
	for index := range structure.NumFields() {
		field := structure.Field(index)
		if field.Anonymous() {
			if embedded, ok := marshalDereference(
				field.Type(),
			).Underlying().(*types.Struct);
				ok {
				fields = append(fields, flattenMarshalFields(embedded, seen)...)
				continue
			}
		}
		fields = append(fields, field)
	}
	return fields
}
