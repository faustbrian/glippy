package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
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
		Documentation: "encoding/json stores a JSON number decoded into an interface value, such as any, map[string]any or []any, as a float64 unless the decoder calls UseNumber. A float64 holds integers exactly only up to 2^53, so larger identifiers, amounts in minor units and timestamps in nanoseconds come back rounded without an error. The rule reports json.Unmarshal, and Decode on a json.Decoder that never calls UseNumber, when the target holds interface values and the same function converts to an integer type a value it asserted to float64 from that target, which shows it reads integers from the numbers.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetNursery},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Integer use is recognized only as a conversion to an integer type of a float64 type assertion on a value reached from the decode target's variable, of a variable assigned from such an assertion, or of the binding of a float64 type switch case on one, in the same top-level function, including its function literals; a number passed elsewhere and converted there is not seen.",
			"A decoder counts as using numbers when UseNumber is called on the same variable or field path, such as c.dec, anywhere in the function; a decoder passed in from another function is assumed not to.",
			"Interface values are found through pointers, maps, slices, arrays, exported struct fields not tagged json:\"-\" and embedded structs; a type with its own UnmarshalJSON or UnmarshalText method is not searched, and fields that a shallower field of the same name hides from encoding/json are still searched.",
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
		for _, call := range jsonNumberDecodes(info, function.Body) {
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
// interface values, whose decoder does not use json.Number, and whose target
// variable body reads integers from: it converts to an integer type a float64
// type assertion on a value reached from that variable, a variable assigned
// from one, or the binding of a float64 type switch case on one.
func jsonNumberDecodes(info *types.Info, body *ast.BlockStmt) []*ast.CallExpr {
	var candidates []*ast.CallExpr
	useNumber := make(map[string]bool)
	decoders := make(map[*ast.CallExpr]string)
	// floats maps a variable holding a float64 asserted from a decoded value
	// to the variable that value was reached from.
	floats := make(map[types.Object]types.Object)
	var conversions []ast.Expr
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				if len(node.Rhs) == 1 && float64Assertion(info, node.Rhs[0]) {
					if name, _ := node.Lhs[0].(*ast.Ident); name != nil {
						if object := info.ObjectOf(name); object != nil {
							assertion := ast.Unparen(
								node.Rhs[0],
							).(*ast.TypeAssertExpr)
							floats[object] = rootVariable(
								info,
								assertion.X,
							)
						}
					}
				}
			case *ast.TypeSwitchStmt:
				var guard ast.Expr
				switch assign := node.Assign.(type) {
				case *ast.AssignStmt:
					guard = assign.Rhs[0]
				case *ast.ExprStmt:
					guard = assign.X
				}
				assertion, _ := ast.Unparen(guard).(*ast.TypeAssertExpr)
				if assertion == nil {
					return true
				}
				for _, statement := range node.Body.List {
					clause, _ := statement.(*ast.CaseClause)
					if clause == nil || len(clause.List) != 1 {
						continue
					}
					value, found := info.Types[clause.List[0]]
					if found && value.IsType() && float64Type(value.Type) {
						if bound := info.Implicits[clause]; bound != nil {
							floats[bound] = rootVariable(
								info,
								assertion.X,
							)
						}
					}
				}
			case *ast.CallExpr:
				if conversion, found := info.Types[node.Fun];
					found &&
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
						decoders[node] = variablePath(info, selector.X)
					}
				case selector != nil && jsonDecoderMethod(object, "UseNumber"):
					if path := variablePath(info, selector.X); path != "" {
						useNumber[path] = true
					}
				}
			}
			return true
		},
	)
	integerRoots := make(map[types.Object]bool)
	for _, argument := range conversions {
		argument = ast.Unparen(argument)
		if assertion, _ := argument.(*ast.TypeAssertExpr);
			assertion != nil && float64Assertion(info, assertion) {
			if root := rootVariable(info, assertion.X); root != nil {
				integerRoots[root] = true
			}
		}
		if identifier, _ := argument.(*ast.Ident); identifier != nil {
			if root := floats[info.Uses[identifier]]; root != nil {
				integerRoots[root] = true
			}
		}
	}
	calls := make([]*ast.CallExpr, 0, len(candidates))
	for _, call := range candidates {
		if path := decoders[call]; path != "" && useNumber[path] {
			continue
		}
		if !integerRoots[rootVariable(info, call.Args[len(call.Args) - 1])] {
			continue
		}
		calls = append(calls, call)
	}
	return calls
}

// rootVariable returns the variable an expression reaches a value from,
// through address-of, dereference, index, field selection, type assertion
// and parentheses, or nil.
func rootVariable(info *types.Info, expression ast.Expr) types.Object {
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.UnaryExpr:
			if current.Op != token.AND {
				return nil
			}
			expression = current.X
		case *ast.StarExpr:
			expression = current.X
		case *ast.IndexExpr:
			expression = current.X
		case *ast.SelectorExpr:
			if _, isField := info.Selections[current]; !isField {
				return nil
			}
			expression = current.X
		case *ast.TypeAssertExpr:
			expression = current.X
		case *ast.Ident:
			variable, _ := info.ObjectOf(current).(*types.Var)
			if variable == nil {
				return nil
			}
			return variable
		default:
			return nil
		}
	}
}

// variablePath identifies a decoder by the variable and field path that
// reach it, such as c.dec, or returns an empty string.
func variablePath(info *types.Info, expression ast.Expr) string {
	var fields []string
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.SelectorExpr:
			if _, isField := info.Selections[current]; !isField {
				return ""
			}
			fields = append([]string{current.Sel.Name}, fields...)
			expression = current.X
		case *ast.StarExpr:
			expression = current.X
		case *ast.Ident:
			variable, _ := info.ObjectOf(current).(*types.Var)
			if variable == nil {
				return ""
			}
			return fmt.Sprintf("%p", variable) + "." + strings.Join(fields, ".")
		default:
			return ""
		}
	}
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
			if name, _ := reflect.StructTag(underlying.Tag(index)).Lookup("json");
				name == "-" {
				continue
			}
			if !field.Exported() && !embeddedStruct(field) {
				continue
			}
			if holdsInterfaceValues(field.Type(), seen) {
				return true
			}
		}
	}
	return false
}

// embeddedStruct reports whether field is an embedded struct, possibly
// through a pointer, which encoding/json descends into even when the type is
// unexported.
func embeddedStruct(field *types.Var) bool {
	if !field.Embedded() {
		return false
	}
	embedded := field.Type()
	if pointer, ok := embedded.Underlying().(*types.Pointer); ok {
		embedded = pointer.Elem()
	}
	_, isStruct := embedded.Underlying().(*types.Struct)
	return isStruct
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
