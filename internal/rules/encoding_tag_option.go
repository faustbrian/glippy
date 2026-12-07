package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/faustbrian/glippy/internal/typeset"
)

type encodingTagOptionRule struct{}

// NewEncodingTagOptionRule constructs the rule for struct tags whose
// encoding/json or encoding/xml options the encoders do not apply as
// written, and for tag keys that appear twice in one tag.
func NewEncodingTagOptionRule() Rule {
	return encodingTagOptionRule{}
}

func (encodingTagOptionRule) Metadata() Metadata {
	return Metadata{
		ID: "encoding-tag-option",
		Summary: "detects json and xml struct tag options the encoders ignore or reject",
		Documentation: "encoding/json ignores tag options it does not know, so a misspelled `omitEmpty`, a quoted `'omitempty'`, or `string` on a field that is not a number, boolean or string changes nothing and the field encodes differently from what the tag says. encoding/xml rejects some option combinations, such as `attr` with `innerxml`, a namespace without a name, a trailing `>` or a `>` chain on an attribute, and returns an error from every Marshal and Unmarshal of the type. A tag key written twice, such as `json:\"a\" json:\"b\"`, keeps only the first value. This rule reports these struct tags, matching Staticcheck SA5008's encoding checks; malformed tag syntax and tags on unexported fields are left to invalid-struct-tag.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeStructType},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Options that only encoding/json/v2 understands, such as inline, unknown, case and format, are accepted as Staticcheck accepts them, although encoding/json v1 ignores them.",
			"A json name of \"-\" followed by options other than a lone trailing comma is reported, as is any other trailing comma, because encoding/json/v2 rejects them; `json:\"-,\"`, which encoding/json documents as naming the field \"-\", is accepted.",
			"Only xml tags that encoding/xml reads are checked: \"-\" tags, unexported fields that are not embedded, and embedded structs or pointers to structs are skipped, although Staticcheck checks them.",
			"An XML name that conflicts with the XMLName of the field's type is reported, but conflicts between the paths of sibling fields are not.",
			"Repeated choice, optional-value and default keys are not reported in a package that imports github.com/jessevdk/go-flags, which allows them.",
			"Tags in the encoding/json packages themselves are not checked for json options.",
			"A type parameter whose constraint has more than 100 terms is treated as unrestricted, so string on it is reported directly and accepted behind a pointer.",
		},
		Examples: []Example{
			{
				Title: "Spell json tag options as encoding/json expects",
				Incorrect: "Name string `json:\"name,omitEmpty\"`",
				Correct: "Name string `json:\"name,omitempty\"`",
			},
		},
	}
}

func (encodingTagOptionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("encoding-tag-option requires type information")
	}
	structure, ok := node.(*ast.StructType)
	if !ok {
		return nil, fmt.Errorf("encoding-tag-option requires a struct type")
	}
	structType, _ := ctx.Info().TypeOf(structure).(*types.Struct)
	findings := make([]Finding, 0)
	if structType == nil {
		return findings, nil
	}
	checker := encodingTagChecker{
		info: ctx.Info(),
		pkg: ctx.Package(),
		goFlags: importsPath(ctx.Package(), "github.com/jessevdk/go-flags"),
	}
	index := 0
	for _, field := range structure.Fields.List {
		width := max(len(field.Names), 1)
		if field.Tag != nil {
			for _, message := range
				checker.check(
					field,
					structType.Field(index),
					structType.Tag(index),
				) {
				range_, err := ctx.Range(field.Tag)
				if err != nil {
					return nil, err
				}
				findings = append(
					findings,
					Finding{
						MessageKey: "encoding-tag-option",
						Message: message,
						Range: range_,
					},
				)
			}
		}
		index += width
	}
	return findings, nil
}

func importsPath(pkg *types.Package, path string) bool {
	for _, imported := range pkg.Imports() {
		if imported.Path() == path {
			return true
		}
	}
	return false
}

type encodingTagChecker struct {
	info *types.Info
	pkg *types.Package
	goFlags bool
	messages []string
}

func (c *encodingTagChecker) report(format string, arguments ...any) {
	c.messages = append(c.messages, fmt.Sprintf(format, arguments...))
}

// check returns the messages for one field's tag, in tag key order.
func (c encodingTagChecker) check(field *ast.Field, variable *types.Var, tag string) []string {
	c.messages = nil
	keys, values, ok := parseEncodingStructTag(tag)
	if !ok {
		// Malformed tag syntax is reported by invalid-struct-tag.
		return nil
	}
	for _, key := range keys {
		value := values[key]
		if len(value) > 1 &&
			!(c.goFlags &&
				(key == "choice" || key == "optional-value" || key == "default")) {
			c.report("duplicate struct tag %q", key)
		}
		switch key {
		case "json":
			if !encodingJSONPackage(c.pkg.Path()) {
				c.checkJSON(field, value[0])
			}
		case "xml":
			if !xmlParsesField(variable, value[0]) {
				continue
			}
			if err := xmlFieldTagError(
				variable.Name(),
				variable.Type(),
				value[0],
				c.pkg,
			);
				err != nil {
				c.report("invalid XML tag: %s", err)
			}
			c.checkXMLOptions(value[0])
		}
	}
	return c.messages
}

// xmlParsesField reports whether encoding/xml reads the field's own xml
// tag: it skips "-" tags and unexported fields that are not embedded, and
// flattens embedded structs and pointers to structs into their fields.
func xmlParsesField(variable *types.Var, tag string) bool {
	if tag == "-" || !variable.Exported() && !variable.Anonymous() {
		return false
	}
	if !variable.Anonymous() {
		return true
	}
	embedded := types.Unalias(variable.Type())
	if pointer, ok := embedded.Underlying().(*types.Pointer); ok {
		embedded = pointer.Elem()
	}
	_, isStruct := embedded.Underlying().(*types.Struct)
	return !isStruct
}

func encodingJSONPackage(path string) bool {
	switch path {
	case "encoding/json", "encoding/json_test", "encoding/json/v2", "encoding/json/v2_test":
		return true
	}
	return false
}

// parseEncodingStructTag splits a struct tag into its keys, in first
// appearance order, and every value of each key. It stops at the first
// syntax error, as reflect.StructTag.Lookup does, and reports false only
// when a quoted value does not unquote.
func parseEncodingStructTag(tag string) ([]string, map[string][]string, bool) {
	keys := make([]string, 0)
	values := make(map[string][]string)
	for tag != "" {
		tag = strings.TrimLeft(tag, " ")
		end := 0
		for end < len(tag) &&
			tag[end] > ' ' &&
			tag[end] != ':' &&
			tag[end] != '"' &&
			tag[end] != 0x7f {
			end++
		}
		if end == 0 || end + 1 >= len(tag) || tag[end] != ':' || tag[end + 1] != '"' {
			break
		}
		name := tag[:end]
		tag = tag[end + 1:]
		end = 1
		for end < len(tag) && tag[end] != '"' {
			if tag[end] == '\\' {
				end++
			}
			end++
		}
		if end >= len(tag) {
			break
		}
		value, err := strconv.Unquote(tag[:end + 1])
		if err != nil {
			return nil, nil, false
		}
		tag = tag[end + 1:]
		if _, seen := values[name]; !seen {
			keys = append(keys, name)
		}
		values[name] = append(values[name], value)
	}
	return keys, values, true
}

func (c *encodingTagChecker) checkXMLOptions(tag string) {
	if space := strings.Index(tag, " "); space >= 0 {
		tag = tag[space + 1:]
	}
	counts := make(map[string]int)
	order := make([]string, 0)
	for _, option := range strings.Split(tag, ",")[1:] {
		switch option {
		case "attr", "chardata", "cdata", "innerxml", "comment", "omitempty", "any":
			if counts[option] == 0 {
				order = append(order, option)
			}
			counts[option]++
		case "":
		default:
			c.report("invalid XML tag: unknown option %q", option)
		}
	}
	for _, option := range order {
		if counts[option] > 1 {
			c.report("invalid XML tag: duplicate option %q", option)
		}
	}
}

// checkJSON validates a json tag value the way encoding/json/v2 parses it,
// for exported or embedded fields; unexported fields are left to
// invalid-struct-tag.
func (c *encodingTagChecker) checkJSON(field *ast.Field, tag string) {
	original := tag
	// "-" skips the field, and "-," names it "-", as encoding/json
	// documents; any other trailing comma is reported, because
	// encoding/json/v2 rejects it.
	if tag == "-" || tag == "-," || len(field.Names) != 0 && !field.Names[0].IsExported() {
		return
	}
	if tag != "" && !strings.HasPrefix(tag, ",") {
		// Almost any unescaped name is accepted, as encoding/json v1 does.
		length := len(tag) -
			len(
				strings.TrimLeftFunc(
					tag,
					func(r rune) bool {
						return !strings.ContainsRune(",\\'\"`", r)
					},
				),
			)
		name := tag[:length]
		if !strings.HasPrefix(tag[length:], ",") && len(name) != len(tag) {
			var err error
			name, length, err = consumeJSONTagOption(tag)
			if err != nil {
				c.report("malformed `json` tag: %v", err)
			}
		}
		if !utf8.ValidString(name) {
			c.report("invalid UTF-8 in JSON object name %q", name)
			name = string([]rune(name))
		}
		if name == "-" && tag[0] == '-' {
			c.report(
				"should encoding/json ignore this field or name it \"-\"? Either use `json:\"-\"` to ignore the field or use `json:\"'-'%s` to specify %q as the name",
				strings.TrimPrefix(strconv.Quote(original), `"-`),
				name,
			)
		}
		tag = tag[length:]
	}
	afterFormat := false
	seen := make(map[string]bool)
	for tag != "" {
		if tag[0] != ',' {
			c.report(
				"malformed `json` tag: invalid character %q before next option (expecting ',')",
				tag[0],
			)
		} else {
			tag = tag[1:]
			if tag == "" {
				c.report("malformed `json` tag: invalid trailing ',' character")
				break
			}
		}
		option, length, err := consumeJSONTagOption(tag)
		if err != nil {
			c.report("malformed `json` tag: %v", err)
		}
		raw := tag[:length]
		tag = tag[length:]
		switch {
		case afterFormat:
			c.report("`format` tag option was not specified last")
		case strings.HasPrefix(raw, "'") &&
			strings.TrimFunc(option, isJSONLetterOrDigit) == "":
			c.report(
				"unnecessarily quoted appearance of `%s` tag option; specify `%s` instead",
				raw,
				option,
			)
		}
		switch option {
		case "case":
			tag = c.checkJSONCase(tag)
		case "embed", "inline", "unknown", "omitzero", "omitempty":
		case "string":
			if !c.jsonStringable(c.info.TypeOf(field.Type)) {
				c.report(
					"invalid appearance of `string` tag option; it is only intended for fields of numeric types or pointers to those",
				)
			}
		case "format":
			var ok bool
			tag, ok = c.checkJSONFormat(tag)
			afterFormat = afterFormat || ok
		default:
			normalized := strings.ReplaceAll(strings.ToLower(option), "_", "")
			switch normalized {
			case "case",
				"inline",
				"unknown",
				"omitzero",
				"omitempty",
				"string",
				"format":
				c.report(
					"invalid appearance of `%s` tag option; specify `%s` instead",
					option,
					normalized,
				)
			default:
				c.report("invalid appearance of unknown `%s` tag option", option)
			}
		}
		if seen[option] {
			c.report("duplicate appearance of `%s` tag option", raw)
		}
		seen[option] = true
	}
	if seen["inline"] && seen["unknown"] {
		c.report("field cannot have both `inline` and `unknown` specified")
	}
}

// checkJSONCase checks the value of a case option and returns the rest of
// the tag after it.
func (c *encodingTagChecker) checkJSONCase(tag string) string {
	if !strings.HasPrefix(tag, ":") {
		c.report(
			"missing value for `case` tag option; specify `case:ignore` or `case:strict` instead",
		)
		return tag
	}
	tag = tag[1:]
	value, length, err := consumeJSONTagOption(tag)
	if err != nil {
		c.report("malformed value for `case` tag option: %v", err)
		return tag
	}
	raw := tag[:length]
	if strings.HasPrefix(raw, "'") {
		c.report(
			"unnecessarily quoted appearance of `case:%s` tag option; specify `case:%s` instead",
			raw,
			value,
		)
	}
	if value != "ignore" && value != "strict" {
		c.report("invalid appearance of unknown `case:%s` tag value", raw)
	}
	return tag[length:]
}

// checkJSONFormat checks the value of a format option and returns the rest
// of the tag after it, and whether a format value was read.
func (c *encodingTagChecker) checkJSONFormat(tag string) (string, bool) {
	if !strings.HasPrefix(tag, ":") {
		c.report("missing value for `format` tag option")
		return tag, false
	}
	tag = tag[1:]
	_, length, err := consumeJSONTagOption(tag)
	if err != nil {
		c.report("malformed value for `format` tag option: %v", err)
		return tag, false
	}
	return tag[length:], true
}

// jsonStringable reports whether the string option applies to every type
// the field can hold: a boolean, number or string, or a pointer to one.
// The terms of a type parameter come from its normalized type set, as
// Staticcheck reads them; any other type, an interface included, is its
// own single term.
func (c *encodingTagChecker) jsonStringable(type_ types.Type) bool {
	terms, restricted := encodingTypeTerms(type_)
	if !restricted || len(terms) == 0 {
		return false
	}
	for _, term := range terms {
		target := term.Underlying()
		if pointer, ok := target.(*types.Pointer); ok {
			target = pointer.Elem()
		}
		// A pointer to a type parameter with no type terms is accepted, as
		// Staticcheck accepts it.
		inner, _ := encodingTypeTerms(target)
		for _, candidate := range inner {
			basic, ok := candidate.Underlying().(*types.Basic)
			if !ok ||
				basic.Info() &
					(types.IsBoolean |
						types.IsInteger |
						types.IsFloat |
						types.IsString) ==
					0 {
				return false
			}
		}
	}
	return true
}

// encodingTypeTerms returns the types a value of type_ can have, and false
// when they are unrestricted. A type parameter has the terms of its
// normalized type set; any other type is its own single term.
func encodingTypeTerms(type_ types.Type) ([]types.Type, bool) {
	if _, ok := types.Unalias(type_).(*types.TypeParam); !ok {
		return []types.Type{type_}, true
	}
	return typeset.Terms(type_)
}

// consumeJSONTagOption consumes the next option, a Go identifier or a
// single-quoted string, and returns it, the number of bytes consumed and an
// error for an invalid option, as encoding/json/v2 does.
func consumeJSONTagOption(in string) (string, int, error) {
	end := strings.IndexByte(in, ',')
	if end < 0 {
		end = len(in)
	}
	switch first, _ := utf8.DecodeRuneInString(in); {
	case first == '_' || unicode.IsLetter(first):
		length := len(in) - len(strings.TrimLeftFunc(in, isJSONLetterOrDigit))
		return in[:length], length, nil
	case first == '\'':
		escaped := false
		quoted := []byte{'"'}
		length := 1
		for len(in) > length {
			r, size := utf8.DecodeRuneInString(in[length:])
			switch {
			case escaped:
				if r == '\'' {
					quoted = quoted[:len(quoted) - 1]
				}
				escaped = false
			case r == '\\':
				escaped = true
			case r == '"':
				quoted = append(quoted, '\\')
			case r == '\'':
				quoted = append(quoted, '"')
				length++
				out, err := strconv.Unquote(string(quoted))
				if err != nil {
					return in[:end], end, fmt.Errorf(
						"invalid single-quoted string: %s",
						in[:length],
					)
				}
				return out, length, nil
			}
			quoted = append(quoted, in[length:][:size]...)
			length += size
		}
		length = min(length, 10)
		return in[:end], end, fmt.Errorf(
			"single-quoted string not terminated: %s...",
			in[:length],
		)
	case in == "":
		return in[:end], end, io.ErrUnexpectedEOF
	default:
		return in[:end], end, fmt.Errorf(
			"invalid character %q at start of option (expecting Unicode letter or single quote)",
			first,
		)
	}
}

func isJSONLetterOrDigit(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
}

type xmlTagFlags int

const (
	xmlTagElement xmlTagFlags = 1 << iota
	xmlTagAttr
	xmlTagCDATA
	xmlTagCharData
	xmlTagInnerXML
	xmlTagComment
	xmlTagAny
	xmlTagOmitEmpty
	xmlTagMode = xmlTagElement |
		xmlTagAttr |
		xmlTagCDATA |
		xmlTagCharData |
		xmlTagInnerXML |
		xmlTagComment |
		xmlTagAny
)

// xmlTagModeNames spells each single xml mode, and any with attr, as the
// option text encoding/xml reports.
var xmlTagModeNames = map[xmlTagFlags]string{
	xmlTagAttr: "attr",
	xmlTagCDATA: "cdata",
	xmlTagCharData: "chardata",
	xmlTagInnerXML: "innerxml",
	xmlTagComment: "comment",
	xmlTagAny: "any",
	xmlTagAny | xmlTagAttr: "any,attr",
}

// xmlFieldTagError returns the error encoding/xml reports for a field with
// the given name, type and xml tag value, or nil.
func xmlFieldTagError(name string, type_ types.Type, tag string, pkg *types.Package) error {
	_, err := xmlTagFieldName(name, type_, tag, pkg)
	return err
}

// xmlTagFieldName parses an xml tag the way encoding/xml's structFieldInfo
// does and returns the element name it gives the field.
func xmlTagFieldName(
	name string,
	type_ types.Type,
	tag string,
	pkg *types.Package,
) (string, error) {
	original := tag
	namespace := ""
	if space := strings.Index(tag, " "); space >= 0 {
		namespace, tag = tag[:space], tag[space + 1:]
	}
	tokens := strings.Split(tag, ",")
	flags := xmlTagFlags(0)
	if len(tokens) == 1 {
		flags = xmlTagElement
	} else {
		tag = tokens[0]
		for _, option := range tokens[1:] {
			switch option {
			case "attr":
				flags |= xmlTagAttr
			case "cdata":
				flags |= xmlTagCDATA
			case "chardata":
				flags |= xmlTagCharData
			case "innerxml":
				flags |= xmlTagInnerXML
			case "comment":
				flags |= xmlTagComment
			case "any":
				flags |= xmlTagAny
			case "omitempty":
				flags |= xmlTagOmitEmpty
			}
		}
		switch mode := flags & xmlTagMode; mode {
		case 0:
			flags |= xmlTagElement
		case xmlTagAttr,
			xmlTagCDATA,
			xmlTagCharData,
			xmlTagInnerXML,
			xmlTagComment,
			xmlTagAny,
			xmlTagAny | xmlTagAttr:
			if name == "XMLName" {
				return "", fmt.Errorf(
					"cannot use option %s on XMLName field",
					xmlTagModeNames[mode],
				)
			}
			if tag != "" && mode != xmlTagAttr {
				return "", fmt.Errorf(
					"cannot specify name together with option ,%s",
					xmlTagModeNames[mode],
				)
			}
		default:
			return "", fmt.Errorf("invalid combination of options: %q", original)
		}
		if flags & xmlTagMode == xmlTagAny {
			flags |= xmlTagElement
		}
		if flags & xmlTagOmitEmpty != 0 && flags & (xmlTagElement | xmlTagAttr) == 0 {
			return "", fmt.Errorf("can only use omitempty on elements and attributes")
		}
	}
	if namespace != "" && tag == "" {
		return "", fmt.Errorf("namespace without name: %q", original)
	}
	if name == "XMLName" || tag == "" {
		return tag, nil
	}
	parents := strings.Split(tag, ">")
	last := parents[len(parents) - 1]
	if last == "" {
		return "", fmt.Errorf("trailing '>'")
	}
	if len(parents) > 1 && flags & xmlTagElement == 0 {
		return "", fmt.Errorf(
			"%s chain not valid with %s flag",
			tag,
			strings.Join(tokens[1:], ","),
		)
	}
	if flags & xmlTagElement != 0 {
		if declared := xmlTagTypeName(type_, pkg); declared != "" && declared != last {
			return "", fmt.Errorf(
				"name %q conflicts with name %q in %s.XMLName",
				last,
				declared,
				types.TypeString(type_, types.RelativeTo(pkg)),
			)
		}
	}
	return last, nil
}

// xmlTagTypeName returns the element name a struct type, or a pointer to one,
// declares in a valid XMLName field tag, or "".
func xmlTagTypeName(type_ types.Type, pkg *types.Package) string {
	seen := make(map[types.Type]bool)
	for {
		pointer, ok := types.Unalias(type_).Underlying().(*types.Pointer)
		if !ok || seen[type_] {
			break
		}
		seen[type_] = true
		type_ = pointer.Elem()
	}
	structure, ok := types.Unalias(type_).Underlying().(*types.Struct)
	if !ok {
		return ""
	}
	for index := range structure.NumFields() {
		field := structure.Field(index)
		if field.Name() != "XMLName" {
			continue
		}
		tag, _ := lookupStructTag(structure.Tag(index), "xml")
		name, err := xmlTagFieldName(field.Name(), field.Type(), tag, pkg)
		if err != nil {
			return ""
		}
		return name
	}
	return ""
}

// lookupStructTag returns the first value of key in a struct tag.
func lookupStructTag(tag, key string) (string, bool) {
	_, values, ok := parseEncodingStructTag(tag)
	if !ok || len(values[key]) == 0 {
		return "", false
	}
	return values[key][0], true
}
