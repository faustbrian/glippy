package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

const errorTypeNameID = "error-type-name"

type errorTypeNameRule struct{}

// NewErrorTypeNameRule constructs the rule for error types whose names do
// not end in Error.
func NewErrorTypeNameRule() Rule {
	return errorTypeNameRule{}
}

func (errorTypeNameRule) Metadata() Metadata {
	return Metadata{
		ID: errorTypeNameID,
		Summary: "detects error types whose names do not end in Error",
		Documentation: "Go names error types with an Error suffix, such as os.PathError and json.SyntaxError, so a reader recognizes an error type in errors.As(err, &target) and in signatures. A type named Timeout or BadInput that implements error hides that it is one. The convention is style, so the rule is in the restriction preset. It is adapted from golangci-lint's errname check for types; error-variable-prefix covers its check of sentinel variables. The rule reports a package-level named type, other than an interface, whose value or pointer has an Error() string method declared in the package, when its name does not end in Error, or in Errors for a slice or map of errors.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeGenDecl},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only types with an Error method of their own, value or pointer receiver, count; a type that gets Error by embedding is not reported.",
			"A slice or map type may end in Errors instead, as in errname.",
			"No fix is offered, because renaming an exported type breaks callers.",
		},
		Examples: []Example{
			{
				Title: "Name an error type with an Error suffix",
				Incorrect: "type BadInput struct{ Field string }\n\nfunc (e *BadInput) Error() string { return \"bad \" + e.Field }",
				Correct: "type BadInputError struct{ Field string }\n\nfunc (e *BadInputError) Error() string { return \"bad \" + e.Field }",
			},
		},
	}
}

func (errorTypeNameRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, _ := node.(*ast.GenDecl)
	if declaration == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a declaration and type information",
			errorTypeNameID,
		)
	}
	if declaration.Tok != token.TYPE {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, spec := range declaration.Specs {
		typeSpec := spec.(*ast.TypeSpec)
		object, _ := ctx.Info().Defs[typeSpec.Name].(*types.TypeName)
		if object == nil ||
			object.Parent() != object.Pkg().Scope() ||
			object.IsAlias() ||
			!declaresErrorMethod(object) ||
			errorTypeNamed(object) {
			continue
		}
		range_, err := ctx.Range(typeSpec.Name)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: errorTypeNameID,
				Message: fmt.Sprintf(
					"%s implements error, but its name does not end in Error",
					object.Name(),
				),
				Range: range_,
				Help: "name the type with an Error suffix, such as " +
					suggestedErrorTypeName(object.Name()),
			},
		)
	}
	return findings, nil
}

// declaresErrorMethod reports whether a named type, other than an
// interface, declares an Error() string method on its value or pointer.
func declaresErrorMethod(object *types.TypeName) bool {
	named, _ := object.Type().(*types.Named)
	if named == nil || types.IsInterface(named) {
		return false
	}
	for method := range named.Methods() {
		signature := method.Signature()
		if method.Name() == "Error" &&
			signature.Params().Len() == 0 &&
			signature.Results().Len() == 1 &&
			types.Identical(signature.Results().At(0).Type(), types.Typ[types.String]) {
			return true
		}
	}
	return false
}

// errorTypeNamed reports whether a type's name follows errname: an Error
// suffix, or an Errors suffix for a slice or map.
func errorTypeNamed(object *types.TypeName) bool {
	if strings.HasSuffix(object.Name(), "Error") {
		return true
	}
	switch object.Type().Underlying().(type) {
	case *types.Slice, *types.Map:
		return strings.HasSuffix(object.Name(), "Errors")
	}
	return false
}

// suggestedErrorTypeName proposes a name with an Error suffix, keeping an
// Err prefix or suffix from turning into ErrError.
func suggestedErrorTypeName(name string) string {
	name = strings.TrimSuffix(name, "Err")
	if trimmed, ok := strings.CutPrefix(name, "Err"); ok && trimmed != "" {
		name = trimmed
	}
	return name + "Error"
}
