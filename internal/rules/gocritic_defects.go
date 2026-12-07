package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

type indexAtLengthRule struct{}

// NewIndexAtLengthRule constructs the rule that reports x[len(x)] on a slice
// or string, which always panics.
func NewIndexAtLengthRule() Rule {
	return indexAtLengthRule{}
}

func (indexAtLengthRule) Metadata() Metadata {
	return Metadata{
		ID: "index-at-length",
		Summary: "detects x[len(x)] on a slice or string, which always panics",
		Documentation: "The valid indexes of a slice or string run from 0 to len(x)-1, so x[len(x)] is out of range for every value of x and panics whenever it runs. It is almost always an off-by-one for the last element, x[len(x)-1]. The rule reports an index expression whose index is len applied to the indexed expression itself, when that expression is a slice or a string and evaluating it has no side effects. gocritic reports the same mistake as offBy1.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeIndexExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"The indexed expression and the len argument are compared by their printed form, so a copy of the slice held in another variable is not reported.",
			"Expressions that contain a function call other than a type conversion or a pure builtin, or a channel receive, are not reported, because two evaluations can differ.",
			"Arrays are left to the compiler, which rejects a constant out-of-range index, and type parameters are not reported.",
			"No fix is offered: the intended index is usually len(x)-1, which still panics on an empty x.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Index the last element",
				Incorrect: "last := items[len(items)]",
				Correct: "last := items[len(items)-1]",
			},
		},
	}
}

func (indexAtLengthRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	expression, ok := node.(*ast.IndexExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"index-at-length requires an index expression and type information",
		)
	}
	info := ctx.Info()
	call, _ := ast.Unparen(expression.Index).(*ast.CallExpr)
	if call == nil ||
		len(call.Args) != 1 ||
		call.Ellipsis != token.NoPos ||
		!isBuiltinCall(info, call, "len") ||
		!sliceOrString(info.TypeOf(expression.X)) ||
		!operandIsRepeatable(info, expression.X) {
		return nil, nil
	}
	if !sameExpressionText(expression.X, call.Args[0]) {
		return nil, nil
	}
	range_, err := ctx.Range(expression)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "index-at-length",
			Message: "index len(x) is out of range for every x, so this always panics",
			Range: range_,
			Help: "index the last element with len(x)-1, after checking that x is not empty",
		},
	}, nil
}

// sliceOrString reports whether a value of the type is a slice or a string,
// whose length is only known at run time.
func sliceOrString(value types.Type) bool {
	if _, isParameter := value.(*types.TypeParam); isParameter {
		return false
	}
	switch underlying := value.Underlying().(type) {
	case *types.Slice:
		return true
	case *types.Basic:
		return underlying.Info() & types.IsString != 0
	}
	return false
}

// sameExpressionText reports whether two expressions print the same.
// types.ExprString shortens composite and function literals to T{…} and
// func(){…}, so expressions that contain one are never treated as equal.
func sameExpressionText(left, right ast.Expr) bool {
	if containsShortenedLiteral(left) || containsShortenedLiteral(right) {
		return false
	}
	return types.ExprString(ast.Unparen(left)) == types.ExprString(ast.Unparen(right))
}

// containsShortenedLiteral reports whether expression contains a composite
// or function literal.
func containsShortenedLiteral(expression ast.Expr) bool {
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			switch node.(type) {
			case *ast.CompositeLit, *ast.FuncLit:
				found = true
			}
			return !found
		},
	)
	return found
}

type duplicateCallArgumentRule struct{}

// NewDuplicateCallArgumentRule constructs the rule that reports the same
// expression passed twice to a call where that makes no sense.
func NewDuplicateCallArgumentRule() Rule {
	return duplicateCallArgumentRule{}
}

func (duplicateCallArgumentRule) Metadata() Metadata {
	return Metadata{
		ID: "duplicate-call-argument",
		Summary: "detects the same expression passed twice to a comparison, copy, search or replace call",
		Documentation: "Comparing a value with itself, copying a slice onto itself, searching a string for itself or replacing a substring with itself gives a fixed result, such as true for strings.HasPrefix(s, s) or a no-op for copy(a, a). Passing the same expression twice usually means one argument was copied and not updated. The rule reports copy, cmp.Compare, maps.Equal, slices.Compare, slices.Equal, math.Dim, math.Max, math.Min, reflect.Copy, reflect.DeepEqual, the strings and bytes Contains, Compare, Equal, EqualFold, HasPrefix, HasSuffix, Index, LastIndex, Split, SplitAfter, SplitN, SplitAfterN, Replace and ReplaceAll functions, and go/types Identical and IdenticalIgnoreTags when the compared arguments are the same side-effect-free expression, and an Equal, Equals, Compare or Cmp method called with its own receiver. In test files the receiver form is not reported, because tests call x.Equal(x) and x.Compare(x) on purpose to check reflexivity; the function forms still are. image/draw.Draw with the same destination and source is not reported, because it is a valid in-place operation. gocritic reports the same mistake as dupArg, including both.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Arguments are compared by their printed form, so syntactically different spellings of the same value are not reported.",
			"Arguments that contain a function call other than a type conversion or a pure builtin, or a channel receive, are not reported, because two evaluations can differ.",
			"Only the listed functions are recognized, by package path and name; function values and wrappers are not followed.",
			"In test files, an Equal, Equals, Compare or Cmp method called with its own receiver is not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Compare against the intended value",
				Incorrect: "if strings.HasPrefix(name, name) {",
				Correct: "if strings.HasPrefix(name, prefix) {",
			},
		},
	}
}

// duplicateArgumentPairs lists, by package path and function name, the two
// argument positions that must not be the same expression.
var duplicateArgumentPairs = map[string][2]int{
	"cmp.Compare": {0, 1},
	"maps.Equal": {0, 1},
	"math.Dim": {0, 1},
	"math.Max": {0, 1},
	"math.Min": {0, 1},
	"reflect.Copy": {0, 1},
	"reflect.DeepEqual": {0, 1},
	"slices.Compare": {0, 1},
	"slices.Equal": {0, 1},
	"strings.Contains": {0, 1},
	"strings.Compare": {0, 1},
	"strings.EqualFold": {0, 1},
	"strings.HasPrefix": {0, 1},
	"strings.HasSuffix": {0, 1},
	"strings.Index": {0, 1},
	"strings.LastIndex": {0, 1},
	"strings.Split": {0, 1},
	"strings.SplitAfter": {0, 1},
	"strings.SplitAfterN": {0, 1},
	"strings.SplitN": {0, 1},
	"strings.Replace": {1, 2},
	"strings.ReplaceAll": {1, 2},
	"bytes.Contains": {0, 1},
	"bytes.Compare": {0, 1},
	"bytes.Equal": {0, 1},
	"bytes.EqualFold": {0, 1},
	"bytes.HasPrefix": {0, 1},
	"bytes.HasSuffix": {0, 1},
	"bytes.Index": {0, 1},
	"bytes.LastIndex": {0, 1},
	"bytes.Split": {0, 1},
	"bytes.SplitAfter": {0, 1},
	"bytes.SplitAfterN": {0, 1},
	"bytes.SplitN": {0, 1},
	"bytes.Replace": {1, 2},
	"bytes.ReplaceAll": {1, 2},
	"go/types.Identical": {0, 1},
	"go/types.IdenticalIgnoreTags": {0, 1},
}

// selfComparisonMethods are methods that compare their receiver with their
// single argument.
var selfComparisonMethods = map[string]bool{
	"Equal": true,
	"Equals": true,
	"Compare": true,
	"Cmp": true,
}

func (duplicateCallArgumentRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"duplicate-call-argument requires a call expression and type information",
		)
	}
	info := ctx.Info()
	if call.Ellipsis != token.NoPos {
		return nil, nil
	}
	first, second, name, receiverForm := duplicateArgumentCandidates(info, call)
	if first == nil ||
		receiverForm && isTestFilePath(ctx.File().Path()) ||
		!operandIsRepeatable(info, first) {
		return nil, nil
	}
	if !sameExpressionText(first, second) {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "duplicate-call-argument",
			Message: fmt.Sprintf(
				"the same expression is passed twice to %s, so the result does not depend on it",
				name,
			),
			Range: range_,
			Help: "replace one argument with the value it was meant to use",
		},
	}, nil
}

// duplicateArgumentCandidates returns the two expressions of call that must
// differ, a name for the call, and whether it is the method receiver form,
// or nils when call is not a recognized one.
func duplicateArgumentCandidates(
	info *types.Info,
	call *ast.CallExpr,
) (ast.Expr, ast.Expr, string, bool) {
	if isBuiltinCall(info, call, "copy") && len(call.Args) == 2 {
		return call.Args[0], call.Args[1], "copy", false
	}
	if selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr);
		selector != nil && len(call.Args) == 1 && selfComparisonMethods[selector.Sel.Name] {
		selection := info.Selections[selector]
		if selection != nil && selection.Kind() == types.MethodVal {
			return selector.X, call.Args[0], selector.Sel.Name, true
		}
	}
	function := staticCalleeFunc(info, call)
	if function == nil || function.Pkg() == nil {
		return nil, nil, "", false
	}
	if signature, _ := function.Type().(*types.Signature);
		signature == nil || signature.Recv() != nil {
		return nil, nil, "", false
	}
	key := function.Pkg().Path() + "." + function.Name()
	pair, found := duplicateArgumentPairs[key]
	if !found || len(call.Args) <= pair[1] {
		return nil, nil, "", false
	}
	return call.Args[pair[0]], call.Args[pair[1]], function.Pkg().Name() +
		"." +
		function.Name(), false
}

type suspiciousMapLiteralKeyRule struct{}

// NewSuspiciousMapLiteralKeyRule constructs the rule that reports map literal
// keys with a stray space or repeated non-constant keys.
func NewSuspiciousMapLiteralKeyRule() Rule {
	return suspiciousMapLiteralKeyRule{}
}

func (suspiciousMapLiteralKeyRule) Metadata() Metadata {
	return Metadata{
		ID: "suspicious-map-literal-key",
		Summary: "detects a string map literal whose key has a stray space or repeats an earlier non-constant key",
		Documentation: "In a map literal with string keys, one key with a single leading or trailing space, such as \"bar \" among \"foo\" and \"baz\", is a typo: the lookup with \"bar\" misses it. A key expression that repeats an earlier one, such as two entries keyed by the same field, makes the earlier entry unreachable, because the later value overwrites it; the compiler rejects repeated constant keys but not repeated variables or fields. The rule reports the only key in a literal of at least two entries that has a single space at exactly one end, unless a key is a single space, and a side-effect-free non-literal key that prints the same as an earlier key. A key padded on both ends, such as \" 21 \", looks like deliberate input for trimming and is not reported, and test files, whose tables often hold such inputs on purpose, are not checked for stray spaces; repeated keys are reported in tests too. gocritic reports the same mistakes as mapKey, including keys padded on both ends and stray spaces in tests.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCompositeLit},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only maps whose key type is a string kind are checked; type-parameter keys are not.",
			"A literal with more than one key containing a space is not reported, because the spaces are then likely part of the keys, and neither is a key padded on both ends.",
			"Test files are not checked for stray spaces.",
			"Repeated keys are compared by their printed form and must be free of calls other than conversions and pure builtins, and of channel receives.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Remove the stray space",
				Incorrect: "limits := map[string]int{\"read\": 10, \"write \": 5}",
				Correct: "limits := map[string]int{\"read\": 10, \"write\": 5}",
			},
		},
	}
}

func (suspiciousMapLiteralKeyRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	literal, ok := node.(*ast.CompositeLit)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"suspicious-map-literal-key requires a composite literal and type information",
		)
	}
	info := ctx.Info()
	if len(literal.Elts) < 2 || !stringKeyedMap(info.TypeOf(literal)) {
		return nil, nil
	}
	findings := make([]Finding, 0)
	if key := strayWhitespaceKey(literal); key != nil && !isTestFilePath(ctx.File().Path()) {
		range_, err := ctx.Range(key)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "stray-space",
				Message: fmt.Sprintf(
					"map key %s has a stray leading or trailing space",
					key.Value,
				),
				Range: range_,
				Help: "remove the space, so lookups with the plain key find this entry",
			},
		)
	}
	seen := make(map[string]bool)
	for _, element := range literal.Elts {
		// The compiler requires every element of a map literal to be a
		// key-value pair.
		pair := element.(*ast.KeyValueExpr)
		key := ast.Unparen(pair.Key)
		if _, isLiteral := key.(*ast.BasicLit);
			isLiteral || !operandIsRepeatable(info, key) {
			continue
		}
		if containsShortenedLiteral(key) {
			continue
		}
		text := types.ExprString(key)
		if !seen[text] {
			seen[text] = true
			continue
		}
		range_, err := ctx.Range(pair.Key)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "repeated-key",
				Message: fmt.Sprintf(
					"map key %s repeats an earlier key, so the earlier entry is overwritten",
					text,
				),
				Range: range_,
				Help: "use the key the entry was meant to have",
			},
		)
	}
	return findings, nil
}

// stringKeyedMap reports whether value is a map whose key is a string kind.
func stringKeyedMap(value types.Type) bool {
	mapType, _ := value.Underlying().(*types.Map)
	if mapType == nil {
		return false
	}
	if _, isParameter := mapType.Key().(*types.TypeParam); isParameter {
		return false
	}
	basic, _ := mapType.Key().Underlying().(*types.Basic)
	return basic != nil && basic.Info() & types.IsString != 0
}

// strayWhitespaceKey returns the single string literal key of literal that
// has exactly one leading or trailing space, or nil when there is none or
// when spaces look deliberate.
func strayWhitespaceKey(literal *ast.CompositeLit) *ast.BasicLit {
	var found *ast.BasicLit
	for _, element := range literal.Elts {
		pair := element.(*ast.KeyValueExpr)
		key, _ := ast.Unparen(pair.Key).(*ast.BasicLit)
		if key == nil || key.Kind != token.STRING || len(key.Value) < len(`" "`) {
			continue
		}
		text := key.Value[1:len(key.Value) - 1]
		if !strings.Contains(text, " ") {
			continue
		}
		if found != nil || text == " " {
			return nil
		}
		leading := strings.HasPrefix(text, " ")
		trailing := strings.HasSuffix(text, " ")
		stray := leading != trailing &&
			!strings.HasPrefix(text, "  ") &&
			!strings.HasSuffix(text, "  ")
		if !stray {
			return nil
		}
		found = key
	}
	return found
}

type invalidFlagNameRule struct{}

// NewInvalidFlagNameRule constructs the rule that reports flag definitions
// whose constant name the flag package rejects or cannot parse.
func NewInvalidFlagNameRule() Rule {
	return invalidFlagNameRule{}
}

func (invalidFlagNameRule) Metadata() Metadata {
	return Metadata{
		ID: "invalid-flag-name",
		Summary: "detects flag definitions whose name is empty, starts with a hyphen, or contains = or a space",
		Documentation: "The flag package panics when a flag is defined with a name that starts with a hyphen or contains =, so flag.Bool(\"-verbose\", ...) crashes the program at start-up. An empty name defines a flag that no command line can set, and a name with whitespace can only be set by quoting the argument, which no user expects. The rule reports a constant name passed to a flag definition function of the flag package or a flag.FlagSet method: Bool, Duration, Float64, Int, Int64, String, Uint, Uint64, Func and BoolFunc take the name first, and their Var forms, Var and TextVar take it second. gocritic reports the same mistake as flagName.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only constant names are checked; a name computed at run time is not.",
			"Only the flag package's definition functions and flag.FlagSet methods are recognized, not wrappers around them.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Name the flag without the hyphen",
				Incorrect: "verbose := flag.Bool(\"-verbose\", false, \"log more\")",
				Correct: "verbose := flag.Bool(\"verbose\", false, \"log more\")",
			},
		},
	}
}

// flagNameArgument maps each flag definition function to the position of
// its name argument.
var flagNameArgument = map[string]int{
	"Bool": 0,
	"Duration": 0,
	"Float64": 0,
	"Int": 0,
	"Int64": 0,
	"String": 0,
	"Uint": 0,
	"Uint64": 0,
	"Func": 0,
	"BoolFunc": 0,
	"BoolVar": 1,
	"DurationVar": 1,
	"Float64Var": 1,
	"IntVar": 1,
	"Int64Var": 1,
	"StringVar": 1,
	"UintVar": 1,
	"Uint64Var": 1,
	"TextVar": 1,
	"Var": 1,
}

func (invalidFlagNameRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"invalid-flag-name requires a call expression and type information",
		)
	}
	info := ctx.Info()
	function := staticCalleeFunc(info, call)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "flag" {
		return nil, nil
	}
	position, found := flagNameArgument[function.Name()]
	if !found || len(call.Args) <= position {
		return nil, nil
	}
	value := info.Types[call.Args[position]].Value
	if value == nil || value.Kind() != constant.String {
		return nil, nil
	}
	problem := flagNameProblem(constant.StringVal(value))
	if problem == "" {
		return nil, nil
	}
	range_, err := ctx.Range(call.Args[position])
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "invalid-flag-name",
			Message: problem,
			Range: range_,
			Help: "name the flag without a leading hyphen, = or spaces, as it is written after the hyphen on the command line",
		},
	}, nil
}

// flagNameProblem describes why the flag package cannot use name, or returns
// an empty string when it can.
func flagNameProblem(name string) string {
	switch {
	case name == "":
		return "the flag name is empty, so no command line can set it"
	case strings.HasPrefix(name, "-"):
		return fmt.Sprintf("flag name %q starts with a hyphen, so defining it panics", name)
	case strings.Contains(name, "="):
		return fmt.Sprintf("flag name %q contains =, so defining it panics", name)
	case strings.ContainsAny(name, " \t\n"):
		return fmt.Sprintf(
			"flag name %q contains whitespace, so it can only be set by quoting the argument",
			name,
		)
	}
	return ""
}
