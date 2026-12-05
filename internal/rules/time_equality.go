package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"github.com/faustbrian/glippy/internal/source"
)

const (
	useTimeEqualFix = "use-time-equal"
	useTimeIsZeroFix = "use-time-is-zero"
)

type timeEqualityRule struct{}

// NewTimeEqualityRule constructs the rule for == and != on time.Time values.
func NewTimeEqualityRule() Rule {
	return timeEqualityRule{}
}

func (timeEqualityRule) Metadata() Metadata {
	return Metadata{
		ID: "time-equality",
		Summary: "detects == and != on time.Time values",
		Documentation: "A time.Time holds a wall clock reading, an optional monotonic clock reading and a location. The == and != operators compare all three, so two values that denote the same instant compare unequal when one carries a monotonic reading, such as a value from time.Now, or when they are in different locations. The time package documentation says to use Equal to compare instants and IsZero to test for the zero time.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		Fixes: []FixMetadata{
			{
				Name: useTimeEqualFix,
				Description: "compare instants with time.Time.Equal",
				Safety: FixSuggestion,
			},
			{
				Name: useTimeIsZeroFix,
				Description: "test for the zero time with time.Time.IsZero",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"A comparison of a value with a chain of UTC, Local, In, Round or Truncate calls on that same value, such as t == t.UTC() or t != t.UTC().Truncate(time.Microsecond), or with a one-argument call that takes it, such as t != normalize(t), checks the representation on purpose and is not reported; so is a comparison of a variable, field or index expression with the same expression, but not of two calls such as time.Now() == time.Now().",
			"Only == and != whose operands both have the time.Time type, or whose one operand has it and the other is an interface, are reported; switch statements, helpers such as slices.Contains, and comparisons in generic code whose operands have a type parameter's type, even one instantiated with time.Time, are not.",
			"A defined type such as type Stamp time.Time has no Equal method and is not reported; its == has the same pitfall, so convert to time.Time before comparing.",
			"Comparison with an empty time.Time{} literal is reported with an IsZero suggestion, because a zero instant in a non-UTC location is not == time.Time{}.",
			"Structs, arrays and map keys that contain a time.Time are reported by time-key-or-struct-equality instead.",
			"Comparing an interface with a time.Time gets no fix, and a fix is withheld when the replacement would remove a comment.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Compare instants with Equal",
				Incorrect: "if deadline == time.Now().Truncate(time.Second) {",
				Correct: "if deadline.Equal(time.Now().Truncate(time.Second)) {",
			},
			{
				Title: "Test for the zero time with IsZero",
				Incorrect: "if shippedAt != (time.Time{}) {",
				Correct: "if !shippedAt.IsZero() {",
			},
		},
	}
}

func (timeEqualityRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	binary, ok := node.(*ast.BinaryExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"time-equality requires a binary expression and type information",
		)
	}
	if binary.Op != token.EQL && binary.Op != token.NEQ {
		return nil, nil
	}
	left := ctx.Info().TypeOf(binary.X)
	right := ctx.Info().TypeOf(binary.Y)
	leftTime := isTimeTime(left)
	rightTime := isTimeTime(right)
	if !leftTime && !rightTime ||
		!leftTime && !types.IsInterface(left) ||
		!rightTime && !types.IsInterface(right) ||
		sameOperand(binary.X, binary.Y) ||
		representationCheck(binary.X, binary.Y) ||
		representationCheck(binary.Y, binary.X) {
		return nil, nil
	}
	range_, err := ctx.Range(binary)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "time-equality",
		Message: fmt.Sprintf(
			"%s on time.Time compares the location and monotonic clock reading as well as the instant",
			binary.Op,
		),
		Range: range_,
		Help: "use Equal to compare instants",
	}
	if !leftTime || !rightTime {
		return []Finding{finding}, nil
	}
	receiver, argument := binary.X, binary.Y
	fixName, method := useTimeEqualFix, "Equal"
	if zeroTimeLiteral(ctx.Info(), binary.X) != zeroTimeLiteral(ctx.Info(), binary.Y) {
		if zeroTimeLiteral(ctx.Info(), binary.X) {
			receiver = binary.Y
		}
		argument = nil
		fixName, method = useTimeIsZeroFix, "IsZero"
		finding.Message = fmt.Sprintf(
			"comparing with time.Time{} using %s misses a zero time in a location other than UTC",
			binary.Op,
		)
		finding.Help = "use IsZero to test for the zero time"
	}
	retained := []ast.Expr{receiver}
	if argument != nil {
		retained = append(retained, argument)
	}
	sources := make([]string, 0, len(retained))
	ranges := make([]source.Range, 0, len(retained))
	for _, expression := range retained {
		expressionRange, err := ctx.Range(expression)
		if err != nil {
			return nil, err
		}
		text, found := ctx.File().Slice(expressionRange)
		if !found {
			return nil, fmt.Errorf("time-equality operand has an invalid source range")
		}
		sources = append(sources, text)
		ranges = append(ranges, expressionRange)
	}
	if commentsOutsideRetainedRanges(ctx.File().Comments(), range_, ranges...) {
		finding.WithheldFixes = []WithheldFix{
			{
				Name: fixName,
				Reason: FixWithheldComments,
				Message: "replacing this comparison would remove comments",
			},
		}
		return []Finding{finding}, nil
	}
	replacement := netIPReceiverSource(receiver, sources[0]) + "." + method + "("
	if argument != nil {
		replacement += sources[1]
	}
	replacement += ")"
	if binary.Op == token.NEQ {
		replacement = "!" + replacement
	}
	finding.Fixes = []Fix{
		{
			Name: fixName,
			Safety: FixSuggestion,
			Edits: []Edit{{Range: range_, NewText: replacement}},
		},
	}
	return []Finding{finding}, nil
}

type timeKeyOrStructEqualityRule struct{}

// NewTimeKeyOrStructEqualityRule constructs the rule for map keys and
// struct or array comparisons that contain a time.Time.
func NewTimeKeyOrStructEqualityRule() Rule {
	return timeKeyOrStructEqualityRule{}
}

func (timeKeyOrStructEqualityRule) Metadata() Metadata {
	return Metadata{
		ID: "time-key-or-struct-equality",
		Summary: "detects map keys and struct or array comparisons that contain a time.Time",
		Documentation: "Map lookups and == on structs and arrays compare a contained time.Time with ==, which includes its location and monotonic clock reading. Two keys or values that denote the same instant then miss each other: a value from time.Now carries a monotonic reading that a parsed or stored value lacks, and the same instant in UTC and in Europe/Helsinki are different keys. Normalize the time before using it as a key, for example with UTC and Truncate or Round(0), or key by a Unix timestamp or a date string, and compare structs field by field with Equal.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr, NodeMapType, NodeIndexExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"A map type is reported where its type expression is written, so a map declared in another package is reported there; an index expression is reported only when the map has a named type from another package.",
			"Code that normalizes every key, for example with UTC().Truncate(time.Hour), is still reported and needs a reasoned suppression; normalization at each insert cannot be proved.",
			"Generic maps and comparisons instantiated with a time.Time type argument, and pointers or interfaces holding a time.Time, are not followed.",
			"== and != directly on time.Time values are reported by time-equality instead.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Key by a normalized value",
				Incorrect: "counts := map[time.Time]int{}\ncounts[event.At]++",
				Correct: "counts := map[int64]int{}\ncounts[event.At.Unix()]++",
			},
			{
				Title: "Compare times inside structs with Equal",
				Incorrect: "if current == previous {",
				Correct: "if current.ID == previous.ID && current.At.Equal(previous.At) {",
			},
		},
	}
}

func (timeKeyOrStructEqualityRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("time-key-or-struct-equality requires type information")
	}
	switch typed := node.(type) {
	case *ast.BinaryExpr:
		return timeStructEqualityFindings(ctx, typed)
	case *ast.MapType:
		key := ctx.Info().TypeOf(typed.Key)
		if !containsTimeValue(key, map[types.Type]bool{}) {
			return nil, nil
		}
		return timeKeyFinding(ctx, typed, key)
	case *ast.IndexExpr:
		named, _ := types.Unalias(ctx.Info().TypeOf(typed.X)).(*types.Named)
		if named == nil || named.Obj().Pkg() == nil || named.Obj().Pkg() == ctx.Package() {
			return nil, nil
		}
		mapType, ok := named.Underlying().(*types.Map)
		if !ok || !containsTimeValue(mapType.Key(), map[types.Type]bool{}) {
			return nil, nil
		}
		return timeKeyFinding(ctx, typed, mapType.Key())
	default:
		return nil, fmt.Errorf(
			"time-key-or-struct-equality requires a binary expression, map type or index expression",
		)
	}
}

func timeStructEqualityFindings(ctx *TypesContext, binary *ast.BinaryExpr) ([]Finding, error) {
	if binary.Op != token.EQL && binary.Op != token.NEQ {
		return nil, nil
	}
	for _, operand := range []ast.Expr{binary.X, binary.Y} {
		type_ := ctx.Info().TypeOf(operand)
		if isTimeTime(type_) || !containsTimeValue(type_, map[types.Type]bool{}) {
			continue
		}
		range_, err := ctx.Range(binary)
		if err != nil {
			return nil, err
		}
		return []Finding{
			{
				MessageKey: "time-key-or-struct-equality",
				Message: fmt.Sprintf(
					"%s on %s compares its time.Time with ==, including the location and monotonic clock reading",
					binary.Op,
					types.TypeString(type_, types.RelativeTo(ctx.Package())),
				),
				Range: range_,
				Help: "compare the fields and use Equal for the time.Time, or normalize the time before comparing",
			},
		}, nil
	}
	return nil, nil
}

func timeKeyFinding(ctx *TypesContext, node ast.Node, key types.Type) ([]Finding, error) {
	range_, err := ctx.Range(node)
	if err != nil {
		return nil, err
	}
	subject := "time.Time map keys compare"
	if !isTimeTime(key) {
		subject = fmt.Sprintf(
			"map key type %s compares its time.Time",
			types.TypeString(key, types.RelativeTo(ctx.Package())),
		)
	}
	return []Finding{
		{
			MessageKey: "time-key-or-struct-equality",
			Message: subject +
				" with ==, so equal instants with different locations or monotonic readings are different keys",
			Range: range_,
			Help: "key by a normalized value such as Unix seconds, or normalize every key with UTC and Truncate or Round(0)",
		},
	}, nil
}

func isTimeTime(type_ types.Type) bool {
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "time" &&
		named.Obj().Name() == "Time"
}

// containsTimeValue reports whether comparing a value of type_ with ==
// compares a time.Time it holds directly, through struct fields or array
// elements.
func containsTimeValue(type_ types.Type, seen map[types.Type]bool) bool {
	if seen[type_] {
		return false
	}
	seen[type_] = true
	if isTimeTime(type_) {
		return true
	}
	switch underlying := type_.Underlying().(type) {
	case *types.Struct:
		for index := range underlying.NumFields() {
			if containsTimeValue(underlying.Field(index).Type(), seen) {
				return true
			}
		}
	case *types.Array:
		return containsTimeValue(underlying.Elem(), seen)
	}
	return false
}

// representationCheck reports whether derived rebuilds original with one
// or more representation changes, as in t == t.UTC() or
// t != t.UTC().Round(0), or passes
// original as the only argument of a call, as in t != normalize(t). Such a
// comparison checks the representation on purpose, so Equal would change
// its meaning.
func representationCheck(derived, original ast.Expr) bool {
	call, ok := ast.Unparen(derived).(*ast.CallExpr)
	if !ok {
		return false
	}
	if len(call.Args) == 1 && sameOperand(call.Args[0], original) {
		return true
	}
	// Walk a chain of representation changes, as in t.UTC().Truncate(d),
	// down to the value it starts from.
	for {
		selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok {
			return false
		}
		switch selector.Sel.Name {
		case "UTC", "Local", "In", "Round", "Truncate":
		default:
			return false
		}
		receiver := ast.Unparen(selector.X)
		if sameOperand(receiver, original) {
			return true
		}
		if call, ok = receiver.(*ast.CallExpr); !ok {
			return false
		}
	}
}

// sameOperand reports whether two expressions are the same storage: the
// same source text made only of identifiers, field selectors and index
// expressions, which evaluate without side effects. Calls such as
// time.Now() and literals such as time.Time{} never match.
func sameOperand(first, second ast.Expr) bool {
	return storageOperand(first) &&
		types.ExprString(ast.Unparen(first)) == types.ExprString(ast.Unparen(second))
}

func storageOperand(expression ast.Expr) bool {
	switch typed := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return storageOperand(typed.X)
	case *ast.IndexExpr:
		_, constantIndex := ast.Unparen(typed.Index).(*ast.BasicLit)
		return storageOperand(typed.X) && (constantIndex || storageOperand(typed.Index))
	}
	return false
}

func zeroTimeLiteral(info *types.Info, expression ast.Expr) bool {
	literal, ok := ast.Unparen(expression).(*ast.CompositeLit)
	return ok && len(literal.Elts) == 0 && isTimeTime(info.TypeOf(literal))
}
