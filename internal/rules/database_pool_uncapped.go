package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

type databasePoolUncappedRule struct{}

// NewDatabasePoolUncappedRule constructs the opt-in rule that reports
// connection pools opened without an explicit connection cap.
func NewDatabasePoolUncappedRule() Rule {
	return databasePoolUncappedRule{}
}

func (databasePoolUncappedRule) Metadata() Metadata {
	return Metadata{
		ID: "database-pool-uncapped",
		Summary: "detects connection pools opened without an explicit connection cap",
		Documentation: "database/sql opens an unlimited number of connections by default, and pgxpool caps a pool at the larger of four and the number of CPUs unless the configuration or the connection string says otherwise. Neither default is tied to what the Postgres server allows, so several replicas under load can exceed max_connections and every new connection fails. This opt-in rule reports sql.Open and sql.OpenDB results that never receive SetMaxOpenConns in the opening function, pgxpool.NewWithConfig calls whose configuration never has MaxConns assigned in that function, and pgxpool.New calls whose connection string is not a constant naming pool_max_conns.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"The cap must be set in the same function that opens the pool; a pool whose cap is set by the caller, or carried in a connection string read from configuration, is reported.",
			"A database/sql pool whose result is not assigned to a local identifier, for example one returned directly, is reported because no SetMaxOpenConns call can be matched to it.",
			"Test files are excluded: a pool opened by a test lives for one test and is sized by the test database, not by production load.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Cap the pool explicitly",
				Incorrect: "config, err := pgxpool.ParseConfig(dsn)\nif err != nil { return nil, err }\nreturn pgxpool.NewWithConfig(ctx, config)",
				Correct: "config, err := pgxpool.ParseConfig(dsn)\nif err != nil { return nil, err }\nconfig.MaxConns = maxConns\nreturn pgxpool.NewWithConfig(ctx, config)",
			},
		},
	}
}

func (databasePoolUncappedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Body() == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"database-pool-uncapped requires a complete control-flow context",
		)
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	body := ctx.Body()
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested || failure != nil {
				return false
			}
			call, _ := node.(*ast.CallExpr)
			if call == nil || !uncappedPoolOpen(info, body, call) {
				return true
			}
			range_, err := ctx.Range(call)
			failure = err
			findings = append(
				findings,
				Finding{
					MessageKey: "pool-uncapped",
					Message: "connection pool is opened without an explicit connection cap",
					Range: range_,
					Help: "set SetMaxOpenConns, pgxpool.Config.MaxConns or pool_max_conns to a value sized against the server's max_connections",
				},
			)
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

func uncappedPoolOpen(info *types.Info, body *ast.BlockStmt, call *ast.CallExpr) bool {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil || function.Signature().Recv() != nil {
		return false
	}
	switch function.Pkg().Path() + "." + function.Name() {
	case "database/sql.Open", "database/sql.OpenDB":
		database := poolResultObject(info, body, call)
		return database == nil ||
			!bodyCallsMethodOn(info, body, database, "SetMaxOpenConns")
	case pgxpoolPackagePath + ".NewWithConfig":
		return len(call.Args) == 2 &&
			!bodyAssignsField(
				info,
				body,
				expressionRootObject(info, call.Args[1]),
				"MaxConns",
			)
	case pgxpoolPackagePath + ".New":
		dsn, constant := constantStringValue(info, call.Args[len(call.Args) - 1])
		return !constant || !strings.Contains(dsn, "pool_max_conns")
	default:
		return false
	}
}

// assignedObject returns the local variable that receives the first result
// of call in an assignment or initialized declaration within body.
func poolResultObject(info *types.Info, body *ast.BlockStmt, call *ast.CallExpr) types.Object {
	var result types.Object
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			statement, _ := node.(ast.Stmt)
			acquisition, found := localCallAcquisitionAtStatement(statement)
			if found && acquisition.call == call && acquisition.identifiers[0] != nil {
				result = info.ObjectOf(acquisition.identifiers[0])
			}
			return result == nil
		},
	)
	return result
}

func bodyCallsMethodOn(
	info *types.Info,
	body *ast.BlockStmt,
	object types.Object,
	name string,
) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			call, _ := node.(*ast.CallExpr)
			selector, _ := ast.Unparen(callFun(call)).(*ast.SelectorExpr)
			found = found ||
				selector != nil &&
					selector.Sel.Name == name &&
					directObject(info, selector.X) == object
			return !found
		},
	)
	return found
}

// bodyAssignsField reports whether body assigns the named field on a value
// rooted at object, such as config.MaxConns = n.
func bodyAssignsField(
	info *types.Info,
	body *ast.BlockStmt,
	object types.Object,
	field string,
) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			assignment, _ := node.(*ast.AssignStmt)
			if assignment != nil {
				for _, target := range assignment.Lhs {
					selector, _ := ast.Unparen(target).(*ast.SelectorExpr)
					found = found ||
						object != nil &&
							selector != nil &&
							selector.Sel.Name == field &&
							expressionRootObject(info, selector.X) ==
								object
				}
			}
			return !found
		},
	)
	return found
}
