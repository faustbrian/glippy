package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"reflect"
	"strconv"
	"strings"
)

type promotedJSONMarshalerRule struct{}

// NewPromotedJSONMarshalerRule constructs the rule for embedded fields whose
// JSON or text marshaling methods replace the outer struct's encoding.
func NewPromotedJSONMarshalerRule() Rule {
	return promotedJSONMarshalerRule{}
}

// jsonMethodSides lists, for encoding and decoding, the methods encoding/json
// prefers, in its order.
var jsonMethodSides = [][]string{{"MarshalJSON", "MarshalText"}, {"UnmarshalJSON", "UnmarshalText"}}

func (promotedJSONMarshalerRule) Metadata() Metadata {
	return Metadata{
		ID: "promoted-json-marshaler",
		Summary: "detects embedded fields whose promoted MarshalJSON, MarshalText or unmarshal methods replace the outer struct's JSON encoding",
		Documentation: "Embedding a type promotes its methods to the outer struct. When the embedded type, most often time.Time, implements json.Marshaler or encoding.TextMarshaler, encoding/json finds the promoted method on the outer struct and encodes only the embedded value, silently dropping every other field. Decoding through a promoted UnmarshalJSON or UnmarshalText fills only the embedded value the same way. The rule reports an embedded field that promotes such a method to a struct that has other exported or json-tagged fields and does not declare the method itself.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only named struct types declared in the file are checked, not anonymous struct types.",
			"A struct whose only other fields are unexported, tagged json:\"-\", or embedded non-struct types that are unexported is not reported, because encoding/json would drop those fields anyway.",
			"A promoted method declared in the same package whose body is a single return of a nil result and a provably non-nil error, a guard that refuses to encode a private value, is not reported, because the outer struct then refuses too; nor is a MarshalJSON or MarshalText with an unnamed or blank receiver whose body is a single return, which encodes a fixed placeholder such as a redaction whatever the value.",
			"The rule does not check whether the struct is ever encoded as JSON, so a type used only with other encoders that ignore these methods is still reported.",
			"No fix is offered, because the remedy, a named field or a method on the outer type, changes the struct's API or its encoding.",
		},
		Examples: []Example{
			{
				Title: "Name the embedded time",
				Incorrect: "type Event struct {\n\ttime.Time\n\tName string `json:\"name\"`\n}",
				Correct: "type Event struct {\n\tAt   time.Time `json:\"at\"`\n\tName string    `json:\"name\"`\n}",
			},
		},
	}
}

func (promotedJSONMarshalerRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("promoted-json-marshaler requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("promoted-json-marshaler requires a file")
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var rangeErr error
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if rangeErr != nil {
				return false
			}
			spec, _ := node.(*ast.TypeSpec)
			if spec == nil {
				return true
			}
			structure, _ := spec.Type.(*ast.StructType)
			typeName, _ := info.Defs[spec.Name].(*types.TypeName)
			if structure == nil || typeName == nil || typeName.IsAlias() {
				return true
			}
			for _, promoted := range
				promotedJSONMethods(
					info,
					ctx.PackageSyntax(),
					typeName,
					structure,
				) {
				range_, err := ctx.Range(promoted.field.Type)
				if err != nil {
					rangeErr = err
					return false
				}
				findings = append(
					findings,
					Finding{
						MessageKey: "promoted-json-marshaler",
						Message: fmt.Sprintf(
							"embedded %s promotes %s to %s, so encoding/json uses only the embedded value and drops the other fields",
							types.ExprString(promoted.field.Type),
							strings.Join(promoted.methods, " and "),
							typeName.Name(),
						),
						Range: range_,
						Help: "give the embedded field a name, or declare the method on " +
							typeName.Name(),
					},
				)
			}
			return true
		},
	)
	if rangeErr != nil {
		return nil, rangeErr
	}
	return findings, nil
}

type promotedJSONMethod struct {
	field *ast.Field
	methods []string
}

// promotedJSONMethods returns the embedded fields of the struct declared by
// typeName that promote the method encoding/json would call on each side,
// when the struct has other fields encoding/json would otherwise encode.
func promotedJSONMethods(
	info *types.Info,
	syntax *PackageSyntax,
	typeName *types.TypeName,
	structure *ast.StructType,
) []promotedJSONMethod {
	named, _ := typeName.Type().(*types.Named)
	underlying, _ := typeName.Type().Underlying().(*types.Struct)
	if named == nil || underlying == nil {
		return nil
	}
	fields := make([]*ast.Field, 0, underlying.NumFields())
	for _, field := range structure.Fields.List {
		count := max(len(field.Names), 1)
		for range count {
			fields = append(fields, field)
		}
	}
	if len(fields) != underlying.NumFields() {
		return nil
	}
	methodsByField := make(map[int][]string)
	for _, side := range jsonMethodSides {
		for _, name := range side {
			object, index, _ := types.LookupFieldOrMethod(
				types.NewPointer(named),
				false,
				typeName.Pkg(),
				name,
			)
			method, isMethod := object.(*types.Func)
			if !isMethod {
				continue
			}
			if len(index) > 1 &&
				otherEncodedFields(underlying, fields, index[0]) &&
				!refusingMethod(info, syntax, method) &&
				!placeholderMarshaler(info, syntax, method) {
				methodsByField[index[0]] = append(methodsByField[index[0]], name)
			}
			break
		}
	}
	result := make([]promotedJSONMethod, 0, len(methodsByField))
	for fieldIndex := range underlying.NumFields() {
		if methods := methodsByField[fieldIndex]; len(methods) != 0 {
			result = append(
				result,
				promotedJSONMethod{field: fields[fieldIndex], methods: methods},
			)
		}
	}
	return result
}

// refusingMethod reports whether method is declared in this package with a
// body that is a single return of a nil first result, when there are two, and
// an error that is provably non-nil: a package-level error variable,
// errors.New, or fmt.Errorf. Such a guard makes encoding fail on purpose, as
// for a value that must not be serialized. Methods of generic types are
// matched through their origin.
func refusingMethod(info *types.Info, syntax *PackageSyntax, method *types.Func) bool {
	if syntax == nil {
		return false
	}
	signature, _ := method.Type().(*types.Signature)
	if signature == nil || signature.Results().Len() == 0 || signature.Results().Len() > 2 {
		return false
	}
	origin := method.Origin()
	for fileIndex := range syntax.Len() {
		for _, declaration := range syntax.At(fileIndex).Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function == nil ||
				function.Body == nil ||
				info.Defs[function.Name] != origin {
				continue
			}
			if len(function.Body.List) != 1 {
				return false
			}
			returned, _ := function.Body.List[0].(*ast.ReturnStmt)
			if returned == nil || len(returned.Results) != signature.Results().Len() {
				return false
			}
			if len(returned.Results) == 2 && !info.Types[returned.Results[0]].IsNil() {
				return false
			}
			return provablyNonNilError(
				info,
				returned.Results[len(returned.Results) - 1],
			)
		}
	}
	return false
}

// placeholderMarshaler reports whether method is a MarshalJSON or MarshalText
// declared in this package whose receiver is unnamed or blank and whose body
// is a single return, so it encodes a fixed placeholder whatever the value,
// as a redaction does on purpose.
func placeholderMarshaler(info *types.Info, syntax *PackageSyntax, method *types.Func) bool {
	if syntax == nil || (method.Name() != "MarshalJSON" && method.Name() != "MarshalText") {
		return false
	}
	origin := method.Origin()
	for fileIndex := range syntax.Len() {
		for _, declaration := range syntax.At(fileIndex).Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function == nil ||
				function.Body == nil ||
				info.Defs[function.Name] != origin {
				continue
			}
			if function.Recv == nil || len(function.Recv.List) != 1 {
				return false
			}
			names := function.Recv.List[0].Names
			if len(names) != 0 && names[0].Name != "_" {
				return false
			}
			if len(function.Body.List) != 1 {
				return false
			}
			_, isReturn := function.Body.List[0].(*ast.ReturnStmt)
			return isReturn
		}
	}
	return false
}

// provablyNonNilError reports whether expression is an error that cannot be
// nil: a package-level variable of a type implementing error, errors.New, or
// fmt.Errorf.
func provablyNonNilError(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if identifier, _ := expression.(*ast.Ident); identifier != nil {
		variable, _ := info.ObjectOf(identifier).(*types.Var)
		return variable != nil &&
			variable.Parent() != nil &&
			variable.Pkg() != nil &&
			variable.Parent() == variable.Pkg().Scope()
	}
	if selector, _ := expression.(*ast.SelectorExpr); selector != nil {
		variable, _ := info.ObjectOf(selector.Sel).(*types.Var)
		return variable != nil &&
			!variable.IsField() &&
			variable.Pkg() != nil &&
			variable.Parent() == variable.Pkg().Scope()
	}
	call, _ := expression.(*ast.CallExpr)
	if call == nil {
		return false
	}
	object := restrictionCallObject(info, call)
	return exactPackageFunction(object, "errors", "New") ||
		exactPackageFunction(object, "fmt", "Errorf")
}

// otherEncodedFields reports whether the struct has a field other than skip
// that encoding/json would encode: an exported field not tagged json:"-", or
// an embedded field whose type encoding/json descends into and finds such a
// field in.
func otherEncodedFields(structure *types.Struct, fields []*ast.Field, skip int) bool {
	for index := range structure.NumFields() {
		if index == skip {
			continue
		}
		tag := ""
		if fields[index].Tag != nil {
			tag, _ = strconv.Unquote(fields[index].Tag.Value)
		}
		if encodedField(structure.Field(index), tag, map[types.Type]bool{}) {
			return true
		}
	}
	return false
}

// encodedField reports whether encoding/json encodes something for field:
// an exported field not tagged json:"-", or an embedded struct, possibly
// through a pointer, that has such a field at any depth. An embedded
// non-struct counts only when it is exported.
func encodedField(field *types.Var, tag string, seen map[types.Type]bool) bool {
	if name, _ := reflect.StructTag(tag).Lookup("json"); name == "-" {
		return false
	}
	if !field.Embedded() {
		return field.Exported()
	}
	embedded := field.Type()
	if pointer, ok := embedded.Underlying().(*types.Pointer); ok {
		embedded = pointer.Elem()
	}
	structure, isStruct := embedded.Underlying().(*types.Struct)
	if !isStruct {
		return field.Exported()
	}
	if seen[embedded] {
		return false
	}
	seen[embedded] = true
	for index := range structure.NumFields() {
		if encodedField(structure.Field(index), structure.Tag(index), seen) {
			return true
		}
	}
	return false
}
