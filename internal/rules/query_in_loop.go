package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type queryInLoopRule struct{}

// NewQueryInLoopRule constructs the rule for database round trips made once
// per loop iteration.
func NewQueryInLoopRule() Rule {
	return queryInLoopRule{}
}

func (queryInLoopRule) Metadata() Metadata {
	return Metadata{
		ID: "query-in-loop",
		Summary: "detects database queries issued once per loop iteration",
		Documentation: "A database query inside a loop costs one network round trip per iteration: the N+1 query pattern. Latency and database load then grow with the size of the input, and a list that is small in tests can be large in production. One query that handles the whole set, such as WHERE id = ANY($1), a multi-row INSERT, COPY, or a pgx.Batch, does the same work in one round trip.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetNursery},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt, NodeRangeStmt},
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"Only direct calls of Query, QueryContext, QueryRow, QueryRowContext, Exec, and ExecContext on database/sql DB, Tx, and Stmt, the Context variants on database/sql Conn, and Query, QueryRow, and Exec on pgx v5 Conn and Tx and pgxpool Pool, Conn, and Tx are recognized; queries made through wrappers, interfaces declared elsewhere, method expressions, or other libraries are not.",
			"Loops with a statically small bound are not reported: ranges over composite literals, arrays, integer constants, and package-level variables, and counter loops that start at an integer constant and compare the counter with another integer constant at most 100 away. Retry loops with a run-time bound, migrations over a dynamic statement list, and other loops whose size is known only at run time are still reported.",
			"Worker loops are not reported when they range over a channel or have no condition; polling loops with a condition, such as for ctx.Err() == nil, are still reported.",
			"A query inside a function literal is reported only when the literal is called where it appears, outside go and defer statements; other literals may run elsewhere.",
			"No fix is offered because batching changes the query and its error handling.",
		},
		Examples: []Example{
			{
				Title: "Load the whole set in one query",
				Incorrect: "for _, id := range ids {\n\trow := db.QueryRowContext(ctx, \"SELECT name FROM users WHERE id = $1\", id)\n\t// scan row\n}",
				Correct: "rows, err := db.QueryContext(ctx, \"SELECT id, name FROM users WHERE id = ANY($1)\", ids)",
			},
		},
	}
}

func (queryInLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("query-in-loop requires type information")
	}
	checker := queryLoopChecker{info: ctx.Info()}
	var body *ast.BlockStmt
	switch loop := node.(type) {
	case *ast.ForStmt:
		body = loop.Body
	case *ast.RangeStmt:
		body = loop.Body
	default:
		return nil, fmt.Errorf("query-in-loop requires a loop statement")
	}
	if !checker.unbounded(node) {
		return nil, nil
	}
	findings := make([]Finding, 0)
	immediate := immediatelyCalledLiterals(body)
	var walkErr error
	ast.Inspect(
		body,
		func(child ast.Node) bool {
			if walkErr != nil {
				return false
			}
			switch value := child.(type) {
			case *ast.FuncLit:
				return immediate[value]
			case *ast.ForStmt, *ast.RangeStmt:
				// A nested loop that is itself reported owns its queries.
				return !checker.unbounded(value)
			case *ast.CallExpr:
				method := checker.queryMethod(value)
				if method == "" {
					return true
				}
				selector := ast.Unparen(value.Fun).(*ast.SelectorExpr)
				range_, err := ctx.PositionRange(selector.Sel.Pos(), value.End())
				if err != nil {
					walkErr = err
					return false
				}
				findings = append(
					findings,
					Finding{
						MessageKey: "query-in-loop",
						Message: fmt.Sprintf(
							"%s runs a database round trip on every loop iteration",
							method,
						),
						Range: range_,
						Help: "load or write the whole set in one query, for example with = ANY($1), a multi-row statement, COPY, or pgx.Batch",
					},
				)
			}
			return true
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// immediatelyCalledLiterals returns the function literals under node that are
// called where they appear, outside go and defer statements, so they run once
// per loop iteration.
func immediatelyCalledLiterals(node ast.Node) map[*ast.FuncLit]bool {
	scheduled := make(map[*ast.CallExpr]bool)
	immediate := make(map[*ast.FuncLit]bool)
	ast.Inspect(
		node,
		func(child ast.Node) bool {
			switch value := child.(type) {
			case *ast.GoStmt:
				scheduled[value.Call] = true
			case *ast.DeferStmt:
				scheduled[value.Call] = true
			case *ast.CallExpr:
				if literal, ok := ast.Unparen(value.Fun).(*ast.FuncLit);
					ok && !scheduled[value] {
					immediate[literal] = true
				}
			}
			return true
		},
	)
	return immediate
}

type queryLoopChecker struct {
	info *types.Info
}

var queryLoopMethods = map[string]map[string]map[string]bool{
	"database/sql": {
		"DB": sqlQueryMethods,
		"Tx": sqlQueryMethods,
		"Conn": sqlQueryMethods,
		"Stmt": sqlQueryMethods,
	},
	"github.com/jackc/pgx/v5": {"Conn": pgxQueryMethods, "Tx": pgxQueryMethods},
	"github.com/jackc/pgx/v5/pgxpool": {
		"Pool": pgxQueryMethods,
		"Conn": pgxQueryMethods,
		"Tx": pgxQueryMethods,
	},
}

var sqlQueryMethods = map[string]bool{
	"Query": true,
	"QueryContext": true,
	"QueryRow": true,
	"QueryRowContext": true,
	"Exec": true,
	"ExecContext": true,
}

var pgxQueryMethods = map[string]bool{"Query": true, "QueryRow": true, "Exec": true}

// queryMethod returns the qualified method name when the call is a
// recognized database query method, and an empty string otherwise.
func (c queryLoopChecker) queryMethod(call *ast.CallExpr) string {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return ""
	}
	selection := c.info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return ""
	}
	function, _ := selection.Obj().(*types.Func)
	if function == nil {
		return ""
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return ""
	}
	receiver := types.Unalias(signature.Recv().Type())
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = types.Unalias(pointer.Elem())
	}
	named, _ := receiver.(*types.Named)
	if named == nil || named.Obj() == nil || named.Obj().Pkg() == nil {
		return ""
	}
	path := named.Obj().Pkg().Path()
	if queryLoopMethods[path][named.Obj().Name()][function.Name()] {
		return named.Obj().Pkg().Name() + "." + named.Obj().Name() + "." + function.Name()
	}
	return ""
}

// unbounded reports whether the loop iterates over a set whose size is not
// statically small: it does not range over a composite literal, array,
// channel, integer constant, or package-level variable, it has a condition,
// and it is not a counter loop between two close integer constants.
func (c queryLoopChecker) unbounded(node ast.Node) bool {
	switch loop := node.(type) {
	case *ast.RangeStmt:
		subject := ast.Unparen(loop.X)
		if _, literal := subject.(*ast.CompositeLit); literal {
			return false
		}
		typeAndValue := c.info.Types[subject]
		if typeAndValue.Value != nil {
			return false
		}
		if typeAndValue.Type != nil {
			switch underlying := typeAndValue.Type.Underlying().(type) {
			case *types.Array, *types.Chan:
				// A channel delivers one message at a time to a worker
				// loop, which cannot batch a set it does not have.
				return false
			case *types.Pointer:
				if _, array := underlying.Elem().Underlying().(*types.Array);
					array {
					return false
				}
			}
		}
		if c.packageVariable(subject) {
			return false
		}
		return true
	case *ast.ForStmt:
		if loop.Cond == nil {
			// A loop without a condition is a polling or worker loop whose
			// iterations are separated by waits, not one pass over a set.
			return false
		}
		return !c.constantCounter(loop)
	default:
		return true
	}
}

// maximumConstantIterations is the largest constant-bounded counter loop the
// rule treats as statically small.
const maximumConstantIterations = 100

// constantCounter reports whether the loop initializes a counter to an
// integer constant and compares that counter with another integer constant
// at most maximumConstantIterations apart, as in for i := 0; i < 3; i++.
func (c queryLoopChecker) constantCounter(loop *ast.ForStmt) bool {
	initialization, _ := loop.Init.(*ast.AssignStmt)
	if initialization == nil || len(initialization.Lhs) != 1 || len(initialization.Rhs) != 1 {
		return false
	}
	counter, _ := ast.Unparen(initialization.Lhs[0]).(*ast.Ident)
	start := c.integerConstant(initialization.Rhs[0])
	condition, _ := ast.Unparen(loop.Cond).(*ast.BinaryExpr)
	if counter == nil || start == nil || condition == nil {
		return false
	}
	switch condition.Op {
	case token.LSS, token.LEQ, token.GTR, token.GEQ, token.NEQ:
	default:
		return false
	}
	object := c.info.ObjectOf(counter)
	var limit constant.Value
	if left, ok := ast.Unparen(condition.X).(*ast.Ident);
		ok && c.info.ObjectOf(left) == object {
		limit = c.integerConstant(condition.Y)
	} else if right, ok := ast.Unparen(condition.Y).(*ast.Ident);
		ok && c.info.ObjectOf(right) == object {
		limit = c.integerConstant(condition.X)
	}
	if object == nil || limit == nil {
		return false
	}
	distance := constant.BinaryOp(limit, token.SUB, start)
	if constant.Sign(distance) < 0 {
		distance = constant.UnaryOp(token.SUB, distance, 0)
	}
	return constant.Compare(distance, token.LEQ, constant.MakeInt64(maximumConstantIterations))
}

func (c queryLoopChecker) integerConstant(expression ast.Expr) constant.Value {
	value := c.info.Types[ast.Unparen(expression)].Value
	if value == nil || value.Kind() != constant.Int {
		return nil
	}
	return value
}

// packageVariable reports whether the expression names a package-level
// variable, directly or through another package.
func (c queryLoopChecker) packageVariable(expression ast.Expr) bool {
	var identifier *ast.Ident
	switch value := expression.(type) {
	case *ast.Ident:
		identifier = value
	case *ast.SelectorExpr:
		if c.info.Selections[value] != nil {
			return false
		}
		identifier = value.Sel
	default:
		return false
	}
	variable, _ := c.info.Uses[identifier].(*types.Var)
	return variable != nil &&
		!variable.IsField() &&
		variable.Pkg() != nil &&
		variable.Parent() == variable.Pkg().Scope()
}
