package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"strconv"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
)

type sprintfConcatenationRule struct{}

const concatenateStringsFix = "concatenate-strings"

// NewSprintfConcatenationRule constructs the rule that reports fmt.Sprintf
// calls whose format only joins string arguments with constant text.
func NewSprintfConcatenationRule() Rule {
	return sprintfConcatenationRule{}
}

func (sprintfConcatenationRule) Metadata() Metadata {
	return Metadata{
		ID: "sprintf-concatenation",
		Summary: "detects fmt.Sprintf calls that only join strings",
		Documentation: "fmt.Sprintf whose constant format consists of text and plain %s or %v directives, each formatting a value of type string, produces exactly the concatenation of the text and the strings. Concatenation with + computes the length once and copies the parts into one allocation, while Sprintf parses the format and boxes every argument into an interface. The rule extends perfsprint v0.10.1's strconcat check, which accepts one directive at the start or end of the format, to any number of directives.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryPerformance},
		Fixes: []FixMetadata{
			{
				Name: concatenateStringsFix,
				Description: "replace fmt.Sprintf with a concatenation of the text and the strings",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"Only the standard library fmt.Sprintf with a constant format is checked; a directive with flags, a width or a precision, a verb other than %s or %v, and explicit argument indexes that reorder or reuse arguments, are left alone.",
			"Only arguments of the predeclared string type are reported; a defined string type can implement fmt.Stringer or fmt.Formatter, which fmt would call, and concatenation would change the result type.",
			"A format that is exactly %s is reported by unnecessary-sprintf instead.",
			"The fix parenthesizes the sum except where the call is a statement, an argument, a composite literal element or a value that is assigned, sent or returned, and is withheld there when every argument is a constant.",
			"The fix writes the text as raw string literals when the format is one raw string literal and the text holds no backquote or carriage return, and as interpreted string literals otherwise; it is withheld when it would remove comments.",
		},
		Examples: []Example{
			{
				Title: "Concatenate strings directly",
				Incorrect: `key := fmt.Sprintf("%s:%s", tenant, name)`,
				Correct: `key := tenant + ":" + name`,
			},
		},
	}
}

func (sprintfConcatenationRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("sprintf-concatenation requires a call expression")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("sprintf-concatenation requires complete type information")
	}
	if len(call.Args) < 2 ||
		call.Ellipsis.IsValid() ||
		!isStandardFunction(ctx.Info(), call.Fun, "fmt", "Sprintf") {
		return nil, nil
	}
	format := ctx.Info().Types[call.Args[0]].Value
	if format == nil || format.Kind() != constant.String {
		return nil, nil
	}
	arguments := call.Args[1:]
	texts, found := concatenationFormat(constant.StringVal(format), len(arguments))
	if !found {
		return nil, nil
	}
	for _, argument := range arguments {
		if !isPredeclared(ctx.Info().TypeOf(argument), types.String, types.UntypedString) {
			return nil, nil
		}
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "string-only-format",
		Message: "fmt.Sprintf that only joins strings is slower than concatenation",
		Range: range_,
		Help: "concatenate the strings with +",
	}
	argumentRanges := make([]source.Range, 0, len(arguments))
	for _, argument := range arguments {
		argumentRange, err := ctx.Range(argument)
		if err != nil {
			return nil, err
		}
		argumentRanges = append(argumentRanges, argumentRange)
	}
	if commentsOutsideRetainedRanges(ctx.File().Comments(), range_, argumentRanges...) {
		finding.WithheldFixes = []WithheldFix{
			{
				Name: concatenateStringsFix,
				Reason: FixWithheldComments,
				Message: "replacing this formatting call would remove comments",
			},
		}
		return []Finding{finding}, nil
	}
	parts := make([]string, 0, 2 * len(arguments) + 1)
	for index, argument := range arguments {
		if texts[index] != "" {
			parts = append(parts, quoteLike(call.Args[0], texts[index]))
		}
		text, _ := ctx.File().Slice(argumentRanges[index])
		parts = append(parts, directExpressionReplacement(argument, text))
	}
	if last := texts[len(arguments)]; last != "" {
		parts = append(parts, quoteLike(call.Args[0], last))
	}
	replacement := strings.Join(parts, " + ")
	if !constantStringFixable(ctx, call) {
		// Outside a statement, argument, composite literal or return value,
		// the sum needs parentheses to keep binding as one operand, and a
		// sum of constants would become a constant, which can be a duplicate
		// switch case or map key or make len a constant.
		if allConstant(ctx.Info(), arguments) {
			return []Finding{finding}, nil
		}
		replacement = "(" + replacement + ")"
	}
	finding.Fixes = []Fix{
		{
			Name: concatenateStringsFix,
			Safety: FixSuggestion,
			Edits: []Edit{{Range: range_, NewText: replacement}},
		},
	}
	return []Finding{finding}, nil
}

// allConstant reports whether every argument is a constant.
func allConstant(info *types.Info, arguments []ast.Expr) bool {
	for _, argument := range arguments {
		if info.Types[argument].Value == nil {
			return false
		}
	}
	return true
}

// concatenationFormat splits a format made of text and plain %s or %v
// directives into the text around the directives, with %% unescaped. It
// reports false unless the format has exactly operands such directives,
// each taking the next argument, and some text or more than one directive.
func concatenationFormat(format string, operands int) ([]string, bool) {
	texts := make([]string, 0, operands + 1)
	var current strings.Builder
	for index := 0; index < len(format); index++ {
		if format[index] != '%' {
			current.WriteByte(format[index])
			continue
		}
		index++
		if index < len(format) && format[index] == '%' {
			current.WriteByte('%')
			continue
		}
		explicit := "[" + strconv.Itoa(len(texts) + 1) + "]"
		if strings.HasPrefix(format[index:], explicit) {
			index += len(explicit)
		}
		if index >= len(format) || (format[index] != 's' && format[index] != 'v') {
			return nil, false
		}
		texts = append(texts, current.String())
		current.Reset()
	}
	texts = append(texts, current.String())
	if len(texts) != operands + 1 {
		return nil, false
	}
	return texts, operands > 1 || texts[0] != "" || texts[1] != ""
}

// quoteLike quotes text as a raw string literal when format is written as
// one, so multi-line text such as SQL stays readable, and as an interpreted
// string literal otherwise or when a raw literal cannot hold the text.
func quoteLike(format ast.Expr, text string) string {
	literal, ok := ast.Unparen(format).(*ast.BasicLit)
	if ok && strings.HasPrefix(literal.Value, "`") && !strings.ContainsAny(text, "`\r") {
		return "`" + text + "`"
	}
	return strconv.Quote(text)
}
