package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
	"unicode"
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
		Documentation: "Go names error types with an Error suffix, such as os.PathError and json.SyntaxError, so a reader recognizes an error type in errors.As(err, &target) and in signatures. A type named Timeout or BadInput that implements error hides that it is one. The convention is style, so the rule is in the restriction preset. It is adapted from golangci-lint's errname check for types; error-variable-prefix covers its check of sentinel variables. The rule reports a package-level named type, other than an interface or an alias, whose value or pointer has an Error() string method declared on it, unless Error is the last camel-case word of its name and appears nowhere else in it, or, for a slice or array type, its last word is Error or Errors and either error or errors appears exactly once, or the name is all lower case or all upper case, which errname accepts as an initialism.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeGenDecl},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only types with an Error method of their own, value or pointer receiver, count; unlike errname, a type that gets Error by embedding, and an alias of an error type, are not reported.",
			"As in errname, a slice or array type may end in Errors instead, a map type may not, and an all-lower-case or all-upper-case name, such as timeout or EOF, is accepted. Unlike errname, which reads the declared type expression, a slice or array is recognized by its underlying type, so a type declared from another slice type counts as one.",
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

// errorTypeNamed reports whether a type's name follows errname: Error as
// its last camel-case word and nowhere else, Errors instead for a slice or
// array, or an all-lower-case or all-upper-case name, which errname treats
// as an initialism.
func errorTypeNamed(object *types.TypeName) bool {
	name := object.Name()
	if name == strings.ToLower(name) || name == strings.ToUpper(name) {
		return true
	}
	words := camelWords(name)
	last := words[len(words) - 1]
	count := 0
	switch object.Type().Underlying().(type) {
	case *types.Slice, *types.Array:
		errorCount, errorsCount := 0, 0
		for _, word := range words {
			switch strings.ToLower(word) {
			case "error":
				errorCount++
			case "errors":
				errorsCount++
			}
		}
		return (errorsCount == 1 || errorCount == 1) &&
			(last == "Error" || last == "Errors")
	}
	for _, word := range words {
		if strings.ToLower(word) == "error" {
			count++
		}
	}
	return count == 1 && last == "Error"
}

// camelWords splits a Go identifier into its camel-case words.
func camelWords(name string) []string {
	words := make([]string, 0)
	start := 0
	runes := []rune(name)
	for index := 1; index < len(runes); index++ {
		if unicode.IsUpper(runes[index]) &&
			(!unicode.IsUpper(runes[index - 1]) ||
				index + 1 < len(runes) && !unicode.IsUpper(runes[index + 1])) {
			words = append(words, string(runes[start:index]))
			start = index
		}
	}
	return append(words, string(runes[start:]))
}

// suggestedErrorTypeName proposes a name with an Error suffix. Every Err,
// Error or Errors word is dropped, so ErrMissing becomes MissingError and
// APIErrorCode APICodeError, Xxx stands in when nothing is left, and the
// first letter keeps its case, so the name keeps its visibility.
func suggestedErrorTypeName(name string) string {
	exported := unicode.IsUpper([]rune(name)[0])
	kept := make([]string, 0)
	for _, word := range camelWords(name) {
		switch strings.ToLower(word) {
		case "err", "error", "errors":
		default:
			kept = append(kept, word)
		}
	}
	if len(kept) == 0 {
		kept = []string{"Xxx"}
	}
	first := []rune(kept[0])
	switch {
	case exported:
		first[0] = unicode.ToUpper(first[0])
	case kept[0] == strings.ToUpper(kept[0]):
		// An initialism such as API becomes api, not aPI.
		first = []rune(strings.ToLower(kept[0]))
	default:
		first[0] = unicode.ToLower(first[0])
	}
	kept[0] = string(first)
	return strings.Join(kept, "") + "Error"
}
