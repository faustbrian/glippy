package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type timerChannelLenRule struct{}

// NewTimerChannelLenRule constructs the rule for len and cap of a timer or
// ticker channel.
func NewTimerChannelLenRule() Rule {
	return timerChannelLenRule{}
}

func (timerChannelLenRule) Metadata() Metadata {
	return Metadata{
		ID: "timer-channel-len",
		Summary: "detects len or cap of a time.Timer or time.Ticker channel",
		Documentation: "Since Go 1.23 the channel of a time.Timer or time.Ticker is unbuffered: a value is delivered only when a receiver is ready, so len and cap of t.C always return zero. Code that polls len(t.C) to see whether the timer fired, or cap(t.C) to size a drain, never sees a pending tick. Receive from the channel in a select with a default case instead.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only direct len and cap calls on the C field of a time.Timer or time.Ticker are recognized; a channel copied into another variable first is not followed.",
			"A program built with asynctimerchan=1, set by GODEBUG, a godebug line or default=go1.22 or older in go.mod or go.work, or a //go:debug directive, restores the buffered channel of Go 1.22 and earlier on Go 1.25 and 1.26; the rule still reports, and the setting has no effect from Go 1.27.",
			"A module whose go.mod has no go directive is analyzed as the newest supported version, although the go command treats it as go 1.16 with buffered timer channels, so such a module is still reported.",
			"A Timer or Ticker built by hand, with its C field set from a composite literal or assignment, is still reported, although its channel may be buffered.",
			"No fix is offered because the replacement receive changes the code's control flow.",
		},
		Examples: []Example{
			{
				Title: "Poll the timer with a non-blocking receive",
				Incorrect: "if len(timer.C) > 0 {\n\treturn expired()\n}",
				Correct: "select {\ncase <-timer.C:\n\treturn expired()\ndefault:\n}",
			},
		},
	}
}

func (timerChannelLenRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("timer-channel-len requires type information")
	}
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("timer-channel-len requires a call expression")
	}
	info := ctx.Info()
	function, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if function == nil || len(call.Args) != 1 {
		return nil, nil
	}
	builtin, _ := info.Uses[function].(*types.Builtin)
	if builtin == nil || (builtin.Name() != "len" && builtin.Name() != "cap") {
		return nil, nil
	}
	selector, _ := ast.Unparen(call.Args[0]).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "C" {
		return nil, nil
	}
	field, _ := info.Uses[selector.Sel].(*types.Var)
	if field == nil || !field.IsField() {
		return nil, nil
	}
	owner := timerOwner(info.Selections[selector])
	if owner == "" {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "timer-channel-len",
			Message: fmt.Sprintf(
				"%s of a time.%s channel is always zero since Go 1.23",
				builtin.Name(),
				owner,
			),
			Range: range_,
			Help: "receive from the channel in a select with a default case to test whether it fired",
		},
	}, nil
}

// timerOwner returns "Timer" or "Ticker" when the selection is the C field
// declared by that time type, directly or through embedding.
func timerOwner(selection *types.Selection) string {
	if selection == nil || selection.Kind() != types.FieldVal {
		return ""
	}
	field, _ := selection.Obj().(*types.Var)
	if field == nil || field.Pkg() == nil || field.Pkg().Path() != "time" {
		return ""
	}
	for _, name := range []string{"Timer", "Ticker"} {
		object := field.Pkg().Scope().Lookup(name)
		if object == nil {
			continue
		}
		structure, _ := object.Type().Underlying().(*types.Struct)
		if structure == nil {
			continue
		}
		for index := range structure.NumFields() {
			if structure.Field(index) == field {
				return name
			}
		}
	}
	return ""
}
