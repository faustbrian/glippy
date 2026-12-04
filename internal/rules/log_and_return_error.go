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
// logged and returned from the same block.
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
		Summary: "detects errors that are logged and then returned from the same block",
		Documentation: "An error should be handled once. Logging an error and then returning it, wrapped or not, hands the same failure to a caller that will usually log it again, so one fault produces several log entries at different layers and the logs no longer say where it was handled. Either handle the error where it is logged, or return it with context and let the caller decide. The Uber and Google style guides, Dave Cheney, Ardan Labs, and 100 Go Mistakes #52 all give this guidance.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBlockStmt, NodeCaseClause, NodeCommClause},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"Only a logging call statement followed by a return statement in the same block is reported; a return after the block, a bare return of named results, or a log call in a helper is not followed.",
			"Logging calls are the log and log/slog functions, the log.Logger and slog.Logger methods, and leveled methods such as Error, Errorf, Errorln, Errorw, Warn, Info, Debug, and Trace on types or interfaces named Logger, SugaredLogger, or Entry, including an error passed earlier in the chain as in logger.With(\"err\", err).Error(...); third-party package-level functions such as logrus.Errorf, interfaces that only embed another logger interface, and builders such as zerolog events are not recognized.",
			"Any statement list is checked, not only an if err != nil body, so logging a possibly nil error and then returning it is reported too.",
			"Error-typed struct fields are not followed, and an error variable that is reassigned or has its address taken between the logging call and the return is treated as a different error.",
			"A returned result counts when it has an error type and mentions the logged error variable, so a return that converts the error into a different error built from it is reported.",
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
	}
	loggedErrors := make(map[types.Object]logged)
	var order []types.Object
	findings := make([]Finding, 0)
	for _, statement := range statements {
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
		switch value := statement.(type) {
		case *ast.ExprStmt:
			call, _ := ast.Unparen(value.X).(*ast.CallExpr)
			if call == nil || !logAndReturnLoggingCall(info, call) {
				continue
			}
			for _, argument := range append([]ast.Expr{call.Fun}, call.Args...) {
				for _, identifier := range errorVariablesIn(info, argument) {
					object := info.Uses[identifier]
					if _, seen := loggedErrors[object]; !seen {
						loggedErrors[object] = logged{
							call: call,
							name: identifier.Name,
						}
						order = append(order, object)
					}
				}
			}
		case *ast.ReturnStmt:
			returned := make(map[types.Object]bool)
			for _, result := range value.Results {
				if !isErrorType(info.TypeOf(result)) {
					continue
				}
				for _, identifier := range errorVariablesIn(info, result) {
					returned[info.Uses[identifier]] = true
				}
			}
			reported := make(map[*ast.CallExpr]bool)
			for _, object := range order {
				entry := loggedErrors[object]
				if !returned[object] || reported[entry.call] {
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
