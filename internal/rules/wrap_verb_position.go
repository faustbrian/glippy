package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
)

const wrapVerbPositionID = "wrap-verb-position"

type wrapVerbPositionRule struct{}

// NewWrapVerbPositionRule constructs the restriction rule for fmt.Errorf
// formats whose only %w is neither first nor last.
func NewWrapVerbPositionRule() Rule {
	return wrapVerbPositionRule{}
}

func (wrapVerbPositionRule) Metadata() Metadata {
	return Metadata{
		ID: wrapVerbPositionID,
		Summary: "detects fmt.Errorf formats whose %w is neither at the end nor at the start",
		Documentation: "The Google Go style guide puts %w at the end of the format, as in fmt.Errorf(\"load config: %w\", err), so the printed chain reads from the outermost context to the root cause, and allows it first only for a sentinel that classifies the error, as in fmt.Errorf(\"%w: %s\", ErrInvalid, name). A %w in the middle of the text splits the context around the cause. Uber's guide and the Go blog do not take a position, so this rule is opt-in.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only calls to the standard fmt.Errorf with a constant format and exactly one %w are checked, and only a %w without flags, width or argument index; a format with several %w, such as \"%w: %w\", is left alone.",
			"Any text after the %w counts, including a trailing period or newline.",
			"No fix is offered because moving the verb changes the error's text.",
		},
		Examples: []Example{
			{
				Title: "Put the wrapped error last",
				Incorrect: "return fmt.Errorf(\"open %w at %s\", err, path)",
				Correct: "return fmt.Errorf(\"open %s: %w\", path, err)",
			},
		},
	}
}

func (wrapVerbPositionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a call and type information",
			wrapVerbPositionID,
		)
	}
	format, directives, ok := errorfDirectives(ctx.Info(), call)
	if !ok {
		return nil, nil
	}
	wraps := make([]formatDirective, 0, 1)
	for _, directive := range directives {
		if directive.verb == 'w' {
			wraps = append(wraps, directive)
		}
	}
	if len(wraps) != 1 ||
		!wraps[0].plain ||
		wraps[0].verbOffset == 1 ||
		wraps[0].verbOffset == len(format) - 1 {
		return nil, nil
	}
	range_, err := ctx.Range(call.Args[0])
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: wrapVerbPositionID,
			Message: "%w sits in the middle of the format, so the wrapped error's text is not where readers look for it",
			Range: range_,
			Help: "put %w at the end of the format, or first when it wraps a sentinel",
		},
	}, nil
}

// errorfDirectives returns the constant format of a call to the standard
// fmt.Errorf and its parsed directives, or false when the call has no
// arguments to format, spreads a slice, or has a format fmt cannot parse.
func errorfDirectives(info *types.Info, call *ast.CallExpr) (string, []formatDirective, bool) {
	if len(call.Args) < 2 ||
		call.Ellipsis.IsValid() ||
		!isStandardFunction(info, call.Fun, "fmt", "Errorf") {
		return "", nil, false
	}
	value := info.Types[call.Args[0]].Value
	if value == nil || value.Kind() != constant.String {
		return "", nil, false
	}
	format := constant.StringVal(value)
	directives, ok := formatDirectives(format)
	return format, directives, ok
}
