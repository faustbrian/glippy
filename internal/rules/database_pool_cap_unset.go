package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"
)

type databasePoolCapUnsetRule struct{}

// NewDatabasePoolCapUnsetRule constructs the opt-in rule that reports
// connection pools opened without an explicit connection cap.
func NewDatabasePoolCapUnsetRule() Rule {
	return databasePoolCapUnsetRule{}
}

func (databasePoolCapUnsetRule) Metadata() Metadata {
	return Metadata{
		ID: "database-pool-cap-unset",
		Summary: "detects connection pools opened without an explicit connection cap",
		Documentation: "database/sql, sqlx and pgx's stdlib driver open an unlimited number of connections by default. pgxpool caps a pool at the larger of four and runtime.NumCPU() unless the configuration or the connection string says otherwise, and NumCPU counts the node's cores, not the container's CPU quota, so the same image opens far more connections on a large node. Neither default is tied to what the database server allows, so several replicas under load can exceed its connection limit and every new connection fails. This opt-in rule reports pool constructors whose result never receives SetMaxOpenConns in the opening function, pgxpool configurations that never have MaxConns assigned there, and pgxpool connection strings that are not constants naming pool_max_conns.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"The cap must be set in the same function that opens the pool, on the same identifier or field-selector path that receives it; a pool whose cap is set by the caller, or carried in a connection string read from configuration, is reported.",
			"A pool opened in a function literal must be capped inside that literal; a cap set in the enclosing function is not seen.",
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

func (databasePoolCapUnsetRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf("database-pool-cap-unset requires type information")
	}
	var body *ast.BlockStmt
	switch function := node.(type) {
	case *ast.FuncDecl:
		body = function.Body
	case *ast.FuncLit:
		body = function.Body
	default:
		return nil, fmt.Errorf(
			"database-pool-cap-unset requires a function declaration or literal",
		)
	}
	if body == nil || strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		body,
		func(current ast.Node) bool {
			if _, nested := current.(*ast.FuncLit); nested || failure != nil {
				return false
			}
			call, _ := current.(*ast.CallExpr)
			if call == nil || !poolCapUnset(info, body, call) {
				return true
			}
			range_, err := ctx.Range(call)
			failure = err
			findings = append(
				findings,
				Finding{
					MessageKey: "pool-cap-unset",
					Message: "connection pool is opened without an explicit connection cap",
					Range: range_,
					Help: "set SetMaxOpenConns, pgxpool.Config.MaxConns or pool_max_conns to a value sized against the database server's connection limit",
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

func poolCapUnset(info *types.Info, body *ast.BlockStmt, call *ast.CallExpr) bool {
	constructor, found := databaseConstructorCall(info, call)
	if !found ||
		!constructor.pool ||
		constructor.wraps ||
		len(call.Args) <= constructor.configArgument {
		return false
	}
	switch constructor.capKind {
	case databaseCapSetter:
		path, root := poolResultPath(info, body, call)
		return root == nil ||
			!bodyCallsMethodOnPath(info, body, path, root, "SetMaxOpenConns")
	case databaseCapConfig:
		return !bodyAssignsField(
			info,
			body,
			expressionRootObject(info, call.Args[constructor.configArgument]),
			"MaxConns",
		)
	case databaseCapConnectionString:
		dsn, constant := constantStringValue(info, call.Args[constructor.configArgument])
		return !constant || !strings.Contains(dsn, "pool_max_conns")
	default:
		return false
	}
}

// poolResultPath returns the identifier or field-selector path, and its
// root variable, that receives the first result of call in body.
func poolResultPath(
	info *types.Info,
	body *ast.BlockStmt,
	call *ast.CallExpr,
) (string, types.Object) {
	path := ""
	var root types.Object
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			assignment, _ := node.(*ast.AssignStmt)
			if assignment != nil &&
				len(assignment.Rhs) == 1 &&
				ast.Unparen(assignment.Rhs[0]) == call &&
				stableSelectorPath(assignment.Lhs[0]) {
				path = types.ExprString(ast.Unparen(assignment.Lhs[0]))
				root = expressionRootObject(info, assignment.Lhs[0])
			}
			specification, _ := node.(*ast.ValueSpec)
			if specification != nil &&
				len(specification.Values) == 1 &&
				ast.Unparen(specification.Values[0]) == call {
				path = specification.Names[0].Name
				root = info.ObjectOf(specification.Names[0])
			}
			return root == nil
		},
	)
	return path, root
}

// bodyCallsMethodOnPath reports whether body calls the named method on the
// expression path rooted at root.
func bodyCallsMethodOnPath(
	info *types.Info,
	body *ast.BlockStmt,
	path string,
	root types.Object,
	name string,
) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			call, _ := node.(*ast.CallExpr)
			if call != nil {
				selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
				found = found ||
					selector != nil &&
						selector.Sel.Name == name &&
						poolSetterPath(selector.X, path) &&
						expressionRootObject(info, selector.X) == root
			}
			return !found
		},
	)
	return found
}

// poolSetterPath reports whether expression is the pool path itself or
// the *sql.DB embedded in it, as in db.DB for an sqlx.DB.
func poolSetterPath(expression ast.Expr, path string) bool {
	text := types.ExprString(ast.Unparen(expression))
	return text == path || text == path + ".DB"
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
