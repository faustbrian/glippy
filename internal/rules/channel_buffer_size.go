package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
)

const channelBufferSizeID = "channel-buffer-size"

type channelBufferSizeRule struct{}

// NewChannelBufferSizeRule constructs the rule for channels made with a
// constant buffer larger than one.
func NewChannelBufferSizeRule() Rule {
	return channelBufferSizeRule{}
}

func (channelBufferSizeRule) Metadata() Metadata {
	return Metadata{
		ID: channelBufferSizeID,
		Summary: "detects channels made with a constant buffer size other than zero or one",
		Documentation: "The Uber Go style guide says a channel should usually be unbuffered or have a buffer of one, because any other size hides how producers behave when consumers fall behind: a buffer of 64 only delays the moment the sender blocks, and the number is rarely derived from anything. A larger buffer is sometimes right, as for a result channel sized to the number of senders so none of them blocks, which is why this is an opt-in restriction rule and why sizes computed at run time are not reported. It reports a make call for a channel type whose size argument is a constant other than 0 or 1.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only constant sizes are reported; a size computed at run time, such as len(jobs), is the usual way to size a channel so that no sender blocks, and is left alone.",
			"No fix is offered: changing the buffer size changes when senders block.",
		},
		Examples: []Example{
			{
				Title: "Use an unbuffered channel",
				Incorrect: "results := make(chan result, 64)",
				Correct: "results := make(chan result)",
			},
		},
	}
}

func (channelBufferSizeRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a call and type information",
			channelBufferSizeID,
		)
	}
	info := ctx.Info()
	identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok || len(call.Args) != 2 {
		return nil, nil
	}
	if builtin, _ := info.Uses[identifier].(*types.Builtin);
		builtin == nil || builtin.Name() != "make" {
		return nil, nil
	}
	if _, channel := unusedCoreType(info.TypeOf(call.Args[0])).(*types.Chan); !channel {
		return nil, nil
	}
	size := info.Types[call.Args[1]].Value
	if size == nil {
		return nil, nil
	}
	if value, exact := constant.Int64Val(constant.ToInt(size));
		exact && (value == 0 || value == 1) {
		return nil, nil
	}
	range_, err := ctx.Range(call.Args[1])
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: channelBufferSizeID,
			Message: fmt.Sprintf(
				"channel buffer size is %s, not zero or one",
				size.ExactString(),
			),
			Range: range_,
			Help: "use an unbuffered channel or a buffer of one, or record why this size is right",
		},
	}, nil
}
