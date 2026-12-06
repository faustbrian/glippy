package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"regexp"
)

type monthAsMinutesLayoutRule struct{}

// NewMonthAsMinutesLayoutRule constructs the rule for time layouts that
// write the month token 01 where the minutes belong.
func NewMonthAsMinutesLayoutRule() Rule {
	return monthAsMinutesLayoutRule{}
}

func (monthAsMinutesLayoutRule) Metadata() Metadata {
	return Metadata{
		ID: "month-as-minutes-layout",
		Summary: "detects time layouts that write the month 01 after an hour where the minutes 04 belong",
		Documentation: "In a Go time layout, 01 is the month and 04 is the minutes. A layout such as \"15:01:05\" or \"3:01 PM\", copied from a strftime or PHP pattern where m or mm means minutes, formats the month in the minutes' place, so 14:30 in December prints as 14:12, and parses a minute value as a month. The rule reports a constant layout passed to Time.Format, Time.AppendFormat, time.Parse or time.ParseInLocation in which an hour token, 15, 03 or 3, is followed by :01. time-layout covers the transposed date 2006-02-01.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a constant layout, a literal or a named constant, passed directly is checked; a layout built at run time, passed through a variable that is not constant, or given to a method expression such as time.Time.Format(at, layout) is not.",
			"An hour token counts only when no digit comes right before it, so a layout such as \"13:01\", which Go reads as month 1, hour 3 and month 01, is not reported.",
			"No fix is offered, because the layout may also be wrong elsewhere; replace 01 after the hour with 04.",
		},
		Examples: []Example{
			{
				Title: "Use 04 for the minutes",
				Incorrect: "ready.Format(\"15:01:05\")",
				Correct: "ready.Format(\"15:04:05\")",
			},
		},
	}
}

// hourThenMonth matches an hour token followed by :01, the month.
var hourThenMonth = regexp.MustCompile(`(^|[^0-9])(15|03|3):01`)

func (monthAsMinutesLayoutRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("month-as-minutes-layout requires type information")
	}
	file, ok := node.(*ast.File)
	if !ok {
		return nil, fmt.Errorf("month-as-minutes-layout requires a file")
	}
	info := ctx.Info()
	var layouts []ast.Expr
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			layout := timeLayoutArgument(info, call)
			if layout == nil {
				return true
			}
			value := info.Types[layout].Value
			if value != nil &&
				value.Kind() == constant.String &&
				hourThenMonth.MatchString(constant.StringVal(value)) {
				layouts = append(layouts, layout)
			}
			return true
		},
	)
	findings := make([]Finding, 0, len(layouts))
	for _, layout := range layouts {
		range_, err := ctx.Range(layout)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "month-as-minutes-layout",
				Message: fmt.Sprintf(
					"layout %s writes 01, the month, after the hour where the minutes 04 belong",
					types.ExprString(layout),
				),
				Range: range_,
				Help: "use 04 for the minutes",
			},
		)
	}
	return findings, nil
}

// timeLayoutArgument returns the layout argument of a call to Time.Format,
// Time.AppendFormat, time.Parse or time.ParseInLocation, or nil.
func timeLayoutArgument(info *types.Info, call *ast.CallExpr) ast.Expr {
	function, _ := restrictionCallObject(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "time" {
		return nil
	}
	position := -1
	if receiver := function.Signature().Recv(); receiver != nil {
		named, _ := types.Unalias(receiver.Type()).(*types.Named)
		if named == nil || named.Obj().Name() != "Time" {
			return nil
		}
		switch function.Name() {
		case "Format":
			position = 0
		case "AppendFormat":
			position = 1
		}
	} else if function.Name() == "Parse" || function.Name() == "ParseInLocation" {
		position = 0
	}
	if position < 0 || position >= len(call.Args) {
		return nil
	}
	return call.Args[position]
}
