package rules

import (
	"fmt"
	"go/ast"
	"strings"
)

const separatorJoinedErrorsID = "separator-joined-errors"

type separatorJoinedErrorsRule struct{}

// NewSeparatorJoinedErrorsRule constructs the restriction rule for
// fmt.Errorf formats that only join wrapped errors with a separator.
func NewSeparatorJoinedErrorsRule() Rule {
	return separatorJoinedErrorsRule{}
}

func (separatorJoinedErrorsRule) Metadata() Metadata {
	return Metadata{
		ID: separatorJoinedErrorsID,
		Summary: "detects fmt.Errorf formats that only join two or more %w with a punctuation separator",
		Documentation: "fmt.Errorf(\"%w; %w\", first, second) adds no context; it only combines errors, which errors.Join, added in Go 1.20, says directly. errors.Join also drops nil errors, where fmt.Errorf prints %!w(<nil>), and separates the messages with newlines. A format that puts a sentinel first, such as \"%w: %w\", classifies the second error and is not reported. The rule follows spf13's go-skills playbook; joining with a separator is valid Go, so it is opt-in.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only calls to the standard fmt.Errorf with a constant format made only of two or more plain %w directives, the first at the start and the last at the end, are checked. Every separator between them must be the same non-empty text made of spaces, tabs, newlines, semicolons, commas and vertical bars.",
			"No fix is offered because errors.Join changes the text, which separates the messages with newlines, and drops nil errors.",
		},
		Examples: []Example{
			{
				Title: "Join the errors",
				Incorrect: "return fmt.Errorf(\"%w; %w\", readErr, closeErr)",
				Correct: "return errors.Join(readErr, closeErr)",
			},
		},
	}
}

func (separatorJoinedErrorsRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a call and type information",
			separatorJoinedErrorsID,
		)
	}
	format, directives, ok := errorfDirectives(ctx.Info(), call)
	if !ok || !separatorOnlyWrapFormat(format, directives) {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: separatorJoinedErrorsID,
			Message: "fmt.Errorf only joins errors with a separator; errors.Join says so directly",
			Range: range_,
			Help: "use errors.Join, which separates the messages with newlines and drops nil errors",
		},
	}, nil
}

// separatorOnlyWrapFormat reports whether a format is two or more plain %w
// directives, from its first byte to its last, separated by the same
// punctuation and whitespace.
func separatorOnlyWrapFormat(format string, directives []formatDirective) bool {
	if len(directives) < 2 ||
		directives[0].verbOffset != 1 ||
		directives[len(directives) - 1].verbOffset != len(format) - 1 {
		return false
	}
	separator := ""
	for index, directive := range directives {
		if directive.verb != 'w' || !directive.plain {
			return false
		}
		if index == 0 {
			continue
		}
		between := format[directives[index - 1].verbOffset + 1:directive.verbOffset - 1]
		if between == "" ||
			strings.Trim(between, " \t\n;,|") != "" ||
			index > 1 && between != separator {
			return false
		}
		separator = between
	}
	return true
}
