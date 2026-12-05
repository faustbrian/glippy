package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

type unescapedURLSegmentRule struct{}

type urlOperand struct {
	expression ast.Expr
	text string
	constant bool
}

// NewUnescapedURLSegmentRule constructs the rule for strings inserted into
// request URLs without escaping.
func NewUnescapedURLSegmentRule() Rule {
	return unescapedURLSegmentRule{}
}

func (unescapedURLSegmentRule) Metadata() Metadata {
	return Metadata{
		ID: "unescaped-url-segment",
		Summary: "detects strings inserted into request URL paths or queries without escaping",
		Documentation: "A tracking number, postcode or other value concatenated or formatted into a request URL path or query without url.PathEscape or url.QueryEscape breaks when it contains /, ?, #, % or a space, and can call a different endpoint than intended. The rule reports a string operand of + or a %s, %v or %q argument of fmt.Sprintf that builds the URL argument of http.NewRequest, http.NewRequestWithContext, or the Get, Head, Post and PostForm functions and http.Client methods, when the operand lies after the scheme and host and is not an escaping call, a constant, a field of the method's receiver, or a value of a named string type.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"The URL argument is followed through one local variable assigned once in the same function; URLs built in helpers or other functions are not followed.",
			"A non-constant operand with no text before it is the base URL, and an operand between :// and the first /, ? or # is the host; neither is reported. Only a :// before any path character names the scheme, so one inside a query, as in /cb?next=http://, does not reset the path. Constants, including named constants and locals assigned a constant, are never reported. A fmt.Sprintf format with explicit argument indexes or starred widths is not followed.",
			"Escaped operands are calls to url.PathEscape, url.QueryEscape, url.Values.Encode, url.URL.String, EscapedPath and RequestURI, and strconv formatting functions. Fields of the method's receiver are treated as configuration, such as a base URL, while fields of other values, such as shipment.TrackingNumber, are reported. Values of named string types, and conversions from them, are treated as already-safe identifiers, so a type TrackingNumber string silences the rule. A local variable assigned once is judged by its value.",
			"A path built elsewhere and passed in as a plain string, such as a path parameter, is reported even when its builder escaped it, which is why this is a restriction rule.",
			"strings.Join and url.JoinPath are not followed.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Escape the path segment",
				Incorrect: "request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+\"/shipments/\"+trackingNumber, nil)",
				Correct: "request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+\"/shipments/\"+url.PathEscape(trackingNumber), nil)",
			},
		},
	}
}

func (unescapedURLSegmentRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, _ := node.(*ast.File)
	if ctx == nil || ctx.Info() == nil || file == nil {
		return nil, fmt.Errorf("unescaped-url-segment requires a file and type information")
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var failure error
	var receiver types.Object
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			var body *ast.BlockStmt
			switch function := node.(type) {
			case *ast.GenDecl:
				receiver = nil
			case *ast.FuncDecl:
				body = function.Body
				receiver = nil
				if function.Recv != nil &&
					len(function.Recv.List) == 1 &&
					len(function.Recv.List[0].Names) == 1 {
					receiver = info.Defs[function.Recv.List[0].Names[0]]
				}
			case *ast.FuncLit:
				body = function.Body
			}
			if body == nil || failure != nil {
				return failure == nil
			}
			assignments := singleAssignments(info, body)
			ast.Inspect(
				body,
				func(inner ast.Node) bool {
					if _, nested := inner.(*ast.FuncLit); nested {
						return false
					}
					call, _ := inner.(*ast.CallExpr)
					if call == nil || failure != nil {
						return failure == nil
					}
					argument := requestURLArgument(info, call)
					if argument == nil {
						return true
					}
					if identifier, ok := ast.Unparen(argument).(*ast.Ident);
						ok {
						if assigned := assignments[info.ObjectOf(
							identifier,
						)];
							assigned != nil {
							argument = assigned
						}
					}
					for _, operand := range
						unescapedURLOperands(
							info,
							argument,
							assignments,
							receiver,
						) {
						range_, err := ctx.Range(operand)
						if err != nil {
							failure = err
							return false
						}
						findings = append(
							findings,
							Finding{
								MessageKey: "unescaped-url-segment",
								Message: fmt.Sprintf(
									"%s is inserted into the request URL without escaping",
									types.ExprString(operand),
								),
								Range: range_,
								Help: "escape the value with url.PathEscape for a path segment or url.QueryEscape or url.Values for a query",
							},
						)
					}
					return true
				},
			)
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// requestURLArgument returns the URL argument of a request-building call.
func requestURLArgument(info *types.Info, call *ast.CallExpr) ast.Expr {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return nil
	}
	function, _ := info.ObjectOf(selector.Sel).(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "net/http" {
		return nil
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil {
		return nil
	}
	index := -1
	if signature.Recv() == nil {
		switch function.Name() {
		case "NewRequest":
			index = 1
		case "NewRequestWithContext":
			index = 2
		case "Get", "Head", "Post", "PostForm":
			index = 0
		}
	} else if namedReceiver(signature.Recv().Type(), "net/http", "Client") {
		switch function.Name() {
		case "Get", "Head", "Post", "PostForm":
			index = 0
		}
	}
	if index < 0 || index >= len(call.Args) {
		return nil
	}
	return call.Args[index]
}

// singleAssignments returns the value of each local variable that the body
// assigns exactly once.
func singleAssignments(info *types.Info, body *ast.BlockStmt) map[types.Object]ast.Expr {
	values := make(map[types.Object]ast.Expr)
	counts := make(map[types.Object]int)
	record := func(target ast.Expr, value ast.Expr) {
		identifier, _ := target.(*ast.Ident)
		if identifier == nil {
			return
		}
		object := info.ObjectOf(identifier)
		if object == nil {
			return
		}
		counts[object]++
		values[object] = value
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch statement := node.(type) {
			case *ast.AssignStmt:
				for index, target := range statement.Lhs {
					var value ast.Expr
					if (statement.Tok == token.ASSIGN ||
						statement.Tok == token.DEFINE) &&
						len(statement.Lhs) == len(statement.Rhs) {
						value = statement.Rhs[index]
					}
					record(target, value)
				}
			case *ast.ValueSpec:
				for index, name := range statement.Names {
					var value ast.Expr
					if len(statement.Values) == len(statement.Names) {
						value = statement.Values[index]
					}
					record(name, value)
				}
			case *ast.UnaryExpr:
				if statement.Op == token.AND {
					if identifier, ok := ast.Unparen(statement.X).(*ast.Ident);
						ok {
						counts[info.ObjectOf(identifier)] += 2
					}
				}
			}
			return true
		},
	)
	result := make(map[types.Object]ast.Expr)
	for object, value := range values {
		if counts[object] == 1 && value != nil {
			result[object] = value
		}
	}
	return result
}

// unescapedURLOperands returns the operands of a URL expression that are
// inserted after the scheme and host without escaping.
func unescapedURLOperands(
	info *types.Info,
	expression ast.Expr,
	assignments map[types.Object]ast.Expr,
	receiver types.Object,
) []ast.Expr {
	operands := urlOperands(info, expression)
	if operands == nil {
		return nil
	}
	result := make([]ast.Expr, 0)
	text := ""
	inPath := false
	pathStarted := false
	base := false
	for _, operand := range operands {
		if operand.constant {
			text += operand.text
			if !pathStarted {
				// Only a :// before any path character names the scheme; one
				// later, as in /cb?next=http://..., is part of the path.
				if scheme := strings.Index(text, "://");
					scheme >= 0 && !strings.ContainsAny(text[:scheme], "/?#") {
					inPath = strings.ContainsAny(text[scheme + 3:], "/?#")
				} else {
					inPath = true
				}
			}
			pathStarted = pathStarted || inPath && text != ""
			continue
		}
		if text == "" && !base {
			// A non-constant operand with no text before it is the base URL.
			base = true
			inPath = true
			continue
		}
		if !inPath {
			// The host, between the scheme and the first path separator.
			continue
		}
		if !safeURLOperand(info, operand.expression, assignments, receiver, 4) {
			result = append(result, operand.expression)
		}
	}
	return result
}

// urlOperands flattens a string concatenation or a fmt.Sprintf call into
// its operands in order, or returns nil for any other expression.
func urlOperands(info *types.Info, expression ast.Expr) []urlOperand {
	expression = ast.Unparen(expression)
	if value := info.Types[expression].Value; value != nil && value.Kind() == constant.String {
		return []urlOperand{
			{expression: expression, text: constant.StringVal(value), constant: true},
		}
	}
	switch value := expression.(type) {
	case *ast.BinaryExpr:
		if value.Op != token.ADD || !basicString(info.TypeOf(value)) {
			return nil
		}
		left := urlOperands(info, value.X)
		if left == nil {
			left = []urlOperand{{expression: ast.Unparen(value.X)}}
		}
		right := urlOperands(info, value.Y)
		if right == nil {
			right = []urlOperand{{expression: ast.Unparen(value.Y)}}
		}
		return append(left, right...)
	case *ast.CallExpr:
		return sprintfURLOperands(info, value)
	}
	return nil
}

// sprintfURLOperands splits fmt.Sprintf with a constant format into text
// and %s or %v arguments.
func sprintfURLOperands(info *types.Info, call *ast.CallExpr) []urlOperand {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || len(call.Args) == 0 {
		return nil
	}
	function, _ := info.ObjectOf(selector.Sel).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "fmt" ||
		function.Name() != "Sprintf" {
		return nil
	}
	format := info.Types[call.Args[0]].Value
	if format == nil || format.Kind() != constant.String {
		return nil
	}
	text := constant.StringVal(format)
	result := make([]urlOperand, 0)
	argument := 1
	literal := strings.Builder{}
	for index := 0; index < len(text); index++ {
		if text[index] != '%' {
			literal.WriteByte(text[index])
			continue
		}
		index++
		if index < len(text) && text[index] == '%' {
			literal.WriteByte('%')
			continue
		}
		for index < len(text) &&
			strings.ContainsRune("+-# 0123456789.", rune(text[index])) {
			index++
		}
		if index < len(text) && (text[index] == '[' || text[index] == '*') {
			// Explicit argument indexes and starred widths are not followed.
			return nil
		}
		if index >= len(text) || argument >= len(call.Args) {
			return nil
		}
		result = append(result, urlOperand{text: literal.String(), constant: true})
		literal.Reset()
		verb := text[index]
		value := call.Args[argument]
		argument++
		if verb == 's' || verb == 'v' || verb == 'q' {
			result = append(result, urlOperand{expression: ast.Unparen(value)})
		} else {
			result = append(result, urlOperand{text: "x", constant: true})
		}
	}
	return append(result, urlOperand{text: literal.String(), constant: true})
}

// safeURLOperand reports whether an operand needs no escaping: a value of
// a non-string or named string type, a conversion from a named string type,
// a field of the method receiver, an escaping or formatting call, or a local
// variable assigned once from one of those.
func safeURLOperand(
	info *types.Info,
	expression ast.Expr,
	assignments map[types.Object]ast.Expr,
	receiver types.Object,
	depth int,
) bool {
	expression = ast.Unparen(expression)
	if !basicString(info.TypeOf(expression)) || info.Types[expression].Value != nil {
		return true
	}
	switch value := expression.(type) {
	case *ast.SelectorExpr:
		if selection := info.Selections[value];
			selection != nil && selection.Kind() == types.FieldVal {
			return receiver != nil && rootObject(info, value) == receiver
		}
	case *ast.Ident:
		if _, isConstant := info.ObjectOf(value).(*types.Const); isConstant {
			return true
		}
		if assigned := assignments[info.ObjectOf(value)]; assigned != nil && depth > 0 {
			return safeURLOperand(info, assigned, assignments, receiver, depth - 1)
		}
	case *ast.CallExpr:
		if len(value.Args) == 1 && info.Types[value.Fun].IsType() {
			named, _ := types.Unalias(info.TypeOf(value.Args[0])).(*types.Named)
			return named != nil && basicString(named.Underlying())
		}
		return escapingCall(info, value)
	}
	return false
}

// rootObject returns the variable at the root of a selector chain.
func rootObject(info *types.Info, expression ast.Expr) types.Object {
	for {
		switch value := ast.Unparen(expression).(type) {
		case *ast.SelectorExpr:
			expression = value.X
		case *ast.StarExpr:
			expression = value.X
		case *ast.Ident:
			return info.ObjectOf(value)
		default:
			return nil
		}
	}
}

func escapingCall(info *types.Info, call *ast.CallExpr) bool {
	var function *types.Func
	switch callee := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		function, _ = info.ObjectOf(callee.Sel).(*types.Func)
	case *ast.Ident:
		function, _ = info.ObjectOf(callee).(*types.Func)
	}
	if function == nil || function.Pkg() == nil {
		return false
	}
	switch function.Pkg().Path() {
	case "net/url":
		switch function.Name() {
		case "PathEscape", "QueryEscape", "Encode", "String", "EscapedPath", "RequestURI":
			return true
		}
	case "strconv":
		return strings.HasPrefix(function.Name(), "Format") || function.Name() == "Itoa"
	}
	return false
}

func basicString(type_ types.Type) bool {
	basic, _ := types.Unalias(type_).(*types.Basic)
	return basic != nil && basic.Info() & types.IsString != 0
}
