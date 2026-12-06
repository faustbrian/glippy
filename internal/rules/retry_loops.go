package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

const (
	unboundedRetryID = "unbounded-retry"
	retryWithoutBackoffID = "retry-without-backoff"
)

type unboundedRetryRule struct{}

type retryWithoutBackoffRule struct{}

// retryLoop is a for loop that repeats a call until the call's error is nil.
// The failure region is the code that runs on every iteration that ends in a
// failed attempt; the success branch, which leaves the loop, is not part of
// it.
type retryLoop struct {
	loop *ast.ForStmt
	label *ast.Ident
	call *ast.CallExpr
	failed types.Object
	failure []ast.Node
	// success is the condition of an if statement that leaves the loop
	// when the error is nil, or nil when the loop continues on failure.
	success ast.Expr
}

// NewUnboundedRetryRule constructs the rule for retry loops with no attempt
// limit and no cancellation check.
func NewUnboundedRetryRule() Rule {
	return unboundedRetryRule{}
}

// NewRetryWithoutBackoffRule constructs the rule for retry loops that retry
// immediately, wait a constant time, or back off without jitter.
func NewRetryWithoutBackoffRule() Rule {
	return retryWithoutBackoffRule{}
}

const retryLoopShapeLimitation = "A retry loop is a for statement without a range clause that assigns a call's error result to a local, and either leaves the loop through return or break when that error is nil, or continues the loop when it is not nil and ends in return or break. Loops that keep working after a success, such as workers and consumers, are not retry loops. Retries through helpers, recursion or goroutines are not followed."

func (unboundedRetryRule) Metadata() Metadata {
	return Metadata{
		ID: unboundedRetryID,
		Summary: "detects retry loops with no attempt limit and no cancellation check",
		Documentation: "A loop that repeats a failing call until it succeeds, with no attempt limit, deadline or context check, never gives up: a dependency that stays down keeps the caller retrying forever, and a cancelled context makes the call fail at once, so the loop spins. The rule reports a retry loop whose loop condition is missing or reads only the error, and whose failure path has no return or break guarded by anything other than the error, such as an attempt counter, ctx.Err() or a select on ctx.Done().",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategoryPerformance},
		KnownLimitations: []string{
			retryLoopShapeLimitation,
			"Any return, break, panic, os.Exit or log.Fatal on the failure path counts as a bound when it is unconditional or guarded by a condition that reads a local variable other than the error, including a variable derived from the error, or by a select case; so a loop bounded only by an error classification, such as if !retryable(err) { return err }, is reported, while one that reads a status code taken from the error is not.",
			"A loop condition that reads any local variable other than the error bounds the loop, even when nothing changes that variable.",
			"Startup loops that wait for a dependency forever are reported; they are why this is a restriction rule.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Bound the attempts and honour cancellation",
				Incorrect: "for {\n\tif err := client.Book(ctx, request); err == nil {\n\t\treturn nil\n\t}\n\ttime.Sleep(time.Second)\n}",
				Correct: "for attempt := 0; attempt < maxAttempts; attempt++ {\n\tif err := client.Book(ctx, request); err == nil {\n\t\treturn nil\n\t}\n\tselect {\n\tcase <-ctx.Done():\n\t\treturn ctx.Err()\n\tcase <-time.After(backoff(attempt)):\n\t}\n}",
			},
		},
	}
}

func (retryWithoutBackoffRule) Metadata() Metadata {
	return Metadata{
		ID: retryWithoutBackoffID,
		Summary: "detects retry loops that retry immediately, wait a constant time, or back off without jitter",
		Documentation: "Retrying at once, or after the same fixed delay, makes every client that failed together retry together, so one slow dependency turns into a retry storm; exponential backoff without jitter keeps the clients in step. The rule reports a retry loop whose failure path never waits, waits only a constant duration, or waits a growing duration in a function that never draws a random number.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			retryLoopShapeLimitation,
			"A wait is a call to time.Sleep, time.After, time.NewTimer, time.Timer.Reset, or any function or method whose name contains sleep, wait, backoff, delay or pause. A wait whose time.Duration argument is computed by a call, read from a field or a parameter, or indexed from a schedule, and a wait with no time.Duration argument, such as a backoff helper's Wait(ctx), are treated as proper backoff.",
			"A duration is constant when it is a constant expression or a local variable assigned only constants. It grows when it multiplies or shifts, or passes to math.Pow, a local variable assigned more than once, such as an attempt counter or a delay that the loop doubles, directly or through other locals. Growth counts as jittered when the function calls anything in math/rand, math/rand/v2 or crypto/rand, or any function whose name contains rand or jitter.",
			"Immediate retries of optimistic-concurrency conflicts, such as a serialization failure in a database transaction, and fixed waits for a server's rate-limit window are often deliberate; they are why this is a restriction rule.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Back off exponentially with jitter",
				Incorrect: "for attempt := 0; attempt < 5; attempt++ {\n\tif err = send(ctx); err == nil {\n\t\treturn nil\n\t}\n\ttime.Sleep(time.Second)\n}",
				Correct: "for attempt := 0; attempt < 5; attempt++ {\n\tif err = send(ctx); err == nil {\n\t\treturn nil\n\t}\n\tdelay := time.Duration(1<<attempt) * 100 * time.Millisecond\n\ttime.Sleep(delay/2 + rand.N(delay/2))\n}",
			},
		},
	}
}

func (unboundedRetryRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runRetryLoopRule(
		ctx,
		node,
		unboundedRetryID,
		func(info *types.Info, _ *ast.BlockStmt, retry retryLoop) retryReport {
			if retryLoopBounded(info, retry) {
				return retryReport{}
			}
			return retryReport{
				message: fmt.Sprintf(
					"%s is retried until it succeeds, with no attempt limit and no cancellation check",
					types.ExprString(retry.call.Fun),
				),
				help: "bound the attempts or the elapsed time, and leave the loop when the context is done",
			}
		},
	)
}

func (retryWithoutBackoffRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runRetryLoopRule(
		ctx,
		node,
		retryWithoutBackoffID,
		func(info *types.Info, body *ast.BlockStmt, retry retryLoop) retryReport {
			var problem string
			switch retryBackoffKind(info, body, retry) {
			case retryBackoffNone:
				problem = " is retried immediately, without waiting between attempts"
			case retryBackoffConstant:
				problem = " is retried after a constant delay"
			case retryBackoffUnjittered:
				problem = " is retried after a growing delay without jitter"
			default:
				return retryReport{}
			}
			return retryReport{
				message: types.ExprString(retry.call.Fun) + problem,
				help: "wait an exponentially growing, randomly jittered delay between attempts, or use a backoff helper",
			}
		},
	)
}

// retryReport is what a retry-loop rule reports about one loop: an empty
// message reports nothing, and a nil node reports at the retried call.
type retryReport struct {
	message string
	help string
	node ast.Node
}

// runRetryLoopRule finds the retry loops of every function in the file and
// reports those for which check returns a message.
func runRetryLoopRule(
	ctx *TypesContext,
	node ast.Node,
	ruleID string,
	check func(*types.Info, *ast.BlockStmt, retryLoop) retryReport,
) ([]Finding, error) {
	file, _ := node.(*ast.File)
	if ctx == nil || ctx.Info() == nil || file == nil {
		return nil, fmt.Errorf("%s requires a file and type information", ruleID)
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
			for _, retry := range retryLoops(info, body) {
				report := check(info, body, retry)
				if report.message == "" {
					continue
				}
				if report.node == nil {
					report.node = retry.call
				}
				range_, err := ctx.Range(report.node)
				if err != nil {
					failure = err
					return false
				}
				findings = append(
					findings,
					Finding{
						MessageKey: ruleID,
						Message: report.message,
						Range: range_,
						Help: report.help,
					},
				)
			}
			return true
		},
	)
	return findings, failure
}

// retryLoops returns the retry loops of a function body, without the loops
// of nested function literals.
func retryLoops(info *types.Info, body *ast.BlockStmt) []retryLoop {
	labels := make(map[*ast.ForStmt]*ast.Ident)
	result := make([]retryLoop, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch statement := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.LabeledStmt:
				if loop, isLoop := statement.Stmt.(*ast.ForStmt); isLoop {
					labels[loop] = statement.Label
				}
			case *ast.ForStmt:
				if retry, found := retryLoopShape(
					info,
					statement,
					labels[statement],
				);
					found {
					result = append(result, retry)
				}
			}
			return true
		},
	)
	return result
}

// retryLoopShape matches the first if statement of the loop body that tests
// an error assigned from a call and either leaves the loop on success or
// continues it on failure.
func retryLoopShape(info *types.Info, loop *ast.ForStmt, label *ast.Ident) (retryLoop, bool) {
	statements := loop.Body.List
	varying := loopVaryingLocals(info, loop)
	for index, statement := range statements {
		condition, isIf := statement.(*ast.IfStmt)
		if !isIf {
			continue
		}
		for _, operator := range []token.Token{token.EQL, token.NEQ} {
			failed := testedError(info, condition.Cond, operator)
			if failed == nil {
				continue
			}
			call := attemptCall(info, condition, statements[:index], failed)
			if call == nil || readsVarying(info, call, varying) {
				// A call whose arguments or receiver change from one
				// iteration to the next searches, such as for a parent
				// directory or the next candidate, rather than retries.
				continue
			}
			retry := retryLoop{loop: loop, label: label, call: call, failed: failed}
			if operator == token.EQL &&
				retryLeavesLoop(info, lastStatement(condition.Body.List), label) {
				for other, region := range statements {
					if other != index {
						retry.failure = append(retry.failure, region)
					}
				}
				retry.failure = append(
					retry.failure,
					condition.Init,
					condition.Cond,
					condition.Else,
				)
				retry.success = condition.Cond
				return retry, true
			}
			if operator == token.NEQ &&
				continuesLoop(condition.Body, label) &&
				retryLeavesLoop(info, lastStatement(statements), label) {
				for _, region := range statements[:index] {
					retry.failure = append(retry.failure, region)
				}
				retry.failure = append(
					retry.failure,
					condition.Init,
					condition.Cond,
					condition.Body,
				)
				return retry, true
			}
		}
	}
	return retryLoop{}, false
}

// loopVaryingLocals returns the locals whose values can differ between
// iterations of the loop: those declared outside the loop body and assigned
// in it or in its post statement, and those declared in the body from a
// value that reads one of them.
func loopVaryingLocals(info *types.Info, loop *ast.ForStmt) map[types.Object]bool {
	values := make(map[types.Object][]ast.Expr)
	varying := make(map[types.Object]bool)
	record := func(target ast.Expr, value ast.Expr) {
		identifier, _ := ast.Unparen(target).(*ast.Ident)
		object := info.ObjectOf(identifier)
		if identifier == nil || object == nil {
			return
		}
		if object.Pos() < loop.Body.Pos() || object.Pos() >= loop.Body.End() {
			varying[object] = true
			return
		}
		values[object] = append(values[object], value)
	}
	for _, node := range []ast.Node{loop.Body, loop.Post} {
		if node == nil {
			continue
		}
		ast.Inspect(
			node,
			func(node ast.Node) bool {
				switch statement := node.(type) {
				case *ast.FuncLit:
					return false
				case *ast.AssignStmt:
					for index, target := range statement.Lhs {
						var value ast.Expr = statement.Rhs[0]
						if len(statement.Lhs) == len(statement.Rhs) {
							value = statement.Rhs[index]
						}
						record(target, value)
					}
				case *ast.ValueSpec:
					for index, name := range statement.Names {
						if len(statement.Values) == len(statement.Names) {
							record(name, statement.Values[index])
						} else if len(statement.Values) == 1 {
							record(name, statement.Values[0])
						}
					}
				case *ast.IncDecStmt:
					record(statement.X, statement.X)
				case *ast.RangeStmt:
					record(statement.Key, statement.X)
					record(statement.Value, statement.X)
				}
				return true
			},
		)
	}
	for changed := true; changed; {
		changed = false
		for object, assigned := range values {
			if varying[object] {
				continue
			}
			for _, value := range assigned {
				if readsVarying(info, value, varying) {
					varying[object] = true
					changed = true
					break
				}
			}
		}
	}
	return varying
}

// readsVarying reports whether an expression reads one of the objects.
func readsVarying(info *types.Info, expression ast.Expr, varying map[types.Object]bool) bool {
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			if identifier, isIdentifier := node.(*ast.Ident); isIdentifier {
				found = found || varying[info.Uses[identifier]]
			}
			return !found
		},
	)
	return found
}

// testedError returns the error local that a condition, or one of its &&
// conjuncts, compares with nil using operator; a == nil test may also be
// one of the || disjuncts.
func testedError(info *types.Info, condition ast.Expr, operator token.Token) types.Object {
	binary, _ := ast.Unparen(condition).(*ast.BinaryExpr)
	if binary == nil {
		return nil
	}
	if binary.Op == token.LAND || binary.Op == token.LOR && operator == token.EQL {
		if found := testedError(info, binary.X, operator); found != nil {
			return found
		}
		return testedError(info, binary.Y, operator)
	}
	if binary.Op != operator {
		return nil
	}
	for _, pair := range [][2]ast.Expr{{binary.X, binary.Y}, {binary.Y, binary.X}} {
		identifier, _ := ast.Unparen(pair[0]).(*ast.Ident)
		if identifier == nil || !info.Types[pair[1]].IsNil() {
			continue
		}
		variable, _ := info.ObjectOf(identifier).(*types.Var)
		if variable != nil && localVariable(variable) && isErrorType(variable.Type()) {
			return variable
		}
	}
	return nil
}

// attemptCall returns the call whose error result the if statement's init,
// or the latest earlier statement of the loop body, assigns to failed.
func attemptCall(
	info *types.Info,
	condition *ast.IfStmt,
	earlier []ast.Stmt,
	failed types.Object,
) *ast.CallExpr {
	if call := assignedCall(info, condition.Init, failed); call != nil {
		return call
	}
	for index := len(earlier) - 1; index >= 0; index-- {
		if call := assignedCall(info, earlier[index], failed); call != nil {
			return call
		}
	}
	return nil
}

// assignedCall returns the call of an assignment or variable declaration
// that stores one of its results in object, unless the call is a wait or a
// context's Err method.
func assignedCall(info *types.Info, statement ast.Stmt, object types.Object) *ast.CallExpr {
	var targets []*ast.Ident
	var values []ast.Expr
	switch statement := statement.(type) {
	case *ast.AssignStmt:
		if statement.Tok != token.ASSIGN && statement.Tok != token.DEFINE {
			return nil
		}
		for _, target := range statement.Lhs {
			identifier, _ := ast.Unparen(target).(*ast.Ident)
			targets = append(targets, identifier)
		}
		values = statement.Rhs
	case *ast.DeclStmt:
		declaration, _ := statement.Decl.(*ast.GenDecl)
		if declaration == nil ||
			declaration.Tok != token.VAR ||
			len(declaration.Specs) != 1 {
			return nil
		}
		// A var declaration holds only value specs.
		specification := declaration.Specs[0].(*ast.ValueSpec)
		targets = specification.Names
		values = specification.Values
	default:
		return nil
	}
	for index, target := range targets {
		if target == nil || info.ObjectOf(target) != object || len(values) == 0 {
			continue
		}
		value := values[0]
		if len(values) == len(targets) {
			value = values[index]
		}
		call, _ := ast.Unparen(value).(*ast.CallExpr)
		if call == nil || retryWaitCall(info, call) || contextErrCall(info, call) {
			return nil
		}
		return call
	}
	return nil
}

func contextErrCall(info *types.Info, call *ast.CallExpr) bool {
	function := staticCalleeFunc(info, call)
	return function != nil &&
		function.Name() == "Err" &&
		function.Pkg() != nil &&
		function.Pkg().Path() == "context"
}

func lastStatement(statements []ast.Stmt) ast.Stmt {
	if len(statements) == 0 {
		return nil
	}
	return statements[len(statements) - 1]
}

// retryLeavesLoop reports whether statement is a return, a terminating call, or
// a break of the loop.
func retryLeavesLoop(info *types.Info, statement ast.Stmt, label *ast.Ident) bool {
	switch statement := statement.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		return statement.Tok == token.BREAK &&
			(statement.Label == nil ||
				label != nil && statement.Label.Name == label.Name)
	case *ast.ExprStmt:
		call, _ := ast.Unparen(statement.X).(*ast.CallExpr)
		return call != nil && terminatingCall(info, call)
	}
	return false
}

// terminatingCall reports a call to panic, os.Exit, runtime.Goexit, a log
// Fatal or Panic function, or a testing method that stops the test.
func terminatingCall(info *types.Info, call *ast.CallExpr) bool {
	if identifier, isIdentifier := ast.Unparen(call.Fun).(*ast.Ident); isIdentifier {
		if builtin, isBuiltin := info.Uses[identifier].(*types.Builtin); isBuiltin {
			return builtin.Name() == "panic"
		}
	}
	function := staticCalleeFunc(info, call)
	if function == nil || function.Pkg() == nil {
		return false
	}
	switch function.Pkg().Path() {
	case "os":
		return function.Name() == "Exit"
	case "runtime":
		return function.Name() == "Goexit"
	case "testing":
		switch function.Name() {
		case "Fatal", "Fatalf", "FailNow", "Skip", "Skipf", "SkipNow":
			return true
		}
		return false
	case "log":
		return strings.HasPrefix(function.Name(), "Fatal") ||
			strings.HasPrefix(function.Name(), "Panic")
	}
	return false
}

// continuesLoop reports whether a block contains a continue of the loop,
// outside nested loops and function literals.
func continuesLoop(block *ast.BlockStmt, label *ast.Ident) bool {
	found := false
	ast.Inspect(
		block,
		func(node ast.Node) bool {
			switch statement := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ForStmt, *ast.RangeStmt:
				// A labeled continue inside a nested loop can still target
				// this loop.
				found = found || label != nil && labeledContinue(statement, label)
				return false
			case *ast.BranchStmt:
				found = found ||
					statement.Tok == token.CONTINUE &&
						(statement.Label == nil ||
							label != nil &&
								statement.Label.Name == label.Name)
			}
			return !found
		},
	)
	return found
}

func labeledContinue(node ast.Node, label *ast.Ident) bool {
	found := false
	ast.Inspect(
		node,
		func(node ast.Node) bool {
			if _, isLiteral := node.(*ast.FuncLit); isLiteral {
				return false
			}
			if branch, isBranch := node.(*ast.BranchStmt); isBranch {
				found = found ||
					branch.Tok == token.CONTINUE &&
						branch.Label != nil &&
						branch.Label.Name == label.Name
			}
			return !found
		},
	)
	return found
}

// retryLoopBounded reports whether the loop condition or an exit on the
// failure path depends on something other than the retried error.
func retryLoopBounded(info *types.Info, retry retryLoop) bool {
	if retry.loop.Cond != nil && readsOtherLocal(info, retry.loop.Cond, retry.failed) {
		return true
	}
	// In err == nil || attempt == limit, the other disjuncts also leave the
	// loop on failure.
	if success, isBinary := ast.Unparen(retry.success).(*ast.BinaryExpr);
		isBinary &&
			success.Op == token.LOR &&
			readsOtherLocal(info, success, retry.failed) {
		return true
	}
	bounded := false
	var visit func(node ast.Node, guarded, conditional bool, nested int)
	visit = func(node ast.Node, guarded, conditional bool, nested int) {
		if node == nil || bounded {
			return
		}
		guard := func(conditions ...ast.Expr) bool {
			for _, condition := range conditions {
				if condition != nil &&
					readsOtherLocal(info, condition, retry.failed) {
					return true
				}
			}
			return guarded
		}
		switch statement := node.(type) {
		case *ast.FuncLit:
			return
		case *ast.ReturnStmt:
			bounded = !conditional || guarded
			return
		case *ast.BranchStmt:
			if statement.Tok == token.BREAK &&
				(statement.Label == nil && nested == 0 ||
					statement.Label != nil &&
						!labelInside(retry.loop.Body, statement.Label)) {
				bounded = !conditional || guarded
			}
			return
		case *ast.CallExpr:
			if terminatingCall(info, statement) {
				bounded = !conditional || guarded
				return
			}
		case *ast.IfStmt:
			visit(statement.Init, guarded, conditional, nested)
			inner := guard(statement.Cond)
			visit(statement.Body, inner, true, nested)
			visit(statement.Else, inner, true, nested)
			return
		case *ast.ForStmt:
			visit(statement.Init, guarded, conditional, nested)
			visit(statement.Body, guard(statement.Cond), true, nested + 1)
			return
		case *ast.RangeStmt:
			visit(statement.Body, guard(statement.X), true, nested + 1)
			return
		case *ast.SwitchStmt:
			visit(statement.Init, guarded, conditional, nested)
			conditions := []ast.Expr{statement.Tag}
			for _, clause := range statement.Body.List {
				// A switch body holds only case clauses.
				conditions = append(conditions, clause.(*ast.CaseClause).List...)
			}
			visit(statement.Body, guard(conditions...), true, nested + 1)
			return
		case *ast.TypeSwitchStmt:
			visit(statement.Init, guarded, conditional, nested)
			visit(statement.Body, guard(typeSwitchSubject(statement)), true, nested + 1)
			return
		case *ast.SelectStmt:
			visit(statement.Body, true, true, nested + 1)
			return
		}
		ast.Inspect(
			node,
			func(child ast.Node) bool {
				if child == node {
					return true
				}
				visit(child, guarded, conditional, nested)
				return false
			},
		)
	}
	for _, node := range retry.failure {
		visit(node, false, false, 0)
	}
	return bounded
}

func typeSwitchSubject(statement *ast.TypeSwitchStmt) ast.Expr {
	// The parser accepts only x.(type) or v := x.(type) here.
	if assign, isAssign := statement.Assign.(*ast.AssignStmt); isAssign {
		return assign.Rhs[0].(*ast.TypeAssertExpr).X
	}
	return statement.Assign.(*ast.ExprStmt).X.(*ast.TypeAssertExpr).X
}

// labelInside reports whether label names a statement inside block, so that
// a break of it stays inside the loop.
func labelInside(block *ast.BlockStmt, label *ast.Ident) bool {
	found := false
	ast.Inspect(
		block,
		func(node ast.Node) bool {
			if labeled, isLabeled := node.(*ast.LabeledStmt); isLabeled {
				found = found || labeled.Label.Name == label.Name
			}
			return !found
		},
	)
	return found
}

// readsOtherLocal reports whether an expression reads a function-local
// variable other than failed and other than a variable whose address it
// takes, such as the target of errors.As.
func readsOtherLocal(info *types.Info, expression ast.Expr, failed types.Object) bool {
	addressed := make(map[*ast.Ident]bool)
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.UnaryExpr:
				if identifier, isIdentifier := ast.Unparen(node.X).(*ast.Ident);
					isIdentifier && node.Op == token.AND {
					addressed[identifier] = true
				}
			case *ast.Ident:
				variable, _ := info.Uses[node].(*types.Var)
				found = found ||
					!addressed[node] &&
						variable != nil &&
						variable != failed &&
						localVariable(variable)
			}
			return !found
		},
	)
	return found
}

// localVariable reports a variable declared in a function, including
// parameters and receivers, rather than a field or package variable.
func localVariable(variable *types.Var) bool {
	return !variable.IsField() &&
		variable.Pkg() != nil &&
		variable.Parent() != nil &&
		variable.Parent() != variable.Pkg().Scope()
}

type retryBackoff int

const (
	retryBackoffProper retryBackoff = iota
	retryBackoffNone
	retryBackoffConstant
	retryBackoffUnjittered
)

// retryBackoffKind classifies the waits on the failure path of a retry loop.
func retryBackoffKind(info *types.Info, body *ast.BlockStmt, retry retryLoop) retryBackoff {
	waits := make([]*ast.CallExpr, 0)
	ticks := false
	opaque := false
	for _, node := range retry.failure {
		if node == nil {
			continue
		}
		ast.Inspect(
			node,
			func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.FuncLit:
					return false
				case *ast.CallExpr:
					if retryWaitCall(info, node) {
						waits = append(waits, node)
					}
				case *ast.UnaryExpr:
					if node.Op == token.ARROW {
						switch receiveWait(info, node.X) {
						case receiveTicker:
							ticks = true
						case receiveOpaque:
							opaque = true
						}
					}
				}
				return true
			},
		)
	}
	if opaque {
		return retryBackoffProper
	}
	if len(waits) == 0 && !ticks {
		return retryBackoffNone
	}
	assignments := localAssignments(info, body)
	jittered := callsRandomness(info, body)
	result := retryBackoffConstant
	for _, wait := range waits {
		duration := durationArgument(info, wait)
		if duration == nil {
			return retryBackoffProper
		}
		switch {
		case constantDuration(info, duration, assignments, 3):
		case !jittered && growingDuration(info, duration, assignments, 3):
			result = retryBackoffUnjittered
		default:
			return retryBackoffProper
		}
	}
	return result
}

type receiveKind int

const (
	receiveIgnored receiveKind = iota
	receiveTicker
	receiveOpaque
)

// receiveWait classifies a channel receive on the failure path. A receive
// from a call, such as time.After or ctx.Done, is judged by the call, and
// one from a time.Timer by the call that set the timer; a time.Ticker ticks
// at a fixed period; any other channel waits for something the rule cannot
// see, which counts as backoff.
func receiveWait(info *types.Info, channel ast.Expr) receiveKind {
	channel = ast.Unparen(channel)
	if _, isCall := channel.(*ast.CallExpr); isCall {
		return receiveIgnored
	}
	if selector, isSelector := channel.(*ast.SelectorExpr);
		isSelector && selector.Sel.Name == "C" {
		owner := info.TypeOf(selector.X)
		if pointer, isPointer := types.Unalias(owner).(*types.Pointer); isPointer {
			owner = pointer.Elem()
		}
		switch timeTypeName(owner) {
		case "Timer":
			return receiveIgnored
		case "Ticker":
			return receiveTicker
		}
	}
	return receiveOpaque
}

// timeTypeName names the time package type, or returns an empty string.
func timeTypeName(type_ types.Type) string {
	named, _ := types.Unalias(type_).(*types.Named)
	if named == nil || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != "time" {
		return ""
	}
	return named.Obj().Name()
}

// retryWaitCall reports a call that waits between attempts.
func retryWaitCall(info *types.Info, call *ast.CallExpr) bool {
	function := staticCalleeFunc(info, call)
	var name string
	switch callee := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		name = callee.Name
	case *ast.SelectorExpr:
		name = callee.Sel.Name
	default:
		return false
	}
	if function != nil && function.Pkg() != nil && function.Pkg().Path() == "time" {
		switch function.Name() {
		case "Sleep", "After", "NewTimer", "Reset":
			return true
		}
		return false
	}
	if function != nil && function.Pkg() != nil && function.Pkg().Path() == "sync" {
		return false
	}
	lower := strings.ToLower(name)
	for _, word := range []string{"sleep", "wait", "backoff", "delay", "pause"} {
		if strings.Contains(lower, word) {
			return true
		}
	}
	return false
}

func durationArgument(info *types.Info, call *ast.CallExpr) ast.Expr {
	for _, argument := range call.Args {
		if timeDuration(info.TypeOf(argument)) {
			return argument
		}
	}
	return nil
}

func timeDuration(type_ types.Type) bool {
	return timeTypeName(type_) == "Duration"
}

// localAssignments returns every value assigned to each local in the
// body; an operator assignment such as delay *= 2 is stored as the
// equivalent binary expression.
func localAssignments(info *types.Info, body *ast.BlockStmt) map[types.Object][]ast.Expr {
	result := make(map[types.Object][]ast.Expr)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch statement := node.(type) {
			case *ast.AssignStmt:
				for index, target := range statement.Lhs {
					identifier, _ := ast.Unparen(target).(*ast.Ident)
					object := info.ObjectOf(identifier)
					if identifier == nil || object == nil {
						continue
					}
					// A call that returns several results is stored for each
					// of its targets.
					value := statement.Rhs[0]
					if len(statement.Lhs) == len(statement.Rhs) {
						value = statement.Rhs[index]
					}
					if operator, isOperator := assignmentOperator[statement.Tok];
						isOperator && value != nil {
						value = &ast.BinaryExpr{
							X: identifier,
							Op: operator,
							Y: value,
						}
					}
					result[object] = append(result[object], value)
				}
			case *ast.ValueSpec:
				for index, name := range statement.Names {
					var value ast.Expr
					switch len(statement.Values) {
					case len(statement.Names):
						value = statement.Values[index]
					case 1:
						value = statement.Values[0]
					}
					result[info.ObjectOf(name)] = append(
						result[info.ObjectOf(name)],
						value,
					)
				}
			case *ast.IncDecStmt:
				if identifier, isIdentifier := ast.Unparen(
					statement.X,
				).(*ast.Ident);
					isIdentifier {
					result[info.ObjectOf(identifier)] = append(
						result[info.ObjectOf(identifier)],
						nil,
					)
				}
			}
			return true
		},
	)
	return result
}

var assignmentOperator = map[token.Token]token.Token{
	token.ADD_ASSIGN: token.ADD,
	token.SUB_ASSIGN: token.SUB,
	token.MUL_ASSIGN: token.MUL,
	token.QUO_ASSIGN: token.QUO,
	token.SHL_ASSIGN: token.SHL,
}

// constantDuration reports a constant expression, or a local variable whose
// every assignment is constant.
func constantDuration(
	info *types.Info,
	expression ast.Expr,
	assignments map[types.Object][]ast.Expr,
	depth int,
) bool {
	if expression == nil {
		return false
	}
	if info.Types[expression].Value != nil {
		return true
	}
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if identifier == nil || depth == 0 {
		return false
	}
	values := assignments[info.ObjectOf(identifier)]
	for _, value := range values {
		if !constantDuration(info, value, assignments, depth - 1) {
			return false
		}
	}
	return len(values) > 0
}

// growingDuration reports an expression that multiplies or shifts, or
// passes to math.Pow, a local assigned more than once, directly or through
// the values assigned to the locals it reads.
func growingDuration(
	info *types.Info,
	expression ast.Expr,
	assignments map[types.Object][]ast.Expr,
	depth int,
) bool {
	if expression == nil || depth == 0 {
		return false
	}
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.BinaryExpr:
				found = found ||
					(node.Op == token.MUL || node.Op == token.SHL) &&
						readsVaryingLocal(info, node, assignments)
			case *ast.CallExpr:
				function := staticCalleeFunc(info, node)
				found = found ||
					function != nil &&
						function.Pkg() != nil &&
						function.Pkg().Path() == "math" &&
						function.Name() == "Pow" &&
						readsVaryingLocal(info, node, assignments)
			case *ast.Ident:
				for _, value := range assignments[info.ObjectOf(node)] {
					if value != expression {
						found = found ||
							growingDuration(
								info,
								value,
								assignments,
								depth - 1,
							)
					}
				}
			}
			return !found
		},
	)
	return found
}

// readsVaryingLocal reports whether an expression reads a local that is
// assigned more than once, such as an attempt counter or a delay that the
// loop doubles.
func readsVaryingLocal(
	info *types.Info,
	expression ast.Expr,
	assignments map[types.Object][]ast.Expr,
) bool {
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			if identifier, isIdentifier := node.(*ast.Ident); isIdentifier {
				found = found || len(assignments[info.ObjectOf(identifier)]) > 1
			}
			return !found
		},
	)
	return found
}

// callsRandomness reports whether the function calls math/rand,
// math/rand/v2 or crypto/rand, or a function whose name mentions rand or
// jitter.
func callsRandomness(info *types.Info, body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			call, isCall := node.(*ast.CallExpr)
			if !isCall {
				return !found
			}
			var name string
			switch callee := ast.Unparen(call.Fun).(type) {
			case *ast.Ident:
				name = callee.Name
			case *ast.SelectorExpr:
				name = callee.Sel.Name
			}
			lower := strings.ToLower(name)
			found = found ||
				strings.Contains(lower, "rand") ||
				strings.Contains(lower, "jitter")
			if function := staticCalleeFunc(info, call);
				function != nil && function.Pkg() != nil {
				switch function.Pkg().Path() {
				case "math/rand", "math/rand/v2", "crypto/rand":
					found = true
				}
			}
			return !found
		},
	)
	return found
}
