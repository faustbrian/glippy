package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type staticWorkerPoolRule struct{}

// NewStaticWorkerPoolRule constructs the restriction rule for counting
// loops that start a fixed number of goroutines pulling work from a shared
// channel.
func NewStaticWorkerPoolRule() Rule {
	return staticWorkerPoolRule{}
}

func (staticWorkerPoolRule) Metadata() Metadata {
	return Metadata{
		ID: "static-worker-pool",
		Summary: "detects fixed pools of worker goroutines that pull from a shared channel",
		Documentation: "A static worker pool starts a fixed number of goroutines up front, each looping over a shared jobs channel, then feeds the channel and closes it. The pool size, the jobs channel, the close, and the wait for the workers all have to be kept consistent by hand, and an early return that skips the close or the drain leaks every worker. Starting one goroutine per item under a bound expresses the same limit with less code: errgroup.Group with SetLimit, or a semaphore such as golang.org/x/sync/semaphore, blocks the spawn when the limit is reached and returns the first error. This restriction rule is enabled only by exact rule ID because fixed pools are a valid design that the Go team's own pipeline examples use; it enforces a project policy that prefers bounded spawn-per-item.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt, NodeRangeStmt},
		Categories: []Category{CategoryMaintainability, CategoryStyle},
		KnownLimitations: []string{
			"Only counting loops are checked: a range over an integer, or a for loop whose condition compares an integer variable that its post statement increments or decrements. Go statements directly in the loop body count, not those in nested loops or function literals; pools started through sync.WaitGroup.Go or errgroup.Group.Go are not reported.",
			"A started goroutine is a worker when it is a function literal that reads a channel declared outside the loop, or a function literal or function declared in the same package that reads such a channel passed to it as an argument. Reading means ranging over the channel, or receiving from it inside a loop and using the value. Workers started as methods, through function values, or through helpers of other packages are not followed. A goroutine that receives once, such as from a start barrier, or that only waits on a channel, as in case <-stop:, is not a pool worker.",
			"No fix is offered because replacing a pool with errgroup.Group changes how errors, cancellation, and results flow.",
		},
		Examples: []Example{
			{
				Title: "Bound a spawn per item instead of a fixed pool",
				Incorrect: "jobs := make(chan job)\nfor range workers {\n\tgo func() {\n\t\tfor j := range jobs {\n\t\t\tprocess(j)\n\t\t}\n\t}()\n}",
				Correct: "var group errgroup.Group\ngroup.SetLimit(workers)\nfor _, j := range items {\n\tgroup.Go(func() error { return process(j) })\n}\nerr := group.Wait()",
			},
		},
	}
}

func (staticWorkerPoolRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("static-worker-pool requires type information")
	}
	var body *ast.BlockStmt
	switch loop := node.(type) {
	case *ast.RangeStmt:
		if !integerType(ctx.Info().TypeOf(loop.X)) {
			return nil, nil
		}
		body = loop.Body
	case *ast.ForStmt:
		if !countingLoop(ctx.Info(), loop) {
			return nil, nil
		}
		body = loop.Body
	default:
		return nil, fmt.Errorf("static-worker-pool requires a loop")
	}
	outside := func(object types.Object) bool {
		return object != nil && (object.Pos() < node.Pos() || object.Pos() >= node.End())
	}
	findings := make([]Finding, 0)
	for _, statement := range loopGoStatements(body) {
		channel := workerChannel(ctx, statement.Call, outside)
		if channel == "" {
			continue
		}
		range_, err := ctx.PositionRange(statement.Go, statement.Call.Fun.End())
		if err != nil {
			return nil, err
		}
		if literal, ok := ast.Unparen(statement.Call.Fun).(*ast.FuncLit); ok {
			range_, err = ctx.PositionRange(statement.Go, literal.Type.End())
			if err != nil {
				return nil, err
			}
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "static-worker-pool",
				Message: fmt.Sprintf(
					"loop starts a fixed pool of workers that pull from %s",
					channel,
				),
				Range: range_,
				Help: "start one goroutine per item under a bound instead, with errgroup.Group and SetLimit or a semaphore",
			},
		)
	}
	return findings, nil
}

func integerType(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	basic, _ := type_.Underlying().(*types.Basic)
	return basic != nil && basic.Info() & types.IsInteger != 0
}

// countingLoop reports whether the for loop compares an integer variable in
// its condition and increments or decrements that variable in its post
// statement.
func countingLoop(info *types.Info, loop *ast.ForStmt) bool {
	condition, _ := ast.Unparen(loop.Cond).(*ast.BinaryExpr)
	if condition == nil {
		return false
	}
	switch condition.Op {
	case token.LSS, token.LEQ, token.GTR, token.GEQ, token.NEQ:
	default:
		return false
	}
	var counter types.Object
	switch post := loop.Post.(type) {
	case *ast.IncDecStmt:
		if identifier, ok := ast.Unparen(post.X).(*ast.Ident); ok {
			counter = info.ObjectOf(identifier)
		}
	case *ast.AssignStmt:
		if (post.Tok == token.ADD_ASSIGN || post.Tok == token.SUB_ASSIGN) &&
			len(post.Lhs) == 1 {
			if identifier, ok := ast.Unparen(post.Lhs[0]).(*ast.Ident); ok {
				counter = info.ObjectOf(identifier)
			}
		}
	}
	if counter == nil || !integerType(counter.Type()) {
		return false
	}
	for _, side := range []ast.Expr{condition.X, condition.Y} {
		if identifier, ok := ast.Unparen(side).(*ast.Ident);
			ok && info.ObjectOf(identifier) == counter {
			return true
		}
	}
	return false
}

// loopGoStatements returns the go statements in the loop body outside
// nested loops and function literals.
func loopGoStatements(body *ast.BlockStmt) []*ast.GoStmt {
	var statements []*ast.GoStmt
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit, *ast.ForStmt, *ast.RangeStmt:
				return false
			case *ast.GoStmt:
				statements = append(statements, value)
				return false
			}
			return true
		},
	)
	return statements
}

// workerChannel returns the source text of the shared channel that the
// started goroutine repeatedly takes values from, or an empty string. A
// function literal may read a channel declared outside the loop directly; a
// function literal or same-package function may also read one passed to it
// as an argument.
func workerChannel(ctx *TypesContext, call *ast.CallExpr, outside func(types.Object) bool) string {
	info := ctx.Info()
	var body *ast.BlockStmt
	var parameters *types.Tuple
	if literal, ok := ast.Unparen(call.Fun).(*ast.FuncLit); ok {
		var found string
		repeatedReceives(
			info,
			literal.Body,
			func(channel ast.Expr) bool {
				if outside(channelRoot(info, channel)) {
					found = types.ExprString(channel)
					return true
				}
				return false
			},
		)
		if found != "" {
			return found
		}
		signature, _ := info.TypeOf(literal).(*types.Signature)
		if signature == nil {
			return ""
		}
		body, parameters = literal.Body, signature.Params()
	} else {
		function := staticGoroutineCallee(info, call.Fun)
		if function == nil {
			return ""
		}
		signature, _ := function.Type().(*types.Signature)
		if signature == nil || signature.Recv() != nil {
			return ""
		}
		declaration := packageFunctionDeclaration(ctx, function.Origin())
		if declaration == nil || declaration.Body == nil {
			return ""
		}
		declared, _ := info.Defs[declaration.Name].(*types.Func)
		if declared == nil {
			return ""
		}
		body, parameters = declaration.Body, declared.Type().(*types.Signature).Params()
	}
	for index, argument := range call.Args {
		if index >= parameters.Len() ||
			!receivableChannel(info.TypeOf(argument)) ||
			!outside(channelRoot(info, argument)) {
			continue
		}
		parameter := parameters.At(index)
		if repeatedReceives(
			info,
			body,
			func(channel ast.Expr) bool {
				identifier, ok := ast.Unparen(channel).(*ast.Ident)
				return ok && info.ObjectOf(identifier) == parameter
			},
		) {
			return types.ExprString(argument)
		}
	}
	return ""
}

// repeatedReceives reports whether the body takes values from a matching
// channel repeatedly, outside nested function literals: a range over it, or
// a receive inside a loop whose value is used. A
// bare receive such as <-stop, or case <-stop: in a select, only waits for
// a signal and does not count.
func repeatedReceives(info *types.Info, body *ast.BlockStmt, matches func(ast.Expr) bool) bool {
	found := false
	signals := make(map[ast.Expr]bool)
	var visit func(node ast.Node, inLoop bool) bool
	visit = func(node ast.Node, inLoop bool) bool {
		ast.Inspect(
			node,
			func(child ast.Node) bool {
				if found {
					return false
				}
				switch value := child.(type) {
				case *ast.FuncLit:
					return false
				case *ast.ExprStmt:
					signals[ast.Unparen(value.X)] = true
				case *ast.RangeStmt:
					if receivableChannel(info.TypeOf(value.X)) &&
						matches(value.X) {
						found = true
						return false
					}
					visit(value.X, inLoop)
					visit(value.Body, true)
					return false
				case *ast.ForStmt:
					if value.Init != nil {
						visit(value.Init, inLoop)
					}
					for _, part := range []ast.Node{value.Cond, value.Post} {
						if part != nil {
							visit(part, true)
						}
					}
					visit(value.Body, true)
					return false
				case *ast.UnaryExpr:
					if inLoop &&
						value.Op == token.ARROW &&
						!signals[value] &&
						receivableChannel(info.TypeOf(value.X)) &&
						matches(value.X) {
						found = true
						return false
					}
				}
				return true
			},
		)
		return found
	}
	return visit(body, false)
}

func receivableChannel(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	channel, _ := type_.Underlying().(*types.Chan)
	return channel != nil && channel.Dir() != types.SendOnly
}

// channelRoot returns the variable at the root of a channel expression such
// as jobs, p.jobs, or (jobs).
func channelRoot(info *types.Info, expression ast.Expr) types.Object {
	for {
		switch value := ast.Unparen(expression).(type) {
		case *ast.Ident:
			variable, _ := info.ObjectOf(value).(*types.Var)
			if variable == nil {
				return nil
			}
			return variable
		case *ast.SelectorExpr:
			if info.Selections[value] == nil {
				variable, _ := info.ObjectOf(value.Sel).(*types.Var)
				if variable == nil {
					return nil
				}
				return variable
			}
			expression = value.X
		default:
			return nil
		}
	}
}
