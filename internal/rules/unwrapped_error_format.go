package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"strings"
	"unicode/utf8"
)

// unwrappedErrorFormatRule reports error arguments that fmt.Errorf formats
// without %w. The default form reports calls that wrap nothing, so the
// result has no error chain at all; the partial form reports calls that wrap
// something else with %w and print an error cause as text, as in
// fmt.Errorf("%w: %v", ErrInvalid, err).
type unwrappedErrorFormatRule struct {
	partial bool
}

const wrapErrorVerbFix = "use-wrap-verb"

// NewUnwrappedErrorFormatRule constructs the rule for fmt.Errorf calls that
// format an error operand with a verb other than %w and wrap nothing.
func NewUnwrappedErrorFormatRule() Rule {
	return unwrappedErrorFormatRule{}
}

// NewUnwrappedErrorCauseRule constructs the rule for fmt.Errorf calls that
// wrap one value with %w and format an error cause with another verb.
func NewUnwrappedErrorCauseRule() Rule {
	return unwrappedErrorFormatRule{partial: true}
}

func (rule unwrappedErrorFormatRule) Metadata() Metadata {
	if rule.partial {
		return unwrappedErrorCauseMetadata()
	}
	return Metadata{
		ID: "unwrapped-error-format",
		Summary: "detects fmt.Errorf calls that format an error with %v or %s instead of %w",
		Documentation: "fmt.Errorf(\"load: %v\", err) keeps the error's message but not the error: errors.Is and errors.As on the result no longer find it, so callers up the stack lose the difference between, say, a not-found and a timeout. %w prints the same text and keeps the error in the chain. Many such calls lose nothing in practice, because no caller inspects the chain or an outer frame formats the result with %v again, so this rule is opt-in for code bases that want every error chain kept. When hiding the cause is intended, for example at an API boundary, format err.Error() instead, which says so, or suppress the finding with a reason. This is the fmt.Errorf check of go-errorlint.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		Fixes: []FixMetadata{
			{
				Name: wrapErrorVerbFix,
				Description: "replace the verb with %w",
				Safety: FixUnsafe,
			},
		},
		KnownLimitations: []string{
			"Only calls to the standard fmt.Errorf with a constant format and no %w directive are checked; a call that wraps something else, such as fmt.Errorf(\"%w: %v\", ErrInvalid, err), is left to the opt-in unwrapped-error-cause rule. Each argument whose type implements error and that a directive other than %T formats is reported once, including arguments selected with an explicit index such as %[1]v. A format that fmt cannot parse is skipped.",
			"Formatting err.Error(), a string, is the way to drop the error on purpose and is not reported.",
			"The fix is unsafe because errors.Is and errors.As on the result start to find the wrapped error, which is the intended change but a change in behavior; the printed text stays the same. It is offered only for a plain %v or %s without flags, width, precision or argument index, written in a single string literal with no escape sequence before the verb and, for a raw string, no carriage return. Go 1.20 and later accept several %w verbs in one call, so every reported verb can be fixed; with two or more, the result's Unwrap method returns []error, so errors.Unwrap on it returns nil while errors.Is and errors.As still find each error.",
		},
		Examples: []Example{
			{
				Title: "Wrap the error",
				Incorrect: "return fmt.Errorf(\"load config: %v\", err)",
				Correct: "return fmt.Errorf(\"load config: %w\", err)",
			},
		},
	}
}

func (rule unwrappedErrorFormatRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a call and type information",
			rule.Metadata().ID,
		)
	}
	info := ctx.Info()
	if len(call.Args) < 2 ||
		call.Ellipsis.IsValid() ||
		!isStandardFunction(info, call.Fun, "fmt", "Errorf") {
		return nil, nil
	}
	value := info.Types[call.Args[0]].Value
	if value == nil || value.Kind() != constant.String {
		return nil, nil
	}
	directives, ok := formatDirectives(constant.StringVal(value))
	if !ok {
		return nil, nil
	}
	arguments := call.Args[1:]
	literal, _ := call.Args[0].(*ast.BasicLit)
	findings := make([]Finding, 0)
	// An argument that some directive wraps is in the chain already, so a
	// second directive that prints it, as in "%w (%[1]v)", loses nothing.
	reported := make(map[int]bool)
	wraps := false
	for _, directive := range directives {
		reported[directive.argument] = reported[directive.argument] || directive.verb == 'w'
		wraps = wraps || directive.verb == 'w'
	}
	if wraps != rule.partial {
		return nil, nil
	}
	for _, directive := range directives {
		if directive.verb == 'w' ||
			directive.verb == 'T' ||
			directive.argument >= len(arguments) ||
			reported[directive.argument] {
			continue
		}
		argument := arguments[directive.argument]
		type_ := info.TypeOf(argument)
		if type_ == nil || isUntypedNil(type_) || !isErrorType(type_) {
			continue
		}
		reported[directive.argument] = true
		range_, err := ctx.Range(argument)
		if err != nil {
			return nil, err
		}
		finding := Finding{
			MessageKey: "unwrapped-error",
			Message: fmt.Sprintf(
				"fmt.Errorf formats an error with %%%c, so errors.Is and errors.As cannot find it",
				directive.verb,
			),
			Range: range_,
			Help: "format the error with %w, or format err.Error() to drop it on purpose",
		}
		if directive.plain &&
			(directive.verb == 'v' || directive.verb == 's') &&
			verbAtSameOffset(literal, directive.verbOffset) {
			start := literal.Pos() + 1 + token.Pos(directive.verbOffset)
			verbRange, err := ctx.PositionRange(start, start + 1)
			if err != nil {
				return nil, err
			}
			finding.Fixes = []Fix{
				{
					Name: wrapErrorVerbFix,
					Safety: FixUnsafe,
					Edits: []Edit{{Range: verbRange, NewText: "w"}},
				},
			}
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

// formatDirective is one fmt directive that consumes an argument for its
// verb.
type formatDirective struct {
	verb rune
	// argument is the zero-based index of the argument the verb formats.
	argument int
	// verbOffset is the byte offset of the verb in the format.
	verbOffset int
	// plain reports whether the directive has no flags, width, precision or
	// argument index, so its verb can be replaced alone.
	plain bool
}

// formatDirectives parses a format string as fmt does and returns, for each
// directive that formats an argument, its verb and the argument it formats,
// following explicit argument indexes and star widths and precisions.
func formatDirectives(format string) ([]formatDirective, bool) {
	directives := make([]formatDirective, 0)
	argument := 0
	for index := 0; index < len(format); {
		if format[index] != '%' {
			index++
			continue
		}
		index++
		plain := true
		for index < len(format) && strings.IndexByte("#0+- ", format[index]) >= 0 {
			plain = false
			index++
		}
		var ok bool
		if index, argument, ok = formatIndex(format, index, argument, &plain); !ok {
			return nil, false
		}
		index, argument = formatNumber(format, index, argument, &plain)
		if index < len(format) && format[index] == '.' {
			plain = false
			if index, argument, ok = formatIndex(format, index + 1, argument, &plain);
				!ok {
				return nil, false
			}
			index, argument = formatNumber(format, index, argument, &plain)
		}
		if index, argument, ok = formatIndex(format, index, argument, &plain); !ok {
			return nil, false
		}
		if index >= len(format) {
			return nil, false
		}
		verb, size := utf8.DecodeRuneInString(format[index:])
		if verb == '%' {
			index += size
			continue
		}
		if !('a' <= verb && verb <= 'z' || 'A' <= verb && verb <= 'Z') {
			return nil, false
		}
		directives = append(
			directives,
			formatDirective{
				verb: verb,
				argument: argument,
				verbOffset: index,
				plain: plain,
			},
		)
		argument++
		index += size
	}
	return directives, true
}

// formatIndex parses an explicit argument index such as [2], which selects
// the next argument as the second one.
func formatIndex(format string, index, argument int, plain *bool) (int, int, bool) {
	if index >= len(format) || format[index] != '[' {
		return index, argument, true
	}
	*plain = false
	end := strings.IndexByte(format[index:], ']')
	if end < 2 {
		return index, argument, false
	}
	number := 0
	for _, digit := range format[index + 1:index + end] {
		if digit < '0' || digit > '9' || number > 1e6 {
			return index, argument, false
		}
		number = number * 10 + int(digit - '0')
	}
	if number < 1 {
		return index, argument, false
	}
	return index + end + 1, number - 1, true
}

// formatNumber parses a width or precision, which is digits or a star that
// consumes an argument.
func formatNumber(format string, index, argument int, plain *bool) (int, int) {
	if index < len(format) && format[index] == '*' {
		*plain = false
		return index + 1, argument + 1
	}
	for index < len(format) && '0' <= format[index] && format[index] <= '9' {
		*plain = false
		index++
	}
	return index, argument
}

// verbAtSameOffset reports whether the format is a single string literal
// whose source text has no escape sequence before the byte offset, so the
// offset in the value is the offset in the source after the opening quote.
// A raw string has no escape sequences, but the parser drops carriage
// returns from its text, so one that held any is refused.
func verbAtSameOffset(literal *ast.BasicLit, offset int) bool {
	if literal == nil ||
		literal.Kind != token.STRING ||
		int(literal.End() - literal.Pos()) != len(literal.Value) ||
		len(literal.Value) < offset + 3 {
		return false
	}
	return literal.Value[0] == '`' || !strings.ContainsRune(literal.Value[1:offset + 1], '\\')
}

func unwrappedErrorCauseMetadata() Metadata {
	return Metadata{
		ID: "unwrapped-error-cause",
		Summary: "detects fmt.Errorf calls that wrap one value with %w but print an error cause with %v",
		Documentation: "fmt.Errorf(\"%w: %v\", ErrInvalid, err) wraps the package's own sentinel and keeps the cause only as text, so errors.Is(result, ErrInvalid) holds but errors.Is and errors.As cannot reach the cause. That is often deliberate, to keep a dependency's errors out of a package's contract, and it is then worth a suppression that says so. When the cause should stay reachable, wrap it too: Go 1.20 and later accept several %w verbs, as in fmt.Errorf(\"%w: %w\", ErrInvalid, err). This rule is opt-in; unwrapped-error-format reports calls that wrap nothing.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryMaintainability},
		Fixes: []FixMetadata{
			{
				Name: wrapErrorVerbFix,
				Description: "replace the verb with %w",
				Safety: FixUnsafe,
			},
		},
		KnownLimitations: []string{
			"Only calls to the standard fmt.Errorf with a constant format that has at least one %w directive are checked. Each argument whose type implements error and that a directive other than %w or %T formats is reported once, unless another directive wraps the same argument with %w. A format that fmt cannot parse is skipped.",
			"Formatting err.Error(), a string, is the way to drop the cause on purpose and is not reported.",
			"The fix is unsafe because errors.Is and errors.As on the result start to find the cause, which may widen a package's error contract. It is offered only for a plain %v or %s without flags, width, precision or argument index, written in a single string literal with no escape sequence before the verb and, for a raw string, no carriage return. Replacing %v with %w beside another %w changes the result's Unwrap method from Unwrap() error to Unwrap() []error, so errors.Unwrap on the result returns nil afterwards; errors.Is and errors.As still find both errors.",
		},
		Examples: []Example{
			{
				Title: "Wrap both the sentinel and the cause",
				Incorrect: "return fmt.Errorf(\"%w: %v\", ErrInvalidDocument, err)",
				Correct: "return fmt.Errorf(\"%w: %w\", ErrInvalidDocument, err)",
			},
		},
	}
}
