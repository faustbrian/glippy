package rules

import (
	"go/constant"
	"slices"
	"time"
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
			"An operand is a count when every identifier and selector in it has a non-duration type, as an untyped constant or an integer variable has; when it is a time.Duration conversion of a count, though not of a duration; when it is a constant below one microsecond; when it is a quotient whose divisor is a duration, as in (d + time.Second - 1) / time.Second; or when it is a variable or field, not a constant, whose name gives the unit it is multiplied by, as in milliseconds * time.Millisecond or cfg.TimeoutSeconds * time.Second. The last two name words decide when they name any unit, else the last word, so waitMilliSeconds * time.Second is reported; a unit word after per is a rate, a unit word after micro or nano is in microseconds or nanoseconds, and the bare words min and sec give no unit.",
			"Any other count stored in a time.Duration, such as retries := time.Duration(3) multiplied by a variable duration, is reported, as in durationcheck; convert at the multiplication instead.",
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
		durationCount(info, right) ||
		namedCountOfUnit(info, left, right) ||
		namedCountOfUnit(info, right, left) {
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
	// A constant below one microsecond, such as a retry count declared as a
	// time.Duration, is a count: no duration is written that way.
	if value := info.Types[expression].Value; value != nil {
		if magnitude, exact := constant.Int64Val(constant.ToInt(value));
			exact &&
				magnitude > -int64(time.Microsecond) &&
				magnitude < int64(time.Microsecond) {
			return true
		}
	}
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

// durationUnits maps the time package's unit constants to the name words
// that mean a count of that unit.
var durationUnits = map[string][]string{
	"Nanosecond": {"nanoseconds", "nanosecond", "nanos", "nsecs", "nsec", "ns"},
	"Microsecond": {"microseconds", "microsecond", "micros", "usecs", "usec", "us"},
	"Millisecond": {
		"milliseconds",
		"millisecond",
		"millisecs",
		"millisec",
		"millis",
		"milli",
		"msecs",
		"msec",
		"ms",
	},
	"Second": {"seconds", "second", "secs", "sec"},
	"Minute": {"minutes", "minute", "mins", "min"},
	"Hour": {"hours", "hour", "hrs"},
}

// namedCountOfUnit reports whether count is a variable or field whose name
// gives the unit that unit, a time package unit constant, multiplies it by,
// as in milliseconds * time.Millisecond: a count kept in a time.Duration.
func namedCountOfUnit(info *types.Info, count, unit ast.Expr) bool {
	var unitName *ast.Ident
	switch typed := ast.Unparen(unit).(type) {
	case *ast.Ident:
		unitName = typed
	case *ast.SelectorExpr:
		unitName = typed.Sel
	default:
		return false
	}
	constant_, ok := info.ObjectOf(unitName).(*types.Const)
	if !ok || constant_.Pkg() == nil || constant_.Pkg().Path() != "time" {
		return false
	}
	var name *ast.Ident
	switch typed := ast.Unparen(count).(type) {
	case *ast.Ident:
		name = typed
	case *ast.SelectorExpr:
		name = typed.Sel
	default:
		return false
	}
	if _, ok := info.ObjectOf(name).(*types.Var); !ok {
		return false
	}
	return nameTimeUnit(name.Name, false) == constant_.Name()
}

// timeUnitOrder lists the time package unit constants in the order a name
// word is matched against them.
var timeUnitOrder = []string{"Nanosecond", "Microsecond", "Millisecond", "Second", "Minute", "Hour"}

// nameTimeUnit returns the time package unit constant that the last two
// words of a camel-case or snake-case name give, else the last word, or ""
// when neither names a unit. The first candidate that names any unit
// decides, so waitMilliSeconds is in milliseconds. A unit word after per is
// a rate, as in budgetPerSecond, and gives no unit; a single unit word after
// micro or nano, as in SentMicroSec, is in microseconds or nanoseconds. The
// bare words min and sec, which often mean minimum and a section, give a
// unit only when short is set.
func nameTimeUnit(name string, short bool) string {
	words := nameWords(name)
	for span := 2; span >= 1; span-- {
		candidate := lastWords(words, span)
		unit := ""
		for _, constant_ := range timeUnitOrder {
			if slices.Contains(durationUnits[constant_], candidate) {
				unit = constant_
				break
			}
		}
		if unit == "" {
			continue
		}
		before := len(words) - span - 1
		switch {
		case before >= 0 && words[before] == "per":
			return ""
		case span == 2:
			return unit
		case before >= 0 && words[before] == "micro":
			return "Microsecond"
		case before >= 0 && words[before] == "nano":
			return "Nanosecond"
		case !short && (candidate == "min" || candidate == "sec"):
			return ""
		}
		return unit
	}
	return ""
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
			"A name counts as milliseconds when its last one or two camel-case or snake-case words are a millisecond word such as ms, msec, millis or milliseconds, so MilliSeconds, MSec and milli_seconds count, and as seconds when they are sec, secs, second or seconds, or when the last word is Unix after another word, as in createdAtUnix; microsecond and nanosecond words, and a unit word after micro or nano as in SentMicroSec, count as neither, and a unit word after per is a rate. A JSON tag counts the same way, except that unix never implies seconds in a tag, and a field's tag decides before a trailing Unix word in its name.",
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
	functionRange, err := ctx.Range(ast.Unparen(call.Fun))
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
		return epochNameUnit(typed.Name, true)
	case *ast.SelectorExpr:
		// A unit word in the name decides; a JSON tag decides before the
		// weaker trailing Unix word, as in CreatedUnix tagged created_ms.
		if nameTimeUnit(typed.Sel.Name, true) != "" {
			return epochNameUnit(typed.Sel.Name, false)
		}
		if unit := epochTagUnit(info, typed); unit != epochUnknown {
			return unit
		}
		return epochNameUnit(typed.Sel.Name, true)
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

// epochNameUnit reads a unit from the last one or two words of a
// camel-case or snake-case name, as nameTimeUnit does, so MilliSeconds, MSec
// and milli_seconds read as milliseconds and MicroSec as neither. A trailing
// Unix word means seconds when allowUnix is set, the name has another word,
// as in createdAtUnix, and no unit word decides first.
func epochNameUnit(name string, allowUnix bool) epochUnit {
	switch nameTimeUnit(name, true) {
	case "Millisecond":
		return epochMilliseconds
	case "Second":
		return epochSeconds
	case "":
		words := nameWords(name)
		if allowUnix && len(words) > 1 && words[len(words) - 1] == "unix" {
			return epochSeconds
		}
	}
	return epochUnknown
}

// nameWords splits a camel-case or snake-case name into lower-case words.
// An upper-case run is one word, except that its last letter starts the
// next word when a lower-case letter follows, as in HTTPServer.
func nameWords(name string) []string {
	var words []string
	for _, part := range strings.Split(name, "_") {
		runes := []rune(part)
		start := 0
		for index := 1; index < len(runes); index++ {
			upper := unicode.IsUpper(runes[index])
			previousUpper := unicode.IsUpper(runes[index - 1])
			nextLower := index + 1 < len(runes) && unicode.IsLower(runes[index + 1])
			if upper && (!previousUpper || nextLower) {
				words = append(words, strings.ToLower(string(runes[start:index])))
				start = index
			}
		}
		if start < len(runes) {
			words = append(words, strings.ToLower(string(runes[start:])))
		}
	}
	return words
}

// lastWords joins the last count words, or returns "" when there are fewer.
func lastWords(words []string, count int) string {
	if len(words) < count {
		return ""
	}
	return strings.Join(words[len(words) - count:], "")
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
	return epochNameUnit(name, false)
}

func epochSelectedStruct(type_ types.Type) *types.Struct {
	if pointer, ok := type_.Underlying().(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	return type_.Underlying().(*types.Struct)
}
