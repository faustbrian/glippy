package rules

import (
	"fmt"
	"go/ast"
	"go/token"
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
		Documentation: "Embedding a type promotes its methods to the outer struct. When the embedded type, most often time.Time, implements json.Marshaler or encoding.TextMarshaler, encoding/json finds the promoted method on the outer struct and encodes only the embedded value, silently dropping every other field. Decoding through a promoted UnmarshalJSON or UnmarshalText fills only the embedded value the same way. The rule reports an embedded field that promotes such a method to a struct that has other exported fields, or embedded fields encoding/json descends into, and does not declare the method itself.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only named struct types declared in the file are checked, not anonymous struct types.",
			"A struct whose only other fields are unexported, tagged json:\"-\", or embedded non-struct types that are unexported is not reported, because encoding/json would drop those fields anyway.",
			"A promoted method declared in the same package whose body is a single return of a nil result and a provably non-nil error, errors.New, fmt.Errorf, or a package-level variable initialized with one, is a guard that refuses to encode a private value and is not reported, because the outer struct then refuses too. Nor is a promoted method of a type that also implements fmt.Formatter and slog.LogValuer, a mixin that redacts the value on every channel.",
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
				!redactingMixin(method) {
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
				syntax,
				returned.Results[len(returned.Results) - 1],
			)
		}
	}
	return false
}

// redactingMixin reports whether the type that declares method also has, in
// its pointer method set, a Format method satisfying fmt.Formatter and a
// LogValue method satisfying slog.LogValuer. A type that controls its
// formatting, its structured logging and its JSON encoding is a mixin that
// redacts the value on every channel, so promoting its marshaler hides the
// outer fields on purpose.
func redactingMixin(method *types.Func) bool {
	signature, _ := method.Origin().Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return false
	}
	receiver := signature.Recv().Type()
	if pointer, isPointer := receiver.(*types.Pointer); isPointer {
		receiver = pointer.Elem()
	}
	named, _ := types.Unalias(receiver).(*types.Named)
	if named == nil {
		return false
	}
	methods := types.NewMethodSet(types.NewPointer(named))
	format := methodSignature(methods, "Format")
	logValue := methodSignature(methods, "LogValue")
	return format != nil &&
		format.Params().Len() == 2 &&
		format.Results().Len() == 0 &&
		namedTypeIs(format.Params().At(0).Type(), "fmt", "State") &&
		types.Identical(format.Params().At(1).Type(), types.Typ[types.Rune]) &&
		logValue != nil &&
		logValue.Params().Len() == 0 &&
		logValue.Results().Len() == 1 &&
		namedTypeIs(logValue.Results().At(0).Type(), "log/slog", "Value")
}

func methodSignature(methods *types.MethodSet, name string) *types.Signature {
	for index := range methods.Len() {
		object := methods.At(index).Obj()
		if object.Name() == name {
			signature, _ := object.Type().(*types.Signature)
			return signature
		}
	}
	return nil
}

func namedTypeIs(type_ types.Type, packagePath, name string) bool {
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == packagePath &&
		named.Obj().Name() == name
}

// provablyNonNilError reports whether expression is an error that cannot be
// nil: errors.New, fmt.Errorf, or a package-level variable declared in this
// package whose initializer is one of them.
func provablyNonNilError(info *types.Info, syntax *PackageSyntax, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if identifier, _ := expression.(*ast.Ident); identifier != nil {
		variable, _ := info.ObjectOf(identifier).(*types.Var)
		if variable == nil ||
			variable.Pkg() == nil ||
			variable.Parent() != variable.Pkg().Scope() {
			return false
		}
		return errorConstructorInitializer(info, syntax, variable)
	}
	call, _ := expression.(*ast.CallExpr)
	return call != nil && errorConstructor(info, call)
}

func errorConstructor(info *types.Info, call *ast.CallExpr) bool {
	object := restrictionCallObject(info, call)
	return exactPackageFunction(object, "errors", "New") ||
		exactPackageFunction(object, "fmt", "Errorf")
}

// errorConstructorInitializer reports whether the package-level variable is
// declared in syntax with errors.New or fmt.Errorf as its initializer.
func errorConstructorInitializer(
	info *types.Info,
	syntax *PackageSyntax,
	variable *types.Var,
) bool {
	for fileIndex := range syntax.Len() {
		for _, declaration := range syntax.At(fileIndex).Decls {
			general, _ := declaration.(*ast.GenDecl)
			if general == nil || general.Tok != token.VAR {
				continue
			}
			for _, spec := range general.Specs {
				value, _ := spec.(*ast.ValueSpec)
				if value == nil || len(value.Values) != len(value.Names) {
					continue
				}
				for index, name := range value.Names {
					if info.Defs[name] != variable {
						continue
					}
					call, _ := ast.Unparen(value.Values[index]).(*ast.CallExpr)
					return call != nil && errorConstructor(info, call)
				}
			}
		}
	}
	return false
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
