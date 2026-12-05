package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"strings"
	"unicode"
)

type durationTimesDurationRule struct{}

// NewDurationTimesDurationRule constructs the rule for products of two
// time.Duration values.
func NewDurationTimesDurationRule() Rule {
	return durationTimesDurationRule{}
}

func (durationTimesDurationRule) Metadata() Metadata {
	return Metadata{
		ID: "duration-times-duration",
		Summary: "detects a time.Duration multiplied by another time.Duration",
		Documentation: "Multiplying two time.Duration values compiles, because both operands have the same type, but multiplies their units as well: a timeout already read as 30 * time.Second and multiplied by time.Second again is 30 billion seconds, so the timer or deadline never fires. One operand of a duration product should be a count: an untyped constant, a value of an integer type, or a time.Duration conversion of one. This is the durationcheck linter's check.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr, NodeAssignStmt},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"An operand counts as a count when every identifier and selector in it has a non-duration type, as an untyped constant or an integer variable has, when it converts such an expression with time.Duration, or when it divides by a duration, as in (d + time.Second - 1) / time.Second * time.Second; a time.Duration conversion of a duration is not a count.",
			"A count stored in a time.Duration variable, such as retries := time.Duration(3), is reported when multiplied by a duration, as in durationcheck; convert at the multiplication instead.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Multiply a duration by a count",
				Incorrect: "timeout := cfg.Timeout * time.Second // cfg.Timeout is a time.Duration",
				Correct: "timeout := cfg.Timeout",
			},
		},
	}
}

func (durationTimesDurationRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("duration-times-duration requires type information")
	}
	var left, right ast.Expr
	switch typed := node.(type) {
	case *ast.BinaryExpr:
		if typed.Op != token.MUL {
			return nil, nil
		}
		left, right = typed.X, typed.Y
	case *ast.AssignStmt:
		if typed.Tok != token.MUL_ASSIGN || len(typed.Lhs) != 1 || len(typed.Rhs) != 1 {
			return nil, nil
		}
		left, right = typed.Lhs[0], typed.Rhs[0]
	default:
		return nil, fmt.Errorf(
			"duration-times-duration requires a binary expression or assignment",
		)
	}
	info := ctx.Info()
	if !isTimeDuration(info.TypeOf(left)) ||
		!isTimeDuration(info.TypeOf(right)) ||
		durationCount(info, left) ||
		durationCount(info, right) {
		return nil, nil
	}
	range_, err := ctx.Range(node)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "duration-times-duration",
			Message: fmt.Sprintf(
				"%s * %s multiplies two time.Duration values, so the result is in nanoseconds squared",
				types.ExprString(left),
				types.ExprString(right),
			),
			Range: range_,
			Help: "multiply a duration by a count, such as time.Duration(n) * time.Second, or drop the second unit",
		},
	}, nil
}

// durationCount reports whether expression is a count rather than a
// duration: no identifier or selector in it has the time.Duration type,
// apart from inside a time.Duration conversion of a count.
func durationCount(info *types.Info, expression ast.Expr) bool {
	switch typed := expression.(type) {
	case *ast.BasicLit:
		return true
	case *ast.ParenExpr:
		return durationCount(info, typed.X)
	case *ast.UnaryExpr:
		return durationCount(info, typed.X)
	case *ast.BinaryExpr:
		// A duration divided by a duration, as in d / time.Second, is a
		// count of the divisor's unit.
		if typed.Op == token.QUO &&
			isTimeDuration(info.TypeOf(typed.Y)) &&
			!durationCount(info, typed.Y) {
			return true
		}
		return durationCount(info, typed.X) && durationCount(info, typed.Y)
	case *ast.Ident:
		return !isTimeDuration(info.ObjectOf(typed).Type())
	case *ast.SelectorExpr:
		return !isTimeDuration(info.ObjectOf(typed.Sel).Type())
	case *ast.CallExpr:
		if conversion, ok := info.Types[typed.Fun]; ok && conversion.IsType() {
			return len(typed.Args) == 1 && durationCount(info, typed.Args[0])
		}
	}
	return !isTimeDuration(info.TypeOf(expression))
}

func isTimeDuration(type_ types.Type) bool {
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "time" &&
		named.Obj().Name() == "Duration"
}

const useMatchingUnixFix = "use-matching-unix-constructor"

type unixTimeUnitMismatchRule struct{}

// NewUnixTimeUnitMismatchRule constructs the rule for epoch values passed to
// the time constructor of another unit.
func NewUnixTimeUnitMismatchRule() Rule {
	return unixTimeUnitMismatchRule{}
}

func (unixTimeUnitMismatchRule) Metadata() Metadata {
	return Metadata{
		ID: "unix-time-unit-mismatch",
		Summary: "detects milliseconds passed to time.Unix and seconds passed to time.UnixMilli",
		Documentation: "Carrier and payment APIs often send epoch timestamps in milliseconds. time.Unix(ms, 0) with a millisecond value gives a date tens of thousands of years ahead, and time.UnixMilli with a second value gives a date in January 1970; either then sorts, expires or schedules wrongly without an error. The rule reports time.Unix with a zero nanosecond argument whose seconds argument is named or tagged as milliseconds or comes from UnixMilli, and time.UnixMilli whose argument is named or tagged as seconds or comes from Unix.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		Fixes: []FixMetadata{
			{
				Name: useMatchingUnixFix,
				Description: "call the constructor that matches the value's unit",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"The unit is read from the argument's last name, the JSON tag of a struct field, or a direct Unix or UnixMilli method call; a conversion such as int64(v) is looked through, but arithmetic and other calls are not.",
			"Names count as milliseconds when they are ms, millis, milli or milliseconds, or end in Ms, MS, Millis, Milli, Milliseconds or the snake-case forms; they count as seconds when they are sec, secs or seconds, or end in Sec, Secs, Seconds or Unix or the snake-case forms. JSON tags ending in _ms, _millis or _milliseconds, and _sec, _secs or _seconds, count the same way.",
			"time.Unix with a nonzero or non-constant nanosecond argument is not reported, and time.UnixMicro is not checked.",
			"The suggestion is withheld when the replacement would remove a comment.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Read millisecond timestamps with UnixMilli",
				Incorrect: "at := time.Unix(event.TimestampMs, 0)",
				Correct: "at := time.UnixMilli(event.TimestampMs)",
			},
		},
	}
}

func (unixTimeUnitMismatchRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"unix-time-unit-mismatch requires a call expression and type information",
		)
	}
	function := directStandardFunction(ctx.Info(), call.Fun, "time")
	if function == nil || len(call.Args) == 0 {
		return nil, nil
	}
	var want epochUnit
	var replacement string
	switch {
	case function.Name() == "Unix" &&
		len(call.Args) == 2 &&
		constantZero(ctx.Info(), call.Args[1]):
		want, replacement = epochMilliseconds, "UnixMilli"
	case function.Name() == "UnixMilli" && len(call.Args) == 1:
		want, replacement = epochSeconds, "Unix"
	default:
		return nil, nil
	}
	if argumentEpochUnit(ctx.Info(), call.Args[0]) != want {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	argumentRange, err := ctx.Range(call.Args[0])
	if err != nil {
		return nil, err
	}
	functionRange, err := ctx.Range(call.Fun)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "unix-time-unit-mismatch",
		Message: fmt.Sprintf(
			"time.%s receives %s, which looks like %s",
			function.Name(),
			types.ExprString(call.Args[0]),
			want,
		),
		Range: range_,
		Help: "use time." + replacement + " for a value in " + string(want),
	}
	if commentsOutsideRetainedRanges(ctx.File().Comments(), range_, argumentRange) {
		finding.WithheldFixes = []WithheldFix{
			{
				Name: useMatchingUnixFix,
				Reason: FixWithheldComments,
				Message: "replacing this call would remove comments",
			},
		}
		return []Finding{finding}, nil
	}
	functionSource, found := ctx.File().Slice(functionRange)
	if !found {
		return nil, fmt.Errorf(
			"unix-time-unit-mismatch function has an invalid source range",
		)
	}
	argumentSource, found := ctx.File().Slice(argumentRange)
	if !found {
		return nil, fmt.Errorf(
			"unix-time-unit-mismatch argument has an invalid source range",
		)
	}
	newFunction := strings.TrimSuffix(functionSource, function.Name()) + replacement
	newText := newFunction + "(" + argumentSource + ")"
	if replacement == "Unix" {
		newText = newFunction + "(" + argumentSource + ", 0)"
	}
	finding.Fixes = []Fix{
		{
			Name: useMatchingUnixFix,
			Safety: FixSuggestion,
			Edits: []Edit{{Range: range_, NewText: newText}},
		},
	}
	return []Finding{finding}, nil
}

type epochUnit string

const (
	epochUnknown epochUnit = ""
	epochSeconds epochUnit = "seconds"
	epochMilliseconds epochUnit = "milliseconds"
)

func constantZero(info *types.Info, expression ast.Expr) bool {
	value := info.Types[expression].Value
	return value != nil && value.String() == "0"
}

// argumentEpochUnit reads the unit an epoch argument is named, tagged or
// produced in.
func argumentEpochUnit(info *types.Info, expression ast.Expr) epochUnit {
	switch typed := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return epochNameUnit(typed.Name)
	case *ast.SelectorExpr:
		if unit := epochNameUnit(typed.Sel.Name); unit != epochUnknown {
			return unit
		}
		return epochTagUnit(info, typed)
	case *ast.CallExpr:
		if conversion, ok := info.Types[typed.Fun]; ok && conversion.IsType() {
			return argumentEpochUnit(info, typed.Args[0])
		}
		selector, ok := typed.Fun.(*ast.SelectorExpr)
		if !ok || len(typed.Args) != 0 {
			return epochUnknown
		}
		method, ok := info.ObjectOf(selector.Sel).(*types.Func)
		if !ok || !isTimeTimeMethod(method) {
			return epochUnknown
		}
		switch method.Name() {
		case "Unix":
			return epochSeconds
		case "UnixMilli":
			return epochMilliseconds
		}
	}
	return epochUnknown
}

func isTimeTimeMethod(method *types.Func) bool {
	signature := method.Type().(*types.Signature)
	if signature.Recv() == nil {
		return false
	}
	named, _ := types.Unalias(signature.Recv().Type()).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "time" &&
		named.Obj().Name() == "Time"
}

var (
	millisecondWords = []string{"milliseconds", "millis", "milli", "ms"}
	secondWords = []string{"seconds", "secs", "sec"}
)

// epochNameUnit reads a unit from the last word of a camel-case or
// snake-case name.
func epochNameUnit(name string) epochUnit {
	word := lastNameWord(name)
	for _, candidate := range millisecondWords {
		if word == candidate {
			return epochMilliseconds
		}
	}
	for _, candidate := range secondWords {
		if word == candidate {
			return epochSeconds
		}
	}
	if word == "unix" && word != strings.ToLower(name) {
		return epochSeconds
	}
	return epochUnknown
}

// lastNameWord returns the last word of name in lower case: the part after
// the last underscore, or the last camel-case word, keeping a trailing
// upper-case run such as MS together.
func lastNameWord(name string) string {
	if index := strings.LastIndexByte(name, '_'); index >= 0 {
		return strings.ToLower(name[index + 1:])
	}
	runes := []rune(name)
	end := len(runes)
	start := end - 1
	if unicode.IsUpper(runes[start]) {
		for start > 0 && unicode.IsUpper(runes[start - 1]) {
			start--
		}
	} else {
		for start > 0 && !unicode.IsUpper(runes[start]) {
			start--
		}
	}
	return strings.ToLower(string(runes[start:end]))
}

// epochTagUnit reads a unit from the JSON tag of the selected struct field.
func epochTagUnit(info *types.Info, selector *ast.SelectorExpr) epochUnit {
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.FieldVal {
		return epochUnknown
	}
	// The type checker resolved a field selection, so every step of its
	// path is a struct or a pointer to one.
	type_ := selection.Recv()
	path := selection.Index()
	for _, index := range path[:len(path) - 1] {
		type_ = epochSelectedStruct(type_).Field(index).Type()
	}
	name, _, _ := strings.Cut(
		reflect.StructTag(epochSelectedStruct(type_).Tag(path[len(path) - 1])).Get("json"),
		",",
	)
	return epochNameUnit("_" + name)
}

func epochSelectedStruct(type_ types.Type) *types.Struct {
	if pointer, ok := type_.Underlying().(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	return type_.Underlying().(*types.Struct)
}
