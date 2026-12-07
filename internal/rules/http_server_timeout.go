package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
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
			"A composite literal that sets ReadHeaderTimeout or ReadTimeout to any non-constant value is accepted. A non-zero constant ReadHeaderTimeout decides alone by its sign, so a negative one is reported even with a positive ReadTimeout; otherwise a missing field or a constant zero or negative value is reported.",
			"A zero server, or a literal stored in a variable or field path such as s.srv or an embedded http.Server, is accepted when the same function assigns its ReadHeaderTimeout or ReadTimeout through the same path. A zero server replaced by a whole-value assignment of a non-zero server, or one that has its address taken or is passed as a pointer to a call, is also accepted, and so is a literal passed to a call by address; assignments in other functions, and servers copied before the assignment, are not followed.",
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
		Summary: "detects errgroup groups without SetLimit and WaitGroups that start a goroutine per loop iteration",
		Documentation: "errgroup.Group.Go starts a new goroutine for every call unless the group has a limit. Called once per item of a runtime-sized slice, map, channel or other loop, it starts as many goroutines as there are items, so the number of concurrent requests, connections and allocations follows the input size. Call SetLimit on the group before the loop. sync.WaitGroup.Go, added in Go 1.25, starts a goroutine per call the same way but has no limit at all, so the rule also reports it in such a loop unless the innermost runtime-sized loop takes a permit from a counting semaphore by sending on a channel or calling Acquire. lifecycle/unbounded-goroutine-fanout reports loops that launch goroutines with the go statement and does not recognize errgroup or WaitGroup.Go, so the two rules report different call sites.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySafety, CategoryPerformance},
		KnownLimitations: []string{
			"Only groups declared in the function without a value and not as a pointer, or as new(errgroup.Group), an errgroup.Group literal or its address, or errgroup.WithContext, are checked; a group received as a parameter, copied from a field or returned by a helper may have its limit set elsewhere. A group declared inside the loop is a group per item and is reported only for a deeper loop.",
			"sync.WaitGroup.Go, added in Go 1.25, starts a goroutine per call and has no limit, so a local WaitGroup declared without a value or as a literal, its address or new(sync.WaitGroup) is reported the same way, unless the body of the innermost runtime-sized loop, outside function literals, sends on a channel or calls a function or method named Acquire, the shapes of a counting semaphore; any such send or Acquire counts, whatever the channel or semaphore. Other bounds are still reported: a semaphore that hands out permits by receiving from a pre-filled channel, TryAcquire, and a worker count capped by runtime.GOMAXPROCS or runtime.NumCPU rather than a constant.",
			"Any SetLimit call on the group in the function counts, whatever its argument and position.",
			"A loop over a constant integer range, a constant string or an array, slice or map literal, or a range over an integer capped by a constant, min(limit, n) of integer type with a constant argument directly or through a local defined once from it, as in a fixed worker pool, is treated as bounded; every other loop, including a three-clause for loop, is treated as runtime-sized.",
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

// serverLiteralHasTimeout reports whether an http.Server literal bounds
// header reads: a ReadHeaderTimeout that is not a constant decides alone
// when it is a non-zero constant, by its sign, and otherwise a positive or
// non-constant ReadHeaderTimeout or ReadTimeout is enough.
func serverLiteralHasTimeout(info *types.Info, literal *ast.CompositeLit) bool {
	fields := make(map[string]ast.Expr)
	for _, element := range literal.Elts {
		pair, _ := element.(*ast.KeyValueExpr)
		if pair == nil {
			// An unkeyed literal must set every field.
			return true
		}
		if key, ok := pair.Key.(*ast.Ident); ok {
			fields[key.Name] = pair.Value
		}
	}
	positive := func(expression ast.Expr) bool {
		if expression == nil {
			return false
		}
		value := info.Types[expression].Value
		return value == nil || constant.Sign(value) > 0
	}
	if header := fields["ReadHeaderTimeout"]; header != nil {
		if value := info.Types[header].Value; value != nil && constant.Sign(value) != 0 {
			return constant.Sign(value) > 0
		}
		if positive(header) {
			return true
		}
	}
	return positive(fields["ReadTimeout"])
}

// serverPathKey names an expression rooted at a variable through field
// selections, such as s.srv, by the root object's identity and the field
// names, or returns an empty string.
func serverPathKey(info *types.Info, expression ast.Expr) string {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident:
		object, _ := info.ObjectOf(value).(*types.Var)
		if object == nil {
			return ""
		}
		return fmt.Sprintf("%p", object)
	case *ast.SelectorExpr:
		selection := info.Selections[value]
		if selection == nil || selection.Kind() != types.FieldVal {
			return ""
		}
		prefix := serverPathKey(info, value.X)
		if prefix == "" {
			return ""
		}
		return prefix + promotedPath(selection) + "." + value.Sel.Name
	case *ast.StarExpr:
		return serverPathKey(info, value.X)
	}
	return ""
}

// promotedPath returns the embedded field names a field selection passes
// through, such as ".Server" for a field promoted from an embedded
// http.Server.
func promotedPath(selection *types.Selection) string {
	index := selection.Index()
	if len(index) < 2 {
		return ""
	}
	path := ""
	type_ := selection.Recv()
	for _, position := range index[:len(index) - 1] {
		structure, _ := derefUnderlying(type_).(*types.Struct)
		if structure == nil || position >= structure.NumFields() {
			return ""
		}
		field := structure.Field(position)
		path += "." + field.Name()
		type_ = field.Type()
	}
	return path
}

func derefUnderlying(type_ types.Type) types.Type {
	type_ = types.Unalias(type_)
	if pointer, ok := type_.(*types.Pointer); ok {
		type_ = types.Unalias(pointer.Elem())
	}
	return type_.Underlying()
}

// zeroServers returns declarations and new calls in the body that create a
// zero http.Server whose read timeouts the body never assigns, and the
// http.Server literals stored in a variable or field path whose read
// timeouts the body assigns later.
func zeroServers(info *types.Info, body *ast.BlockStmt) ([]ast.Node, []ast.Node) {
	if body == nil {
		return nil, nil
	}
	literals := make(map[string][]ast.Node)
	var recordLiteral func(key string, value ast.Expr)
	recordLiteral = func(key string, value ast.Expr) {
		if key == "" {
			return
		}
		expression := ast.Unparen(value)
		if unary, ok := expression.(*ast.UnaryExpr); ok && unary.Op == token.AND {
			expression = ast.Unparen(unary.X)
		}
		literal, _ := expression.(*ast.CompositeLit)
		if literal == nil {
			return
		}
		if namedReceiver(info.TypeOf(literal), "net/http", "Server") {
			literals[key] = append(literals[key], literal)
			return
		}
		for _, element := range literal.Elts {
			if pair, ok := element.(*ast.KeyValueExpr); ok {
				if field, ok := pair.Key.(*ast.Ident); ok {
					recordLiteral(key + "." + field.Name, pair.Value)
				}
			}
		}
	}
	created := make(map[string]ast.Node)
	assigned := make(map[string]bool)
	handedOff := make([]ast.Node, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			switch value := node.(type) {
			case *ast.CallExpr:
				// A server passed on as a pointer may be configured there.
				for _, argument := range value.Args {
					if !namedReceiver(
						info.TypeOf(argument),
						"net/http",
						"Server",
					) ||
						!pointerType(info.TypeOf(argument)) {
						continue
					}
					if key := serverPathKey(info, argument); key != "" {
						assigned[key] = true
					}
					expression := ast.Unparen(argument)
					if unary, ok := expression.(*ast.UnaryExpr);
						ok && unary.Op == token.AND {
						if literal, ok := ast.Unparen(
							unary.X,
						).(*ast.CompositeLit);
							ok {
							handedOff = append(handedOff, literal)
						}
					}
				}
			case *ast.UnaryExpr:
				// A server whose address is passed on may be configured there.
				if value.Op == token.AND &&
					namedReceiver(info.TypeOf(value.X), "net/http", "Server") {
					if key := serverPathKey(info, value.X); key != "" {
						assigned[key] = true
					}
				}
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
							created[serverPathKey(info, name)] = name
						}
					}
					return true
				}
				for index, name := range value.Names {
					if index >= len(value.Values) {
						continue
					}
					recordLiteral(
						serverPathKey(info, name),
						value.Values[index],
					)
					if newServerCall(info, value.Values[index]) {
						created[serverPathKey(info, name)] = value.Values[index]
					}
				}
			case *ast.AssignStmt:
				for index, target := range value.Lhs {
					if selector, ok := target.(*ast.SelectorExpr);
						ok &&
							(selector.Sel.Name == "ReadHeaderTimeout" ||
								selector.Sel.Name ==
									"ReadTimeout") {
						if selection := info.Selections[selector];
							selection != nil {
							if key := serverPathKey(info, selector.X);
								key != "" {
								assigned[key +
									promotedPath(
										selection,
									)] = true
							}
						}
					}
					if len(value.Lhs) != len(value.Rhs) {
						continue
					}
					key := serverPathKey(info, target)
					recordLiteral(key, value.Rhs[index])
					switch {
					case key == "":
					case newServerCall(info, value.Rhs[index]):
						created[key] = value.Rhs[index]
					case namedReceiver(
						info.TypeOf(target),
						"net/http",
						"Server",
					) &&
						!zeroServerValue(info, value.Rhs[index]):
						// A whole-value assignment replaces the zero server.
						delete(created, key)
					}
				}
			}
			return true
		},
	)
	result := make([]ast.Node, 0)
	for key, node := range created {
		if key != "" && !assigned[key] {
			result = append(result, node)
		}
	}
	configured := handedOff
	for key, nodes := range literals {
		if assigned[key] {
			configured = append(configured, nodes...)
		}
	}
	return result, configured
}

// zeroServerValue reports whether an expression is a zero http.Server: an
// empty literal, its address, or new(http.Server).
func zeroServerValue(info *types.Info, expression ast.Expr) bool {
	if newServerCall(info, expression) {
		return true
	}
	expression = ast.Unparen(expression)
	if unary, ok := expression.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		expression = ast.Unparen(unary.X)
	}
	literal, ok := expression.(*ast.CompositeLit)
	return ok && len(literal.Elts) == 0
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
				finding := Finding{
					MessageKey: "errgroup-without-limit",
					Message: fmt.Sprintf(
						"errgroup.Group.%s starts a goroutine per loop iteration and the group has no limit",
						selector.Sel.Name,
					),
					Range: range_,
					Help: "call SetLimit on the group before the loop",
				}
				if method, _ := info.ObjectOf(selector.Sel).(*types.Func);
					waitGroupGo(method) {
					finding.Message = "sync.WaitGroup.Go starts a goroutine per loop iteration and nothing limits how many run at once"
					finding.Help = "send on a buffered channel or call Acquire in the loop before Go, or range over min(constant, n) workers, or use an errgroup with SetLimit"
				}
				findings = append(findings, finding)
			}
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// unlimitedGroupLaunches returns the calls inside runtime-sized loops of
// the body that start a goroutine per iteration: Go and TryGo on local
// errgroup groups that the body never limits, and Go on local
// sync.WaitGroups unless the innermost runtime-sized loop takes a permit.
// A call is reported only when such a loop encloses the call but not the
// declaration.
func unlimitedGroupLaunches(info *types.Info, body *ast.BlockStmt) []*ast.CallExpr {
	declaredDepth := make(map[types.Object]int)
	limited := make(map[types.Object]bool)
	type launch struct {
		call *ast.CallExpr
		depth int
	}
	launches := make([]launch, 0)
	capped := cappedCounts(info, body)
	var loops []ast.Node
	declare := func(target ast.Expr, value ast.Expr, hasValue bool) {
		identifier, _ := target.(*ast.Ident)
		if identifier == nil {
			return
		}
		object := info.Defs[identifier]
		if object == nil || !errgroupType(object.Type()) && !waitGroupType(object.Type()) {
			return
		}
		if hasValue && !freshErrgroup(info, value) && !freshWaitGroup(info, value) {
			return
		}
		if !hasValue && pointerType(object.Type()) {
			// A nil pointer declaration is filled in later from elsewhere.
			return
		}
		declaredDepth[object] = len(loops)
	}
	var visit func(node ast.Node) bool
	visit = func(node ast.Node) bool {
		switch value := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ValueSpec:
			for index, name := range value.Names {
				switch {
				case len(value.Values) == 0:
					declare(name, nil, false)
				case len(value.Values) == len(value.Names):
					declare(name, value.Values[index], true)
				case index == 0 && len(value.Values) == 1:
					declare(name, value.Values[0], true)
				}
			}
		case *ast.AssignStmt:
			if value.Tok == token.DEFINE {
				for index, target := range value.Lhs {
					switch {
					case len(value.Rhs) == len(value.Lhs):
						declare(target, value.Rhs[index], true)
					case index == 0 && len(value.Rhs) == 1:
						declare(target, value.Rhs[0], true)
					}
				}
			}
		case *ast.ForStmt, *ast.RangeStmt:
			bounded := false
			if loop, ok := value.(*ast.RangeStmt); ok {
				bounded = staticRangeOperand(info, loop.X) ||
					cappedCount(info, loop.X, capped)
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
			object := directObject(info, selector.X)
			if waitGroupGo(method) {
				// A WaitGroup has no limit; a permit taken in the innermost
				// runtime-sized loop, a channel send or an Acquire call,
				// bounds it instead.
				if object != nil &&
					len(loops) > 0 &&
					!loopTakesPermit(info, loops[len(loops) - 1]) {
					launches = append(
						launches,
						launch{call: value, depth: len(loops)},
					)
				}
				return true
			}
			if method == nil ||
				method.Pkg() == nil ||
				method.Pkg().Path() != errgroupPackagePath {
				return true
			}
			switch method.Name() {
			case "SetLimit":
				if object != nil {
					limited[object] = true
				}
			case "Go", "TryGo":
				if object != nil && len(loops) > 0 {
					launches = append(
						launches,
						launch{call: value, depth: len(loops)},
					)
				}
			}
		}
		return true
	}
	ast.Inspect(body, visit)
	result := make([]*ast.CallExpr, 0, len(launches))
	for _, item := range launches {
		object := directObject(info, ast.Unparen(item.call.Fun).(*ast.SelectorExpr).X)
		depth, local := declaredDepth[object]
		if local && !limited[object] && item.depth > depth {
			result = append(result, item.call)
		}
	}
	return result
}

// cappedCounts returns the local variables in body defined once by :=
// from a min call with a constant argument, such as
// workers := min(maxWorkers, len(items)), and never assigned again.
func cappedCounts(info *types.Info, body *ast.BlockStmt) map[types.Object]bool {
	defined := make(map[types.Object]bool)
	changed := make(map[types.Object]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for index, target := range node.Lhs {
					identifier, ok := target.(*ast.Ident)
					if !ok {
						continue
					}
					if object := info.Defs[identifier]; object != nil {
						if len(node.Rhs) == len(node.Lhs) &&
							cappedCount(info, node.Rhs[index], nil) {
							defined[object] = true
						}
						continue
					}
					changed[info.Uses[identifier]] = true
				}
			case *ast.RangeStmt:
				if node.Tok == token.ASSIGN {
					for _, target := range []ast.Expr{node.Key, node.Value} {
						if identifier, ok := target.(*ast.Ident); ok {
							changed[info.Uses[identifier]] = true
						}
					}
				}
			case *ast.IncDecStmt:
				if identifier, ok := node.X.(*ast.Ident); ok {
					changed[info.Uses[identifier]] = true
				}
			case *ast.UnaryExpr:
				if identifier, ok := node.X.(*ast.Ident);
					ok && node.Op == token.AND {
					changed[info.Uses[identifier]] = true
				}
			}
			return true
		},
	)
	for object := range changed {
		delete(defined, object)
	}
	return defined
}

// cappedCount reports whether a range operand is an integer bounded by a
// constant: a call of the builtin min with a constant argument, or a local
// variable in capped.
func cappedCount(info *types.Info, operand ast.Expr, capped map[types.Object]bool) bool {
	operand = ast.Unparen(operand)
	type_ := info.TypeOf(operand)
	if type_ == nil {
		return false
	}
	basic, ok := type_.Underlying().(*types.Basic)
	if !ok || basic.Info() & types.IsInteger == 0 {
		return false
	}
	if identifier, ok := operand.(*ast.Ident); ok {
		return capped[info.Uses[identifier]]
	}
	call, ok := operand.(*ast.CallExpr)
	if !ok {
		return false
	}
	function, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok || function.Name != "min" {
		return false
	}
	if _, builtin := info.Uses[function].(*types.Builtin); !builtin {
		return false
	}
	for _, argument := range call.Args {
		if info.Types[argument].Value != nil {
			return true
		}
	}
	return false
}

// waitGroupType reports whether type_ is sync.WaitGroup or a pointer to it.
func waitGroupType(type_ types.Type) bool {
	return namedReceiver(type_, "sync", "WaitGroup")
}

// waitGroupGo reports whether method is sync.WaitGroup.Go, added in Go
// 1.25.
func waitGroupGo(method *types.Func) bool {
	if method == nil || method.Name() != "Go" {
		return false
	}
	receiver := method.Signature().Recv()
	return receiver != nil && waitGroupType(receiver.Type())
}

// freshWaitGroup reports whether a value creates a new WaitGroup: a
// sync.WaitGroup literal or its address, or new(sync.WaitGroup).
func freshWaitGroup(info *types.Info, value ast.Expr) bool {
	expression := ast.Unparen(value)
	if unary, ok := expression.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		expression = ast.Unparen(unary.X)
	}
	switch fresh := expression.(type) {
	case *ast.CompositeLit:
		return waitGroupType(info.TypeOf(fresh))
	case *ast.CallExpr:
		builtin, ok := ast.Unparen(fresh.Fun).(*ast.Ident)
		if !ok || builtin.Name != "new" || len(fresh.Args) != 1 {
			return false
		}
		_, isBuiltin := info.Uses[builtin].(*types.Builtin)
		return isBuiltin && waitGroupType(info.TypeOf(fresh.Args[0]))
	}
	return false
}

// loopTakesPermit reports whether the body of loop, outside function
// literals, sends on a channel or calls a function or method named
// Acquire, the shapes of a counting semaphore that bounds the goroutines
// the loop starts.
func loopTakesPermit(info *types.Info, loop ast.Node) bool {
	var body *ast.BlockStmt
	switch loop := loop.(type) {
	case *ast.ForStmt:
		body = loop.Body
	case *ast.RangeStmt:
		body = loop.Body
	}
	permit := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.SendStmt:
				permit = true
			case *ast.CallExpr:
				if selector, ok := ast.Unparen(node.Fun).(*ast.SelectorExpr);
					ok && selector.Sel.Name == "Acquire" {
					_, method := info.Uses[selector.Sel].(*types.Func)
					permit = permit || method
				}
			}
			return !permit
		},
	)
	return permit
}

// freshErrgroup reports whether a value creates a new group:
// new(errgroup.Group), an errgroup.Group literal or its address, or
// errgroup.WithContext.
func freshErrgroup(info *types.Info, value ast.Expr) bool {
	expression := ast.Unparen(value)
	if unary, ok := expression.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		expression = ast.Unparen(unary.X)
	}
	switch fresh := expression.(type) {
	case *ast.CompositeLit:
		return errgroupType(info.TypeOf(fresh))
	case *ast.CallExpr:
		if builtin, ok := ast.Unparen(fresh.Fun).(*ast.Ident);
			ok && builtin.Name == "new" && len(fresh.Args) == 1 {
			if _, isBuiltin := info.Uses[builtin].(*types.Builtin); isBuiltin {
				return errgroupType(info.TypeOf(fresh.Args[0]))
			}
		}
		function := staticFunctionCallee(info, fresh)
		return function != nil &&
			function.Pkg() != nil &&
			function.Pkg().Path() == errgroupPackagePath &&
			function.Name() == "WithContext"
	}
	return false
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
