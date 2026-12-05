package rules

import (
	"fmt"
	"go/constant"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
	"unicode"
)

type uncheckedIndexBoundRule struct{}

// NewUncheckedIndexBoundRule constructs the rule for strings and bytes Index
// results used as slice bounds without a not-found check.
func NewUncheckedIndexBoundRule() Rule {
	return uncheckedIndexBoundRule{}
}

// searchFunctions are the strings and bytes functions that return -1 when
// they find nothing.
var searchFunctions = []string{
	"Index",
	"IndexByte",
	"IndexRune",
	"IndexAny",
	"IndexFunc",
	"LastIndex",
	"LastIndexByte",
	"LastIndexAny",
	"LastIndexFunc",
}

func (uncheckedIndexBoundRule) Metadata() Metadata {
	return Metadata{
		ID: "unchecked-index-bound",
		Summary: "detects a strings or bytes search result used as a slice bound, directly, plus a constant, or through a variable, without a check for -1",
		Documentation: "strings.Index and its relatives return -1 when nothing is found, so s[:i] panics and s[i+1:] silently returns the whole string when the separator is missing. The rule reports a slice bound that is such a call, or that call plus a constant, directly or through a local variable assigned once from it that the function neither compares nor switches on before the slice, unless an earlier strings or bytes Contains, ContainsRune, ContainsAny, ContainsFunc, HasPrefix, HasSuffix, Count or Cut call on the same arguments, or an earlier comparison of the same search call, shows the search succeeds. An Index or LastIndex search for \"\" or nil never returns -1 and is not reported. Most reports in practice rely on the input format guaranteeing the separator, and s[strings.LastIndex(s, sep)+1:] is a common deliberate idiom for the part after the last separator or the whole string, so the rule is opt-in. A search call used directly as a bound outside a test file, which always panics when nothing is found, is left to negative-search-bound. strings.Cut and bytes.Cut report whether the separator was found.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: searchBoundLimitations,
		Examples: []Example{
			{
				Title: "Use strings.Cut",
				Incorrect: "value := header[strings.Index(header, \":\")+1:]",
				Correct: "_, value, found := strings.Cut(header, \":\")\nif !found {\n\treturn ErrMalformedHeader\n}",
			},
		},
	}
}

// searchBoundLimitations are shared by the search bound rules.
var searchBoundLimitations = []string{
	"Only a call or a plain local variable assigned once from one, within one top-level function, in source order, is followed.",
	"Any comparison of the variable, or switch on it, earlier in the function counts as a check, whether or not it tests for -1.",
	"A Contains, ContainsRune, ContainsAny, ContainsFunc, HasPrefix, HasSuffix, Count or Cut call, or any comparison of the same search call, counts as a check when it comes earlier in the function with arguments written the same way, naming the same constant text, such as \"[\" and '[', or written string([]byte{c}) for the byte c of an IndexByte search, whether or not it guards the slice.",
	"An Index or LastIndex search for \"\" or nil is not reported, because it returns 0 or the input's length.",
	"A search for a separator the input format guarantees, such as an exponent in strconv.FormatFloat output, is still reported; strings.Cut states that knowledge in the code.",
	"No fix is offered, because what a missing separator should do is a program decision.",
}

func (uncheckedIndexBoundRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSearchBounds(ctx, node, "unchecked-index-bound", false)
}

// runSearchBounds reports the unchecked search bounds in a file. With narrow
// set it reports only a search call used directly as a bound, outside test
// files, which panics whenever the search finds nothing; otherwise it
// reports every other unchecked search bound.
func runSearchBounds(
	ctx *TypesContext,
	node ast.Node,
	ruleID string,
	narrow bool,
) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", ruleID)
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("%s requires a file", ruleID)
	}
	info := ctx.Info()
	testFile := strings.HasSuffix(ctx.File().Path(), "_test.go")
	if narrow && testFile {
		return []Finding{}, nil
	}
	findings := make([]Finding, 0)
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Body == nil {
			continue
		}
		facts := collectFunctionFacts(info, function.Body)
		var bounds []ast.Expr
		var guards []*ast.CallExpr
		// compared holds the search calls that a comparison tests, such
		// as strings.Index(s, ":") >= 0.
		var compared []*ast.CallExpr
		switches := make(map[types.Object][]token.Pos)
		ast.Inspect(
			function.Body,
			func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.SliceExpr:
					for _, bound := range []ast.Expr{node.Low, node.High} {
						if bound != nil {
							bounds = append(bounds, bound)
						}
					}
				case *ast.CallExpr:
					if searchGuard(info, node) {
						guards = append(guards, node)
					}
				case *ast.BinaryExpr:
					switch node.Op {
					case token.EQL,
						token.NEQ,
						token.LSS,
						token.LEQ,
						token.GTR,
						token.GEQ:
						for _, side := range []ast.Expr{node.X, node.Y} {
							if _, call := searchCall(info, side);
								call != nil {
								compared = append(compared, call)
							}
						}
					}
				case *ast.SwitchStmt:
					if tag, _ := ast.Unparen(node.Tag).(*ast.Ident);
						tag != nil {
						if object := info.ObjectOf(tag); object != nil {
							switches[object] = append(
								switches[object],
								node.Pos(),
							)
						}
					}
				}
				return true
			},
		)
		for _, bound := range bounds {
			search, call, withOffset := uncheckedSearch(info, facts, switches, bound)
			if call == nil ||
				emptyNeedle(info, search, call) ||
				guardedSearch(info, guards, call) ||
				comparedSearch(info, compared, search, call) {
				continue
			}
			direct := !withOffset && ast.Unparen(bound) == call
			if (direct && !testFile) != narrow {
				continue
			}
			range_, err := ctx.Range(bound)
			if err != nil {
				return nil, err
			}
			message := fmt.Sprintf(
				"slice bound %s uses %s, which is -1 when nothing is found",
				types.ExprString(bound),
				search,
			)
			if !withOffset {
				message = fmt.Sprintf(
					"slice bound %s panics when %s finds nothing, because it is then -1",
					types.ExprString(bound),
					search,
				)
			}
			findings = append(
				findings,
				Finding{
					MessageKey: ruleID,
					Message: message,
					Range: range_,
					Help: "check the result for -1 first, or use strings.Cut or bytes.Cut",
				},
			)
		}
	}
	return findings, nil
}

// uncheckedSearch returns the search function a slice bound uses without a
// check for -1, the call, and whether the bound adds a constant to its
// result. The call is nil when the bound is not such a search.
func uncheckedSearch(
	info *types.Info,
	facts *functionFacts,
	switches map[types.Object][]token.Pos,
	bound ast.Expr,
) (string, *ast.CallExpr, bool) {
	position := bound.Pos()
	bound = ast.Unparen(bound)
	offset := false
	if sum, _ := bound.(*ast.BinaryExpr); sum != nil && sum.Op == token.ADD {
		if _, constant := constantInteger(info, sum.Y); constant {
			bound = ast.Unparen(sum.X)
			offset = true
		}
	}
	if name, call := searchCall(info, bound); call != nil {
		return name, call, offset
	}
	identifier, _ := bound.(*ast.Ident)
	if identifier == nil {
		return "", nil, false
	}
	variable, _ := info.ObjectOf(identifier).(*types.Var)
	if variable == nil ||
		facts.comparedBefore(facts.comparisons[variable], position) ||
		facts.comparedBefore(switches[variable], position) {
		return "", nil, false
	}
	last, found := facts.lastAssignment(variable, position)
	if !found || last.value == nil || len(facts.assignments[variable]) != 1 {
		return "", nil, false
	}
	name, call := searchCall(info, last.value)
	return name, call, offset
}

// searchCall returns the name of the strings or bytes search function that
// expression calls, and the call, or nil.
func searchCall(info *types.Info, expression ast.Expr) (string, *ast.CallExpr) {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil {
		return "", nil
	}
	object := restrictionCallObject(info, call)
	for _, packagePath := range []string{"strings", "bytes"} {
		for _, name := range searchFunctions {
			if exactPackageFunction(object, packagePath, name) {
				return packagePath + "." + name, call
			}
		}
	}
	return "", nil
}

// searchGuards are the strings and bytes functions whose true result shows
// that a search with the same arguments finds something.
var searchGuards = []string{
	"Contains",
	"ContainsRune",
	"ContainsAny",
	"ContainsFunc",
	"HasPrefix",
	"HasSuffix",
	"Count",
	"Cut",
}

func searchGuard(info *types.Info, call *ast.CallExpr) bool {
	object := restrictionCallObject(info, call)
	for _, packagePath := range []string{"strings", "bytes"} {
		for _, name := range searchGuards {
			if exactPackageFunction(object, packagePath, name) {
				return true
			}
		}
	}
	return false
}

// guardedSearch reports whether a guard call before search passes the same
// arguments, written the same way.
func guardedSearch(info *types.Info, guards []*ast.CallExpr, search *ast.CallExpr) bool {
	for _, guard := range guards {
		if guard.Pos() >= search.Pos() || len(guard.Args) != len(search.Args) {
			continue
		}
		same := true
		for index, argument := range guard.Args {
			if !sameSearchArgument(info, argument, search.Args[index]) {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	return false
}

// sameSearchArgument reports whether a guard argument and a search
// argument are written the same way, name the same constant text, such as
// "[" and '[', or are string([]byte{c}) beside the byte c an IndexByte or
// LastIndexByte search takes.
func sameSearchArgument(info *types.Info, guard, search ast.Expr) bool {
	if types.ExprString(guard) == types.ExprString(search) {
		return true
	}
	guardText, guardKnown := constantText(info, guard)
	searchText, searchKnown := constantText(info, search)
	if guardKnown && searchKnown {
		return guardText == searchText
	}
	if byteArgument(info, search) {
		if element := byteSliceString(info, guard); element != nil {
			return types.ExprString(element) == types.ExprString(search)
		}
	}
	return false
}

// byteArgument reports whether expression has type byte.
func byteArgument(info *types.Info, expression ast.Expr) bool {
	basic, _ := types.Unalias(info.TypeOf(expression)).(*types.Basic)
	return basic != nil && basic.Kind() == types.Uint8
}

// byteSliceString returns c when expression is string([]byte{c}), or nil.
func byteSliceString(info *types.Info, expression ast.Expr) ast.Expr {
	conversion, _ := ast.Unparen(expression).(*ast.CallExpr)
	if conversion == nil || len(conversion.Args) != 1 {
		return nil
	}
	target, found := info.Types[conversion.Fun]
	if !found || !target.IsType() {
		return nil
	}
	if basic, _ := target.Type.Underlying().(*types.Basic);
		basic == nil || basic.Info() & types.IsString == 0 {
		return nil
	}
	literal, _ := ast.Unparen(conversion.Args[0]).(*ast.CompositeLit)
	if literal == nil || len(literal.Elts) != 1 {
		return nil
	}
	return literal.Elts[0]
}

// comparedSearch reports whether a comparison before call tests a call of
// the same search function with the same arguments.
func comparedSearch(
	info *types.Info,
	compared []*ast.CallExpr,
	search string,
	call *ast.CallExpr,
) bool {
	for _, earlier := range compared {
		if earlier.Pos() >= call.Pos() || len(earlier.Args) != len(call.Args) {
			continue
		}
		if name, _ := searchCall(info, earlier); name != search {
			continue
		}
		same := true
		for index, argument := range earlier.Args {
			if !sameSearchArgument(info, argument, call.Args[index]) {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	return false
}

// emptyNeedle reports whether call is an Index or LastIndex search for ""
// or nil, which returns 0 or the input's length and never -1.
func emptyNeedle(info *types.Info, search string, call *ast.CallExpr) bool {
	switch search {
	case "strings.Index", "strings.LastIndex", "bytes.Index", "bytes.LastIndex":
	default:
		return false
	}
	if len(call.Args) != 2 {
		return false
	}
	needle := ast.Unparen(call.Args[1])
	if value, found := info.Types[needle]; found && value.IsNil() {
		return true
	}
	text, known := constantText(info, needle)
	return known && text == ""
}

// constantText returns the text a constant string, rune or byte argument
// stands for.
func constantText(info *types.Info, expression ast.Expr) (string, bool) {
	value := info.Types[ast.Unparen(expression)].Value
	if value == nil {
		return "", false
	}
	switch value.Kind() {
	case constant.String:
		return constant.StringVal(value), true
	case constant.Int:
		code, exact := constant.Int64Val(value)
		if !exact || code < 0 || code > unicode.MaxRune {
			return "", false
		}
		if byteArgument(info, expression) {
			if code > 255 {
				return "", false
			}
			return string([]byte{byte(code)}), true
		}
		return string(rune(code)), true
	}
	return "", false
}
