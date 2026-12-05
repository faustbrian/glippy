package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"reflect"
	"strconv"
	"strings"
)

type ineffectiveArrayOmitemptyRule struct{}

// NewIneffectiveArrayOmitemptyRule constructs the rule for omitempty on
// fixed-length array fields, which encoding/json never omits.
func NewIneffectiveArrayOmitemptyRule() Rule {
	return ineffectiveArrayOmitemptyRule{}
}

func (ineffectiveArrayOmitemptyRule) Metadata() Metadata {
	return Metadata{
		ID: "ineffective-array-omitempty",
		Summary: "detects json omitempty on fixed-length array fields, which encoding/json never omits",
		Documentation: "encoding/json omits a field tagged omitempty only when its value is empty: false, 0, a nil pointer or interface, or an array, slice, map or string of length zero. An array's length is part of its type, so a [N]T field with N greater than zero is never empty and the tag never omits it; a zero array such as [32]byte{} is encoded in full. The rule reports such tags. The same mistake on struct-typed fields, including time.Time, is reported by modernize's omitzero analyzer.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only json tags are checked; other encoders interpret omitempty in their own ways.",
			"Unexported fields are skipped, because encoding/json ignores them whatever their tags say.",
			"No fix is offered: removing the option changes nothing, while omitzero, a pointer or a slice changes the encoding, and which one fits is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Omit the zero value with omitzero",
				Incorrect: "Digest [32]byte `json:\"digest,omitempty\"`",
				Correct: "Digest [32]byte `json:\"digest,omitzero\"`",
			},
		},
	}
}

func (ineffectiveArrayOmitemptyRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("ineffective-array-omitempty requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("ineffective-array-omitempty requires a file")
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
			structure, _ := node.(*ast.StructType)
			if structure == nil {
				return true
			}
			for _, field := range structure.Fields.List {
				if field.Tag == nil ||
					!jsonOmitempty(field.Tag.Value) ||
					!anyExportedName(field.Names) {
					continue
				}
				array, _ := info.TypeOf(field.Type).Underlying().(*types.Array)
				if array == nil || array.Len() == 0 {
					continue
				}
				range_, err := ctx.Range(field.Tag)
				if err != nil {
					rangeErr = err
					return false
				}
				findings = append(
					findings,
					Finding{
						MessageKey: "ineffective-array-omitempty",
						Message: fmt.Sprintf(
							"omitempty never omits %s, because an array of length %d is never empty",
							types.ExprString(field.Type),
							array.Len(),
						),
						Range: range_,
						Help: "use omitzero to omit the zero array, or drop the option",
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

// jsonOmitempty reports whether a raw struct tag literal has a json key whose
// options include omitempty.
func jsonOmitempty(literal string) bool {
	tag, err := strconv.Unquote(literal)
	if err != nil {
		return false
	}
	value, found := reflect.StructTag(tag).Lookup("json")
	if !found {
		return false
	}
	_, options, _ := strings.Cut(value, ",")
	for option := range strings.SplitSeq(options, ",") {
		if option == "omitempty" {
			return true
		}
	}
	return false
}

// anyExportedName reports whether a field declares an exported name;
// encoding/json ignores unexported fields whatever their tags say.
func anyExportedName(names []*ast.Ident) bool {
	for _, name := range names {
		if name.IsExported() {
			return true
		}
	}
	return false
}
