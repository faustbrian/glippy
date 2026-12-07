package rules

import (
	"fmt"
	"go/ast"
	"strings"
)

const pointerToReferenceFieldOrResultID = "pointer-to-reference-field-or-result"

type pointerToReferenceFieldOrResultRule struct{}

// NewPointerToReferenceFieldOrResultRule constructs the restriction rule for
// struct fields and function results that point to an interface, map,
// channel, or function.
func NewPointerToReferenceFieldOrResultRule() Rule {
	return pointerToReferenceFieldOrResultRule{}
}

func (pointerToReferenceFieldOrResultRule) Metadata() Metadata {
	return Metadata{
		ID: pointerToReferenceFieldOrResultID,
		Summary: "detects struct fields and function results that point to an interface, map, channel, or function",
		Documentation: "Interface, map, channel, and function values already refer to their underlying data, so a pointer to one adds an indirection and a possible nil dereference. The Uber style guide says a pointer to an interface is almost never needed, and Code Review Comments recommends holding and returning these types by value. pointer-to-reference-type reports such parameters, where an out-parameter is a legitimate reason for the pointer; this restriction rule reports the same types as struct fields and function results, where a pointer is needed only to share one replaceable value between holders, which is rare enough to justify a reviewed suppression.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeStructType, NodeFuncType},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Every struct type and every function signature is checked, including interface methods, function types and function literals, because a field or result type is chosen where it is declared.",
			"A field that holders share on purpose, so that replacing the map or interface through one is seen by all of them, is reported; suppress it with a reason.",
			"Pointers to type parameters are not reported, even when every type in the constraint is a reference type.",
			"No fix is offered because removing the pointer changes every use of the field or result.",
		},
		Examples: []Example{
			{
				Title: "Hold the map by value",
				Incorrect: "type Cache struct { entries *map[string]int }",
				Correct: "type Cache struct { entries map[string]int }",
			},
		},
	}
}

func (pointerToReferenceFieldOrResultRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", pointerToReferenceFieldOrResultID)
	}
	var fields *ast.FieldList
	var noun, verb string
	switch value := node.(type) {
	case *ast.StructType:
		fields, noun, verb = value.Fields, "field", "hold"
	case *ast.FuncType:
		fields, noun, verb = value.Results, "result", "return"
	default:
		return nil, fmt.Errorf(
			"%s requires a struct or function type",
			pointerToReferenceFieldOrResultID,
		)
	}
	if fields == nil {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, field := range fields.List {
		star, _ := field.Type.(*ast.StarExpr)
		if star == nil {
			continue
		}
		kind := referenceTypeKind(ctx.Info().TypeOf(star.X))
		if kind == "" {
			continue
		}
		range_, err := ctx.Range(field.Type)
		if err != nil {
			return nil, err
		}
		subject := noun
		names := make([]string, 0, len(field.Names))
		for _, name := range field.Names {
			names = append(names, name.Name)
		}
		if len(names) == 0 && noun == "field" {
			// An embedded field is named after its type.
			names = append(names, embeddedFieldName(star.X))
		}
		verbForm := "is"
		switch {
		case len(names) == 1:
			subject += " " + names[0]
		case len(names) > 1:
			subject += "s " + strings.Join(names, ", ")
			verbForm = "are"
		}
		findings = append(
			findings,
			Finding{
				MessageKey: pointerToReferenceFieldOrResultID,
				Message: fmt.Sprintf(
					"%s %s a pointer to %s, which is already a reference",
					subject,
					verbForm,
					kind,
				),
				Range: range_,
				Help: verb + " the " + referenceTypeNoun(kind) + " by value",
			},
		)
	}
	return findings, nil
}

// embeddedFieldName returns the name an embedded field takes from its type.
func embeddedFieldName(expression ast.Expr) string {
	switch value := expression.(type) {
	case *ast.SelectorExpr:
		return value.Sel.Name
	case *ast.IndexExpr:
		return embeddedFieldName(value.X)
	case *ast.IndexListExpr:
		return embeddedFieldName(value.X)
	default:
		return expression.(*ast.Ident).Name
	}
}
