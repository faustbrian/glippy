package rules

import (
	"errors"
	"fmt"
	"go/ast"
	"go/types"
	"reflect"
	"slices"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/tools/go/types/typeutil"
)

type unsupportedMarshalRule struct{}

// NewUnsupportedMarshalRule constructs the rule for json and xml encoding of
// values whose type the encoder cannot represent.
func NewUnsupportedMarshalRule() Rule {
	return unsupportedMarshalRule{}
}

func (unsupportedMarshalRule) Metadata() Metadata {
	return Metadata{
		ID: "unsupported-marshal",
		Summary: "detects json and xml encoding of channels, functions, and other unsupported types",
		Documentation: "encoding/json and encoding/xml cannot encode channels, functions, complex numbers, and, for json, maps whose keys are neither basic types nor text marshalers. Passing a value that is or reaches such a type through exported fields returns an error at run time every time. Staticcheck reports the same mistake as SA1026, and this rule follows its static model of both encoders: field visibility, tags, embedding, Marshaler and TextMarshaler implementations, and pointer receivers that only apply to addressable values.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only direct calls to json.Marshal, json.MarshalIndent, xml.Marshal, xml.MarshalIndent, and the Encode methods of json.Encoder and xml.Encoder are checked, on the static type of the argument.",
			"An argument of interface type is not checked, because its dynamic type is unknown.",
			"For xml, struct tag errors that encoding/xml would report are not reported here; go vet's structtag check covers them.",
		},
		Examples: []Example{
			{
				Title: "Exclude fields that cannot be encoded",
				Incorrect: "type Job struct {\n\tDone chan struct{}\n}\njson.Marshal(job)",
				Correct: "type Job struct {\n\tDone chan struct{} `json:\"-\"`\n}\njson.Marshal(job)",
			},
		},
	}
}

func (unsupportedMarshalRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf(
			"unsupported-marshal requires a call expression and type information",
		)
	}
	format := marshalFormat(ctx.Info(), call)
	if format == "" || len(call.Args) == 0 {
		return nil, nil
	}
	value := marshalType{typ: ctx.Info().TypeOf(call.Args[0])}
	var failure *unsupportedType
	if format == "json" {
		failure = (&jsonModel{}).encoder(value, "x")
	} else {
		failure = (&xmlModel{}).value(value, "x")
	}
	if failure == nil || failure.aborted {
		return nil, nil
	}
	range_, err := ctx.Range(call.Args[0])
	if err != nil {
		return nil, err
	}
	kind := "unsupported"
	if failure.cyclic {
		kind = "cyclic"
	}
	message := fmt.Sprintf(
		"trying to marshal %s type %s",
		kind,
		types.TypeString(failure.typ, types.RelativeTo(ctx.Package())),
	)
	if failure.path != "x" {
		message += ", via " + failure.path
	}
	return []Finding{
		{
			MessageKey: "unsupported-marshal",
			Message: message,
			Range: range_,
			Help: "exclude the field with a \"-\" tag, change its type, or give the type a Marshal method",
		},
	}, nil
}

// marshalFormat returns json or xml when the call is one of the encoding
// entry points SA1026 checks.
func marshalFormat(info *types.Info, call *ast.CallExpr) string {
	function, ok := typeutil.Callee(info, call).(*types.Func)
	if !ok || function.Pkg() == nil {
		return ""
	}
	format := map[string]string{
		"encoding/json": "json",
		"encoding/xml": "xml",
	}[function.Pkg().Path()]
	signature := function.Type().(*types.Signature)
	if signature.Recv() == nil {
		if function.Name() == "Marshal" || function.Name() == "MarshalIndent" {
			return format
		}
		return ""
	}
	pointer, ok := signature.Recv().Type().(*types.Pointer)
	if !ok || function.Name() != "Encode" {
		return ""
	}
	if named, ok := pointer.Elem().(*types.Named); ok && named.Obj().Name() == "Encoder" {
		return format
	}
	return ""
}

// marshalType is a type together with whether the encoder sees it through an
// addressable value, which decides whether pointer-receiver marshal methods
// apply.
type marshalType struct {
	typ types.Type
	addressable bool
}

func (t marshalType) underlying() types.Type {
	return t.typ.Underlying()
}

func (t marshalType) elem() marshalType {
	switch underlying := t.underlying().(type) {
	case *types.Pointer:
		return marshalType{typ: underlying.Elem(), addressable: true}
	case *types.Slice:
		return marshalType{typ: underlying.Elem(), addressable: true}
	case *types.Array:
		return marshalType{typ: underlying.Elem(), addressable: t.addressable}
	default:
		return marshalType{typ: t.underlying().(*types.Map).Elem()}
	}
}

func (t marshalType) field(index int) (*types.Var, string, marshalType) {
	structure := t.underlying().(*types.Struct)
	field := structure.Field(index)
	return field, structure.Tag(
		index,
	), marshalType{typ: field.Type(), addressable: t.addressable}
}

func (t marshalType) isPointer() bool {
	_, ok := t.underlying().(*types.Pointer)
	return ok
}

func (t marshalType) isStruct() bool {
	_, ok := t.underlying().(*types.Struct)
	return ok
}

// marshals reports whether the type or, when it is addressable and not a
// pointer, its pointer has the method with the given signature shape.
func (t marshalType) marshals(method string, results ...string) bool {
	candidates := []types.Type{t.typ}
	if t.addressable && !t.isPointer() {
		candidates = append(candidates, types.NewPointer(t.typ))
	}
	for _, candidate := range candidates {
		object, _, _ := types.LookupFieldOrMethod(candidate, false, nil, method)
		function, ok := object.(*types.Func)
		if ok &&
			signatureShape(function.Type().(*types.Signature)) ==
				strings.Join(results, ",") {
			return true
		}
	}
	return false
}

// signatureShape renders a method signature's parameter and result types,
// such as "->[]byte,error" for MarshalText.
func signatureShape(signature *types.Signature) string {
	parts := make([]string, 0)
	for index := range signature.Params().Len() {
		parts = append(parts, types.TypeString(signature.Params().At(index).Type(), nil))
	}
	shape := strings.Join(parts, ",") + "->"
	parts = parts[:0]
	for index := range signature.Results().Len() {
		parts = append(parts, types.TypeString(signature.Results().At(index).Type(), nil))
	}
	return shape + strings.Join(parts, ",")
}

const (
	jsonMarshalerShape = "->[]byte,error"
	textMarshalerShape = "->[]byte,error"
	xmlMarshalerShape = "*encoding/xml.Encoder,encoding/xml.StartElement->error"
	xmlAttrMarshalerShape = "encoding/xml.Name->encoding/xml.Attr,error"
)

// unsupportedType describes why encoding fails. An aborted result means
// encoding/xml stops with a struct tag error first, which SA1026 leaves to
// go vet, so nothing is reported.
type unsupportedType struct {
	typ types.Type
	path string
	cyclic bool
	aborted bool
}

type seenTypes struct {
	addressable typeutil.Map
	other typeutil.Map
}

// visit records the type and reports whether it was already visited with the
// same addressability.
func (seen *seenTypes) visit(t marshalType) bool {
	table := &seen.other
	if t.addressable {
		table = &seen.addressable
	}
	if table.At(t.typ) != nil {
		return true
	}
	table.Set(t.typ, true)
	return false
}

// jsonModel follows encoding/json's encoder rules on static types, as
// Staticcheck's fakejson does.
type jsonModel struct {
	seen seenTypes
}

func (model *jsonModel) encoder(t marshalType, path string) *unsupportedType {
	if model.seen.visit(t) ||
		t.marshals("MarshalJSON", jsonMarshalerShape) ||
		t.marshals("MarshalText", textMarshalerShape) {
		return nil
	}
	switch underlying := t.underlying().(type) {
	case *types.Basic, *types.Interface:
		return nil
	case *types.Struct:
		return model.structure(t, path)
	case *types.Map:
		key := marshalType{typ: underlying.Key()}
		_, basic := key.underlying().(*types.Basic)
		_, parameter := key.typ.(*types.TypeParam)
		if !basic && !parameter && !key.marshals("MarshalText", textMarshalerShape) {
			return &unsupportedType{typ: t.typ, path: path}
		}
		return model.encoder(t.elem(), path + "[k]")
	case *types.Slice:
		element := t.elem()
		basic, ok := element.underlying().(*types.Basic)
		pointer := marshalType{typ: types.NewPointer(element.typ)}
		if ok &&
			basic.Kind() == types.Uint8 &&
			!pointer.marshals("MarshalJSON", jsonMarshalerShape) &&
			!pointer.marshals("MarshalText", textMarshalerShape) {
			return nil
		}
		return model.encoder(element, path + "[0]")
	case *types.Array:
		return model.encoder(t.elem(), path + "[0]")
	case *types.Pointer:
		return model.encoder(t.elem(), path)
	}
	return &unsupportedType{typ: t.typ, path: path}
}

type jsonField struct {
	name string
	tagged bool
	index []int
}

// structure walks the fields encoding/json encodes, breadth first through
// embedded structs, keeping the dominant field for each name.
func (model *jsonModel) structure(t marshalType, path string) *unsupportedType {
	type level struct {
		typ marshalType
		index []int
	}
	next := []level{{typ: t}}
	visited := map[types.Type]bool{}
	fields := make([]jsonField, 0)
	counts := map[types.Type]int{}
	for len(next) > 0 {
		current := next
		next = nil
		previous := counts
		counts = map[types.Type]int{}
		for _, entry := range current {
			if visited[entry.typ.typ] {
				continue
			}
			visited[entry.typ.typ] = true
			for index := range entry.typ.underlying().(*types.Struct).NumFields() {
				field, tag, fieldType := entry.typ.field(index)
				embedded := fieldType
				if embedded.isPointer() {
					embedded = embedded.elem()
				}
				if !field.Exported() &&
					(!field.Anonymous() || !embedded.isStruct()) {
					continue
				}
				tagName := reflect.StructTag(tag).Get("json")
				if tagName == "-" {
					continue
				}
				name, _, _ := strings.Cut(tagName, ",")
				if !validJSONName(name) {
					name = ""
				}
				fieldIndex := append(append([]int(nil), entry.index...), index)
				followed := fieldType
				if namedType(followed.typ) == "" && followed.isPointer() {
					followed = followed.elem()
				}
				if name != "" || !field.Anonymous() || !followed.isStruct() {
					record := jsonField{
						name: name,
						tagged: name != "",
						index: fieldIndex,
					}
					if name == "" {
						record.name = field.Name()
					}
					fields = append(fields, record)
					if previous[entry.typ.typ] > 1 {
						fields = append(fields, record)
					}
					continue
				}
				counts[followed.typ]++
				if counts[followed.typ] == 1 {
					next = append(next, level{typ: followed, index: fieldIndex})
				}
			}
		}
	}
	sort.SliceStable(
		fields,
		func(i, j int) bool {
			switch {
			case fields[i].name != fields[j].name:
				return fields[i].name < fields[j].name
			case len(fields[i].index) != len(fields[j].index):
				return len(fields[i].index) < len(fields[j].index)
			case fields[i].tagged != fields[j].tagged:
				return fields[i].tagged
			}
			return indexLess(fields[i].index, fields[j].index)
		},
	)
	kept := make([]jsonField, 0, len(fields))
	for start := 0; start < len(fields); {
		end := start + 1
		for end < len(fields) && fields[end].name == fields[start].name {
			end++
		}
		if end - start == 1 ||
			len(fields[start].index) != len(fields[start + 1].index) ||
			fields[start].tagged != fields[start + 1].tagged {
			kept = append(kept, fields[start])
		}
		start = end
	}
	sort.Slice(
		kept,
		func(i, j int) bool {
			return indexLess(kept[i].index, kept[j].index)
		},
	)
	for _, field := range kept {
		fieldType, fieldPath := fieldByIndex(t, field.index)
		if failure := model.encoder(fieldType, path + fieldPath); failure != nil {
			return failure
		}
	}
	return nil
}

func indexLess(left, right []int) bool {
	return slices.Compare(left, right) < 0
}

func validJSONName(name string) bool {
	if name == "" {
		return false
	}
	for _, character := range name {
		if !strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", character) &&
			!unicode.IsLetter(character) &&
			!unicode.IsDigit(character) {
			return false
		}
	}
	return true
}

func namedType(value types.Type) string {
	named, ok := types.Unalias(value).(*types.Named)
	if !ok {
		return ""
	}
	return named.Obj().Name()
}

// fieldByIndex follows a field index through embedded structs and pointers
// and returns the field's type and its path, such as .T7.T3.Ch.
func fieldByIndex(t marshalType, index []int) (marshalType, string) {
	var path strings.Builder
	for _, position := range index {
		if t.isPointer() {
			t = t.elem()
		}
		field, _, fieldType := t.field(position)
		path.WriteString("." + field.Name())
		t = fieldType
	}
	return t, path.String()
}

// xmlModel follows encoding/xml's encoder rules on static types, as
// Staticcheck's fakexml does. Tag errors stop the check without a report.
type xmlModel struct {
	seen seenTypes
}

const (
	xmlElement = 1 << iota
	xmlAttribute
	xmlCDATA
	xmlCharData
	xmlInnerXML
	xmlComment
	xmlAny
	xmlOmitEmpty
	xmlMode = xmlElement |
		xmlAttribute |
		xmlCDATA |
		xmlCharData |
		xmlInnerXML |
		xmlComment |
		xmlAny
)

type xmlField struct {
	index []int
	name string
	namespace string
	flags int
	parents []string
}

var errXMLTag = errors.New("xml tag error")

func (model *xmlModel) value(t marshalType, path string) *unsupportedType {
	if model.seen.visit(t) {
		return nil
	}
	seen := map[types.Type]bool{}
	for t.isPointer() {
		t = t.elem()
		if seen[t.typ] {
			return &unsupportedType{typ: t.typ, path: path, cyclic: true}
		}
		seen[t.typ] = true
	}
	if _, isInterface := t.underlying().(*types.Interface);
		isInterface ||
			t.marshals("MarshalXML", xmlMarshalerShape) ||
			t.marshals("MarshalText", textMarshalerShape) {
		return nil
	}
	if (isSliceOrArray(t)) && !isByteSequence(t) {
		return model.value(t.elem(), path + "[0]")
	}
	fields, err := xmlFields(t)
	if err != nil {
		return &unsupportedType{aborted: true}
	}
	for _, field := range fields {
		if field.flags & xmlAttribute == 0 {
			continue
		}
		fieldType, fieldPath := xmlFieldByIndex(t, field.index)
		if failure := model.attribute(fieldType, path + fieldPath); failure != nil {
			return failure
		}
	}
	if !t.isStruct() {
		return xmlSimple(t, path)
	}
	for _, field := range fields {
		fieldType, fieldPath := xmlFieldByIndex(t, field.index)
		switch field.flags & xmlMode {
		case xmlAttribute, xmlCDATA, xmlCharData, xmlComment:
			continue
		case xmlInnerXML:
			if xmlInnerBytes(fieldType) {
				continue
			}
		}
		if failure := model.value(fieldType, path + fieldPath); failure != nil {
			return failure
		}
	}
	return nil
}

func xmlInnerBytes(t marshalType) bool {
	for t.isPointer() {
		t = t.elem()
	}
	slice, ok := t.typ.(*types.Slice)
	return ok && types.Identical(slice.Elem(), types.Typ[types.Byte]) ||
		types.Identical(t.typ, types.Typ[types.String])
}

func (model *xmlModel) attribute(t marshalType, path string) *unsupportedType {
	if t.marshals("MarshalXMLAttr", xmlAttrMarshalerShape) ||
		t.marshals("MarshalText", textMarshalerShape) {
		return nil
	}
	if t.isPointer() {
		t = t.elem()
	}
	if _, ok := t.underlying().(*types.Slice); ok && !isByteSequence(t) {
		return model.attribute(t.elem(), path + "[0]")
	}
	if namedPath(t.typ) == "encoding/xml.Attr" {
		return nil
	}
	return xmlSimple(t, path)
}

func xmlSimple(t marshalType, path string) *unsupportedType {
	switch t.underlying().(type) {
	case *types.Basic, *types.Interface:
		return nil
	case *types.Slice, *types.Array:
		if isByteSequence(t) {
			return nil
		}
	}
	return &unsupportedType{typ: t.typ, path: path}
}

func isSliceOrArray(t marshalType) bool {
	switch t.underlying().(type) {
	case *types.Slice, *types.Array:
		return true
	}
	return false
}

// isByteSequence reports whether a slice or array holds bytes.
func isByteSequence(t marshalType) bool {
	basic, ok := t.elem().underlying().(*types.Basic)
	return ok && basic.Kind() == types.Uint8
}

func namedPath(value types.Type) string {
	named, ok := types.Unalias(value).(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return ""
	}
	return named.Obj().Pkg().Path() + "." + named.Obj().Name()
}

// xmlFields returns the fields encoding/xml encodes for a struct, flattening
// embedded structs and resolving name conflicts as encoding/xml does.
func xmlFields(t marshalType) ([]xmlField, error) {
	if !t.isStruct() || namedPath(t.typ) == "encoding/xml.Name" {
		return nil, nil
	}
	fields := make([]xmlField, 0)
	for index := range t.underlying().(*types.Struct).NumFields() {
		field, tag, fieldType := t.field(index)
		xmlTag := reflect.StructTag(tag).Get("xml")
		if !field.Exported() && !field.Anonymous() || xmlTag == "-" {
			continue
		}
		embedded := fieldType
		if embedded.isPointer() {
			embedded = embedded.elem()
		}
		if field.Anonymous() && embedded.isStruct() {
			inner, err := xmlFields(embedded)
			if err != nil {
				return nil, err
			}
			for _, innerField := range inner {
				innerField.index = append([]int{index}, innerField.index...)
				if fields, err = addXMLField(fields, innerField); err != nil {
					return nil, err
				}
			}
			continue
		}
		parsed, err := parseXMLField(field, xmlTag, index)
		if err != nil {
			return nil, err
		}
		if field.Name() == "XMLName" {
			continue
		}
		if fields, err = addXMLField(fields, parsed); err != nil {
			return nil, err
		}
	}
	return fields, nil
}

func parseXMLField(field *types.Var, tag string, index int) (xmlField, error) {
	parsed := xmlField{index: []int{index}}
	if space := strings.Index(tag, " "); space >= 0 {
		parsed.namespace, tag = tag[:space], tag[space + 1:]
	}
	tokens := strings.Split(tag, ",")
	tag = tokens[0]
	if len(tokens) == 1 {
		parsed.flags = xmlElement
	} else {
		options := map[string]int{
			"attr": xmlAttribute,
			"cdata": xmlCDATA,
			"chardata": xmlCharData,
			"innerxml": xmlInnerXML,
			"comment": xmlComment,
			"any": xmlAny,
			"omitempty": xmlOmitEmpty,
		}
		for _, option := range tokens[1:] {
			parsed.flags |= options[option]
		}
		switch mode := parsed.flags & xmlMode; mode {
		case 0:
			parsed.flags |= xmlElement
		case xmlAttribute,
			xmlCDATA,
			xmlCharData,
			xmlInnerXML,
			xmlComment,
			xmlAny,
			xmlAny | xmlAttribute:
			if field.Name() == "XMLName" || tag != "" && mode != xmlAttribute {
				return xmlField{}, errXMLTag
			}
		default:
			return xmlField{}, errXMLTag
		}
		if parsed.flags & xmlMode == xmlAny {
			parsed.flags |= xmlElement
		}
		if parsed.flags & xmlOmitEmpty != 0 &&
			parsed.flags & (xmlElement | xmlAttribute) == 0 {
			return xmlField{}, errXMLTag
		}
	}
	if parsed.namespace != "" && tag == "" {
		return xmlField{}, errXMLTag
	}
	if field.Name() == "XMLName" {
		parsed.name = tag
		return parsed, nil
	}
	fieldType := marshalType{typ: field.Type()}
	if tag == "" {
		parsed.name = field.Name()
		if name := xmlTypeName(fieldType); name != "" {
			parsed.name = name
		}
		return parsed, nil
	}
	parents := strings.Split(tag, ">")
	if parents[0] == "" {
		parents[0] = field.Name()
	}
	if parents[len(parents) - 1] == "" || len(parents) > 1 && parsed.flags & xmlElement == 0 {
		return xmlField{}, errXMLTag
	}
	parsed.name = parents[len(parents) - 1]
	parsed.parents = parents[:len(parents) - 1]
	if name := xmlTypeName(fieldType);
		parsed.flags & xmlElement != 0 && name != "" && name != parsed.name {
		return xmlField{}, errXMLTag
	}
	return parsed, nil
}

// xmlTypeName returns the element name a struct type declares through its
// XMLName field's tag, or "" when it declares none.
func xmlTypeName(t marshalType) string {
	seen := map[types.Type]bool{}
	for t.isPointer() {
		t = t.elem()
		if seen[t.typ] {
			return ""
		}
		seen[t.typ] = true
	}
	if !t.isStruct() {
		return ""
	}
	for index := range t.underlying().(*types.Struct).NumFields() {
		field, tag, _ := t.field(index)
		if field.Name() != "XMLName" {
			continue
		}
		parsed, err := parseXMLField(field, reflect.StructTag(tag).Get("xml"), index)
		if err != nil {
			return ""
		}
		return parsed.name
	}
	return ""
}

// addXMLField adds a field unless a shallower field with a conflicting name
// hides it; a conflict at the same depth is a tag error.
func addXMLField(fields []xmlField, added xmlField) ([]xmlField, error) {
	conflicts := make([]int, 0)
	for position, existing := range fields {
		if existing.flags & xmlMode != added.flags & xmlMode ||
			existing.namespace != "" &&
				added.namespace != "" &&
				existing.namespace != added.namespace ||
			!xmlPathsConflict(existing, added) {
			continue
		}
		conflicts = append(conflicts, position)
	}
	for _, position := range conflicts {
		if len(fields[position].index) < len(added.index) {
			return fields, nil
		}
		if len(fields[position].index) == len(added.index) {
			return nil, errXMLTag
		}
	}
	for position := len(conflicts) - 1; position >= 0; position-- {
		fields = append(fields[:conflicts[position]], fields[conflicts[position] + 1:]...)
	}
	return append(fields, added), nil
}

func xmlPathsConflict(existing, added xmlField) bool {
	shared := min(len(existing.parents), len(added.parents))
	for position := range shared {
		if existing.parents[position] != added.parents[position] {
			return false
		}
	}
	switch {
	case len(existing.parents) > len(added.parents):
		return existing.parents[len(added.parents)] == added.name
	case len(existing.parents) < len(added.parents):
		return added.parents[len(existing.parents)] == existing.name
	}
	return existing.name == added.name
}

func xmlFieldByIndex(t marshalType, index []int) (marshalType, string) {
	var path strings.Builder
	for position, fieldIndex := range index {
		if position > 0 && t.isPointer() && t.elem().isStruct() {
			t = t.elem()
		}
		field, _, fieldType := t.field(fieldIndex)
		path.WriteString("." + field.Name())
		t = fieldType
	}
	return t, path.String()
}
