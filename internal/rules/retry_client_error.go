package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

const retryOnClientErrorID = "retry-on-client-error"

type retryOnClientErrorRule struct{}

// NewRetryOnClientErrorRule constructs the rule for retry loops that retry
// 4xx responses.
func NewRetryOnClientErrorRule() Rule {
	return retryOnClientErrorRule{}
}

func (retryOnClientErrorRule) Metadata() Metadata {
	return Metadata{
		ID: retryOnClientErrorID,
		Summary: "detects retry loops that retry 4xx responses",
		Documentation: "A 4xx response other than 408, 425 or 429 says the request itself is wrong: a validation error, a missing resource or a conflict. Sending it again fails the same way, wastes the attempts and the server's capacity, and delays the real error. The rule follows a retry loop after an attempt that returned no error and a 400, 404 or 422 status, and reports the retried call when that response reaches the next attempt, such as when the loop succeeds only on status < 400 and retries everything else, or continues on status >= 400.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategoryPerformance},
		KnownLimitations: []string{
			retryLoopShapeLimitation,
			"A range over an integer, such as for range 3, is not checked by this rule.",
			"A status is the StatusCode field of the attempt's http.Response, or of a local declared in the loop body from it, an integer result of the retried call whose name contains status, or a local declared in the loop body and assigned once from one of them. A response read before the attempt, such as when the attempt is a Decode, is not followed.",
			"The loop body is followed from the attempt with the error nil, the response non-nil and the status fixed. Conditions on the status, the error, the response and constants are evaluated. A condition the rule cannot evaluate that reads the response, the status, the error or a local derived from them, such as a classification helper, a lookup table or retry := shouldRetry(response), stops the rule from reporting; other conditions, such as an attempt counter, are followed both ways. Inner loops, type switches, goto, labeled branches other than a continue of the retry loop, and assigning the response, status or error again also stop it.",
			"Errors classified as permanent by a helper, rather than by status, are not checked; DEVELOP-6367 plans that classification.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Retry only transient statuses",
				Incorrect: "for attempt := 0; attempt < 3; attempt++ {\n\tresponse, err := client.Do(request)\n\tif err == nil && response.StatusCode < 400 {\n\t\treturn response, nil\n\t}\n\ttime.Sleep(backoff(attempt))\n}",
				Correct: "for attempt := 0; attempt < 3; attempt++ {\n\tresponse, err := client.Do(request)\n\tif err == nil && response.StatusCode < 500 && response.StatusCode != http.StatusTooManyRequests {\n\t\treturn response, nil\n\t}\n\ttime.Sleep(backoff(attempt))\n}",
			},
		},
	}
}

func (retryOnClientErrorRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runRetryLoopRule(
		ctx,
		node,
		retryOnClientErrorID,
		func(info *types.Info, _ *ast.BlockStmt, retry retryLoop) retryReport {
			code := retriedClientError(info, retry)
			// Ranges over integers are checked only for backoff.
			if retry.ranged || code == 0 {
				return retryReport{}
			}
			return retryReport{
				message: fmt.Sprintf(
					"%s is retried after a %d response, which fails the same way again",
					types.ExprString(retry.call.Fun),
					code,
				),
				help: "retry only transport errors, 5xx responses and 408, 425 and 429, and return other 4xx responses",
			}
		},
	)
}

// clientErrorSamples are the statuses the rule tries, in report order.
var clientErrorSamples = []int64{400, 404, 422}

// retriedClientError returns the first sample status that the loop retries,
// or 0.
func retriedClientError(info *types.Info, retry retryLoop) int64 {
	statements := retry.loop.Body.List
	start := -1
	for index, statement := range statements {
		if statement.Pos() <= retry.call.Pos() && retry.call.End() <= statement.End() {
			start = index
			break
		}
	}
	simulation := statusSimulation{
		info: info,
		retry: retry,
		tracked: map[types.Object]bool{retry.failed: true},
		assignments: retryAssignments(info, retry.loop.Body),
	}
	attempt := statements[start]
	if condition, isIf := attempt.(*ast.IfStmt); isIf && condition.Init != nil {
		attempt = condition.Init
	}
	simulation.attempt = attempt
	for _, target := range assignedTargets(attempt) {
		if object := info.ObjectOf(target); object != nil {
			simulation.tracked[object] = true
		}
	}
	simulation.dependent = dependentLocals(
		info,
		retry.loop.Body,
		simulation.tracked,
		simulation.assignments,
	)
	if !simulation.mentionsStatus(retry.loop.Body) {
		return 0
	}
	for _, code := range clientErrorSamples {
		simulation.code = code
		simulation.budget = 256
		outcome := simulation.run(statements[start:])
		if outcome == simulatedFallsThrough || outcome == simulatedRetries {
			if simulation.loopContinues() {
				return code
			}
		}
	}
	return 0
}

func assignedTargets(statement ast.Stmt) []*ast.Ident {
	targets := make([]*ast.Ident, 0)
	switch statement := statement.(type) {
	case *ast.AssignStmt:
		for _, target := range statement.Lhs {
			if identifier, isIdentifier := ast.Unparen(target).(*ast.Ident);
				isIdentifier {
				targets = append(targets, identifier)
			}
		}
	case *ast.DeclStmt:
		if declaration, isGeneral := statement.Decl.(*ast.GenDecl); isGeneral {
			for _, specification := range declaration.Specs {
				if value, isValue := specification.(*ast.ValueSpec); isValue {
					targets = append(targets, value.Names...)
				}
			}
		}
	}
	return targets
}

type simulatedOutcome int

const (
	simulatedFallsThrough simulatedOutcome = iota
	simulatedExits
	simulatedRetries
	simulatedBreaksSwitch
	simulatedUnknown
)

// statusSimulation follows one iteration of a retry loop after an attempt
// that returned a nil error and the status code.
type statusSimulation struct {
	info *types.Info
	retry retryLoop
	attempt ast.Stmt
	tracked map[types.Object]bool
	// dependent holds the tracked values and the locals declared in the
	// loop body from them, such as retry := shouldRetry(response).
	dependent map[types.Object]bool
	assignments map[types.Object][]ast.Expr
	code int64
	budget int
	switches int
}

func (simulation *statusSimulation) loopContinues() bool {
	if simulation.retry.loop.Cond == nil {
		return true
	}
	value := simulation.evaluate(simulation.retry.loop.Cond)
	return value.kind != valueBool || value.truth
}

func (simulation *statusSimulation) run(statements []ast.Stmt) simulatedOutcome {
	if len(statements) == 0 {
		return simulatedFallsThrough
	}
	simulation.budget--
	if simulation.budget < 0 {
		return simulatedUnknown
	}
	head, rest := statements[0], statements[1:]
	then := func(outcome simulatedOutcome) simulatedOutcome {
		if outcome == simulatedFallsThrough {
			return simulation.run(rest)
		}
		return outcome
	}
	switch statement := head.(type) {
	case *ast.ReturnStmt:
		return simulatedExits
	case *ast.BranchStmt:
		return simulation.branch(statement)
	case *ast.ExprStmt:
		if call, isCall := ast.Unparen(statement.X).(*ast.CallExpr);
			isCall && terminatingCall(simulation.info, call) {
			return simulatedExits
		}
	case *ast.BlockStmt:
		return then(simulation.run(statement.List))
	case *ast.LabeledStmt:
		return simulation.run(append([]ast.Stmt{statement.Stmt}, rest...))
	case *ast.IfStmt:
		return simulation.ifStatement(statement, rest, then)
	case *ast.SwitchStmt:
		return simulation.switchStatement(statement, rest)
	case *ast.SelectStmt:
		simulation.switches++
		defer func() {
			simulation.switches--
		}()
		outcome := simulatedExits
		for _, clause := range statement.Body.List {
			// A select body holds only communication clauses.
			outcome = combineOutcomes(
				outcome,
				simulation.afterSwitch(
					simulation.run(clause.(*ast.CommClause).Body),
					rest,
				),
			)
		}
		return outcome
	case *ast.ForStmt, *ast.RangeStmt, *ast.TypeSwitchStmt:
		return simulatedUnknown
	case *ast.AssignStmt, *ast.DeclStmt, *ast.IncDecStmt:
		if head != simulation.attempt && simulation.writesTracked(head) {
			return simulatedUnknown
		}
	}
	return simulation.run(rest)
}

func (simulation *statusSimulation) branch(statement *ast.BranchStmt) simulatedOutcome {
	label := simulation.retry.label
	switch {
	case statement.Tok == token.BREAK && statement.Label == nil:
		if simulation.switches > 0 {
			return simulatedBreaksSwitch
		}
		return simulatedExits
	case statement.Tok == token.CONTINUE &&
		(statement.Label == nil || label != nil && statement.Label.Name == label.Name):
		return simulatedRetries
	}
	return simulatedUnknown
}

func (simulation *statusSimulation) ifStatement(
	statement *ast.IfStmt,
	rest []ast.Stmt,
	then func(simulatedOutcome) simulatedOutcome,
) simulatedOutcome {
	if statement.Init != nil &&
		statement.Init != simulation.attempt &&
		simulation.writesTracked(statement.Init) {
		return simulatedUnknown
	}
	otherwise := func() simulatedOutcome {
		if statement.Else == nil {
			return simulation.run(rest)
		}
		return then(simulation.run([]ast.Stmt{statement.Else}))
	}
	value := simulation.evaluate(statement.Cond)
	if value.kind == valueBool {
		if value.truth {
			return then(simulation.run(statement.Body.List))
		}
		return otherwise()
	}
	if simulation.opaque(statement.Cond) {
		return simulatedUnknown
	}
	return combineOutcomes(then(simulation.run(statement.Body.List)), otherwise())
}

func (simulation *statusSimulation) switchStatement(
	statement *ast.SwitchStmt,
	rest []ast.Stmt,
) simulatedOutcome {
	if statement.Init != nil && simulation.writesTracked(statement.Init) {
		return simulatedUnknown
	}
	simulation.switches++
	defer func() {
		simulation.switches--
	}()
	var defaultClause *ast.CaseClause
	outcome := simulatedOutcome(-1)
	for _, item := range statement.Body.List {
		// A switch body holds only case clauses.
		clause := item.(*ast.CaseClause)
		if clause.List == nil {
			defaultClause = clause
			continue
		}
		matched := valueOf(false)
		for _, expression := range clause.List {
			condition := expression
			if statement.Tag != nil {
				condition = &ast.BinaryExpr{
					X: statement.Tag,
					Op: token.EQL,
					Y: expression,
				}
			}
			value := simulation.evaluate(condition)
			if value.kind != valueBool {
				if simulation.opaque(condition) {
					return simulatedUnknown
				}
				matched = value
				continue
			}
			if value.truth {
				matched = value
				break
			}
		}
		if matched.kind == valueBool && !matched.truth {
			continue
		}
		taken := simulation.afterSwitch(simulation.run(clause.Body), rest)
		if matched.kind == valueBool {
			if outcome < 0 {
				return taken
			}
			return combineOutcomes(outcome, taken)
		}
		{
			// The case may or may not match: both ways are possible.
			if outcome < 0 {
				outcome = taken
			} else {
				outcome = combineOutcomes(outcome, taken)
			}
		}
	}
	fallen := simulation.run(rest)
	if defaultClause != nil {
		fallen = simulation.afterSwitch(simulation.run(defaultClause.Body), rest)
	}
	if outcome < 0 {
		return fallen
	}
	return combineOutcomes(outcome, fallen)
}

// afterSwitch continues after a switch or select clause that fell through or
// broke out of it.
func (simulation *statusSimulation) afterSwitch(
	outcome simulatedOutcome,
	rest []ast.Stmt,
) simulatedOutcome {
	if outcome == simulatedFallsThrough || outcome == simulatedBreaksSwitch {
		simulation.switches--
		defer func() {
			simulation.switches++
		}()
		return simulation.run(rest)
	}
	return outcome
}

// combineOutcomes merges two possible ways through the iteration: a retry
// on either wins, then an unknown way, then an exit.
func combineOutcomes(first, second simulatedOutcome) simulatedOutcome {
	for _, outcome := range
		[]simulatedOutcome{
			simulatedRetries,
			simulatedFallsThrough,
			simulatedUnknown,
			simulatedBreaksSwitch,
		} {
		if first == outcome || second == outcome {
			return outcome
		}
	}
	return simulatedExits
}

// writesTracked reports a statement that assigns the response, the status
// or the error.
func (simulation *statusSimulation) writesTracked(statement ast.Stmt) bool {
	for _, target := range assignedTargets(statement) {
		if simulation.tracked[simulation.info.ObjectOf(target)] {
			return true
		}
	}
	if increment, isIncrement := statement.(*ast.IncDecStmt); isIncrement {
		identifier, _ := ast.Unparen(increment.X).(*ast.Ident)
		return identifier != nil && simulation.tracked[simulation.info.ObjectOf(identifier)]
	}
	return false
}

// opaque reports a condition that reads the response, the status, the
// error or a local derived from them, which the simulation could not
// evaluate; only conditions independent of the attempt, such as a counter,
// are followed both ways.
func (simulation *statusSimulation) opaque(condition ast.Expr) bool {
	found := false
	ast.Inspect(
		condition,
		func(node ast.Node) bool {
			if identifier, isIdentifier := node.(*ast.Ident); isIdentifier {
				found = found ||
					simulation.dependent[simulation.info.Uses[identifier]]
			}
			return !found
		},
	)
	return found
}

// dependentLocals returns the tracked values and every local declared in
// the body whose assigned value reads one of them, transitively.
func dependentLocals(
	info *types.Info,
	body *ast.BlockStmt,
	tracked map[types.Object]bool,
	assignments map[types.Object][]ast.Expr,
) map[types.Object]bool {
	dependent := make(map[types.Object]bool, len(tracked))
	for object := range tracked {
		dependent[object] = true
	}
	for changed := true; changed; {
		changed = false
		for object, values := range assignments {
			if dependent[object] ||
				object.Pos() < body.Pos() ||
				object.Pos() >= body.End() {
				continue
			}
			for _, value := range values {
				if value != nil && readsVarying(info, value, dependent) {
					dependent[object] = true
					changed = true
					break
				}
			}
		}
	}
	return dependent
}

func (simulation *statusSimulation) mentionsStatus(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			expression, isExpression := node.(ast.Expr)
			found = found || isExpression && simulation.status(expression)
			return !found
		},
	)
	return found
}

// status reports an expression that holds the attempt's status code.
func (simulation *statusSimulation) status(expression ast.Expr) bool {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.SelectorExpr:
		root, _ := ast.Unparen(expression.X).(*ast.Ident)
		return expression.Sel.Name == "StatusCode" &&
			httpResponse(simulation.info.TypeOf(expression.X)) &&
			root != nil &&
			simulation.dependent[simulation.info.Uses[root]]
	case *ast.Ident:
		object := simulation.info.Uses[expression]
		if simulation.tracked[object] && object != simulation.retry.failed {
			lower := strings.ToLower(object.Name())
			basic, _ := object.Type().Underlying().(*types.Basic)
			return basic != nil &&
				basic.Info() & types.IsInteger != 0 &&
				strings.Contains(lower, "status")
		}
		return simulation.statusLocal(object)
	}
	return false
}

// statusLocal reports a local declared in the loop body and assigned once
// from a status.
func (simulation *statusSimulation) statusLocal(object types.Object) bool {
	values := simulation.assignments[object]
	return object != nil &&
		object.Pos() >= simulation.retry.loop.Body.Pos() &&
		object.Pos() < simulation.retry.loop.Body.End() &&
		len(values) == 1 &&
		values[0] != nil &&
		simulation.status(values[0])
}

func httpResponse(type_ types.Type) bool {
	if pointer, isPointer := types.Unalias(type_).(*types.Pointer); isPointer {
		type_ = pointer.Elem()
	}
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == netHTTPPackagePath &&
		named.Obj().Name() == "Response"
}

type valueKind int

const (
	valueUnknown valueKind = iota
	valueBool
	valueInt
	valueNil
	valueNonNil
)

type simulatedValue struct {
	kind valueKind
	truth bool
	number int64
}

func valueOf(truth bool) simulatedValue {
	return simulatedValue{kind: valueBool, truth: truth}
}

// evaluate computes a condition with the error nil and the status fixed,
// or returns an unknown value.
func (simulation *statusSimulation) evaluate(expression ast.Expr) simulatedValue {
	expression = ast.Unparen(expression)
	if value := simulation.info.Types[expression].Value; value != nil {
		switch value.Kind() {
		case constant.Bool:
			return valueOf(constant.BoolVal(value))
		case constant.Int:
			number, exact := constant.Int64Val(value)
			if exact {
				return simulatedValue{kind: valueInt, number: number}
			}
		}
		return simulatedValue{}
	}
	if simulation.info.Types[expression].IsNil() {
		return simulatedValue{kind: valueNil}
	}
	if simulation.status(expression) {
		return simulatedValue{kind: valueInt, number: simulation.code}
	}
	switch expression := expression.(type) {
	case *ast.Ident:
		object := simulation.info.Uses[expression]
		if object == simulation.retry.failed {
			return simulatedValue{kind: valueNil}
		}
		// A response that came with a nil error is not nil.
		if simulation.tracked[object] && httpResponse(object.Type()) {
			return simulatedValue{kind: valueNonNil}
		}
	case *ast.CallExpr:
		// errors.Is and errors.As are false for the nil error of an
		// attempt that succeeded.
		function := staticCalleeFunc(simulation.info, expression)
		if function != nil &&
			function.Pkg() != nil &&
			function.Pkg().Path() == "errors" &&
			(function.Name() == "Is" || function.Name() == "As") &&
			simulation.evaluate(expression.Args[0]).kind == valueNil {
			return valueOf(false)
		}
	case *ast.UnaryExpr:
		if value := simulation.evaluate(expression.X);
			expression.Op == token.NOT && value.kind == valueBool {
			return valueOf(!value.truth)
		}
	case *ast.BinaryExpr:
		return simulation.binary(expression)
	}
	return simulatedValue{}
}

func (simulation *statusSimulation) binary(expression *ast.BinaryExpr) simulatedValue {
	left := simulation.evaluate(expression.X)
	right := simulation.evaluate(expression.Y)
	switch expression.Op {
	case token.LAND, token.LOR:
		short := expression.Op == token.LOR
		if left.kind == valueBool && left.truth == short ||
			right.kind == valueBool && right.truth == short {
			return valueOf(short)
		}
		if left.kind == valueBool && right.kind == valueBool {
			return valueOf(!short)
		}
		return simulatedValue{}
	case token.EQL, token.NEQ:
		nilness := func(value simulatedValue) bool {
			return value.kind == valueNil || value.kind == valueNonNil
		}
		if nilness(left) && nilness(right) {
			return valueOf((left.kind == right.kind) == (expression.Op == token.EQL))
		}
	}
	if left.kind != valueInt || right.kind != valueInt {
		return simulatedValue{}
	}
	switch expression.Op {
	case token.EQL:
		return valueOf(left.number == right.number)
	case token.NEQ:
		return valueOf(left.number != right.number)
	case token.LSS:
		return valueOf(left.number < right.number)
	case token.LEQ:
		return valueOf(left.number <= right.number)
	case token.GTR:
		return valueOf(left.number > right.number)
	case token.GEQ:
		return valueOf(left.number >= right.number)
	case token.QUO:
		if right.number != 0 {
			return simulatedValue{kind: valueInt, number: left.number / right.number}
		}
	case token.ADD:
		return simulatedValue{kind: valueInt, number: left.number + right.number}
	case token.SUB:
		return simulatedValue{kind: valueInt, number: left.number - right.number}
	}
	return simulatedValue{}
}
