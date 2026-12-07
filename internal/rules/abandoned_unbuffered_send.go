package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"sort"
)

type abandonedUnbufferedSendRule struct{}

// NewAbandonedUnbufferedSendRule constructs the rule for goroutines that
// send on an unbuffered channel the parent may stop receiving from.
func NewAbandonedUnbufferedSendRule() Rule {
	return abandonedUnbufferedSendRule{}
}

func (abandonedUnbufferedSendRule) Metadata() Metadata {
	return Metadata{
		ID: "abandoned-unbuffered-send",
		Summary: "detects goroutines that send on an unbuffered channel the parent may abandon",
		Documentation: "A goroutine that delivers its result on an unbuffered channel blocks until someone receives. When the parent receives only inside a select that can take another case, such as ctx.Done() or a timeout, and then returns, nobody ever receives: the goroutine blocks forever and leaks, together with everything it references. Give the channel a buffer of one, so the send always completes, or make the goroutine's send select on the same cancellation.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a local channel made with make(chan T) or a constant zero size, sent on with a plain send statement directly inside a function literal started by a go statement of the same function, is checked; sends in selects or in closures nested in the goroutine are not.",
			"The parent must use the channel only for receives in select cases, and every such select must have a default or another communication case through which the parent leaves without receiving: a case that returns or panics, or, when the select is not inside a loop of the function and the function has no goto, any case. Any other use, such as a plain receive, a range, a close, passing the channel on, storing it, or capturing it in another closure, means the receive may be guaranteed and suppresses the report.",
			"No fix is offered because a buffer size or a cancellable send is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Buffer the result channel",
				Incorrect: "result := make(chan int)\ngo func() { result <- compute() }()\nselect {\ncase value := <-result:\n\treturn value, nil\ncase <-ctx.Done():\n\treturn 0, ctx.Err()\n}",
				Correct: "result := make(chan int, 1)\ngo func() { result <- compute() }()\nselect {\ncase value := <-result:\n\treturn value, nil\ncase <-ctx.Done():\n\treturn 0, ctx.Err()\n}",
			},
		},
	}
}

func (abandonedUnbufferedSendRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("abandoned-unbuffered-send requires type information")
	}
	var body *ast.BlockStmt
	switch function := node.(type) {
	case *ast.FuncDecl:
		body = function.Body
	case *ast.FuncLit:
		body = function.Body
	default:
		return nil, fmt.Errorf(
			"abandoned-unbuffered-send requires a function declaration or literal",
		)
	}
	if body == nil {
		return nil, nil
	}
	analysis := unbufferedSendAnalysis{
		info: ctx.Info(),
		makes: make(map[types.Object]*ast.CallExpr),
		sends: make(map[types.Object][]*ast.SendStmt),
		escapeReceives: make(map[types.Object]int),
		otherUses: make(map[types.Object]bool),
		allowed: make(map[*ast.Ident]bool),
	}
	analysis.collect(body)
	findings := make([]Finding, 0)
	for object, call := range analysis.makes {
		sends := analysis.sends[object]
		if len(sends) == 0 ||
			analysis.escapeReceives[object] == 0 ||
			analysis.otherUses[object] {
			continue
		}
		range_, err := ctx.Range(call)
		if err != nil {
			return nil, err
		}
		sendRange, err := ctx.Range(sends[0])
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "abandoned-unbuffered-send",
				Message: fmt.Sprintf(
					"unbuffered channel %s: the goroutine's send blocks forever if the select takes another case",
					object.Name(),
				),
				Range: range_,
				Label: "unbuffered channel made here",
				Related: []Related{
					{
						Range: sendRange,
						Message: "goroutine sends here",
						Label: "goroutine sends here",
					},
				},
				Help: "give the channel a buffer of one, or make the goroutine's send select on the same cancellation",
			},
		)
	}
	sort.Slice(
		findings,
		func(left, right int) bool {
			return findings[left].Range.Start < findings[right].Range.Start
		},
	)
	return findings, nil
}

type unbufferedSendAnalysis struct {
	info *types.Info
	// makes maps a local channel to its unbuffered make call.
	makes map[types.Object]*ast.CallExpr
	// sends holds plain sends on the channel inside launched literals.
	sends map[types.Object][]*ast.SendStmt
	// escapeReceives counts receives of the channel in select cases of the
	// parent whose select has an escape case, as hasEscapeCase defines it.
	escapeReceives map[types.Object]int
	// otherUses records any other use of the channel.
	otherUses map[types.Object]bool
	// allowed holds identifiers already classified as a make target, a
	// launched send, or an escape receive.
	allowed map[*ast.Ident]bool
}

func (a *unbufferedSendAnalysis) collect(body *ast.BlockStmt) {
	// Go statements and makes of this function, in source order, outside
	// nested function literals, which are functions of their own.
	var launched []*ast.FuncLit
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.GoStmt:
				if literal, ok := ast.Unparen(value.Call.Fun).(*ast.FuncLit); ok {
					launched = append(launched, literal)
				}
			case *ast.AssignStmt:
				if value.Tok == token.DEFINE && len(value.Lhs) == len(value.Rhs) {
					for index, left := range value.Lhs {
						a.recordMake(left, value.Rhs[index])
					}
				}
			case *ast.ValueSpec:
				if len(value.Names) == len(value.Values) {
					for index, name := range value.Names {
						a.recordMake(name, value.Values[index])
					}
				}
			}
			return true
		},
	)
	if len(a.makes) == 0 {
		return
	}
	// Plain sends in the launched literals' own bodies, outside any select
	// and nested function literal.
	for _, literal := range launched {
		ast.Inspect(
			literal.Body,
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.SelectStmt, *ast.FuncLit:
					return false
				case *ast.SendStmt:
					if object := a.channel(value.Chan); object != nil {
						a.sends[object] = append(a.sends[object], value)
						a.allowed[ast.Unparen(value.Chan).(*ast.Ident)] = true
					}
				}
				return true
			},
		)
	}
	// Receives in select cases of the parent, outside function literals. A
	// goto anywhere in the function can jump back over a select, so it puts
	// every select in a loop.
	hasGoto := functionHasGoto(body)
	var loops []ast.Node
	var visit func(ast.Node) bool
	visit = func(node ast.Node) bool {
		switch value := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ForStmt, *ast.RangeStmt:
			loops = append(loops, value)
			ast.Inspect(sendLoopBody(value), visit)
			loops = loops[:len(loops) - 1]
			return false
		case *ast.SelectStmt:
			if len(value.Body.List) >= 2 {
				for _, clause := range value.Body.List {
					communication, _ := clause.(*ast.CommClause)
					if communication == nil || communication.Comm == nil {
						continue
					}
					object, identifier := a.receivedChannel(communication.Comm)
					if object == nil ||
						!a.hasEscapeCase(
							value,
							object,
							hasGoto || len(loops) != 0,
						) {
						continue
					}
					a.escapeReceives[object]++
					a.allowed[identifier] = true
				}
			}
		}
		return true
	}
	ast.Inspect(body, visit)
	// Any other use of the channel, anywhere in the function, suppresses it.
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			identifier, ok := node.(*ast.Ident)
			if !ok || a.allowed[identifier] {
				return true
			}
			if object := a.info.Uses[identifier]; object != nil {
				if _, tracked := a.makes[object]; tracked {
					a.otherUses[object] = true
				}
			}
			return true
		},
	)
	for object, sends := range a.sends {
		sort.Slice(
			sends,
			func(left, right int) bool {
				return sends[left].Pos() < sends[right].Pos()
			},
		)
		a.sends[object] = sends
	}
}

func sendLoopBody(loop ast.Node) *ast.BlockStmt {
	switch value := loop.(type) {
	case *ast.ForStmt:
		return value.Body
	case *ast.RangeStmt:
		return value.Body
	default:
		return nil
	}
}

// recordMake records a local channel defined from an unbuffered make call.
func (a *unbufferedSendAnalysis) recordMake(name ast.Expr, value ast.Expr) {
	identifier, _ := name.(*ast.Ident)
	call, _ := ast.Unparen(value).(*ast.CallExpr)
	if identifier == nil || call == nil || !exactBuiltinMakeChannel(a.info, call) {
		return
	}
	if len(call.Args) > 1 {
		size := a.info.Types[call.Args[1]].Value
		if size == nil || size.Kind() != constant.Int || constant.Sign(size) != 0 {
			return
		}
	}
	object := a.info.Defs[identifier]
	if object == nil {
		return
	}
	a.makes[object] = call
	a.allowed[identifier] = true
}

// channel returns the tracked channel a plain identifier names.
func (a *unbufferedSendAnalysis) channel(expression ast.Expr) types.Object {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if identifier == nil {
		return nil
	}
	object := a.info.Uses[identifier]
	if _, tracked := a.makes[object]; !tracked {
		return nil
	}
	return object
}

// receivedChannel returns the tracked channel a select communication
// receives from, as <-ch, v := <-ch, or v, ok = <-ch.
func (a *unbufferedSendAnalysis) receivedChannel(statement ast.Stmt) (types.Object, *ast.Ident) {
	var expression ast.Expr
	switch value := statement.(type) {
	case *ast.ExprStmt:
		expression = value.X
	case *ast.AssignStmt:
		if len(value.Rhs) == 1 {
			expression = value.Rhs[0]
		}
	}
	receive, _ := ast.Unparen(expression).(*ast.UnaryExpr)
	if receive == nil || receive.Op != token.ARROW {
		return nil, nil
	}
	object := a.channel(receive.X)
	if object == nil {
		return nil, nil
	}
	return object, ast.Unparen(receive.X).(*ast.Ident)
}

// hasEscapeCase reports whether the select has a default or a communication
// case that does not receive from the channel through which the parent
// leaves without receiving: a case body that returns or panics, or, when the
// select is not inside a loop of this function, any case body. A function
// with a goto counts as a loop.
func (a *unbufferedSendAnalysis) hasEscapeCase(
	statement *ast.SelectStmt,
	object types.Object,
	inLoop bool,
) bool {
	for _, clause := range statement.Body.List {
		communication, _ := clause.(*ast.CommClause)
		if communication == nil {
			continue
		}
		leaves := clauseLeavesFunction(communication.Body) || !inLoop
		if !leaves {
			continue
		}
		if communication.Comm == nil {
			return true
		}
		if received, _ := a.receivedChannel(communication.Comm); received != object {
			return true
		}
	}
	return false
}

// functionHasGoto reports whether the body has a goto outside nested
// function literals, whose labels are their own.
func functionHasGoto(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.BranchStmt:
				if value.Tok == token.GOTO {
					found = true
				}
			}
			return !found
		},
	)
	return found
}

// clauseLeavesFunction reports whether a case body ends with a return or a
// panic call.
func clauseLeavesFunction(body []ast.Stmt) bool {
	if len(body) == 0 {
		return false
	}
	switch last := body[len(body) - 1].(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.ExprStmt:
		call, _ := ast.Unparen(last.X).(*ast.CallExpr)
		if call == nil {
			return false
		}
		identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
		return identifier != nil && identifier.Name == "panic"
	default:
		return false
	}
}
