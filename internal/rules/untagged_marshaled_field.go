package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"reflect"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

type untaggedMarshaledFieldRule struct{}

// NewUntaggedMarshaledFieldRule constructs the opt-in rule that requires a
// codec tag on every exported field of a struct passed to that codec.
func NewUntaggedMarshaledFieldRule() Rule {
	return untaggedMarshaledFieldRule{}
}

func (untaggedMarshaledFieldRule) Metadata() Metadata {
	return Metadata{
		ID: "untagged-marshaled-field",
		Summary: "detects structs passed to a json, xml, yaml, toml, mapstructure or sqlx call that have an exported field without that codec's tag",
		Documentation: "encoding/json, encoding/xml and the other codecs fall back to the Go field name when a field has no tag, so renaming a Go field silently changes the wire or storage name, and the encoded names depend on Go naming rather than an agreed format. This restriction rule requires every exported field of a struct handed to one of these codecs, and of every struct reached through its fields, to carry that codec's tag; `json:\"-\"` and its equivalents count as a tag. It follows the musttag linter: the same codec functions and argument positions, the same skip for types that encode themselves, and only struct types declared in the module being checked.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryMaintainability, CategoryStyle},
		KnownLimitations: []string{
			"Only direct calls to the encoding/json, encoding/xml, gopkg.in/yaml.v3, github.com/BurntSushi/toml, github.com/mitchellh/mapstructure and github.com/jmoiron/sqlx functions and methods that musttag lists are checked, on the static type of the argument; a call through a function value or a wrapper is not.",
			"Named struct types declared outside the module being checked are not inspected, because their tags cannot be changed there; an anonymous struct is always inspected.",
			"A type whose value or pointer method set has the codec's marshaling method, or MarshalText or UnmarshalText, is skipped by method name, as musttag skips implementers of those interfaces; go vet checks the signatures.",
			"An embedded field needs no tag, but the struct it embeds is inspected, also when an unexported struct is embedded by value for a json, xml, toml or db codec; a field tagged with \"-\" is skipped together with its type.",
			"Unlike musttag, a package-level variable declared in another file is checked, a method expression such as (*json.Encoder).Encode(encoder, value) is read past its receiver argument, and for json, xml, toml and db the exported fields of an unexported struct embedded by value, which those codecs promote, are inspected. An unexported struct embedded through a pointer is skipped, although encoding/json encodes its fields.",
		},
		Examples: []Example{
			{
				Title: "Name every encoded field",
				Incorrect: "type Order struct {\n\tID string\n}\njson.Marshal(Order{ID: \"1\"})",
				Correct: "type Order struct {\n\tID string `json:\"id\"`\n}\njson.Marshal(Order{ID: \"1\"})",
			},
		},
	}
}

func (untaggedMarshaledFieldRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf(
			"untagged-marshaled-field requires a call expression and type information",
		)
	}
	codec, found := taggedCodecCall(ctx.Info(), call)
	if !found || codec.argument >= len(call.Args) {
		return nil, nil
	}
	argument := call.Args[codec.argument]
	argumentType := ctx.Info().TypeOf(argument)
	if argumentType == nil {
		return nil, nil
	}
	checker := untaggedFieldChecker{
		module: ctx.ModulePath(),
		local: ctx.Package().Path(),
		tag: codec.tag,
		methods: codec.methods,
		seen: make(map[string]bool),
	}
	field, structure, found := checker.untagged(argumentType)
	if !found {
		return nil, nil
	}
	range_, err := ctx.Range(argument)
	if err != nil {
		return nil, err
	}
	owner := "an anonymous struct"
	if named, ok := structure.(*types.Named); ok {
		owner = types.TypeString(
			named,
			func(pkg *types.Package) string {
				if pkg == ctx.Package() {
					return ""
				}
				return pkg.Name()
			},
		)
	}
	return []Finding{
		{
			MessageKey: "untagged-marshaled-field",
			Message: fmt.Sprintf(
				"exported field %s of %s has no %s tag, so %s uses the Go field name",
				field,
				owner,
				codec.tag,
				codec.name,
			),
			Range: range_,
			Help: fmt.Sprintf(
				"give every exported field a %s tag, or %s:\"-\" to leave it out",
				codec.tag,
				codec.tag,
			),
		},
	}, nil
}

type taggedCodec struct {
	name string
	tag string
	argument int
	methods []string
}

// taggedCodecFunctions lists musttag's built-in functions: the struct tag
// each one reads and the argument whose type it reads it from.
var taggedCodecFunctions = map[string]struct {
	tag string
	argument int
	encode bool
}{
	"encoding/json.Marshal": {"json", 0, true},
	"encoding/json.MarshalIndent": {"json", 0, true},
	"encoding/json.Unmarshal": {"json", 1, false},
	"(*encoding/json.Encoder).Encode": {"json", 0, true},
	"(*encoding/json.Decoder).Decode": {"json", 0, false},
	"encoding/xml.Marshal": {"xml", 0, true},
	"encoding/xml.MarshalIndent": {"xml", 0, true},
	"encoding/xml.Unmarshal": {"xml", 1, false},
	"(*encoding/xml.Encoder).Encode": {"xml", 0, true},
	"(*encoding/xml.Decoder).Decode": {"xml", 0, false},
	"(*encoding/xml.Encoder).EncodeElement": {"xml", 0, true},
	"(*encoding/xml.Decoder).DecodeElement": {"xml", 0, false},
	"gopkg.in/yaml.v3.Marshal": {"yaml", 0, true},
	"gopkg.in/yaml.v3.Unmarshal": {"yaml", 1, false},
	"(*gopkg.in/yaml.v3.Encoder).Encode": {"yaml", 0, true},
	"(*gopkg.in/yaml.v3.Decoder).Decode": {"yaml", 0, false},
	"github.com/BurntSushi/toml.Unmarshal": {"toml", 1, false},
	"github.com/BurntSushi/toml.Decode": {"toml", 1, false},
	"github.com/BurntSushi/toml.DecodeFS": {"toml", 2, false},
	"github.com/BurntSushi/toml.DecodeFile": {"toml", 1, false},
	"(*github.com/BurntSushi/toml.Encoder).Encode": {"toml", 0, true},
	"(*github.com/BurntSushi/toml.Decoder).Decode": {"toml", 0, false},
	"github.com/mitchellh/mapstructure.Decode": {"mapstructure", 1, false},
	"github.com/mitchellh/mapstructure.DecodeMetadata": {"mapstructure", 1, false},
	"github.com/mitchellh/mapstructure.WeakDecode": {"mapstructure", 1, false},
	"github.com/mitchellh/mapstructure.WeakDecodeMetadata": {"mapstructure", 1, false},
	"github.com/jmoiron/sqlx.Get": {"db", 1, false},
	"github.com/jmoiron/sqlx.GetContext": {"db", 2, false},
	"github.com/jmoiron/sqlx.Select": {"db", 1, false},
	"github.com/jmoiron/sqlx.SelectContext": {"db", 2, false},
	"github.com/jmoiron/sqlx.StructScan": {"db", 1, false},
	"(*github.com/jmoiron/sqlx.Conn).GetContext": {"db", 1, false},
	"(*github.com/jmoiron/sqlx.Conn).SelectContext": {"db", 1, false},
	"(*github.com/jmoiron/sqlx.DB).Get": {"db", 0, false},
	"(*github.com/jmoiron/sqlx.DB).GetContext": {"db", 1, false},
	"(*github.com/jmoiron/sqlx.DB).Select": {"db", 0, false},
	"(*github.com/jmoiron/sqlx.DB).SelectContext": {"db", 1, false},
	"(*github.com/jmoiron/sqlx.NamedStmt).Get": {"db", 0, false},
	"(*github.com/jmoiron/sqlx.NamedStmt).GetContext": {"db", 1, false},
	"(*github.com/jmoiron/sqlx.NamedStmt).Select": {"db", 0, false},
	"(*github.com/jmoiron/sqlx.NamedStmt).SelectContext": {"db", 1, false},
	"(*github.com/jmoiron/sqlx.Row).StructScan": {"db", 0, false},
	"(*github.com/jmoiron/sqlx.Rows).StructScan": {"db", 0, false},
	"(*github.com/jmoiron/sqlx.Stmt).Get": {"db", 0, false},
	"(*github.com/jmoiron/sqlx.Stmt).GetContext": {"db", 1, false},
	"(*github.com/jmoiron/sqlx.Stmt).Select": {"db", 0, false},
	"(*github.com/jmoiron/sqlx.Stmt).SelectContext": {"db", 1, false},
	"(*github.com/jmoiron/sqlx.Tx).Get": {"db", 0, false},
	"(*github.com/jmoiron/sqlx.Tx).GetContext": {"db", 1, false},
	"(*github.com/jmoiron/sqlx.Tx).Select": {"db", 0, false},
	"(*github.com/jmoiron/sqlx.Tx).SelectContext": {"db", 1, false},
}

// taggedCodecMethods names the methods by which a type encodes or decodes
// itself for one tag, which makes its fields irrelevant.
var taggedCodecMethods = map[string][2][]string{
	"json": {{"MarshalJSON", "MarshalText"}, {"UnmarshalJSON", "UnmarshalText"}},
	"xml": {{"MarshalXML", "MarshalText"}, {"UnmarshalXML", "UnmarshalText"}},
	"yaml": {{"MarshalYAML", "MarshalText"}, {"UnmarshalYAML", "UnmarshalText"}},
	"toml": {{"MarshalText"}, {"UnmarshalTOML", "UnmarshalText"}},
	"mapstructure": {nil, nil},
	"db": {nil, {"Scan"}},
}

// taggedCodecPromotes lists the tags whose codecs encode the exported
// fields of an unexported embedded struct as if they were the outer
// struct's own; mapstructure needs a squash option and yaml.v3 an inline
// one, so their embedded unexported structs are left alone.
var taggedCodecPromotes = map[string]bool{"json": true, "xml": true, "toml": true, "db": true}

// taggedCodecCall identifies a call to one of the codec functions and the
// argument whose struct it reads or fills.
func taggedCodecCall(info *types.Info, call *ast.CallExpr) (taggedCodec, bool) {
	function, ok := typeutil.Callee(info, call).(*types.Func)
	if !ok {
		return taggedCodec{}, false
	}
	entry, found := taggedCodecFunctions[vendorlessFullName(function.FullName())]
	if !found {
		return taggedCodec{}, false
	}
	name := function.Pkg().Name() + "." + function.Name()
	if receiver := function.Signature().Recv(); receiver != nil {
		if named, ok := types.Unalias(receiver.Type()).(*types.Pointer); ok {
			if owner, ok := named.Elem().(*types.Named); ok {
				name = function.Pkg().Name() +
					"." +
					owner.Obj().Name() +
					"." +
					function.Name()
			}
		}
	}
	codec := taggedCodec{name: name, tag: entry.tag, argument: entry.argument}
	methods := taggedCodecMethods[entry.tag]
	if entry.encode {
		codec.methods = methods[0]
	} else {
		codec.methods = methods[1]
	}
	// A method expression, such as (*json.Encoder).Encode(encoder, value),
	// passes the receiver as its first argument.
	if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		if selection := info.Selections[selector];
			selection != nil && selection.Kind() == types.MethodExpr {
			codec.argument++
		}
	}
	return codec, true
}

// vendorlessFullName removes a vendor directory prefix from a qualified
// function name, as golang.org/x/tools/imports.VendorlessPath does for paths.
func vendorlessFullName(name string) string {
	prefix := ""
	switch {
	case strings.HasPrefix(name, "(*"):
		prefix, name = "(*", name[2:]
	case strings.HasPrefix(name, "("):
		prefix, name = "(", name[1:]
	}
	if index := strings.LastIndex(name, "/vendor/"); index >= 0 {
		name = name[index + len("/vendor/"):]
	} else if strings.HasPrefix(name, "vendor/") {
		name = name[len("vendor/"):]
	}
	return prefix + name
}

type untaggedFieldChecker struct {
	module string
	local string
	tag string
	methods []string
	seen map[string]bool
}

// untagged returns the first exported field without the tag in the structs
// reachable from type_, and the struct that declares it.
func (c untaggedFieldChecker) untagged(type_ types.Type) (string, types.Type, bool) {
	type_ = types.Unalias(type_)
	key := types.TypeString(type_, nil)
	if c.seen[key] {
		return "", nil, false
	}
	c.seen[key] = true
	if c.encodesItself(type_) {
		return "", nil, false
	}
	switch current := type_.(type) {
	case *types.Pointer:
		return c.untagged(current.Elem())
	case *types.Array:
		return c.untagged(current.Elem())
	case *types.Slice:
		return c.untagged(current.Elem())
	case *types.Map:
		return c.untagged(current.Elem())
	case *types.Named:
		structure, ok := current.Underlying().(*types.Struct)
		if !ok || !c.inModule(current.Obj().Pkg()) {
			return "", nil, false
		}
		return c.fields(structure, current)
	case *types.Struct:
		return c.fields(current, current)
	}
	return "", nil, false
}

func (c untaggedFieldChecker) fields(
	structure *types.Struct,
	owner types.Type,
) (string, types.Type, bool) {
	for index := range structure.NumFields() {
		field := structure.Field(index)
		value, tagged := reflect.StructTag(structure.Tag(index)).Lookup(c.tag)
		// json, xml, toml and sqlx promote the exported fields of an embedded
		// struct even when the embedded type is unexported. Embedding through
		// a pointer is skipped: encoding/json encodes those fields but cannot
		// decode into them, and the rule does not tell the two apart.
		if !field.Exported() {
			if _, pointer := types.Unalias(field.Type()).(*types.Pointer);
				!field.Embedded() ||
					pointer ||
					value == "-" ||
					!taggedCodecPromotes[c.tag] {
				continue
			}
			if name, declaring, found := c.untagged(field.Type()); found {
				return name, declaring, true
			}
			continue
		}
		if !tagged && !field.Embedded() {
			return field.Name(), owner, true
		}
		if value == "-" {
			continue
		}
		if name, declaring, found := c.untagged(field.Type()); found {
			return name, declaring, true
		}
	}
	return "", nil, false
}

// encodesItself reports whether the type or its pointer has one of the
// codec's own encoding methods.
func (c untaggedFieldChecker) encodesItself(type_ types.Type) bool {
	if len(c.methods) == 0 {
		return false
	}
	candidates := []types.Type{type_}
	if _, pointer := type_.(*types.Pointer); !pointer {
		if _, isInterface := type_.Underlying().(*types.Interface); !isInterface {
			candidates = append(candidates, types.NewPointer(type_))
		}
	}
	for _, candidate := range candidates {
		methods := types.NewMethodSet(candidate)
		for _, name := range c.methods {
			if methods.Lookup(nil, name) != nil {
				return true
			}
		}
	}
	return false
}

// inModule reports whether a named type is declared in the module being
// checked, where its tags can be changed. Only named struct types reach
// it, and every one of those belongs to a package.
func (c untaggedFieldChecker) inModule(pkg *types.Package) bool {
	if c.module == "" {
		return pkg.Path() == c.local
	}
	return pkg.Path() == c.module || strings.HasPrefix(pkg.Path(), c.module + "/")
}
