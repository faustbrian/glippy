package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"strings"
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
		Documentation: "In a Go time layout, 01 is the month and 04 is the minutes. A layout such as \"15:01:05\" or \"3:01 PM\", copied from a pattern such as HH:mm:ss in Java, ICU, .NET or moment, where mm means minutes, formats the month in the minutes' place, so 14:30 in December prints as 14:12, and parses a minute value as a month. The rule reports a constant layout passed to Time.Format, Time.AppendFormat, time.Parse or time.ParseInLocation in which an hour token, 15, 03 or 3, is followed by the zero-padded month 01 directly or after one :, . or h, as in \"15:01\", \"15.01\", \"15h01\" or \"150105\". The layout is read with the time package's digit tokens, so \"200615:01\" is the year, the hour and the month. time-layout covers the transposed date 2006-02-01.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a constant layout passed directly, as a literal, a named constant or a constant expression, is checked, also through a method expression such as time.Time.Format(at, layout); a layout built at run time, or a call through a method value or function value such as f := at.Format or parse := time.Parse, is not.",
			"Only :, . and h between the hour and the month, or nothing, are taken as a time separator; an hour followed by a space, / or - and then 01 may start a date, as in \"15 01/02/2006\", and is not reported.",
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

// hourBeforeMonth reports whether layout, read with Go's layout
// tokenization, has an hour token, 15, 03 or 3, followed by the
// zero-padded month 01 directly or after one :, . or h.
func hourBeforeMonth(layout string) bool {
	hourEnd := -1
	for index := 0; index < len(layout); {
		token, width := layoutDigitToken(layout[index:])
		switch token {
		case "hour":
			hourEnd = index + width
		case "month":
			if hourEnd >= 0 {
				between := layout[hourEnd:index]
				if between == "" ||
					between == ":" ||
					between == "." ||
					between == "h" {
					return true
				}
			}
			hourEnd = -1
		case "":
		default:
			hourEnd = -1
		}
		index += width
	}
	return false
}

// layoutDigitToken classifies the start of layout the way time's layout
// parser does for the tokens that begin with a digit or an underscore:
// "hour" for 15, 03 and 3, "month" for 01, another name for every other
// such token, or "" for one literal byte. It returns the token's width.
func layoutDigitToken(layout string) (string, int) {
	switch {
	case strings.HasPrefix(layout, "2006"), strings.HasPrefix(layout, "_2006"):
		return "year", strings.Index(layout, "2006") + 4
	case strings.HasPrefix(layout, "002"), strings.HasPrefix(layout, "__2"):
		return "day", 3
	case strings.HasPrefix(layout, "15"), strings.HasPrefix(layout, "03"):
		return "hour", 2
	case strings.HasPrefix(layout, "01"):
		return "month", 2
	case strings.HasPrefix(layout, "_2"):
		return "day", 2
	case len(layout) >= 2 && layout[0] == '0' && layout[1] >= '2' && layout[1] <= '6':
		return "number", 2
	}
	switch layout[0] {
	case '3':
		return "hour", 1
	case '1', '2', '4', '5':
		return "number", 1
	}
	return "", 1
}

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
				hourBeforeMonth(constant.StringVal(value)) {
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
	// A method expression such as time.Time.Format(at, layout) takes the
	// receiver as its first argument.
	if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		if selection := info.Selections[selector];
			selection != nil && selection.Kind() == types.MethodExpr {
			position++
		}
	}
	if position < 0 || position >= len(call.Args) {
		return nil
	}
	return call.Args[position]
}
