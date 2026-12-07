package rules

import (
	"fmt"
	"go/ast"
	"strings"
)

const failurePrefixInWrapID = "failure-prefix-in-wrap"

// failurePrefixes are the openings the Uber and Google style guides name
// as noise in wrap text, lower-cased and followed by the space that ends
// the phrase.
var failurePrefixes = []string{"failed to ", "unable to ", "couldn't ", "could not "}

type failurePrefixInWrapRule struct{}

// NewFailurePrefixInWrapRule constructs the restriction rule for wrap text
// that opens with "failed to" and similar phrases.
func NewFailurePrefixInWrapRule() Rule {
	return failurePrefixInWrapRule{}
}

func (failurePrefixInWrapRule) Metadata() Metadata {
	return Metadata{
		ID: failurePrefixInWrapID,
		Summary: "detects fmt.Errorf wrap text that starts with \"failed to\", \"unable to\", \"couldn't\" or \"could not\"",
		Documentation: "Every level that wraps an error with \"failed to ...: %w\" adds the same phrase, so the final message reads \"failed to x: failed to y: failed to z: connection refused\". The Uber style guide asks wrap text to name the operation instead, as in \"new store: %w\", and the Google guide asks for context that adds information. The phrases are harmless where only one level wraps, so this rule is opt-in.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only calls to the standard fmt.Errorf with a constant format that wraps an error with %w are checked; errors.New text and formats that print an error with %v start a chain rather than wrap one.",
			"Only the start of the format is checked, ignoring letter case; the phrases later in the text, after other context, are not reported.",
			"No fix is offered because the replacement wording is the author's choice.",
		},
		Examples: []Example{
			{
				Title: "Name the operation",
				Incorrect: "return fmt.Errorf(\"failed to open config: %w\", err)",
				Correct: "return fmt.Errorf(\"open config: %w\", err)",
			},
		},
	}
}

func (failurePrefixInWrapRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a call and type information",
			failurePrefixInWrapID,
		)
	}
	format, directives, ok := errorfDirectives(ctx.Info(), call)
	if !ok {
		return nil, nil
	}
	wraps := false
	for _, directive := range directives {
		wraps = wraps || directive.verb == 'w'
	}
	lower := strings.ToLower(format)
	for _, prefix := range failurePrefixes {
		if !wraps || !strings.HasPrefix(lower, prefix) {
			continue
		}
		range_, err := ctx.Range(call.Args[0])
		if err != nil {
			return nil, err
		}
		phrase := strings.TrimSuffix(prefix, " ")
		return []Finding{
			{
				MessageKey: failurePrefixInWrapID,
				Message: "wrap text starts with \"" +
					phrase +
					"\", which repeats at every level of the error chain",
				Range: range_,
				Help: "name the operation instead, as in \"open config: %w\"",
			},
		}, nil
	}
	return nil, nil
}
