package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"
)

type jsonNumberPrecisionLossRule struct{}

// NewJSONNumberPrecisionLossRule constructs the rule for JSON decoded into
// interface values whose numbers the code then reads as float64.
func NewJSONNumberPrecisionLossRule() Rule {
	return jsonNumberPrecisionLossRule{}
}

func (jsonNumberPrecisionLossRule) Metadata() Metadata {
	return Metadata{
		ID: "json-number-precision-loss",
		Summary: "detects JSON decoded into interface values without UseNumber in functions that convert the numbers to integers",
		Documentation: "encoding/json stores a JSON number decoded into an interface value, such as any, map[string]any or []any, as a float64 unless the decoder calls UseNumber. A float64 holds integers exactly only up to 2^53, so larger identifiers, amounts in minor units and timestamps in nanoseconds come back rounded without an error. The rule reports json.Unmarshal, and Decode on a json.Decoder that never calls UseNumber, when the target holds interface values and the same function converts a value asserted to float64 into an integer type, which shows it reads integers from the numbers.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetNursery},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Integer use is recognized only as a conversion to an integer type of a float64 type assertion, of a variable assigned from one, or of a float64 type switch binding, anywhere in the same top-level function, including its function literals; a number formatted or compared as a float, or passed elsewhere and converted there, is not seen, and a conversion of an unrelated value counts.",
			"A decoder counts as using numbers when UseNumber is called on the same variable anywhere in the function; a decoder passed in from another function is assumed not to.",
			"Interface values are found through pointers, maps, slices, arrays and the exported fields of structs; a type with its own UnmarshalJSON or UnmarshalText method is not searched.",
			"Test files are not checked, because tests commonly decode into maps and compare small known numbers.",
			"No fix is offered, because UseNumber changes every number in the decoded value to json.Number.",
		},
		Examples: []Example{
			{
				Title: "Keep large integers exact",
				Incorrect: "var payload map[string]any\njson.Unmarshal(body, &payload)\nid := int64(payload[\"id\"].(float64))",
				Correct: "decoder := json.NewDecoder(bytes.NewReader(body))\ndecoder.UseNumber()\ndecoder.Decode(&payload)\nid, err := payload[\"id\"].(json.Number).Int64()",
			},
		},
	}
}

func (jsonNumberPrecisionLossRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("json-number-precision-loss requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("json-number-precision-loss requires a file")
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Body == nil {
			continue
		}
		calls, readsFloat := jsonNumberDecodes(info, function.Body)
		if !readsFloat {
			continue
		}
		for _, call := range calls {
			range_, err := ctx.Range(call)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "json-number-precision-loss",
					Message: "JSON numbers decoded into interface values become float64, which rounds integers above 2^53",
					Range: range_,
					Help: "call UseNumber on the json.Decoder, or decode into typed fields such as int64 or json.Number",
				},
			)
		}
	}
	return findings, nil
}

// jsonNumberDecodes returns the decode calls in body whose target holds
// interface values and whose decoder does not use json.Number, and whether
// body converts a value asserted to float64 to an integer type, which shows
// that it reads integers from the decoded numbers.
func jsonNumberDecodes(info *types.Info, body *ast.BlockStmt) ([]*ast.CallExpr, bool) {
	var candidates []*ast.CallExpr
	useNumber := make(map[types.Object]bool)
	decoders := make(map[*ast.CallExpr]types.Object)
	floats := make(map[types.Object]bool)
	var conversions []ast.Expr
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				if len(node.Rhs) == 1 && float64Assertion(info, node.Rhs[0]) {
					if name, _ := node.Lhs[0].(*ast.Ident); name != nil {
						if object := info.ObjectOf(name); object != nil {
							floats[object] = true
						}
					}
				}
			case *ast.CaseClause:
				for _, expression := range node.List {
					value, found := info.Types[expression]
					if found && value.IsType() && float64Type(value.Type) {
						if bound := info.Implicits[node]; bound != nil {
							floats[bound] = true
						}
					}
				}
			case *ast.CallExpr:
				if conversion, found := info.Types[node.Fun]; found &&
					conversion.IsType() &&
					len(node.Args) == 1 &&
					integerType(conversion.Type) {
					conversions = append(conversions, node.Args[0])
				}
				selector, _ := ast.Unparen(node.Fun).(*ast.SelectorExpr)
				object := restrictionCallObject(info, node)
				switch {
				case exactPackageFunction(object, "encoding/json", "Unmarshal") &&
					len(node.Args) == 2:
					if holdsInterfaceValues(
						info.TypeOf(node.Args[1]),
						map[types.Type]bool{},
					) {
						candidates = append(candidates, node)
					}
				case selector != nil &&
					jsonDecoderMethod(object, "Decode") &&
					len(node.Args) == 1:
					if holdsInterfaceValues(
						info.TypeOf(node.Args[0]),
						map[types.Type]bool{},
					) {
						candidates = append(candidates, node)
						decoders[node] = decoderVariable(info, selector.X)
					}
				case selector != nil && jsonDecoderMethod(object, "UseNumber"):
					if variable := decoderVariable(info, selector.X);
						variable != nil {
						useNumber[variable] = true
					}
				}
			}
			return true
		},
	)
	readsFloat := false
	for _, argument := range conversions {
		argument = ast.Unparen(argument)
		if float64Assertion(info, argument) {
			readsFloat = true
		}
		if identifier, _ := argument.(*ast.Ident); identifier != nil && floats[info.Uses[identifier]] {
			readsFloat = true
		}
	}
	calls := make([]*ast.CallExpr, 0, len(candidates))
	for _, call := range candidates {
		if variable := decoders[call]; variable != nil && useNumber[variable] {
			continue
		}
		calls = append(calls, call)
	}
	return calls, readsFloat
}

// jsonDecoderMethod reports whether object is the named method of
// encoding/json's Decoder.
func jsonDecoderMethod(object types.Object, name string) bool {
	function, _ := object.(*types.Func)
	if function == nil || function.Name() != name {
		return false
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return false
	}
	receiver := signature.Recv().Type()
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = pointer.Elem()
	}
	return exactNamedType(receiver, "encoding/json", "Decoder")
}

// decoderVariable returns the variable a decoder receiver expression names.
func decoderVariable(info *types.Info, expression ast.Expr) types.Object {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if identifier == nil {
		return nil
	}
	variable, _ := info.ObjectOf(identifier).(*types.Var)
	if variable == nil {
		return nil
	}
	return variable
}

// float64Assertion reports whether expression is a type assertion to
// float64.
func float64Assertion(info *types.Info, expression ast.Expr) bool {
	assertion, _ := ast.Unparen(expression).(*ast.TypeAssertExpr)
	return assertion != nil && assertion.Type != nil && float64Type(info.TypeOf(assertion.Type))
}

func float64Type(type_ types.Type) bool {
	basic, _ := types.Unalias(type_).(*types.Basic)
	return basic != nil && basic.Kind() == types.Float64
}

// holdsInterfaceValues reports whether decoding into a value of type_ can
// store a JSON number in an empty interface: through pointers, maps, slices,
// arrays and exported struct fields, stopping at types that decode
// themselves.
func holdsInterfaceValues(type_ types.Type, seen map[types.Type]bool) bool {
	if type_ == nil || seen[type_] {
		return false
	}
	seen[type_] = true
	if decodesItself(type_) {
		return false
	}
	switch underlying := types.Unalias(type_).Underlying().(type) {
	case *types.Interface:
		return underlying.Empty()
	case *types.Pointer:
		return holdsInterfaceValues(underlying.Elem(), seen)
	case *types.Map:
		return holdsInterfaceValues(underlying.Elem(), seen)
	case *types.Slice:
		return holdsInterfaceValues(underlying.Elem(), seen)
	case *types.Array:
		return holdsInterfaceValues(underlying.Elem(), seen)
	case *types.Struct:
		for index := range underlying.NumFields() {
			field := underlying.Field(index)
			if (field.Exported() || field.Embedded()) &&
				holdsInterfaceValues(field.Type(), seen) {
				return true
			}
		}
	}
	return false
}

// decodesItself reports whether a pointer to type_ implements
// json.Unmarshaler or encoding.TextUnmarshaler.
func decodesItself(type_ types.Type) bool {
	if _, isPointer := types.Unalias(type_).(*types.Pointer); isPointer {
		return false
	}
	if _, isInterface := types.Unalias(type_).Underlying().(*types.Interface); isInterface {
		return false
	}
	methods := types.NewMethodSet(types.NewPointer(type_))
	for _, name := range []string{"UnmarshalJSON", "UnmarshalText"} {
		for index := range methods.Len() {
			if methods.At(index).Obj().Name() == name {
				return true
			}
		}
	}
	return false
}
