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
			"A struct whose only other fields are unexported and untagged is not reported, because encoding/json would drop those fields anyway.",
			"A promoted method declared in the same package whose body only returns an error, a guard that refuses to encode a private value, is not reported, because the outer struct then refuses too.",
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
				!refusingMethod(info, syntax, method) {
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
// body that only returns a nil first result and a non-nil error, a guard
// that makes encoding fail on purpose, as for a value that must not be
// serialized.
func refusingMethod(info *types.Info, syntax *PackageSyntax, method *types.Func) bool {
	if syntax == nil {
		return false
	}
	for fileIndex := range syntax.Len() {
		for _, declaration := range syntax.At(fileIndex).Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function == nil ||
				function.Body == nil ||
				info.Defs[function.Name] != method {
				continue
			}
			if len(function.Body.List) != 1 {
				return false
			}
			returned, _ := function.Body.List[0].(*ast.ReturnStmt)
			if returned == nil || len(returned.Results) == 0 {
				return false
			}
			first := info.Types[returned.Results[0]]
			last := info.Types[returned.Results[len(returned.Results) - 1]]
			return (len(returned.Results) == 1 || first.IsNil()) && !last.IsNil()
		}
	}
	return false
}

// otherEncodedFields reports whether the struct has a field other than skip
// that encoding/json would encode: an exported field or one with a json tag
// that does not exclude it.
func otherEncodedFields(structure *types.Struct, fields []*ast.Field, skip int) bool {
	for index := range structure.NumFields() {
		if index == skip {
			continue
		}
		tag := ""
		if fields[index].Tag != nil {
			tag, _ = strconv.Unquote(fields[index].Tag.Value)
		}
		name, tagged := reflect.StructTag(tag).Lookup("json")
		if name == "-" {
			continue
		}
		if structure.Field(index).Exported() || tagged {
			return true
		}
	}
	return false
}
