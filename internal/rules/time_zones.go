package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

const businessLocalPackagesOption = "packages"

func businessLocalPackagesMetadata() []OptionMetadata {
	packagesDefault := StringsOption([]string{})
	return []OptionMetadata{
		{
			Name: businessLocalPackagesOption,
			Summary: "import paths of packages that handle business-local times; a trailing /... matches a package and everything below it, an external test package counts as the package it tests, and an empty list checks every package; an entry that is empty, relative, starts or ends with a slash, or has ... anywhere but a trailing /... fails the analysis when the rule runs",
			Kind: OptionStrings,
			Default: &packagesDefault,
		},
	}
}

// inBusinessLocalPackage reports whether the analyzed package is one the
// packages option selects. An external test package, path_test, belongs to
// the package it tests. It fails on a pattern that is not an import path or
// an import path followed by /....
func inBusinessLocalPackage(ctx *TypesContext) (bool, error) {
	patterns, _ := ctx.StringsOption(businessLocalPackagesOption)
	if len(patterns) == 0 {
		return true, nil
	}
	return packageMatches(ctx, businessLocalPackagesOption, patterns)
}

// packageMatches reports whether the analyzed package matches one of the
// import path patterns. An external test package, path_test, belongs to the
// package it tests. It fails on a pattern that is not an import path or an
// import path followed by /....
func packageMatches(ctx *TypesContext, option string, patterns []string) (bool, error) {
	for _, pattern := range patterns {
		tree := strings.TrimSuffix(pattern, "/...")
		if tree == "" ||
			strings.HasPrefix(tree, ".") ||
			strings.HasPrefix(tree, "/") ||
			strings.HasSuffix(tree, "/") ||
			strings.Contains(tree, "...") ||
			strings.Contains(tree, "//") {
			return false, fmt.Errorf(
				"%s entry %q is not an import path or an import path followed by /...",
				option,
				pattern,
			)
		}
	}
	path := ctx.Package().Path()
	if strings.HasSuffix(ctx.Package().Name(), "_test") {
		path = strings.TrimSuffix(path, "_test")
	}
	for _, pattern := range patterns {
		if tree, found := strings.CutSuffix(pattern, "/..."); found {
			if path == tree || strings.HasPrefix(path, tree + "/") {
				return true, nil
			}
		} else if path == pattern {
			return true, nil
		}
	}
	return false, nil
}

// timeLayoutElements lists the date and zone elements of a constant layout.
func timeLayoutElements(layout string) (date bool, zone bool) {
	for _, element := range []string{"2006", "06", "Jan", "Mon", "01", "02", "_2", "002"} {
		if strings.Contains(layout, element) {
			date = true
		}
	}
	for _, element := range []string{"MST", "Z07", "-07"} {
		if strings.Contains(layout, element) {
			zone = true
		}
	}
	return date, zone
}

// statesUTC reports whether a layout ends in a literal Z, UTC or GMT, as in
// 20060102T150405Z, which tells Parse the input is UTC.
func statesUTC(layout string) bool {
	return strings.HasSuffix(layout, "Z") ||
		strings.HasSuffix(layout, "UTC") ||
		strings.HasSuffix(layout, "GMT")
}

type parseWithoutLocationRule struct{}

// NewParseWithoutLocationRule constructs the rule for time.Parse of
// business-local times without a zone.
func NewParseWithoutLocationRule() Rule {
	return parseWithoutLocationRule{}
}

func (parseWithoutLocationRule) Metadata() Metadata {
	return Metadata{
		ID: "parse-without-location",
		Summary: "detects time.Parse of a date layout without a zone in business-local code",
		Documentation: "time.Parse interprets a value without a zone or offset as UTC. A pickup date, billing period or carrier timestamp written in the business's local time is then off by the zone offset, and lands on the previous or next day near midnight. time.ParseInLocation takes the intended location. The rule reports time.Parse with a constant layout that has date elements but no zone element (MST, Z07 or -07 forms), and does not end in a literal Z, UTC or GMT that states the input is UTC, in the packages the packages option selects, or in every package where the rule is enabled when the option is empty.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		Options: businessLocalPackagesMetadata(),
		KnownLimitations: []string{
			"Only direct time.Parse calls with a constant layout are checked, not method values or other wrappers; a layout without a year, month, weekday or day element, such as 15:04, is not reported, and neither is a call whose time result is assigned to the blank identifier, which only validates the input. Date elements are the padded forms and names (2006, 06, Jan, Mon, 01, 02, _2, 002), so an unpadded layout such as 1/2 without a year is not recognized.",
			"Inputs that are UTC by contract, such as a provider's documented UTC timestamps, are reported in the selected packages and need time.ParseInLocation(layout, value, time.UTC) or a reasoned suppression, which also documents the contract.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Parse local dates in their location",
				Incorrect: "day, err := time.Parse(\"2006-01-02\", input)",
				Correct: "day, err := time.ParseInLocation(\"2006-01-02\", input, helsinki)",
			},
		},
	}
}

func (parseWithoutLocationRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf(
			"parse-without-location requires a call expression and type information",
		)
	}
	function := directStandardFunction(ctx.Info(), call.Fun, "time")
	if function == nil || function.Name() != "Parse" || len(call.Args) != 2 {
		return nil, nil
	}
	layout, ok := constantString(ctx.Info(), call.Args[0])
	if !ok {
		return nil, nil
	}
	if date, zone := timeLayoutElements(layout); !date || zone || statesUTC(layout) {
		return nil, nil
	}
	if selected, err := inBusinessLocalPackage(ctx); err != nil || !selected {
		return nil, err
	}
	discarded := ctx.memoized(
		"parse-without-location/discarded",
		func() any {
			return discardedFirstResults(ctx.Syntax())
		},
	).(map[ast.Expr]bool)
	if discarded[call] {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "parse-without-location",
			Message: fmt.Sprintf(
				"time.Parse reads layout %q, which has no zone, as UTC",
				layout,
			),
			Range: range_,
			Help: "use time.ParseInLocation with the business location, or time.UTC when the input is UTC by contract",
		},
	}, nil
}

// discardedFirstResults returns the calls whose first result is assigned
// to the blank identifier, as in _, err := time.Parse(layout, value), which
// only validates the value.
func discardedFirstResults(file *ast.File) map[ast.Expr]bool {
	discarded := make(map[ast.Expr]bool)
	mark := func(targets []ast.Expr, values []ast.Expr) {
		if len(values) != 1 {
			return
		}
		if blank, ok := targets[0].(*ast.Ident); ok && blank.Name == "_" {
			discarded[ast.Unparen(values[0])] = true
		}
	}
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.AssignStmt:
				mark(typed.Lhs, typed.Rhs)
			case *ast.ValueSpec:
				targets := make([]ast.Expr, len(typed.Names))
				for index, name := range typed.Names {
					targets[index] = name
				}
				mark(targets, typed.Values)
			}
			return true
		},
	)
	return discarded
}

type dateFormatInServerZoneRule struct{}

// NewDateFormatInServerZoneRule constructs the rule for business dates
// formatted in the process's local zone.
func NewDateFormatInServerZoneRule() Rule {
	return dateFormatInServerZoneRule{}
}

func (dateFormatInServerZoneRule) Metadata() Metadata {
	return Metadata{
		ID: "date-format-in-server-zone",
		Summary: "detects date-only formatting of a time not converted to a business location",
		Documentation: "Format and AppendFormat write a time in its own location. A value from time.Now, or one read without a location, is in time.Local, which is UTC in most containers, so a billing period, pickup date or invoice date for a customer in Helsinki falls on the previous day between midnight and 02:00 or 03:00 local time. The rule reports Format and AppendFormat with a constant layout that has date elements but no zone element, in the packages the packages option selects, or in every package where the rule is enabled when the option is empty, unless the time comes from In, UTC, time.Date with a location other than time.Local, time.Parse, which keeps the input's own zone or UTC, or time.ParseInLocation, directly, through Add, AddDate, Truncate or Round, or through a local variable that every assignment gives such a value.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		Options: businessLocalPackagesMetadata(),
		KnownLimitations: []string{
			"Only a local variable assigned in the same file is followed; a parameter, named result, field or call result counts as unconverted, so a helper that formats a time its caller already converted is reported and needs the conversion moved into it, on the receiver or into a new local, or a reasoned suppression; reassigning the parameter does not count.",
			"Values converted with UTC count as converted, because the conversion states the zone; a business that runs on UTC needs no further change.",
			"Only direct Format and AppendFormat calls with a constant layout are checked; method expressions such as time.Time.Format(t, layout), a single multi-value argument, and layouts without a padded date element are not. A layout ending in a literal Z is reported, because formatting a time that is not in UTC with a Z suffix is wrong too.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Convert to the business location before formatting a date",
				Incorrect: "period := time.Now().Format(\"2006-01\")",
				Correct: "period := time.Now().In(helsinki).Format(\"2006-01\")",
			},
		},
	}
}

func (dateFormatInServerZoneRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf(
			"date-format-in-server-zone requires a call expression and type information",
		)
	}
	receiver, method := timeMethodCall(ctx.Info(), call)
	layoutIndex := 0
	switch method {
	case "Format":
	case "AppendFormat":
		layoutIndex = 1
	default:
		return nil, nil
	}
	// A single multi-value argument, as in t.AppendFormat(parts()), has no
	// layout expression of its own.
	if len(call.Args) != layoutIndex + 1 {
		return nil, nil
	}
	layout, ok := constantString(ctx.Info(), call.Args[layoutIndex])
	if !ok {
		return nil, nil
	}
	if date, zone := timeLayoutElements(layout); !date || zone {
		return nil, nil
	}
	if selected, err := inBusinessLocalPackage(ctx); err != nil || !selected {
		return nil, err
	}
	assignments := ctx.memoized(
		"date-format-in-server-zone/assignments",
		func() any {
			return localAssignments(ctx.Info(), ctx.Syntax())
		},
	).(map[types.Object][]ast.Expr)
	if timeInExplicitLocation(ctx.Info(), assignments, receiver, map[types.Object]bool{}) {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "date-format-in-server-zone",
			Message: fmt.Sprintf(
				"%s formats date layout %q in the time's own location, which is the server's zone unless converted",
				method,
				layout,
			),
			Range: range_,
			Help: "convert with In(location) before formatting a business date, or UTC when the date is UTC by contract",
		},
	}, nil
}

// timeMethodCall returns the receiver and name of a call to a time.Time
// method, or an empty name.
func timeMethodCall(info *types.Info, call *ast.CallExpr) (ast.Expr, string) {
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil, ""
	}
	method, ok := info.ObjectOf(selector.Sel).(*types.Func)
	if !ok || !isTimeTimeMethod(method) {
		return nil, ""
	}
	return selector.X, method.Name()
}

func isTimeTimeMethod(method *types.Func) bool {
	receiver := method.Type().(*types.Signature).Recv()
	return receiver != nil && isTimeTime(receiver.Type())
}

// localAssignments maps each variable declared in a function of file to the
// values assigned to it there; a nil value marks an assignment whose value
// cannot be read, such as a multi-value call or a range variable.
func localAssignments(info *types.Info, file *ast.File) map[types.Object][]ast.Expr {
	assignments := make(map[types.Object][]ast.Expr)
	record := func(target ast.Expr, value ast.Expr) {
		identifier, ok := ast.Unparen(target).(*ast.Ident)
		if !ok {
			return
		}
		if object := info.ObjectOf(identifier); object != nil {
			assignments[object] = append(assignments[object], value)
		}
	}
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.FuncType:
				// A parameter or named result holds whatever the caller or the
				// return statement supplies.
				for _, list := range []*ast.FieldList{typed.Params, typed.Results} {
					if list == nil {
						continue
					}
					for _, field := range list.List {
						for _, name := range field.Names {
							record(name, nil)
						}
					}
				}
			case *ast.AssignStmt:
				for index, target := range typed.Lhs {
					var value ast.Expr
					if typed.Tok == token.ASSIGN || typed.Tok == token.DEFINE {
						value = assignedValue(
							typed.Rhs,
							len(typed.Lhs),
							index,
						)
					}
					record(target, value)
				}
			case *ast.ValueSpec:
				for index, name := range typed.Names {
					record(
						name,
						assignedValue(
							typed.Values,
							len(typed.Names),
							index,
						),
					)
				}
			case *ast.RangeStmt:
				record(typed.Key, nil)
				if typed.Value != nil {
					record(typed.Value, nil)
				}
			}
			return true
		},
	)
	return assignments
}

// assignedValue returns the value assigned to target index of count
// targets: its own value, or for the first target of a multi-value call,
// the call, whose first result such as ParseInLocation's is the time.
func assignedValue(values []ast.Expr, count, index int) ast.Expr {
	switch {
	case len(values) == count:
		return values[index]
	case len(values) == 1 && index == 0:
		return values[0]
	}
	return nil
}

// timeInExplicitLocation reports whether expression is a time.Time whose
// location the code chose: from In, UTC, time.Date with a location other
// than time.Local, time.Parse, which keeps the input's zone or UTC, or
// time.ParseInLocation, possibly through methods that
// keep the location or a local variable every assignment gives such a value.
func timeInExplicitLocation(
	info *types.Info,
	assignments map[types.Object][]ast.Expr,
	expression ast.Expr,
	visiting map[types.Object]bool,
) bool {
	switch typed := ast.Unparen(expression).(type) {
	case *ast.Ident:
		object, ok := info.ObjectOf(typed).(*types.Var)
		values := assignments[object]
		if !ok || len(values) == 0 {
			return false
		}
		// A variable updated from itself, as in local = local.Add(d), keeps
		// the location its other assignments give it.
		if visiting[object] {
			return true
		}
		visiting[object] = true
		defer delete(visiting, object)
		for _, value := range values {
			if value == nil ||
				!timeInExplicitLocation(info, assignments, value, visiting) {
				return false
			}
		}
		return true
	case *ast.CallExpr:
		if receiver, method := timeMethodCall(info, typed); method != "" {
			switch method {
			case "In", "UTC":
				return true
			case "Add", "AddDate", "Truncate", "Round":
				return timeInExplicitLocation(info, assignments, receiver, visiting)
			}
			return false
		}
		function := directStandardFunction(info, typed.Fun, "time")
		switch {
		case function == nil:
			return false
		case function.Name() == "ParseInLocation" || function.Name() == "Parse":
			return true
		case function.Name() == "Date" && len(typed.Args) == 8:
			location, ok := ast.Unparen(typed.Args[7]).(*ast.SelectorExpr)
			if !ok {
				return true
			}
			variable, ok := info.ObjectOf(location.Sel).(*types.Var)
			return !ok ||
				variable.Pkg() == nil ||
				variable.Pkg().Path() != "time" ||
				variable.Name() != "Local"
		}
	}
	return false
}

type addDateMonthOverflowRule struct{}

// NewAddDateMonthOverflowRule constructs the opt-in rule for month and year
// arithmetic that normalizes month ends.
func NewAddDateMonthOverflowRule() Rule {
	return addDateMonthOverflowRule{}
}

func (addDateMonthOverflowRule) Metadata() Metadata {
	return Metadata{
		ID: "add-date-month-overflow",
		Summary: "detects AddDate with a month or year offset, which normalizes month ends",
		Documentation: "time.Time.AddDate adds years and months to the date fields and then normalizes an overflowing day, so 31 January plus one month is 3 March, or 2 March in a leap year, and 29 February plus one year is 1 March. Billing periods, subscription renewals and month-based deadlines usually mean the last day of the shorter month instead. The rule reports AddDate whose years or months argument is not the constant zero and asks for the intent: keep it where normalization is meant, or clamp to the month end.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Every AddDate with a month or year offset is reported, including calls on dates that can never be a month end, such as the first of a month; those need a reasoned suppression.",
			"AddDate called with a single multi-value argument is not reported, because its offsets cannot be read.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Clamp to the end of the shorter month",
				Incorrect: "next := start.AddDate(0, 1, 0)",
				Correct: "next := addMonthsClamped(start, 1) // last day of the month when start's day does not exist",
			},
		},
	}
}

func (addDateMonthOverflowRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"add-date-month-overflow requires a call expression and type information",
		)
	}
	if _, method := timeMethodCall(ctx.Info(), call);
		method != "AddDate" || len(call.Args) != 3 {
		return nil, nil
	}
	if constantZeroValue(ctx.Info(), call.Args[0]) &&
		constantZeroValue(ctx.Info(), call.Args[1]) {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "add-date-month-overflow",
			Message: "AddDate with a month or year offset normalizes a day past the month end, so 31 January plus one month is 3 March",
			Range: range_,
			Help: "keep AddDate where normalization is meant, or clamp to the last day of the target month",
		},
	}, nil
}

func constantZeroValue(info *types.Info, expression ast.Expr) bool {
	value := info.Types[expression].Value
	return value != nil && constant.Sign(value) == 0
}
