package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"strings"
)

type httpServerTimeoutRule struct{}

type errgroupWithoutLimitRule struct{}

const errgroupPackagePath = "golang.org/x/sync/errgroup"

// NewHTTPServerTimeoutRule constructs the rule for HTTP servers that never
// time out reading a request.
func NewHTTPServerTimeoutRule() Rule {
	return httpServerTimeoutRule{}
}

// NewErrgroupWithoutLimitRule constructs the rule for errgroup groups that
// start one goroutine per loop iteration without a limit.
func NewErrgroupWithoutLimitRule() Rule {
	return errgroupWithoutLimitRule{}
}

func (httpServerTimeoutRule) Metadata() Metadata {
	return Metadata{
		ID: "http-server-timeout",
		Summary: "detects HTTP servers without a timeout for reading request headers",
		Documentation: "An http.Server whose ReadHeaderTimeout and ReadTimeout are both zero waits forever for a client to finish sending its headers. A slow or hostile client can hold every connection open that way, a slowloris attack, until the server runs out of file descriptors or memory. The package functions http.ListenAndServe, http.ListenAndServeTLS, http.Serve and http.ServeTLS build such a server and cannot set a timeout. gosec reports the two forms as G112 and G114. The rule reports an http.Server composite literal that sets neither field, a zero http.Server declared or allocated with new whose fields are not set later in the same function, and calls to those package functions.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySafety, CategorySuspicious},
		KnownLimitations: []string{
			"A composite literal that sets ReadHeaderTimeout or ReadTimeout to any non-constant value is accepted; only a missing field or a constant zero or negative value is reported.",
			"A zero server is accepted when the same function assigns its ReadHeaderTimeout or ReadTimeout field; assignments in other functions, and servers copied before the assignment, are not followed.",
			"WriteTimeout and IdleTimeout are not required. A missing IdleTimeout falls back to ReadTimeout, and a streaming handler may need no WriteTimeout.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Bound the time to read request headers",
				Incorrect: "server := &http.Server{Addr: \":8080\", Handler: mux}",
				Correct: "server := &http.Server{Addr: \":8080\", Handler: mux, ReadHeaderTimeout: 5 * time.Second}",
			},
		},
	}
}

func (errgroupWithoutLimitRule) Metadata() Metadata {
	return Metadata{
		ID: "errgroup-without-limit",
		Summary: "detects errgroup groups that start a goroutine per loop iteration without SetLimit",
		Documentation: "errgroup.Group.Go starts a new goroutine for every call unless the group has a limit. Called once per item of a runtime-sized slice, map, channel or other loop, it starts as many goroutines as there are items, so the number of concurrent requests, connections and allocations follows the input size. Call SetLimit on the group before the loop. lifecycle/unbounded-goroutine-fanout reports loops that launch goroutines with the go statement and does not recognize errgroup, so the two rules report different call sites.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySafety, CategoryPerformance},
		KnownLimitations: []string{
			"Only groups declared in the function, as var group errgroup.Group, new(errgroup.Group), an errgroup.Group literal or errgroup.WithContext, are checked; a group received as a parameter or stored in a field may have its limit set elsewhere.",
			"Any SetLimit call on the group in the function counts, whatever its argument and position.",
			"A loop over a constant integer range, a constant string or an array, slice or map literal is treated as bounded; every other loop, including a three-clause for loop, is treated as runtime-sized.",
			"Go and TryGo calls in nested function literals are not attributed to an outer loop.",
			"It is a restriction rule because a loop over a small runtime-sized collection is often fine.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Limit the group",
				Incorrect: "group, ctx := errgroup.WithContext(ctx)\nfor _, id := range ids {\n\tgroup.Go(func() error { return fetch(ctx, id) })\n}\nreturn group.Wait()",
				Correct: "group, ctx := errgroup.WithContext(ctx)\ngroup.SetLimit(8)\nfor _, id := range ids {\n\tgroup.Go(func() error { return fetch(ctx, id) })\n}\nreturn group.Wait()",
			},
		},
	}
}

func (httpServerTimeoutRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, _ := node.(*ast.File)
	if ctx == nil || ctx.Info() == nil || file == nil {
		return nil, fmt.Errorf("http-server-timeout requires a file and type information")
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	type report struct {
		node ast.Node
		message string
	}
	reports := make([]report, 0)
	configuredLater := make(map[ast.Node]bool)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.CompositeLit:
				if namedReceiver(info.TypeOf(value), "net/http", "Server") &&
					!serverLiteralHasTimeout(info, value) {
					reports = append(
						reports,
						report{
							value,
							"http.Server has no ReadHeaderTimeout or ReadTimeout",
						},
					)
				}
			case *ast.CallExpr:
				callee := staticFunctionCallee(info, value)
				if callee == nil ||
					callee.Pkg() == nil ||
					callee.Pkg().Path() != "net/http" {
					return true
				}
				signature, _ := callee.Type().(*types.Signature)
				if signature == nil || signature.Recv() != nil {
					return true
				}
				switch callee.Name() {
				case "ListenAndServe", "ListenAndServeTLS", "Serve", "ServeTLS":
					reports = append(
						reports,
						report{
							value,
							"http." +
								callee.Name() +
								" serves without read timeouts",
						},
					)
				}
			case *ast.FuncDecl, *ast.FuncLit:
				var body *ast.BlockStmt
				if declaration, ok := value.(*ast.FuncDecl); ok {
					body = declaration.Body
				} else {
					body = value.(*ast.FuncLit).Body
				}
				zeros, configured := zeroServers(info, body)
				for _, zero := range zeros {
					reports = append(
						reports,
						report{
							zero,
							"http.Server has no ReadHeaderTimeout or ReadTimeout",
						},
					)
				}
				for _, literal := range configured {
					configuredLater[literal] = true
				}
			}
			return true
		},
	)
	findings := make([]Finding, 0, len(reports))
	for _, item := range reports {
		if configuredLater[item.node] {
			continue
		}
		range_, err := ctx.Range(item.node)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "http-server-timeout",
				Message: item.message,
				Range: range_,
				Help: "build an http.Server with a positive ReadHeaderTimeout and serve with it",
			},
		)
	}
	sortFindingsByRange(findings)
	return findings, nil
}

// serverLiteralHasTimeout reports whether an http.Server literal sets
// ReadHeaderTimeout or ReadTimeout to a value that is not a constant zero or
// negative duration.
func serverLiteralHasTimeout(info *types.Info, literal *ast.CompositeLit) bool {
	for _, element := range literal.Elts {
		pair, _ := element.(*ast.KeyValueExpr)
		if pair == nil {
			// An unkeyed literal must set every field.
			return true
		}
		key, _ := pair.Key.(*ast.Ident)
		if key == nil || (key.Name != "ReadHeaderTimeout" && key.Name != "ReadTimeout") {
			continue
		}
		value := info.Types[pair.Value].Value
		if value == nil || constant.Sign(value) > 0 {
			return true
		}
	}
	return false
}

// zeroServers returns declarations and new calls in the body that create a
// zero http.Server whose read timeouts the body never assigns, and the
// http.Server literals assigned to a variable whose read timeouts the body
// assigns later.
func zeroServers(info *types.Info, body *ast.BlockStmt) ([]ast.Node, []ast.Node) {
	if body == nil {
		return nil, nil
	}
	literals := make(map[types.Object][]ast.Node)
	recordLiteral := func(target ast.Expr, value ast.Expr) {
		expression := ast.Unparen(value)
		if unary, ok := expression.(*ast.UnaryExpr); ok {
			expression = ast.Unparen(unary.X)
		}
		literal, _ := expression.(*ast.CompositeLit)
		if literal == nil || !namedReceiver(info.TypeOf(literal), "net/http", "Server") {
			return
		}
		if object := directObject(info, target); object != nil {
			literals[object] = append(literals[object], literal)
		}
	}
	created := make(map[types.Object]ast.Node)
	assigned := make(map[types.Object]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			switch value := node.(type) {
			case *ast.ValueSpec:
				if len(value.Values) == 0 {
					for _, name := range value.Names {
						object := info.Defs[name]
						if object != nil &&
							namedReceiver(
								object.Type(),
								"net/http",
								"Server",
							) &&
							!pointerType(object.Type()) {
							created[object] = name
						}
					}
					return true
				}
				for index, name := range value.Names {
					if index < len(value.Values) {
						recordLiteral(name, value.Values[index])
					}
					if index < len(value.Values) &&
						newServerCall(info, value.Values[index]) {
						if object := info.Defs[name]; object != nil {
							created[object] = value.Values[index]
						}
					}
				}
			case *ast.AssignStmt:
				for index, target := range value.Lhs {
					if selector, ok := target.(*ast.SelectorExpr);
						ok &&
							(selector.Sel.Name == "ReadHeaderTimeout" ||
								selector.Sel.Name ==
									"ReadTimeout") {
						if object := directObject(info, selector.X);
							object != nil {
							assigned[object] = true
						}
					}
					if len(value.Lhs) == len(value.Rhs) {
						recordLiteral(target, value.Rhs[index])
					}
					if len(value.Lhs) == len(value.Rhs) &&
						newServerCall(info, value.Rhs[index]) {
						if object := directObject(info, target);
							object != nil {
							created[object] = value.Rhs[index]
						}
					}
				}
			}
			return true
		},
	)
	result := make([]ast.Node, 0)
	for object, node := range created {
		if !assigned[object] {
			result = append(result, node)
		}
	}
	configured := make([]ast.Node, 0)
	for object, nodes := range literals {
		if assigned[object] {
			configured = append(configured, nodes...)
		}
	}
	return result, configured
}

func newServerCall(info *types.Info, expression ast.Expr) bool {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 1 {
		return false
	}
	builtin, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if builtin == nil {
		return false
	}
	if _, ok := info.Uses[builtin].(*types.Builtin); !ok || builtin.Name != "new" {
		return false
	}
	return namedReceiver(info.TypeOf(call.Args[0]), "net/http", "Server")
}

func pointerType(type_ types.Type) bool {
	_, pointer := types.Unalias(type_).(*types.Pointer)
	return pointer
}

func staticFunctionCallee(info *types.Info, call *ast.CallExpr) *types.Func {
	switch callee := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		function, _ := info.ObjectOf(callee.Sel).(*types.Func)
		return function
	case *ast.Ident:
		function, _ := info.ObjectOf(callee).(*types.Func)
		return function
	}
	return nil
}

func sortFindingsByRange(findings []Finding) {
	for index := 1; index < len(findings); index++ {
		for current := index;
			current > 0 &&
				findings[current].Range.Start < findings[current - 1].Range.Start;
			current-- {
			findings[current], findings[current - 1] = findings[current -
				1], findings[current]
		}
	}
}

func (errgroupWithoutLimitRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, _ := node.(*ast.File)
	if ctx == nil || ctx.Info() == nil || file == nil {
		return nil, fmt.Errorf(
			"errgroup-without-limit requires a file and type information",
		)
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			var body *ast.BlockStmt
			switch function := node.(type) {
			case *ast.FuncDecl:
				body = function.Body
			case *ast.FuncLit:
				body = function.Body
			}
			if body == nil || failure != nil {
				return failure == nil
			}
			for _, call := range unlimitedGroupLaunches(info, body) {
				range_, err := ctx.Range(call)
				if err != nil {
					failure = err
					return false
				}
				selector := ast.Unparen(call.Fun).(*ast.SelectorExpr)
				findings = append(
					findings,
					Finding{
						MessageKey: "errgroup-without-limit",
						Message: fmt.Sprintf(
							"errgroup.Group.%s starts a goroutine per loop iteration and the group has no limit",
							selector.Sel.Name,
						),
						Range: range_,
						Help: "call SetLimit on the group before the loop",
					},
				)
			}
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// unlimitedGroupLaunches returns Go and TryGo calls inside runtime-sized
// loops of the body on local errgroup groups that the body never limits.
func unlimitedGroupLaunches(info *types.Info, body *ast.BlockStmt) []*ast.CallExpr {
	local := make(map[types.Object]bool)
	limited := make(map[types.Object]bool)
	launches := make([]*ast.CallExpr, 0)
	var loops []ast.Node
	var visit func(node ast.Node) bool
	visit = func(node ast.Node) bool {
		switch value := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ValueSpec:
			for _, name := range value.Names {
				if object := info.Defs[name];
					object != nil && errgroupType(object.Type()) {
					local[object] = true
				}
			}
		case *ast.AssignStmt:
			if value.Tok.String() == ":=" {
				for _, target := range value.Lhs {
					if identifier, ok := target.(*ast.Ident); ok {
						if object := info.Defs[identifier];
							object != nil &&
								errgroupType(object.Type()) {
							local[object] = true
						}
					}
				}
			}
		case *ast.ForStmt, *ast.RangeStmt:
			bounded := false
			if loop, ok := value.(*ast.RangeStmt); ok {
				bounded = staticRangeOperand(info, loop.X)
			}
			if !bounded {
				loops = append(loops, value)
				ast.Inspect(value, visitAfterLoop(visit))
				loops = loops[:len(loops) - 1]
				return false
			}
		case *ast.CallExpr:
			selector, _ := ast.Unparen(value.Fun).(*ast.SelectorExpr)
			if selector == nil {
				return true
			}
			method, _ := info.ObjectOf(selector.Sel).(*types.Func)
			if method == nil ||
				method.Pkg() == nil ||
				method.Pkg().Path() != errgroupPackagePath {
				return true
			}
			object := directObject(info, selector.X)
			switch method.Name() {
			case "SetLimit":
				if object != nil {
					limited[object] = true
				}
			case "Go", "TryGo":
				if object != nil && len(loops) > 0 {
					launches = append(launches, value)
				}
			}
		}
		return true
	}
	ast.Inspect(body, visit)
	result := make([]*ast.CallExpr, 0, len(launches))
	for _, call := range launches {
		object := directObject(info, ast.Unparen(call.Fun).(*ast.SelectorExpr).X)
		if local[object] && !limited[object] {
			result = append(result, call)
		}
	}
	return result
}

// visitAfterLoop adapts visit for the children of a loop node, so the loop
// itself is not visited again.
func visitAfterLoop(visit func(ast.Node) bool) func(ast.Node) bool {
	first := true
	return func(node ast.Node) bool {
		if first {
			first = false
			return true
		}
		return visit(node)
	}
}

func errgroupType(type_ types.Type) bool {
	return namedReceiver(type_, errgroupPackagePath, "Group")
}

// staticRangeOperand reports whether a range operand has a size fixed in
// the source: a constant integer or string, or an array, slice or map
// literal.
func staticRangeOperand(info *types.Info, operand ast.Expr) bool {
	if info.Types[operand].Value != nil {
		return true
	}
	if _, literal := ast.Unparen(operand).(*ast.CompositeLit); literal {
		return true
	}
	_, array := types.Unalias(info.TypeOf(operand)).Underlying().(*types.Array)
	return array
}
