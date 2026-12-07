package rules

import (
	"fmt"
	"go/ast"
	"reflect"
	"strconv"
	"strings"
)

const partiallyTaggedStructID = "partially-tagged-struct"

// partiallyTaggedCodecs are the struct tag keys whose encoders derive the
// encoded name of an untagged field from its Go name: json, xml and toml
// write it as is, and yaml lowercases it.
var partiallyTaggedCodecs = []string{"json", "xml", "yaml", "toml"}

type partiallyTaggedStructRule struct{}

// NewPartiallyTaggedStructRule constructs the restriction rule for structs
// that tag some exported fields for a codec and leave others untagged.
func NewPartiallyTaggedStructRule() Rule {
	return partiallyTaggedStructRule{}
}

func (partiallyTaggedStructRule) Metadata() Metadata {
	return Metadata{
		ID: partiallyTaggedStructID,
		Summary: "detects structs that give some exported fields a json, xml, yaml, or toml tag and leave others untagged",
		Documentation: "When some fields of a struct carry a json tag, the struct has an agreed encoded form, and an exported field without the tag silently gets a name derived from its Go name, the name itself for json, xml and toml and its lowercase for yaml, so renaming it changes the format and its spelling differs from its tagged neighbours. Tagging every exported field, with `json:\"-\"` for one that must not be encoded, makes each field's encoded name a decision. This restriction rule reports each exported, non-embedded field that lacks a json, xml, yaml, or toml tag while another encoded field of the same struct has one that names its field; the tag of an unexported field does not count, because the codecs ignore that field, and a tag such as `json:\",omitempty\"` or `json:\"-\"` keeps or drops the Go name, so it does not show the struct has an agreed form, but it does count as a tag for its own field. untagged-marshaled-field requires tags on structs that reach a codec call; this rule needs no call and applies to every struct whose author started tagging it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeStructType},
		Categories: []Category{CategoryMaintainability, CategoryStyle},
		KnownLimitations: []string{
			"Embedded fields are not reported, because encoding/json and the other codecs inline an untagged embedded struct on purpose.",
			"Unexported fields are neither counted nor reported, because the codecs ignore them, and an untagged XMLName field is not reported for xml, which names the element from its value or the type instead.",
			"A struct that is never encoded, but tags some fields for one codec, is reported like any other.",
			"No fix is offered because the encoded name of the field is a format decision.",
		},
		Examples: []Example{
			{
				Title: "Tag every exported field",
				Incorrect: "type Order struct {\n\tID    string `json:\"id\"`\n\tTotal int\n}",
				Correct: "type Order struct {\n\tID    string `json:\"id\"`\n\tTotal int    `json:\"total\"`\n}",
			},
		},
	}
}

func (partiallyTaggedStructRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	structType, ok := node.(*ast.StructType)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a struct type and source context",
			partiallyTaggedStructID,
		)
	}
	// firstTagged holds, per codec, the tag literal of the first field whose
	// tag gives it a name under that codec's key.
	firstTagged := make(map[string]*ast.BasicLit)
	type candidate struct {
		name *ast.Ident
		missing []string
	}
	candidates := make([]candidate, 0)
	for _, field := range structType.Fields.List {
		tag := reflect.StructTag("")
		if field.Tag != nil {
			// The parser accepts only valid string literals as tags.
			unquoted, _ := strconv.Unquote(field.Tag.Value)
			tag = reflect.StructTag(unquoted)
		}
		// Codecs ignore unexported fields, so only an encoded field's tag
		// shows the struct has an agreed form.
		encoded := len(field.Names) == 0 && embeddedFieldName(field.Type).IsExported()
		for _, name := range field.Names {
			encoded = encoded || name.IsExported()
		}
		missing := make([]string, 0)
		for _, codec := range partiallyTaggedCodecs {
			value, found := tag.Lookup(codec)
			name, _, _ := strings.Cut(value, ",")
			switch {
			case !found:
				missing = append(missing, codec)
			case encoded && firstTagged[codec] == nil && name != "" && name != "-":
				// Only a tag that names the field shows the struct has an
				// agreed encoded form; `json:",omitempty"` keeps the Go name.
				firstTagged[codec] = field.Tag
			}
		}
		for _, name := range field.Names {
			if name.IsExported() {
				candidates = append(
					candidates,
					candidate{name: name, missing: missing},
				)
			}
		}
	}
	findings := make([]Finding, 0)
	for _, candidate := range candidates {
		codecs := make([]string, 0)
		for _, codec := range candidate.missing {
			// encoding/xml takes the element name from an untagged XMLName
			// field's value or the type name, not from the field name.
			if firstTagged[codec] != nil &&
				(codec != "xml" || candidate.name.Name != "XMLName") {
				codecs = append(codecs, codec)
			}
		}
		if len(codecs) == 0 {
			continue
		}
		nodes := []ast.Node{candidate.name}
		for _, codec := range codecs {
			nodes = append(nodes, firstTagged[codec])
		}
		ranges := make([]Related, 0, len(nodes))
		for _, node := range nodes {
			range_, err := ctx.Range(node)
			if err != nil {
				return nil, err
			}
			ranges = append(ranges, Related{Range: range_})
		}
		related := ranges[1:]
		for index, codec := range codecs {
			related[index].Message = codec + " tag here"
			related[index].Label = codec + " tag here"
		}
		pronoun := "one"
		if len(codecs) > 1 {
			pronoun = "them"
		}
		findings = append(
			findings,
			Finding{
				MessageKey: partiallyTaggedStructID,
				Message: fmt.Sprintf(
					"field %s has no %s tag, but other fields of the struct have %s",
					candidate.name.Name,
					strings.Join(codecs, " or "),
					pronoun,
				),
				Range: ranges[0].Range,
				Related: related,
				Help: "tag the field, or give it a \"-\" tag to leave it out",
			},
		)
	}
	return findings, nil
}
