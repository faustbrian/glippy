package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"slices"
	"strings"
)

// goQueueModule is the module path of go-queue without its major version,
// whose deliveries a handler or a manual consumer can settle with Ack, Nack
// and NackFailure.
const goQueueModule = "github.com/faustbrian/go-queue"

// inGoQueue reports whether a package belongs to go-queue at any major
// version, and not to a module whose path merely starts the same way, such
// as go-queue-control-plane.
func inGoQueue(path string) bool {
	return path == goQueueModule || strings.HasPrefix(path, goQueueModule + "/")
}

type unconditionalMessageAckRule struct{}

// NewUnconditionalMessageAckRule constructs the rule for go-queue
// deliveries settled on every path: by a deferred call, or inside a run
// function whose result the queue already settles from.
func NewUnconditionalMessageAckRule() Rule {
	return unconditionalMessageAckRule{}
}

func (unconditionalMessageAckRule) Metadata() Metadata {
	return Metadata{
		ID: "unconditional-message-ack",
		Summary: "detects go-queue deliveries settled by a deferred call or inside a run function the queue settles",
		Documentation: "go-queue settles a delivery from its run function's result: Ack when it returns nil, and NackFailure or Nack, which retry or dead-letter it, when it returns an error. A run function registered with WithRunFunc that calls Ack, Nack or NackFailure itself settles first, and backends such as valkeystream settle a delivery only once, so a failure returned afterwards is acknowledged and lost. A consumer that takes deliveries with Worker.Request settles them itself, and a deferred Ack there runs on the failure paths too. Return the outcome from a run function and let the queue settle it; in a manual consumer, Ack only after the work succeeded and Nack or NackFailure otherwise.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeDeferStmt, NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Settlement calls are the Ack, Nack and NackFailure methods declared in go-queue's core and job packages, called through core.Acknowledger, core.FailureAcknowledger or *job.Message; wrappers and other queue libraries are not recognized. go-rabbitmq-queues and go-kafka settle from the handler's result and give the handler no settlement call.",
			"A deferred call is reported when it settles directly, or when the function literal it calls settles in a top-level statement of its body, as an expression statement, an assigned or returned value, or an if statement's init or condition, before any statement that can return. A literal that chooses Ack or NackFailure from the outcome, such as one that returns after NackFailure when err is set and acknowledges otherwise, is not reported. Any unconditional settlement, including a deferred Nack, is reported, because it runs on every path.",
			"A run function is the argument of a WithRunFunc option from a go-queue package. A function literal argument is checked in its own body, and a function or method of the current package that the argument names is checked one hop deep; settlements in nested function literals and further calls are not followed.",
			"The rule is opt-in because a run function may settle on purpose, for example to dead-letter a malformed delivery before the queue retries it.",
			"Test files are not checked, because tests settle deliveries by hand to drive a backend.",
			"No fix is offered.",
		},
		Examples: []Example{
			{
				Title: "Let the queue settle from the result",
				Incorrect: "valkeystream.WithRunFunc(func(ctx context.Context, task core.TaskMessage) error {\n\tdefer task.(*job.Message).Ack()\n\treturn handle(ctx, task)\n})",
				Correct: "valkeystream.WithRunFunc(func(ctx context.Context, task core.TaskMessage) error {\n\treturn handle(ctx, task)\n})",
			},
		},
	}
}

func (rule unconditionalMessageAckRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	deferStatement, isDefer := node.(*ast.DeferStmt)
	call, isCall := node.(*ast.CallExpr)
	if ctx == nil || ctx.Info() == nil || !isDefer && !isCall {
		return nil, fmt.Errorf(
			"unconditional-message-ack requires a defer statement or call and type information",
		)
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	if isDefer {
		settlement := deferredSettlement(info, deferStatement.Call)
		if settlement == nil {
			return nil, nil
		}
		return settlementFinding(
			ctx,
			deferStatement,
			fmt.Sprintf(
				"this deferred %s settles the go-queue delivery on every path, including failures",
				settlementName(info, settlement),
			),
			"settle after the outcome is known: Ack on success, Nack or NackFailure on failure",
		)
	}
	if !isGoQueueRunFuncOption(info, call) || len(call.Args) != 1 {
		return nil, nil
	}
	argument := ast.Unparen(call.Args[0])
	if literal, ok := argument.(*ast.FuncLit); ok {
		// A deferred settlement is the defer statement's finding.
		settlement := firstUndeferredSettlement(info, literal.Body)
		if settlement == nil {
			return nil, nil
		}
		return settlementFinding(
			ctx,
			settlement,
			fmt.Sprintf(
				"this run function calls %s, but the queue settles the delivery from its result",
				settlementName(info, settlement),
			),
			"return the outcome and let the queue settle the delivery",
		)
	}
	function, ok := referencedObject(info, argument).(*types.Func)
	if !ok {
		return nil, nil
	}
	declaration := packageFunctionDeclaration(ctx, function.Origin())
	if declaration == nil || declaration.Body == nil {
		return nil, nil
	}
	settlement := firstSettlement(info, declaration.Body)
	if settlement == nil {
		return nil, nil
	}
	return settlementFinding(
		ctx,
		argument,
		fmt.Sprintf(
			"%s calls %s, but the queue settles the delivery from its result",
			declaration.Name.Name,
			settlementName(info, settlement),
		),
		"return the outcome and let the queue settle the delivery",
	)
}

type ackBeforeEffectsRule struct{}

// NewAckBeforeEffectsRule constructs the rule for go-queue deliveries
// acknowledged before a later fallible call in the same block.
func NewAckBeforeEffectsRule() Rule {
	return ackBeforeEffectsRule{}
}

func (ackBeforeEffectsRule) Metadata() Metadata {
	return Metadata{
		ID: "ack-before-effects",
		Summary: "detects go-queue deliveries acknowledged before a later call that can fail",
		Documentation: "An acknowledged delivery is gone from the queue. When a consumer acknowledges a go-queue delivery and only then commits a transaction, writes a row or calls another service, a failure or a crash between the two loses the work: the broker will not redeliver it. Acknowledge last, after every effect the delivery stands for has succeeded.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBlockStmt},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only the Ack methods declared in go-queue's core and job packages count, as in unconditional-message-ack.",
			"The Ack may be made by a statement of the block itself, as an expression statement, an assigned or returned value, or an if statement's init or condition, or in a nested statement list whose path continues after the statement, as in if ok { _ = message.Ack() }. A nested list that ends in a return, a branch statement or a call to panic, such as an early return, leaves first, so its Ack is not followed by the outer block's later calls. The later call must be in a statement after the acknowledging one in the same block; calls after the end of an enclosing block, in other functions, or in function literals are not followed.",
			"A later call counts when its last result is an error, except errors.New, errors.Join, fmt.Errorf and further settlement calls. Whether the call has an effect the delivery stands for is not checked, so a fallible call that only reads or logs is reported too; that is why the rule is opt-in.",
			"Calls in the acknowledging statement itself, such as the error branch of if err := message.Ack(); err != nil, are not later calls.",
			"Test files are not checked, because tests settle deliveries by hand and then inspect the backend.",
			"No fix is offered.",
		},
		Examples: []Example{
			{
				Title: "Acknowledge after the effect",
				Incorrect: "if err := message.Ack(); err != nil {\n\treturn err\n}\nreturn tx.Commit(ctx)",
				Correct: "if err := tx.Commit(ctx); err != nil {\n\treturn err\n}\nreturn message.Ack()",
			},
		},
	}
}

func (ackBeforeEffectsRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	block, ok := node.(*ast.BlockStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("ack-before-effects requires a block and type information")
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	for index, statement := range block.List {
		ack := firstAck(info, statement)
		if ack == nil {
			continue
		}
		for _, later := range block.List[index + 1:] {
			effect := firstFallibleCall(info, later)
			if effect == nil {
				continue
			}
			return settlementFinding(
				ctx,
				ack,
				fmt.Sprintf(
					"the go-queue delivery is acknowledged before %s, which can fail",
					callName(effect),
				),
				"acknowledge after every effect has succeeded",
			)
		}
	}
	return nil, nil
}

func settlementFinding(ctx *TypesContext, node ast.Node, message, help string) ([]Finding, error) {
	range_, err := ctx.Range(node)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{MessageKey: "queue-settlement", Message: message, Range: range_, Help: help},
	}, nil
}

// settlementMethod returns the go-queue Ack, Nack or NackFailure method a
// call invokes, or nil.
func settlementMethod(info *types.Info, call *ast.CallExpr) *types.Func {
	function, ok := referencedObject(info, call.Fun).(*types.Func)
	if !ok || function.Pkg() == nil {
		return nil
	}
	signature, _ := function.Type().(*types.Signature)
	path := function.Pkg().Path()
	if signature == nil ||
		signature.Recv() == nil ||
		!inGoQueue(path) ||
		!strings.HasSuffix(path, "/core") && !strings.HasSuffix(path, "/job") {
		return nil
	}
	switch function.Name() {
	case "Ack", "Nack", "NackFailure":
		return function
	}
	return nil
}

func settlementName(info *types.Info, call *ast.CallExpr) string {
	return settlementMethod(info, call).Name()
}

// deferredSettlement returns the settlement call a deferred call makes,
// directly or in the body of the function literal it calls.
func deferredSettlement(info *types.Info, call *ast.CallExpr) *ast.CallExpr {
	if settlementMethod(info, call) != nil {
		return call
	}
	if literal, ok := ast.Unparen(call.Fun).(*ast.FuncLit); ok {
		return unconditionalSettlement(info, literal.Body)
	}
	return nil
}

// unconditionalSettlement returns a settlement call that a top-level
// statement of the body makes before any statement that can return, so the
// settlement runs on every path through the body.
func unconditionalSettlement(info *types.Info, body *ast.BlockStmt) *ast.CallExpr {
	for _, statement := range body.List {
		if settlement := ownLevelCall(info, statement, "Ack", "Nack", "NackFailure");
			settlement != nil {
			return settlement
		}
		if mayReturn(statement) {
			return nil
		}
	}
	return nil
}

// mayReturn reports whether a statement contains a return, outside
// function literals.
func mayReturn(statement ast.Stmt) bool {
	found := false
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			switch node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				found = true
			}
			return !found
		},
	)
	return found
}

// ownLevelCall returns a settlement call with one of the names that a
// statement makes itself: as an expression statement, an assigned or
// returned value, or in an if statement's init or condition. Calls in the
// statement's nested blocks belong to those blocks.
func ownLevelCall(info *types.Info, statement ast.Stmt, names ...string) *ast.CallExpr {
	var expressions []ast.Expr
	switch statement := statement.(type) {
	case *ast.ExprStmt:
		expressions = []ast.Expr{statement.X}
	case *ast.AssignStmt:
		expressions = statement.Rhs
	case *ast.ReturnStmt:
		expressions = statement.Results
	case *ast.IfStmt:
		if statement.Init != nil {
			if call := ownLevelCall(info, statement.Init, names...); call != nil {
				return call
			}
		}
		expressions = []ast.Expr{statement.Cond}
	}
	for _, expression := range expressions {
		call := firstCall(
			expression,
			func(call *ast.CallExpr) bool {
				method := settlementMethod(info, call)
				return method != nil && slices.Contains(names, method.Name())
			},
		)
		if call != nil {
			return call
		}
	}
	return nil
}

// firstSettlement returns the first settlement call in a node, not looking
// into function literals.
func firstSettlement(info *types.Info, node ast.Node) *ast.CallExpr {
	return firstCall(
		node,
		func(call *ast.CallExpr) bool {
			return settlementMethod(info, call) != nil
		},
	)
}

// firstUndeferredSettlement returns the first settlement call in a node
// that is not the call of a defer statement.
func firstUndeferredSettlement(info *types.Info, node ast.Node) *ast.CallExpr {
	deferred := make(map[*ast.CallExpr]bool)
	ast.Inspect(
		node,
		func(child ast.Node) bool {
			if statement, ok := child.(*ast.DeferStmt); ok {
				deferred[statement.Call] = true
			}
			return true
		},
	)
	return firstCall(
		node,
		func(call *ast.CallExpr) bool {
			return !deferred[call] && settlementMethod(info, call) != nil
		},
	)
}

// firstAck returns the first go-queue Ack call in a statement.
func firstAck(info *types.Info, statement ast.Stmt) *ast.CallExpr {
	if call := ownLevelCall(info, statement, "Ack"); call != nil {
		return call
	}
	for _, list := range childStatementLists(statement) {
		if call := fallThroughAck(info, list.list); call != nil {
			return call
		}
	}
	return nil
}

// fallThroughAck returns an Ack made in a nested statement list whose path
// continues after the enclosing statement: a list that ends in a return,
// branch or panic leaves first, so its Ack is not followed by the outer
// block's later calls.
func fallThroughAck(info *types.Info, list []ast.Stmt) *ast.CallExpr {
	if terminates(&ast.BlockStmt{List: list}) {
		return nil
	}
	for _, statement := range list {
		if call := firstAck(info, statement); call != nil {
			return call
		}
	}
	return nil
}

// firstFallibleCall returns the first call in a statement whose last result
// is an error, other than error constructors and settlement calls.
func firstFallibleCall(info *types.Info, statement ast.Stmt) *ast.CallExpr {
	return firstCall(
		statement,
		func(call *ast.CallExpr) bool {
			signature, ok := info.TypeOf(call.Fun).(*types.Signature)
			if !ok ||
				signature.Results().Len() == 0 ||
				!isErrorType(
					signature.Results().At(signature.Results().Len() - 1).Type(),
				) ||
				settlementMethod(info, call) != nil {
				return false
			}
			return !isStandardFunction(info, call.Fun, "errors", "New") &&
				!isStandardFunction(info, call.Fun, "errors", "Join") &&
				!isStandardFunction(info, call.Fun, "fmt", "Errorf")
		},
	)
}

func firstCall(node ast.Node, match func(*ast.CallExpr) bool) *ast.CallExpr {
	var found *ast.CallExpr
	ast.Inspect(
		node,
		func(child ast.Node) bool {
			if found != nil {
				return false
			}
			switch child := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				if match(child) {
					found = child
					return false
				}
			}
			return true
		},
	)
	return found
}

func callName(call *ast.CallExpr) string {
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		return function.Name
	case *ast.SelectorExpr:
		return function.Sel.Name
	}
	return "a later call"
}

// isGoQueueRunFuncOption reports whether a call constructs a go-queue
// WithRunFunc option.
func isGoQueueRunFuncOption(info *types.Info, call *ast.CallExpr) bool {
	function, ok := referencedObject(info, call.Fun).(*types.Func)
	return ok &&
		function.Name() == "WithRunFunc" &&
		function.Pkg() != nil &&
		inGoQueue(function.Pkg().Path())
}
