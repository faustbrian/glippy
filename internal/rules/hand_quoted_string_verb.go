package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
)

const handQuotedStringVerbID = "hand-quoted-string-verb"

// handQuotedPrintfFunctions lists, per package, the printf-style functions
// and methods whose output is a message for people. Sprintf and the other
// general formatters are left out: their output is often another language,
// such as SQL, YAML, shell or an HTTP header, whose quoting %q does not
// follow.
var handQuotedPrintfFunctions = map[string]map[string]bool{
	"fmt": {"Errorf": true},
	"log": {"Printf": true, "Fatalf": true, "Panicf": true},
	"testing": {"Errorf": true, "Fatalf": true, "Logf": true, "Skipf": true},
}

type handQuotedStringVerbRule struct{}

// NewHandQuotedStringVerbRule constructs the restriction rule for %s
// directives wrapped in literal quote characters.
func NewHandQuotedStringVerbRule() Rule {
	return handQuotedStringVerbRule{}
}

func (handQuotedStringVerbRule) Metadata() Metadata {
	return Metadata{
		ID: handQuotedStringVerbID,
		Summary: "detects printf formats that wrap %s in literal quote characters instead of using %q",
		Documentation: "A message such as fmt.Errorf(\"open \\\"%s\\\"\", path) quotes a string by hand, so a value that contains a quote, a newline or a control character prints ambiguously or breaks the line. %q quotes the value with Go syntax and escapes those characters. The Google Go style guide asks for %q. Only functions whose output is a message for people are checked: fmt.Errorf, log and testing; Sprintf, Printf and Fprintf often build SQL, YAML, shell or HTTP headers, where Go quoting would be wrong. Hand quoting with single quotes is reported too, although %q changes the quote character. The output differs whenever the value holds such characters, so this rule is opt-in and offers no fix.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only fmt.Errorf, the log Printf, Fatalf and Panicf functions and Logger methods, and the testing Errorf, Fatalf, Logf and Skipf methods are checked, with a constant format and no spread arguments. fmt.Sprintf, Printf, Fprintf and Appendf are not, because their output is often SQL, YAML, shell or an HTTP header, and other printf wrappers are not.",
			"Only a %s without flags, width, precision or argument index, with the same quote character, a double or single quote, right before and right after it, is reported, unless that opening quote is escaped with a backslash in the value, as in text that itself shows Go or JSON source, and only when the value is a string or byte slice without a Format method, whose %q output is the quoted text.",
			"No fix is offered because %q escapes characters the hand-quoted form prints as they are.",
		},
		Examples: []Example{
			{
				Title: "Quote with %q",
				Incorrect: "log.Printf(\"open \\\"%s\\\"\", path)",
				Correct: "log.Printf(\"open %q\", path)",
			},
		},
	}
}

func (handQuotedStringVerbRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a call and type information",
			handQuotedStringVerbID,
		)
	}
	info := ctx.Info()
	formatIndex, ok := handQuotedFormatIndex(info, call)
	if !ok || call.Ellipsis.IsValid() || len(call.Args) <= formatIndex {
		return nil, nil
	}
	value := info.Types[call.Args[formatIndex]].Value
	if value == nil || value.Kind() != constant.String {
		return nil, nil
	}
	format := constant.StringVal(value)
	directives, ok := formatDirectives(format)
	if !ok {
		return nil, nil
	}
	arguments := call.Args[formatIndex + 1:]
	findings := make([]Finding, 0)
	for _, directive := range directives {
		offset := directive.verbOffset
		if directive.verb != 's' ||
			!directive.plain ||
			offset < 2 ||
			offset + 1 >= len(format) ||
			format[offset - 2] != format[offset + 1] ||
			offset >= 3 && format[offset - 3] == '\\' ||
			format[offset + 1] != '"' && format[offset + 1] != '\'' ||
			directive.argument >= len(arguments) ||
			!quotableString(info.TypeOf(arguments[directive.argument])) {
			continue
		}
		formatRange, err := ctx.Range(call.Args[formatIndex])
		if err != nil {
			return nil, err
		}
		argumentRange, err := ctx.Range(arguments[directive.argument])
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: handQuotedStringVerbID,
				Message: "the format quotes %s by hand; %q quotes the value and escapes quotes and control characters inside it",
				Range: formatRange,
				Related: []Related{
					{
						Range: argumentRange,
						Message: "the value formatted with the hand-quoted %s",
						Label: "value quoted by hand",
					},
				},
				Help: "replace the quoted %s with %q",
			},
		)
	}
	return findings, nil
}

// handQuotedFormatIndex returns the index of the format parameter of a
// call to one of the checked printf-style functions or methods.
func handQuotedFormatIndex(info *types.Info, call *ast.CallExpr) (int, bool) {
	var identifier *ast.Ident
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		identifier = function
	case *ast.SelectorExpr:
		identifier = function.Sel
	default:
		return 0, false
	}
	function, _ := info.ObjectOf(identifier).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		!handQuotedPrintfFunctions[function.Pkg().Path()][function.Name()] {
		return 0, false
	}
	signature := function.Type().(*types.Signature)
	return signature.Params().Len() - 2, true
}

// quotableString reports whether %q prints a value of the type as its
// quoted text: a string or byte slice that has no Format method.
func quotableString(type_ types.Type) bool {
	if type_ == nil || hasFormatMethod(type_) {
		return false
	}
	switch underlying := type_.Underlying().(type) {
	case *types.Basic:
		return underlying.Info() & types.IsString != 0
	case *types.Slice:
		element, _ := underlying.Elem().(*types.Basic)
		return element != nil && element.Kind() == types.Byte
	}
	return false
}
