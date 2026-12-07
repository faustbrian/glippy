package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

const slogMixedArgumentsID = "slog-mixed-arguments"

// slogArgumentStart maps each log/slog function and method that takes
// key-value arguments to the index of its first such argument.
var slogArgumentStart = map[string]int{
	"log/slog.Log": 3,
	"log/slog.Debug": 1,
	"log/slog.Info": 1,
	"log/slog.Warn": 1,
	"log/slog.Error": 1,
	"log/slog.DebugContext": 2,
	"log/slog.InfoContext": 2,
	"log/slog.WarnContext": 2,
	"log/slog.ErrorContext": 2,
	"log/slog.With": 0,
	"log/slog.Group": 1,
	"(*log/slog.Logger).Log": 3,
	"(*log/slog.Logger).Debug": 1,
	"(*log/slog.Logger).Info": 1,
	"(*log/slog.Logger).Warn": 1,
	"(*log/slog.Logger).Error": 1,
	"(*log/slog.Logger).DebugContext": 2,
	"(*log/slog.Logger).InfoContext": 2,
	"(*log/slog.Logger).WarnContext": 2,
	"(*log/slog.Logger).ErrorContext": 2,
	"(*log/slog.Logger).With": 0,
}

type slogMixedArgumentsRule struct{}

// NewSlogMixedArgumentsRule constructs the rule for slog calls that mix
// key-value pairs with slog.Attr values.
func NewSlogMixedArgumentsRule() Rule {
	return slogMixedArgumentsRule{}
}

func (slogMixedArgumentsRule) Metadata() Metadata {
	return Metadata{
		ID: slogMixedArgumentsID,
		Summary: "detects slog calls that mix key-value pairs and attributes",
		Documentation: "log/slog accepts structured arguments either as alternating keys and values or as slog.Attr values, and a call may mix both. A call that mixes them is harder to read and review, and a key-value pair placed after an Attr is easy to misalign when the list is edited. This rule reports a log/slog function or slog.Logger method call that passes at least one string key and at least one slog.Attr, pointing at the first Attr. A slog.Group call among key-value pairs is accepted, as in sloglint. This is sloglint's default no-mixed-args check.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only log/slog's own functions and slog.Logger methods are checked; wrappers that forward to them are not, because sloglint checks them only when configured by name.",
			"A key is an argument whose type is exactly string, as in sloglint, so a key of a named string type is treated as a value.",
			"A spread []any or []slog.Attr argument is skipped, because its elements are not visible.",
		},
		Examples: []Example{
			{
				Title: "Use one argument style per call",
				Incorrect: "slog.Info(\"saved\", \"id\", id, slog.Int(\"size\", size))",
				Correct: "slog.Info(\"saved\", \"id\", id, \"size\", size)",
			},
		},
	}
}

func (slogMixedArgumentsRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", slogMixedArgumentsID)
	}
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("%s requires a call expression", slogMixedArgumentsID)
	}
	info := ctx.Info()
	callee := typeutil.StaticCallee(info, call)
	if callee == nil {
		return nil, nil
	}
	start, found := slogArgumentStart[callee.FullName()]
	if !found || len(call.Args) <= start {
		return nil, nil
	}
	attribute := mixedSlogAttribute(info, call.Args[start:])
	if attribute == nil {
		return nil, nil
	}
	range_, err := ctx.Range(attribute)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: slogMixedArgumentsID,
			Message: "key-value pairs and attributes should not be mixed",
			Range: range_,
			Help: "write every argument of the call as key-value pairs, or every one as a slog.Attr",
		},
	}, nil
}

// mixedSlogAttribute returns the first slog.Attr argument, other than a
// slog.Group call, when the arguments also hold a string key; otherwise nil.
func mixedSlogAttribute(info *types.Info, arguments []ast.Expr) ast.Expr {
	keys := false
	var attributes []ast.Expr
	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		switch types.TypeString(info.TypeOf(argument), nil) {
		case "string":
			keys = true
			index++
		case "log/slog.Attr":
			attributes = append(attributes, argument)
		}
	}
	if !keys {
		return nil
	}
	for _, attribute := range attributes {
		if call, isCall := ast.Unparen(attribute).(*ast.CallExpr); isCall {
			if callee := typeutil.StaticCallee(info, call);
				callee != nil && callee.FullName() == "log/slog.Group" {
				continue
			}
		}
		return attribute
	}
	return nil
}
