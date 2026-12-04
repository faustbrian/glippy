package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type uncheckedSplitIndexRule struct{}

// NewUncheckedSplitIndexRule constructs the rule for constant indexes into
// split results that are never length-checked.
func NewUncheckedSplitIndexRule() Rule {
	return uncheckedSplitIndexRule{}
}

func (uncheckedSplitIndexRule) Metadata() Metadata {
	return Metadata{
		ID: "unchecked-split-index",
		Summary: "detects constant indexes into split results without a length check",
		Documentation: "strings.Split returns a single element when the separator is missing, and strings.Fields returns none for blank input, so strings.Split(header, \" \")[1] or fields[0] panics with an index out of range on malformed input. Input that comes from a request, a file, or a carrier is exactly where the separator can be missing. Check the length first, or use strings.Cut, which reports whether the separator was found.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetNursery},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only strings and bytes Split, SplitN, SplitAfter, SplitAfterN, Fields, and FieldsFunc results whose input is not a constant are tracked, indexed with a constant directly or through a variable whose last assignment statement that ends before the index is such a call. Indexes from 1 are reported for the split functions, which return at least one part for a non-empty separator and a non-zero count, and from 0 for the fields functions, a constant empty separator and a constant zero count. Slice expressions are not checked.",
			"Any len or cap call on the variable, or passing it to another function, between the variable's last assignment and the index counts as a check, whether or not it guards the index; so does a strings or bytes Contains, Count, Index, or LastIndex call on the same input and separator anywhere earlier in the function.",
			"No fix is offered because the right handling of malformed input is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Use strings.Cut",
				Incorrect: "token := strings.Split(header, \" \")[1]",
				Correct: "_, token, found := strings.Cut(header, \" \")\nif !found {\n\treturn errMalformedHeader\n}",
			},
		},
	}
}

func (uncheckedSplitIndexRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("unchecked-split-index requires type information")
	}
	var body *ast.BlockStmt
	switch function := node.(type) {
	case *ast.FuncDecl:
		body = function.Body
	case *ast.FuncLit:
		body = function.Body
	default:
		return nil, fmt.Errorf(
			"unchecked-split-index requires a function declaration or literal",
		)
	}
	if body == nil {
		return nil, nil
	}
	info := ctx.Info()
	// assignments lists every assignment of each variable in source order,
	// with the split call when the assigned value is one.
	assignments := make(map[types.Object][]splitAssignment)
	// searched holds the earliest position of a separator search per input
	// and separator; checked and escaped hold the positions of len or cap
	// calls and of other calls that take each variable.
	searched := make(map[string]token.Pos)
	checked := make(map[types.Object][]token.Pos)
	escaped := make(map[types.Object][]token.Pos)
	appendPosition := func(
		positions map[types.Object][]token.Pos,
		object types.Object,
		position token.Pos,
	) {
		positions[object] = append(positions[object], position)
	}
	// record notes an assignment at the end of its statement, so an index
	// inside the statement reads the value from the earlier assignment and
	// a check inside it does not count for the new value.
	record := func(identifier *ast.Ident, value ast.Expr, end token.Pos) {
		object := info.ObjectOf(identifier)
		if object == nil {
			return
		}
		assignment := splitAssignment{end: end}
		if value != nil && splitFunction(info, value) != "" {
			assignment.call, _ = ast.Unparen(value).(*ast.CallExpr)
		}
		assignments[object] = append(assignments[object], assignment)
	}
	inspectOwnBody(
		body,
		func(node ast.Node) {
			switch value := node.(type) {
			case *ast.AssignStmt:
				for index, left := range value.Lhs {
					identifier, _ := left.(*ast.Ident)
					if identifier == nil {
						continue
					}
					var assigned ast.Expr
					if len(value.Lhs) == len(value.Rhs) {
						assigned = value.Rhs[index]
					}
					record(identifier, assigned, value.End())
				}
			case *ast.ValueSpec:
				if len(value.Values) == 0 {
					return
				}
				for index, name := range value.Names {
					var assigned ast.Expr
					if len(value.Values) == len(value.Names) {
						assigned = value.Values[index]
					}
					record(name, assigned, value.End())
				}
			case *ast.CallExpr:
				if key := separatorSearchKey(info, value); key != "" {
					if previous, found := searched[key];
						!found || value.Pos() < previous {
						searched[key] = value.Pos()
					}
				}
				for _, argument := range value.Args {
					identifier, _ := ast.Unparen(argument).(*ast.Ident)
					if identifier == nil {
						continue
					}
					object := info.Uses[identifier]
					if isBuiltinNamed(info, value, "len") ||
						isBuiltinNamed(info, value, "cap") {
						appendPosition(checked, object, value.Pos())
					} else {
						appendPosition(escaped, object, value.Pos())
					}
				}
			}
		},
	)
	// between reports whether one of the positions lies after the end of
	// the value's assignment and before its index.
	between := func(
		positions map[types.Object][]token.Pos,
		object types.Object,
		start, end token.Pos,
	) bool {
		for _, position := range positions[object] {
			if start <= position && position < end {
				return true
			}
		}
		return false
	}
	findings := make([]Finding, 0)
	var walkErr error
	inspectOwnBody(
		body,
		func(node ast.Node) {
			if walkErr != nil {
				return
			}
			index, ok := node.(*ast.IndexExpr)
			if !ok {
				return
			}
			position, ok := constantIndex(info, index.Index)
			if !ok {
				return
			}
			call, _ := ast.Unparen(index.X).(*ast.CallExpr)
			if splitFunction(info, index.X) == "" {
				call = nil
				identifier, _ := ast.Unparen(index.X).(*ast.Ident)
				if identifier == nil {
					return
				}
				object := info.Uses[identifier]
				// The value indexed is the one from the last assignment whose
				// statement ends before the index, and it must be a split call
				// with nothing that could have validated it in between.
				var last *splitAssignment
				for current := range assignments[object] {
					if assignments[object][current].end <= index.Pos() {
						last = &assignments[object][current]
					}
				}
				if last == nil ||
					last.call == nil ||
					between(checked, object, last.end, index.Pos()) ||
					between(escaped, object, last.end, index.Pos()) {
					return
				}
				call = last.call
			}
			key := splitKey(info, call)
			if searchPosition, found := searched[key];
				found && key != "" && searchPosition < index.Pos() {
				return
			}
			function := splitFunction(info, call)
			if position < minimumUnsafeIndex(info, call, function) {
				return
			}
			range_, err := ctx.Range(index)
			if err != nil {
				walkErr = err
				return
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "unchecked-split-index",
					Message: fmt.Sprintf(
						"index %d of a %s result panics when the input has fewer parts",
						position,
						function,
					),
					Range: range_,
					Help: "check the length first, or use strings.Cut, which reports whether the separator was found",
				},
			)
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// splitAssignment is one assignment of a variable, ending where its
// statement ends, with the split call when the assigned value is one.
type splitAssignment struct {
	end token.Pos
	call *ast.CallExpr
}

// inspectOwnBody visits every node of the body outside nested function
// literals, which are functions of their own.
func inspectOwnBody(body *ast.BlockStmt, visit func(ast.Node)) {
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if node == nil {
				return false
			}
			if _, literal := node.(*ast.FuncLit); literal {
				return false
			}
			visit(node)
			return true
		},
	)
}

// splitFunction returns the qualified name of a strings or bytes split or
// fields call whose input is not a constant, and an empty string otherwise.
func splitFunction(info *types.Info, expression ast.Expr) string {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) == 0 {
		return ""
	}
	if info.Types[call.Args[0]].Value != nil {
		return ""
	}
	for _, packagePath := range []string{"strings", "bytes"} {
		function := directStandardFunction(info, call.Fun, packagePath)
		if function == nil {
			continue
		}
		switch function.Name() {
		case "Split", "SplitN", "SplitAfter", "SplitAfterN", "Fields", "FieldsFunc":
			return packagePath + "." + function.Name()
		}
	}
	return ""
}

// splitKey returns the input and separator of a split call as one string
// built from the variables they name, or an empty string for fields calls.
func splitKey(info *types.Info, call *ast.CallExpr) string {
	if call == nil || len(call.Args) < 2 {
		return ""
	}
	return operandKey(info, call.Args[0]) + "\x00" + operandKey(info, call.Args[1])
}

// operandKey renders an expression with each identifier replaced by the
// identity of the object it names, so shadowed variables differ. Every other
// node is rendered with its type, its operator, which slice bounds and
// whether a call spreads its last argument, and a closing marker, so distinct
// expressions such as a[b:] and a[:b], or f(g(a), b) and f(g(a, b)), differ.
func operandKey(info *types.Info, expression ast.Expr) string {
	var key []byte
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case nil:
				key = append(key, ')')
				return false
			case *ast.Ident:
				key = fmt.Appendf(key, "%s@%p;(", value.Name, info.ObjectOf(value))
			case *ast.BasicLit:
				key = fmt.Appendf(key, "%s;(", value.Value)
			case *ast.BinaryExpr:
				key = fmt.Appendf(key, "%T%s(", value, value.Op)
			case *ast.UnaryExpr:
				key = fmt.Appendf(key, "%T%s(", value, value.Op)
			case *ast.SliceExpr:
				key = fmt.Appendf(
					key,
					"%T[%t:%t:%t](",
					value,
					value.Low != nil,
					value.High != nil,
					value.Max != nil,
				)
			case *ast.CallExpr:
				key = fmt.Appendf(key, "%T...%t(", value, value.Ellipsis.IsValid())
			default:
				key = fmt.Appendf(key, "%T(", value)
			}
			return true
		},
	)
	return string(key)
}

// separatorSearchKey returns the key of a strings or bytes Contains, Count,
// Index, or LastIndex call, which shows the code checked for the separator.
func separatorSearchKey(info *types.Info, call *ast.CallExpr) string {
	if len(call.Args) != 2 {
		return ""
	}
	for _, packagePath := range []string{"strings", "bytes"} {
		function := directStandardFunction(info, call.Fun, packagePath)
		if function == nil {
			continue
		}
		switch function.Name() {
		case "Contains", "Count", "Index", "LastIndex":
			return operandKey(info, call.Args[0]) +
				"\x00" +
				operandKey(info, call.Args[1])
		}
	}
	return ""
}

// minimumUnsafeIndex returns the smallest index that can be out of range:
// 0 for the fields functions, for a constant empty separator, which yields no
// parts for empty input, and for a constant count of zero, which yields none;
// 1 otherwise, because a split with a non-empty separator returns at least
// one part.
func minimumUnsafeIndex(info *types.Info, call *ast.CallExpr, function string) int64 {
	switch function {
	case "strings.Fields", "strings.FieldsFunc", "bytes.Fields", "bytes.FieldsFunc":
		return 0
	}
	if len(call.Args) >= 2 {
		if separator := info.Types[call.Args[1]].Value;
			separator != nil &&
				separator.Kind() == constant.String &&
				constant.StringVal(separator) == "" {
			return 0
		}
	}
	if len(call.Args) == 3 {
		if count := info.Types[call.Args[2]].Value;
			count != nil && count.Kind() == constant.Int && constant.Sign(count) == 0 {
			return 0
		}
	}
	return 1
}

func constantIndex(info *types.Info, expression ast.Expr) (int64, bool) {
	value := info.Types[ast.Unparen(expression)].Value
	if value == nil || value.Kind() != constant.Int {
		return 0, false
	}
	return constant.Int64Val(value)
}

func isBuiltinNamed(info *types.Info, call *ast.CallExpr, name string) bool {
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if identifier == nil {
		return false
	}
	builtin, _ := info.Uses[identifier].(*types.Builtin)
	return builtin != nil && builtin.Name() == name
}
