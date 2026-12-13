package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/tools/go/types/typeutil"
)

type persistedIotaEnumRule struct{}

// NewPersistedIotaEnumRule constructs the rule for struct fields encoded
// under an encoding tag whose type numbers its constants with iota.
func NewPersistedIotaEnumRule() Rule {
	return persistedIotaEnumRule{}
}

// encodingTagMethods maps each struct tag key whose encoder writes an
// integer enum as its number to the methods that make the encoder write the
// type some other way. For json, encoding/json/v2 honors each method on
// the type or its pointer; the v1 API honors a pointer method only on an
// addressable value.
var encodingTagMethods = map[string][]string{
	"json": {"MarshalJSON", "MarshalJSONTo", "MarshalText", "AppendText"},
	"xml": {"MarshalXML", "MarshalXMLAttr", "MarshalText"},
	"yaml": {"MarshalYAML", "MarshalText"},
	"toml": {"MarshalTOML", "MarshalText"},
	"db": {"Value"},
	"bson": {"MarshalBSONValue"},
	"msgpack": {"MarshalMsgpack", "EncodeMsgpack", "MarshalBinary", "MarshalText"},
}

// jsonMapKeyMethods are the methods that make some encoding/json encoder
// write a map key as text rather than as its number.
var jsonMapKeyMethods = []string{"MarshalText", "AppendText", "MarshalJSON", "MarshalJSONTo"}

// encodingTagKeys lists the keys of encodingTagMethods in a fixed order.
var encodingTagKeys = []string{"json", "xml", "yaml", "toml", "db", "bson", "msgpack"}

func (persistedIotaEnumRule) Metadata() Metadata {
	return Metadata{
		ID: "persisted-iota-enum",
		Summary: "detects struct fields encoded under a json, db or similar tag whose integer enum type numbers its constants with iota",
		Documentation: "A struct field with a json, xml, yaml, toml, db, bson or msgpack tag is written out as its number when its type is a defined integer type. When that type's constants are numbered with iota, inserting a constant anywhere but at the end, or reordering them, renumbers every later constant: rows, messages and cached payloads written before the change silently change meaning, and nothing fails to compile. Give each constant an explicit value, or make the type encode by name with MarshalText (or Value for database/sql) so stored values do not depend on declaration order.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresDependencySyntax: true,
		Categories: []Category{CategoryCorrectness, CategoryMaintainability},
		KnownLimitations: []string{
			"Only struct tags count as evidence that a value is stored or sent: values passed to database/sql, encoders or caches directly, and untagged fields of encoded structs, are not seen.",
			"The field's type counts after removing pointers, slices, arrays and map values. Map keys count only under a json tag, where encoding/json writes an integer key as its number unless a method writes it as text. When the field's package passes encoding/json's Marshal, MarshalIndent or Encoder.Encode a value whose static type reaches the field, through pointers, slices, arrays, map values and the struct fields v1 writes under its embedding and duplicate-name rules, a key type is not reported only when it has MarshalText on the value, or AppendText on the value in a build whose v1 API is built on v2; the v1 API ignores pointer methods, MarshalJSON and MarshalJSONTo on keys, and its legacy encoder in a build with GOEXPERIMENT=nojsonv2 also ignores AppendText. For any other field a key type with MarshalText, AppendText, MarshalJSON or MarshalJSONTo on the type or its pointer is not reported, because encoding/json/v2 writes it as text. A struct the v1 API writes from another package, through an interface value such as an any parameter, or through a type with a json method, including one promoted from an embedded field, is therefore a missed case, as is a key in an embedded field. Keys under the other tags, whose encoders treat them differently, and types nested inside other named types are not followed.",
			"The enum type must be declared in the field's own module, and its declaring package must be in the load with its syntax; enums from other modules are not checked.",
			"A type is an iota enum when at least two of its constants are declared in its own package and at least one takes its value from an expression that uses iota, including implicit repetition of such a specification.",
			"A type with a method that changes how the tag's encoder writes it, such as MarshalJSON, MarshalJSONTo, MarshalText or AppendText for json, or Value for db, is not reported for that tag. The methods are matched by name, on the type or its pointer. The v1 json API honors a pointer method only when the field is addressable, so a struct marshaled by value still writes such a field as its number, and the legacy v1 encoder in a build with GOEXPERIMENT=nojsonv2 ignores AppendText and MarshalJSONTo; both are missed cases.",
			"A tag whose value for the key is exactly \"-\" excludes the field from that encoder and is not reported; \"-,\" names the field \"-\" and is reported. An unexported field that is not embedded is not reported, because the standard library and the common encoders do not write it; one written by a tool that does, such as tinylib/msgp with -unexported, is a missed case. Under a json tag an embedded field with an unexported name, which is the name of its type or alias, also a generic alias instance, is not reported either, for its value or its map keys: encoding/json v1 ignores it when its type, after removing one pointer, is not a struct, and v2 refuses to marshal it. Other tags still report it, because encoding/xml writes it. Test files are not checked.",
			"No fix is offered: whether to freeze the current numbers or switch to names depends on what is already stored.",
		},
		Examples: []Example{
			{
				Title: "Freeze the stored numbers",
				Incorrect: "type Status int\n\nconst (\n\tPending Status = iota\n\tShipped\n)\n\ntype Order struct {\n\tStatus Status `json:\"status\"`\n}",
				Correct: "type Status int\n\nconst (\n\tPending Status = 0\n\tShipped Status = 1\n)\n\ntype Order struct {\n\tStatus Status `json:\"status\"`\n}",
			},
		},
	}
}

func (persistedIotaEnumRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("persisted-iota-enum requires type information")
	}
	module := packageModulePath(ctx)
	if module == "" {
		return []PackageFinding{}, nil
	}
	finder := iotaEnumFinder{
		ctx: ctx,
		module: module,
		modules: make(map[string]string),
		enums: make(map[*types.TypeName]*types.Const),
	}
	views, _ := ctx.ProgramPackages()
	for _, view := range views {
		finder.modules[view.PackageID()] = view.ModulePath()
	}
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !file.Target() || !nonTestSyntax(file) {
			continue
		}
		var failure error
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				structure, ok := node.(*ast.StructType)
				if !ok || failure != nil {
					return failure == nil
				}
				for _, field := range structure.Fields.List {
					finding, found, err := finder.check(file, field)
					if err != nil {
						failure = err
						return false
					}
					if found {
						findings = append(findings, finding)
					}
				}
				return true
			},
		)
		if failure != nil {
			return nil, failure
		}
	}
	return findings, nil
}

type iotaEnumFinder struct {
	ctx *PackageContext
	module string
	// modules maps each loaded package ID to its module path, which
	// dependency views do not record.
	modules map[string]string
	// enums maps each checked type to its first iota constant, or nil when
	// the type is not an iota enum.
	enums map[*types.TypeName]*types.Const
	// jsonV1 is encoding/json when the package passes a value to one of
	// its encoders, and jsonV1Fields holds the struct fields those values
	// write, once jsonResolved is set. jsonV1Types holds the types already
	// followed.
	jsonV1 *types.Package
	jsonV1Fields map[*types.Var]bool
	jsonV1Types typeutil.Map
	jsonResolved bool
}

// check reports a field whose tag encodes an iota enum by its number.
func (f *iotaEnumFinder) check(file PackageFile, field *ast.Field) (PackageFinding, bool, error) {
	// The standard library and the common encoders do not write an
	// unexported field that is not embedded.
	if field.Tag == nil ||
		len(field.Names) > 0 && !slices.ContainsFunc(field.Names, (*ast.Ident).IsExported) {
		return PackageFinding{}, false, nil
	}
	// A tag that parsed is a valid string literal, so unquoting it succeeds.
	tag, _ := strconv.Unquote(field.Tag.Value)
	named, mapKeys := encodedNamedTypes(f.ctx.Info().TypeOf(field.Type))
	if constant := f.iotaConstant(named); constant != nil {
		for _, key := range encodingTagKeys {
			value, present := reflect.StructTag(tag).Lookup(key)
			// Only the exact value "-" omits a field; "-," names it "-".
			if !present ||
				value == "-" ||
				key == "json" && unexportedEmbedded(field) ||
				hasAnyMethod(named, encodingTagMethods[key]) {
				continue
			}
			return iotaEnumFinding(
				file,
				field,
				key + " tag as a number",
				named,
				constant,
			)
		}
	}
	// encoding/json writes an integer map key as its decimal number unless
	// the key type has a method that writes it as text, and which methods
	// count depends on the API; see jsonKeyAsText.
	if value, present := reflect.StructTag(tag).Lookup("json");
		present && value != "-" && !unexportedEmbedded(field) {
		for _, mapKey := range mapKeys {
			constant := f.iotaConstant(mapKey)
			if constant == nil || f.jsonKeyAsText(field, mapKey) {
				continue
			}
			return iotaEnumFinding(
				file,
				field,
				"json tag with " +
					mapKey.Obj().Name() +
					" map keys written as numbers",
				mapKey,
				constant,
			)
		}
	}
	return PackageFinding{}, false, nil
}

// unexportedEmbedded reports whether the field is embedded under an
// unexported name, which is the name of its type or alias after removing
// one pointer and any type arguments. encoding/json v1 ignores such a
// field when that type is not a struct, and v2 refuses to marshal it, so
// neither writes it; check asks only about integer types and maps, which
// are never structs. encoding/xml writes it. An embedded type from another
// package is always exported.
func unexportedEmbedded(field *ast.Field) bool {
	if len(field.Names) > 0 {
		return false
	}
	type_ := field.Type
	if pointer, ok := type_.(*ast.StarExpr); ok {
		type_ = pointer.X
	}
	switch instance := type_.(type) {
	case *ast.IndexExpr:
		type_ = instance.X
	case *ast.IndexListExpr:
		type_ = instance.X
	}
	name, ok := type_.(*ast.Ident)
	return ok && !name.IsExported()
}

// jsonKeyAsText reports whether the json encoder writes the map key type
// of the field as text. The v2 API honors MarshalText,
// AppendText, MarshalJSON and MarshalJSONTo on the key or its pointer. The
// v1 API never takes a key's address and ignores MarshalJSON and
// MarshalJSONTo, so it honors only MarshalText on the value and, when it
// is built on v2, AppendText on the value. The v1 rules apply when the
// package passes encoding/json a value whose static type reaches the
// field, which proves that v1 writes it; otherwise v2's apply, so a value
// passed as an interface or written from another package is missed.
func (f *iotaEnumFinder) jsonKeyAsText(field *ast.Field, key *types.Named) bool {
	if !f.jsonResolved {
		f.jsonResolved = true
		f.jsonV1Fields = make(map[*types.Var]bool)
		f.findJSONV1Writes()
	}
	written := slices.ContainsFunc(
		field.Names,
		func(name *ast.Ident) bool {
			variable, _ := f.ctx.Info().Defs[name].(*types.Var)
			return f.jsonV1Fields[variable]
		},
	)
	if !written {
		return hasAnyMethod(key, jsonMapKeyMethods)
	}
	methods := types.NewMethodSet(key)
	if methods.Lookup(key.Obj().Pkg(), "MarshalText") != nil {
		return true
	}
	// The v1 API built on v2 declares DefaultOptionsV1; the legacy encoder
	// of a build without the jsonv2 experiment, such as one with
	// GOEXPERIMENT=nojsonv2, does not and ignores AppendText.
	return f.jsonV1.Scope().Lookup("DefaultOptionsV1") != nil &&
		methods.Lookup(key.Obj().Pkg(), "AppendText") != nil
}

// findJSONV1Writes records encoding/json and the structs written by each
// call in the package's non-test files to its Marshal, MarshalIndent or
// Encoder.Encode.
func (f *iotaEnumFinder) findJSONV1Writes() {
	inspect := func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		var name *ast.Ident
		switch function := ast.Unparen(call.Fun).(type) {
		case *ast.Ident:
			name = function
		case *ast.SelectorExpr:
			name = function.Sel
		default:
			return true
		}
		function, ok := f.ctx.Info().Uses[name].(*types.Func)
		if !ok || function.Pkg() == nil || function.Pkg().Path() != "encoding/json" {
			return true
		}
		method := function.Signature().Recv() != nil
		if method && function.Name() == "Encode" ||
			!method &&
				slices.Contains(
					[]string{"Marshal", "MarshalIndent"},
					function.Name(),
				) {
			f.jsonV1 = function.Pkg()
			f.addJSONV1Structs(f.ctx.Info().TypeOf(call.Args[0]))
		}
		return true
	}
	for _, file := range f.ctx.Files() {
		if nonTestSyntax(file) {
			ast.Inspect(file.Syntax(), inspect)
		}
	}
}

// addJSONV1Structs records the struct fields the v1 API writes for a
// value of the type, through pointers, slices, arrays and map values. It
// stops at a type with a json method, also one promoted from an embedded
// field, whose output it cannot see, and at a type it already followed.
func (f *iotaEnumFinder) addJSONV1Structs(type_ types.Type) {
	for f.jsonV1Types.At(type_) == nil {
		f.jsonV1Types.Set(type_, true)
		switch current := type_.(type) {
		case *types.Alias:
			type_ = types.Unalias(current)
		case *types.Named:
			if hasAnyMethod(current, jsonMapKeyMethods) {
				return
			}
			type_ = current.Underlying()
		case *types.Pointer:
			type_ = current.Elem()
		case *types.Slice:
			type_ = current.Elem()
		case *types.Array:
			type_ = current.Elem()
		case *types.Map:
			type_ = current.Elem()
		case *types.Struct:
			methods := types.NewMethodSet(types.NewPointer(current))
			for _, name := range jsonMapKeyMethods {
				if methods.Lookup(nil, name) != nil {
					return
				}
			}
			for _, field := range jsonV1StructFields(current) {
				f.jsonV1Fields[field] = true
				f.addJSONV1Structs(field.Type())
			}
			return
		default:
			return
		}
	}
}

// jsonV1Field is a field the v1 API may write under a name, with the
// depth of embedding it is promoted from.
type jsonV1Field struct {
	field *types.Var
	depth int
	tagged bool
}

// jsonV1StructFields returns the fields the v1 API writes for the struct.
// Like encoding/json, it flattens untagged embedded structs level by
// level, skipping a struct already flattened at a shallower level, skips
// fields tagged "-", unexported non-embedded fields and unexported
// embedded non-structs, and for each name keeps the shallowest field,
// else the one shallowest field whose tag names it, else none.
func jsonV1StructFields(structure *types.Struct) []*types.Var {
	candidates := make(map[string][]jsonV1Field)
	names := make([]string, 0)
	visited := make(map[*types.Struct]bool)
	level := []*types.Struct{structure}
	for depth := 0; len(level) > 0; depth++ {
		next := make([]*types.Struct, 0)
		for _, current := range level {
			if visited[current] {
				continue
			}
			for index := range current.NumFields() {
				field := current.Field(index)
				tag := reflect.StructTag(current.Tag(index)).Get("json")
				name, _, _ := strings.Cut(tag, ",")
				// The legacy encoder files a field whose tag name it rejects
				// under the field's own name, and the v2-based one may not, so
				// such a struct's fields are not known in both builds.
				if name != "" && !validJSONTagName(name) {
					return nil
				}
				embedded := field.Type()
				if pointer, ok := embedded.(*types.Pointer); ok {
					embedded = pointer.Elem()
				}
				inner, isStruct := embedded.Underlying().(*types.Struct)
				switch {
				case tag == "-",
					!field.Exported() && !(field.Embedded() && isStruct):
					continue
				case field.Embedded() && name == "" && isStruct:
					next = append(next, inner)
					continue
				}
				tagged := name != ""
				if !tagged {
					name = field.Name()
				}
				if candidates[name] == nil {
					names = append(names, name)
				}
				candidates[name] = append(
					candidates[name],
					jsonV1Field{field: field, depth: depth, tagged: tagged},
				)
			}
		}
		// A struct embedded twice at one level is flattened twice, so its
		// fields tie, as encoding/json makes them.
		for _, current := range level {
			visited[current] = true
		}
		level = next
	}
	fields := make([]*types.Var, 0, len(names))
	for _, name := range names {
		// Candidates are appended level by level, so the first is shallowest.
		group := candidates[name]
		shallowest := make([]jsonV1Field, 0)
		tagged := make([]jsonV1Field, 0)
		for _, candidate := range group {
			if candidate.depth == group[0].depth {
				shallowest = append(shallowest, candidate)
				if candidate.tagged {
					tagged = append(tagged, candidate)
				}
			}
		}
		switch {
		case len(shallowest) == 1:
			fields = append(fields, shallowest[0].field)
		case len(tagged) == 1:
			fields = append(fields, tagged[0].field)
		}
	}
	return fields
}

// validJSONTagName reports whether the legacy encoding/json accepts the
// name of a json tag, as its isValidTag does.
func validJSONTagName(name string) bool {
	for _, character := range name {
		if !strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", character) &&
			!unicode.IsLetter(character) &&
			!unicode.IsDigit(character) {
			return false
		}
	}
	return true
}

// nonTestSyntax reports whether the file has syntax and is not a test file.
func nonTestSyntax(file PackageFile) bool {
	return file.Syntax() != nil &&
		file.Source() != nil &&
		!strings.HasSuffix(file.Source().Path(), "_test.go")
}

// iotaEnumFinding reports a field whose encoding, as described, writes the
// iota enum's numbers.
func iotaEnumFinding(
	file PackageFile,
	field *ast.Field,
	encoding string,
	named *types.Named,
	constant *types.Const,
) (PackageFinding, bool, error) {
	var anchor ast.Node = field.Type
	label := "embedded field"
	// check skips a field with names only when none is exported.
	if index := slices.IndexFunc(field.Names, (*ast.Ident).IsExported); index >= 0 {
		anchor = field.Names[index]
		label = "field " + field.Names[index].Name
	}
	range_, err := file.Range(anchor)
	if err != nil {
		return PackageFinding{}, false, err
	}
	return PackageFinding{
		File: file,
		Finding: Finding{
			MessageKey: "persisted-iota-enum",
			Message: fmt.Sprintf(
				"%s is encoded under its %s, but %s numbers its constants with iota from %s, so inserting or reordering a constant changes values already stored or sent",
				label,
				encoding,
				named.Obj().Name(),
				constant.Name(),
			),
			Range: range_,
			Help: "give each constant an explicit value, or encode the type by name with MarshalText",
		},
	}, true, nil
}

// encodedNamedTypes returns the defined integer type a field encodes,
// looking through pointers, slices, arrays and map values, and the defined
// integer key types of the maps it passes on the way.
func encodedNamedTypes(type_ types.Type) (*types.Named, []*types.Named) {
	mapKeys := make([]*types.Named, 0)
	for {
		switch current := types.Unalias(type_).(type) {
		case *types.Pointer:
			type_ = current.Elem()
		case *types.Slice:
			type_ = current.Elem()
		case *types.Array:
			type_ = current.Elem()
		case *types.Map:
			if key := integerNamedType(current.Key()); key != nil {
				mapKeys = append(mapKeys, key)
			}
			type_ = current.Elem()
		default:
			return integerNamedType(current), mapKeys
		}
	}
}

// integerNamedType returns the type when it is a non-generic defined integer
// type declared in a package, or nil.
func integerNamedType(type_ types.Type) *types.Named {
	named, ok := types.Unalias(type_).(*types.Named)
	if !ok {
		return nil
	}
	basic, ok := named.Underlying().(*types.Basic)
	if !ok ||
		basic.Info() & types.IsInteger == 0 ||
		named.TypeParams().Len() > 0 ||
		named.Obj().Pkg() == nil {
		return nil
	}
	return named
}

// hasAnyMethod reports whether the type or a pointer to it has one of the
// named methods.
func hasAnyMethod(named *types.Named, names []string) bool {
	methods := types.NewMethodSet(types.NewPointer(named))
	for _, name := range names {
		if methods.Lookup(named.Obj().Pkg(), name) != nil {
			return true
		}
	}
	return false
}

// iotaConstant returns the first constant of the type whose value uses iota
// when the type is an iota enum of the field's module, or nil, also for a
// nil type.
func (f *iotaEnumFinder) iotaConstant(named *types.Named) *types.Const {
	if named == nil {
		return nil
	}
	object := named.Obj()
	if constant, found := f.enums[object]; found {
		return constant
	}
	var constant *types.Const
	if info, files, ok := f.declaringPackage(object.Pkg()); ok {
		constant = firstIotaConstant(info, files, object.Type())
	}
	f.enums[object] = constant
	return constant
}

// declaringPackage returns the syntax of the package that declares a type,
// when it is the current package or a dependency in the same module.
func (f *iotaEnumFinder) declaringPackage(
	package_ *types.Package,
) (*types.Info, []*ast.File, bool) {
	if package_ == f.ctx.Package() {
		files := make([]*ast.File, 0)
		for _, file := range f.ctx.Files() {
			files = append(files, file.Syntax())
		}
		return f.ctx.Info(), files, true
	}
	for _, dependency := range f.ctx.Dependencies() {
		if dependency.Package() != package_ ||
			f.modules[dependency.PackageID()] != f.module {
			continue
		}
		files := make([]*ast.File, 0)
		for _, file := range dependency.Files() {
			files = append(files, file.Syntax())
		}
		return dependency.Info(), files, true
	}
	return nil, nil, false
}

// firstIotaConstant returns the first constant of the type that takes its
// value from an expression using iota, when the package declares at least
// two constants of the type, or nil.
func firstIotaConstant(info *types.Info, files []*ast.File, type_ types.Type) *types.Const {
	var first *types.Const
	count := 0
	for _, file := range files {
		for _, declaration := range file.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.CONST {
				continue
			}
			var values []ast.Expr
			for _, spec := range general.Specs {
				valueSpec := spec.(*ast.ValueSpec)
				if len(valueSpec.Values) > 0 {
					values = valueSpec.Values
				}
				usesIota := expressionsUseIota(info, values)
				for _, name := range valueSpec.Names {
					constant, ok := info.Defs[name].(*types.Const)
					if !ok || !types.Identical(constant.Type(), type_) {
						continue
					}
					count++
					if usesIota && (first == nil || first.Name() == "_") {
						first = constant
					}
				}
			}
		}
	}
	if count < 2 {
		return nil
	}
	return first
}

func expressionsUseIota(info *types.Info, expressions []ast.Expr) bool {
	iota := types.Universe.Lookup("iota")
	found := false
	for _, expression := range expressions {
		ast.Inspect(
			expression,
			func(node ast.Node) bool {
				identifier, ok := node.(*ast.Ident)
				if ok && info.Uses[identifier] == iota {
					found = true
				}
				return !found
			},
		)
	}
	return found
}
