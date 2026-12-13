package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

type logAndReturnErrorRule struct{}

// NewLogAndReturnErrorRule constructs the rule for errors that are both
// logged and returned on the same path.
func NewLogAndReturnErrorRule() Rule {
	return logAndReturnErrorRule{}
}

// logAndReturnStandardFunctions lists the logging functions, and the methods
// of log.Logger and slog.Logger, that return to their caller.
var logAndReturnStandardFunctions = map[string][]string{
	"log": {"Print", "Printf", "Println"},
	"log/slog": {
		"Debug",
		"DebugContext",
		"Error",
		"ErrorContext",
		"Info",
		"InfoContext",
		"Log",
		"LogAttrs",
		"Warn",
		"WarnContext",
	},
}

// logAndReturnLoggerTypes names the third-party logger types whose leveled
// methods count as logging, such as zap's Logger and SugaredLogger and
// logrus's Logger and Entry.
var logAndReturnLoggerTypes = []string{"Entry", "Logger", "SugaredLogger"}

var logAndReturnLoggerMethods = []string{
	"Debug",
	"DebugContext",
	"Debugf",
	"Debugln",
	"Debugw",
	"Error",
	"ErrorContext",
	"Errorf",
	"Errorln",
	"Errorw",
	"Info",
	"InfoContext",
	"Infof",
	"Infoln",
	"Infow",
	"Log",
	"Logf",
	"Logln",
	"Logw",
	"Print",
	"Printf",
	"Println",
	"Trace",
	"Tracef",
	"Traceln",
	"Warn",
	"WarnContext",
	"Warnf",
	"Warning",
	"Warningf",
	"Warningln",
	"Warnln",
	"Warnw",
}

func (logAndReturnErrorRule) Metadata() Metadata {
	return Metadata{
		ID: "log-and-return-error",
		Summary: "detects errors that are logged and then returned",
		Documentation: "An error should be handled once. Logging an error and then returning it, wrapped or not, hands the same failure to a caller that will usually log it again, so one fault produces several log entries at different layers and the logs no longer say where it was handled. Either handle the error where it is logged, or return it with context and let the caller decide. The rule reports a logging call followed by a return of the error in the same block, and a logging call inside an if, switch, select, or nested block when every path from it leaves that statement and reaches a later return of the error in the enclosing block. The Uber and Google style guides, Dave Cheney, Ardan Labs, and 100 Go Mistakes #52 all give this guidance.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBlockStmt, NodeCaseClause, NodeCommClause},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"A logging call is followed to a return in the same block, or out of if, switch, select, and nested blocks to a return in an enclosing block; a log inside a loop or a labeled statement is not followed out of it, a bare return of named results is not followed, and a log call in a helper is not recognized.",
			"A log in a branch is reported only when no path from it to the later return contains a return, continue, goto, or fallthrough statement, a labeled break, a break that leaves a loop or the block holding the return, a call to panic or a selector call named Exit, Fatal*, Panic*, FailNow, Skip*, or Goexit, a loop without a condition, an empty select, or a write to the variable outside function literals; any of these suppresses the report even when it cannot change the outcome.",
			"A variable may change out of sight when it is package-level, its address is taken anywhere in the file, or a function literal in the file assigns it. A log of such a variable in a branch is never followed. In the same block it is not reported when the variable is a named result of a function in the file, since a deferred call such as ignoreClosed(&err) or func() { err = nil }() may clear it after the return, or when a call other than a conversion, a channel receive or send, a select with cases, or a range over a channel or a function runs between the log and the return, including a call in the return results that does not take the variable; any of these suppresses the report, even when it cannot change the variable. A log in the same block or a branch is also not reported when the return writes the error into a result variable of the enclosing function that may change out of sight, such as a named result that a deferred func() { err = nil }() or ignoreClosed(&err) may clear, whatever variable is logged.",
			"Logs in the init statement or condition of an if or switch, and logs in defer or go statements, are not followed out of a branch.",
			"Logging calls are the log and log/slog functions, the log.Logger and slog.Logger methods, and leveled methods such as Error, Errorf, Errorln, Errorw, Warn, Info, Debug, and Trace on types or interfaces named Logger, SugaredLogger, or Entry, including an error passed earlier in the chain as in logger.With(\"err\", err).Error(...); third-party package-level functions such as logrus.Errorf, interfaces that only embed another logger interface, and builders such as zerolog events are not recognized.",
			"Any statement list is checked, not only an if err != nil body, so logging a possibly nil error and then returning it is reported too.",
			"Error-typed struct fields are not followed, and an error variable that is reassigned or has its address taken between the logging call and the return is treated as a different error.",
			"A returned result counts when it has an error type and mentions the logged error variable, and the result variable it is written into cannot change out of sight, so a return that converts the error into a different error built from it is reported.",
			"No fix is offered because whether to keep the log or the return is a design decision.",
		},
		Examples: []Example{
			{
				Title: "Return the error with context instead of logging it",
				Incorrect: "if err != nil { log.Printf(\"load config: %v\", err); return fmt.Errorf(\"load config: %w\", err) }",
				Correct: "if err != nil { return fmt.Errorf(\"load config: %w\", err) }",
			},
		},
	}
}

func (logAndReturnErrorRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("log-and-return-error requires type information")
	}
	info := ctx.Info()
	var statements []ast.Stmt
	switch value := node.(type) {
	case *ast.BlockStmt:
		statements = value.List
	case *ast.CaseClause:
		statements = value.Body
	case *ast.CommClause:
		statements = value.Body
	default:
		return nil, fmt.Errorf("log-and-return-error received unsupported node %T", node)
	}
	type logged struct {
		call *ast.CallExpr
		name string
		// outOfSight marks a variable that a call may change without a
		// visible write, so a call before the return drops the entry.
		outOfSight bool
	}
	loggedErrors := make(map[types.Object]logged)
	var order []types.Object
	// branchLogs holds logging calls nested in an earlier if, switch,
	// select, or block statement of this list from which every path falls
	// out of that statement and reaches the current one.
	var branchLogs []logAndReturnBranchLog
	findings := make([]Finding, 0)
	for _, statement := range statements {
		_, returns := statement.(*ast.ReturnStmt)
		branchLogs = slices.DeleteFunc(
			branchLogs,
			func(entry logAndReturnBranchLog) bool {
				if returns {
					return slices.Contains(
						errorVariablesWritten(info, statement),
						entry.object,
					)
				}
				return !logAndReturnPassesThrough(
					info,
					statement,
					entry.object,
					false,
				)
			},
		)
		for _, object := range errorVariablesWritten(info, statement) {
			if _, seen := loggedErrors[object]; seen {
				delete(loggedErrors, object)
				order = slices.DeleteFunc(
					order,
					func(candidate types.Object) bool {
						return candidate == object
					},
				)
			}
		}
		if !returns {
			order = slices.DeleteFunc(
				order,
				func(object types.Object) bool {
					if !loggedErrors[object].outOfSight ||
						!logAndReturnCallsIn(info, statement, nil) {
						return false
					}
					delete(loggedErrors, object)
					return true
				},
			)
		}
		switch value := statement.(type) {
		case *ast.IfStmt,
			*ast.SwitchStmt,
			*ast.TypeSwitchStmt,
			*ast.SelectStmt,
			*ast.BlockStmt:
			for _, entry := range logAndReturnFallingOut(info, value, false) {
				if !logAndReturnOutOfSight(ctx, entry.object) {
					branchLogs = append(branchLogs, entry)
				}
			}
		case *ast.ExprStmt:
			call, _ := ast.Unparen(value.X).(*ast.CallExpr)
			if call == nil || !logAndReturnLoggingCall(info, call) {
				continue
			}
			for _, argument := range append([]ast.Expr{call.Fun}, call.Args...) {
				for _, identifier := range errorVariablesIn(info, argument) {
					object := info.Uses[identifier]
					if logAndReturnNamedResult(ctx, object) &&
						logAndReturnOutOfSight(ctx, object) {
						continue
					}
					if _, seen := loggedErrors[object]; !seen {
						loggedErrors[object] = logged{
							call: call,
							name: identifier.Name,
							outOfSight: logAndReturnOutOfSight(
								ctx,
								object,
							),
						}
						order = append(order, object)
					}
				}
			}
		case *ast.ReturnStmt:
			returned := make(map[types.Object]bool)
			resultVariables := logAndReturnResultVariables(ctx)[value]
			for index, result := range value.Results {
				if !isErrorType(info.TypeOf(result)) ||
					logAndReturnOutOfSight(ctx, resultVariables.At(index)) {
					continue
				}
				for _, identifier := range errorVariablesIn(info, result) {
					returned[info.Uses[identifier]] = true
				}
			}
			candidates := make([]logAndReturnBranchLog, 0, len(order) + len(branchLogs))
			for _, object := range order {
				entry := loggedErrors[object]
				if entry.outOfSight && logAndReturnCallsIn(info, value, object) {
					continue
				}
				candidates = append(
					candidates,
					logAndReturnBranchLog{
						call: entry.call,
						object: object,
						name: entry.name,
					},
				)
			}
			candidates = append(candidates, branchLogs...)
			reported := make(map[*ast.CallExpr]bool)
			for _, entry := range candidates {
				if !returned[entry.object] || reported[entry.call] {
					continue
				}
				reported[entry.call] = true
				range_, err := ctx.Range(entry.call)
				if err != nil {
					return nil, err
				}
				findings = append(
					findings,
					Finding{
						MessageKey: "log-and-return-error",
						Message: fmt.Sprintf(
							"error %s is logged and then returned",
							entry.name,
						),
						Range: range_,
						Help: "handle the error once: either log it and stop, or return it with context and let the caller log it",
					},
				)
			}
			return findings, nil
		}
	}
	return findings, nil
}

// logAndReturnBranchLog is a logging call of an error variable.
type logAndReturnBranchLog struct {
	call *ast.CallExpr
	object types.Object
	name string
}

// logAndReturnFallingOut returns the logging calls of error variables
// nested in an if, switch, select, or block statement from which every
// path completes the statement without writing the logged variable or
// leaving by a return, a branch, or a call that does not return. Loops and
// labeled statements are not entered. When breakable is true the statement
// sits in a clause of a switch, type switch, or select being followed, so
// an unlabeled break that leaves that clause also completes the statement
// being followed; the statements it skips still filter the log, which can
// only drop a report.
func logAndReturnFallingOut(
	info *types.Info,
	statement ast.Stmt,
	breakable bool,
) []logAndReturnBranchLog {
	var lists [][]ast.Stmt
	switch value := statement.(type) {
	case *ast.IfStmt:
		lists = append(lists, value.Body.List)
		if value.Else != nil {
			lists = append(lists, []ast.Stmt{value.Else})
		}
	case *ast.SwitchStmt:
		lists = logAndReturnClauseBodies(value.Body)
		breakable = true
	case *ast.TypeSwitchStmt:
		lists = logAndReturnClauseBodies(value.Body)
		breakable = true
	case *ast.SelectStmt:
		lists = logAndReturnClauseBodies(value.Body)
		breakable = true
	case *ast.BlockStmt:
		lists = append(lists, value.List)
	}
	var falling []logAndReturnBranchLog
	for _, list := range lists {
		var pending []logAndReturnBranchLog
		for _, nested := range list {
			pending = slices.DeleteFunc(
				pending,
				func(entry logAndReturnBranchLog) bool {
					return !logAndReturnPassesThrough(
						info,
						nested,
						entry.object,
						breakable,
					)
				},
			)
			pending = append(
				pending,
				logAndReturnFallingOut(info, nested, breakable)...,
			)
			pending = append(pending, logAndReturnLoggedErrors(info, nested)...)
		}
		falling = append(falling, pending...)
	}
	return falling
}

func logAndReturnClauseBodies(body *ast.BlockStmt) [][]ast.Stmt {
	lists := make([][]ast.Stmt, 0, len(body.List))
	for _, clause := range body.List {
		switch value := clause.(type) {
		case *ast.CaseClause:
			lists = append(lists, value.Body)
		case *ast.CommClause:
			lists = append(lists, value.Body)
		}
	}
	return lists
}

// logAndReturnLoggedErrors returns the error variables that a logging call
// statement logs.
func logAndReturnLoggedErrors(info *types.Info, statement ast.Stmt) []logAndReturnBranchLog {
	expression, _ := statement.(*ast.ExprStmt)
	if expression == nil {
		return nil
	}
	call, _ := ast.Unparen(expression.X).(*ast.CallExpr)
	if call == nil || !logAndReturnLoggingCall(info, call) {
		return nil
	}
	var logged []logAndReturnBranchLog
	for _, argument := range append([]ast.Expr{call.Fun}, call.Args...) {
		for _, identifier := range errorVariablesIn(info, argument) {
			logged = append(
				logged,
				logAndReturnBranchLog{
					call: call,
					object: info.Uses[identifier],
					name: identifier.Name,
				},
			)
		}
	}
	return logged
}

// logAndReturnPassesThrough reports whether every path through the
// statement completes it with the variable unchanged: the statement has no
// return or branch statement other than a break that leaves a switch, type
// switch, or select, no call that does not return, no loop without a
// condition, no empty select, and does not assign the variable or take its
// address outside function literals. An unlabeled break outside any such
// statement within this one counts as leaving one only when breakable is
// true.
func logAndReturnPassesThrough(
	info *types.Info,
	statement ast.Stmt,
	object types.Object,
	breakable bool,
) bool {
	allowed := logAndReturnSwitchBreaks(statement, breakable)
	passes := true
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				// Writes in function literals are excluded file-wide by
				// logAndReturnOutOfSight, and their returns and branches
				// are their own.
				return false
			case *ast.ReturnStmt:
				passes = false
			case *ast.BranchStmt:
				passes = passes && allowed[value]
			case *ast.ForStmt:
				passes = passes && value.Cond != nil
			case *ast.SelectStmt:
				passes = passes && len(value.Body.List) != 0
			case *ast.CallExpr:
				passes = passes && !callEndsControl(info, value)
			}
			return passes
		},
	)
	return passes && !slices.Contains(errorVariablesWritten(info, statement), object)
}

// logAndReturnSwitchBreaks returns the unlabeled break statements in the
// statement whose target is a switch, type switch, or select: the nearest
// enclosing such statement or loop within it is not a loop, or there is
// none and breakable is true. Function literals are not entered.
func logAndReturnSwitchBreaks(statement ast.Stmt, breakable bool) map[*ast.BranchStmt]bool {
	allowed := make(map[*ast.BranchStmt]bool)
	var walk func(ast.Node, bool)
	walk = func(root ast.Node, breakable bool) {
		ast.Inspect(
			root,
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.FuncLit:
					return false
				case *ast.ForStmt:
					walk(value.Body, false)
					return false
				case *ast.RangeStmt:
					walk(value.Body, false)
					return false
				case *ast.SwitchStmt:
					walk(value.Body, true)
					return false
				case *ast.TypeSwitchStmt:
					walk(value.Body, true)
					return false
				case *ast.SelectStmt:
					walk(value.Body, true)
					return false
				case *ast.BranchStmt:
					allowed[value] = breakable &&
						value.Tok == token.BREAK &&
						value.Label == nil
				}
				return true
			},
		)
	}
	walk(statement, breakable)
	return allowed
}

// logAndReturnOutOfSight reports whether a call between a log and a later
// return may change the variable without a visible write: a package-level
// variable, which any function may assign, a variable whose address is
// taken anywhere in the file, which a callee may write through, or a
// variable that a function literal of the file assigns, which a call may
// run. A log of such a variable in a branch is not followed; in the same
// list it is dropped when a call runs between the log and the return or
// the variable is a named result.
func logAndReturnOutOfSight(ctx *TypesContext, object types.Object) bool {
	if object.Pkg() != nil && object.Parent() == object.Pkg().Scope() {
		return true
	}
	return ctx.memoized(
		"log-and-return-error-out-of-sight",
		func() any {
			changed := make(map[types.Object]bool)
			ast.Inspect(
				ctx.Syntax(),
				func(node ast.Node) bool {
					switch value := node.(type) {
					case *ast.FuncLit:
						// errorVariablesWritten stops at nested literals,
						// which this walk visits in turn.
						for _, written := range
							errorVariablesWritten(
								ctx.Info(),
								value.Body,
							) {
							changed[written] = true
						}
					case *ast.UnaryExpr:
						identifier, _ := ast.Unparen(value.X).(*ast.Ident)
						if value.Op == token.AND && identifier != nil {
							changed[ctx.Info().ObjectOf(
								identifier,
							)] = true
						}
					}
					return true
				},
			)
			return changed
		},
	).(map[types.Object]bool)[object]
}

// logAndReturnNamedResult reports whether the variable is a named result
// of a function in the file, which a deferred call may change after the
// return statement sets it.
func logAndReturnNamedResult(ctx *TypesContext, object types.Object) bool {
	return ctx.memoized(
		"log-and-return-error-named-results",
		func() any {
			results := make(map[types.Object]bool)
			ast.Inspect(
				ctx.Syntax(),
				func(node ast.Node) bool {
					function, _ := node.(*ast.FuncType)
					if function != nil && function.Results != nil {
						for _, field := range function.Results.List {
							for _, name := range field.Names {
								results[ctx.Info().Defs[name]] = true
							}
						}
					}
					return true
				},
			)
			return results
		},
	).(map[types.Object]bool)[object]
}

// logAndReturnResultVariables maps each return statement in the file to
// the result variables of its innermost enclosing function. A return
// writes each result into its variable, so a result whose variable is out
// of sight, such as a named result that a deferred literal or a callee
// given its address clears, may never reach the caller.
func logAndReturnResultVariables(ctx *TypesContext) map[*ast.ReturnStmt]*types.Tuple {
	return ctx.memoized(
		"log-and-return-error-result-variables",
		func() any {
			results := make(map[*ast.ReturnStmt]*types.Tuple)
			ast.Inspect(
				ctx.Syntax(),
				func(node ast.Node) bool {
					var signature types.Type
					switch value := node.(type) {
					case *ast.FuncDecl:
						signature = ctx.Info().Defs[value.Name].Type()
					case *ast.FuncLit:
						signature = ctx.Info().TypeOf(value)
					default:
						return true
					}
					// The file walk is pre-order, so a nested function
					// literal is visited after its enclosing function and
					// overwrites the entries of its own returns.
					ast.Inspect(
						node,
						func(nested ast.Node) bool {
							if statement, ok := nested.(*ast.ReturnStmt);
								ok {
								results[statement] = signature.(*types.Signature).Results()
							}
							return true
						},
					)
					return true
				},
			)
			return results
		},
	).(map[*ast.ReturnStmt]*types.Tuple)
}

// logAndReturnCallsIn reports whether the node contains a call, other than
// a conversion, outside function literals, or a step that lets other code
// run as a call does: a channel receive or send, a select with cases, or a
// range over a channel or a function. With an object, a call whose
// arguments or receiver use the object is skipped, because the value is
// read before that call runs, but calls nested inside it still count.
func logAndReturnCallsIn(info *types.Info, node ast.Node, object types.Object) bool {
	found := false
	ast.Inspect(
		node,
		func(child ast.Node) bool {
			switch value := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.UnaryExpr:
				found = found || value.Op == token.ARROW
			case *ast.SendStmt:
				found = true
			case *ast.SelectStmt:
				found = found || len(value.Body.List) != 0
			case *ast.RangeStmt:
				switch info.TypeOf(value.X).Underlying().(type) {
				case *types.Chan, *types.Signature:
					found = true
				}
			case *ast.CallExpr:
				if info.Types[value.Fun].IsType() {
					return true
				}
				found = found ||
					!slices.ContainsFunc(
						errorVariablesIn(info, value),
						func(identifier *ast.Ident) bool {
							return info.Uses[identifier] == object
						},
					)
			}
			return !found
		},
	)
	return found
}

// errorVariablesIn returns the identifiers in the expression that use a
// variable of an error type, without entering function literals.
func errorVariablesIn(info *types.Info, expression ast.Expr) []*ast.Ident {
	var identifiers []*ast.Ident
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.Ident:
				variable, _ := info.Uses[value].(*types.Var)
				if variable != nil &&
					!variable.IsField() &&
					isErrorType(variable.Type()) {
					identifiers = append(identifiers, value)
				}
			}
			return true
		},
	)
	return identifiers
}

// errorVariablesWritten returns the error-typed variables that the statement
// may replace: assignment and range targets and operands of &, without
// entering function literals.
func errorVariablesWritten(info *types.Info, statement ast.Stmt) []types.Object {
	var written []types.Object
	record := func(expression ast.Expr) {
		identifier, _ := ast.Unparen(expression).(*ast.Ident)
		if identifier == nil {
			return
		}
		if variable, _ := info.ObjectOf(identifier).(*types.Var); variable != nil {
			written = append(written, variable)
		}
	}
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.AssignStmt:
				for _, target := range value.Lhs {
					record(target)
				}
			case *ast.RangeStmt:
				if value.Key != nil {
					record(value.Key)
				}
				if value.Value != nil {
					record(value.Value)
				}
			case *ast.UnaryExpr:
				if value.Op == token.AND {
					record(value.X)
				}
			}
			return true
		},
	)
	return written
}

func logAndReturnLoggingCall(info *types.Info, call *ast.CallExpr) bool {
	function, _ := restrictionCallObject(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil || len(call.Args) == 0 {
		return false
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil {
		return false
	}
	if names, found := logAndReturnStandardFunctions[function.Pkg().Path()];
		found && slices.Contains(names, function.Name()) {
		if signature.Recv() == nil {
			return true
		}
		return logAndReturnReceiverName(signature.Recv().Type()) == "Logger"
	}
	if signature.Recv() == nil || !slices.Contains(logAndReturnLoggerMethods, function.Name()) {
		return false
	}
	return slices.Contains(
		logAndReturnLoggerTypes,
		logAndReturnReceiverName(signature.Recv().Type()),
	)
}

func logAndReturnReceiverName(receiver types.Type) string {
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = pointer.Elem()
	}
	named, _ := types.Unalias(receiver).(*types.Named)
	if named == nil {
		return ""
	}
	return named.Obj().Name()
}
