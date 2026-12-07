package rules

import (
	"fmt"
	"go/types"
	"strings"
)

// The xml tag flags mirror encoding/xml's fieldFlags.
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

// xmlModeNames spells each single xml mode, and any with attr, as the
// option text encoding/xml reports.
var xmlModeNames = map[int]string{
	xmlAttribute: "attr",
	xmlCDATA: "cdata",
	xmlCharData: "chardata",
	xmlInnerXML: "innerxml",
	xmlComment: "comment",
	xmlAny: "any",
	xmlAny | xmlAttribute: "any,attr",
}

// xmlOptionFlags maps each option encoding/xml knows to its flag; any other
// option is ignored, as encoding/xml ignores it.
var xmlOptionFlags = map[string]int{
	"attr": xmlAttribute,
	"cdata": xmlCDATA,
	"chardata": xmlCharData,
	"innerxml": xmlInnerXML,
	"comment": xmlComment,
	"any": xmlAny,
	"omitempty": xmlOmitEmpty,
}

// xmlTagField is a struct field's xml tag as encoding/xml's structFieldInfo
// reads it: the element or attribute name, its namespace, the mode and
// omitempty flags, and the parent elements of an a>b>c chain.
type xmlTagField struct {
	name string
	namespace string
	flags int
	parents []string
}

// xmlTagLookup returns the xml value of a raw struct tag.
type xmlTagLookup func(structTag string) string

// xmlFieldRole says what encoding/xml does with a struct field.
type xmlFieldRole int

const (
	// xmlFieldSkipped is a field encoding/xml ignores: an xml:"-" tag, or an
	// unexported field that is not embedded.
	xmlFieldSkipped xmlFieldRole = iota
	// xmlFieldFlattened is an embedded struct, or pointer to one, whose
	// fields encoding/xml reads in place of its own tag.
	xmlFieldFlattened
	// xmlFieldOwn is a field whose own xml tag encoding/xml parses.
	xmlFieldOwn
)

// xmlFieldRoleOf reports how encoding/xml treats a field with the given xml
// tag value.
func xmlFieldRoleOf(field *types.Var, tag string) xmlFieldRole {
	if tag == "-" || !field.Exported() && !field.Anonymous() {
		return xmlFieldSkipped
	}
	if !field.Anonymous() {
		return xmlFieldOwn
	}
	embedded := types.Unalias(field.Type())
	if pointer, ok := embedded.Underlying().(*types.Pointer); ok {
		embedded = pointer.Elem()
	}
	if _, isStruct := embedded.Underlying().(*types.Struct); isStruct {
		return xmlFieldFlattened
	}
	return xmlFieldOwn
}

// parseXMLTag parses the xml tag of a field with the given name and type the
// way encoding/xml's structFieldInfo does, returning the error encoding/xml
// reports for an invalid tag. lookup reads the xml tag of an XMLName field in
// the field's type, and qualifier prints that type in a name conflict.
func parseXMLTag(
	fieldName string,
	fieldType types.Type,
	tag string,
	lookup xmlTagLookup,
	qualifier types.Qualifier,
) (xmlTagField, error) {
	original := tag
	parsed := xmlTagField{}
	if space := strings.Index(tag, " "); space >= 0 {
		parsed.namespace, tag = tag[:space], tag[space + 1:]
	}
	tokens := strings.Split(tag, ",")
	tag = tokens[0]
	if len(tokens) == 1 {
		parsed.flags = xmlElement
	} else {
		for _, option := range tokens[1:] {
			parsed.flags |= xmlOptionFlags[option]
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
			if fieldName == "XMLName" {
				return xmlTagField{}, fmt.Errorf(
					"cannot use option %s on XMLName field",
					xmlModeNames[mode],
				)
			}
			if tag != "" && mode != xmlAttribute {
				return xmlTagField{}, fmt.Errorf(
					"cannot specify name together with option ,%s",
					xmlModeNames[mode],
				)
			}
		default:
			return xmlTagField{}, fmt.Errorf(
				"invalid combination of options: %q",
				original,
			)
		}
		if parsed.flags & xmlMode == xmlAny {
			parsed.flags |= xmlElement
		}
		if parsed.flags & xmlOmitEmpty != 0 &&
			parsed.flags & (xmlElement | xmlAttribute) == 0 {
			return xmlTagField{}, fmt.Errorf(
				"can only use omitempty on elements and attributes",
			)
		}
	}
	if parsed.namespace != "" && tag == "" {
		return xmlTagField{}, fmt.Errorf("namespace without name: %q", original)
	}
	if fieldName == "XMLName" {
		parsed.name = tag
		return parsed, nil
	}
	if tag == "" {
		parsed.name = fieldName
		if name, namespace := xmlDeclaredName(fieldType, lookup); name != "" {
			parsed.name, parsed.namespace = name, namespace
		}
		return parsed, nil
	}
	parents := strings.Split(tag, ">")
	if parents[0] == "" {
		parents[0] = fieldName
	}
	last := parents[len(parents) - 1]
	if last == "" {
		return xmlTagField{}, fmt.Errorf("trailing '>'")
	}
	if len(parents) > 1 && parsed.flags & xmlElement == 0 {
		return xmlTagField{}, fmt.Errorf(
			"%s chain not valid with %s flag",
			tag,
			strings.Join(tokens[1:], ","),
		)
	}
	parsed.name = last
	parsed.parents = parents[:len(parents) - 1]
	if parsed.flags & xmlElement != 0 {
		if declared, _ := xmlDeclaredName(fieldType, lookup);
			declared != "" && declared != last {
			return xmlTagField{}, fmt.Errorf(
				"name %q conflicts with name %q in %s.XMLName",
				last,
				declared,
				types.TypeString(fieldType, qualifier),
			)
		}
	}
	return parsed, nil
}

// xmlDeclaredName returns the element name and namespace a struct type, or a
// pointer to one, declares in a valid XMLName field tag, or "" when it
// declares none.
func xmlDeclaredName(type_ types.Type, lookup xmlTagLookup) (string, string) {
	seen := make(map[types.Type]bool)
	for {
		pointer, ok := types.Unalias(type_).Underlying().(*types.Pointer)
		if !ok {
			break
		}
		if seen[type_] {
			return "", ""
		}
		seen[type_] = true
		type_ = pointer.Elem()
	}
	structure, ok := types.Unalias(type_).Underlying().(*types.Struct)
	if !ok {
		return "", ""
	}
	for index := range structure.NumFields() {
		field := structure.Field(index)
		if field.Name() != "XMLName" {
			continue
		}
		parsed, err := parseXMLTag(
			field.Name(),
			field.Type(),
			lookup(structure.Tag(index)),
			lookup,
			nil,
		)
		if err != nil {
			return "", ""
		}
		return parsed.name, parsed.namespace
	}
	return "", ""
}
