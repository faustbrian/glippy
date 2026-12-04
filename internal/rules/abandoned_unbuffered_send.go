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
			"Only a local channel made with make(chan T) or a constant zero size, sent on with a plain send statement inside a function literal started by a go statement in the same function, is checked.",
			"The parent must use the channel only for receives in select statements that have a default or another communication case whose body returns or panics, so the parent can leave without receiving; any other use, such as a plain receive, a range, a close, passing the channel on, or storing it, means the receive may be guaranteed and suppresses the report.",
			"A send inside a select, or after the literal passes the channel elsewhere, is not reported.",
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
				Related: []Related{
					{Range: sendRange, Message: "goroutine sends here"},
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
	// escapeReceives counts receives in select cases that have another
	// non-default case.
	escapeReceives map[types.Object]int
	// otherUses records any other use of the channel.
	otherUses map[types.Object]bool
	// allowed holds identifiers already classified as a make target, a
	// launched send, or an escape receive.
	allowed map[*ast.Ident]bool
}

func (a *unbufferedSendAnalysis) collect(body *ast.BlockStmt) {
	launched := make(map[*ast.FuncLit]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.GoStmt:
				if literal, ok := ast.Unparen(value.Call.Fun).(*ast.FuncLit); ok {
					launched[literal] = true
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
	// Sends in launched literals, outside any select.
	for literal := range launched {
		ast.Inspect(
			literal.Body,
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.SelectStmt:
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
	// Receives in select cases of the parent, outside function literals.
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, ok := node.(*ast.FuncLit); ok {
				return false
			}
			statement, ok := node.(*ast.SelectStmt)
			if !ok || len(statement.Body.List) < 2 {
				return true
			}
			for _, clause := range statement.Body.List {
				communication, _ := clause.(*ast.CommClause)
				if communication == nil || communication.Comm == nil {
					continue
				}
				object, identifier := a.receivedChannel(communication.Comm)
				if object == nil || !a.hasOtherCase(statement, object) {
					continue
				}
				a.escapeReceives[object]++
				a.allowed[identifier] = true
			}
			return true
		},
	)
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

// hasOtherCase reports whether the select has a default or a communication
// case that does not receive from the channel and whose body returns or
// panics, through which the parent leaves without receiving.
func (a *unbufferedSendAnalysis) hasOtherCase(statement *ast.SelectStmt, object types.Object) bool {
	for _, clause := range statement.Body.List {
		communication, _ := clause.(*ast.CommClause)
		if communication == nil || !clauseLeavesFunction(communication.Body) {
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
