package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

type mathRandUseRule struct{}

// NewMathRandUseRule constructs the restriction rule for every call into
// math/rand and math/rand/v2.
func NewMathRandUseRule() Rule {
	return mathRandUseRule{}
}

func (mathRandUseRule) Metadata() Metadata {
	metadata := securityMetadata(
		"math-rand-use",
		"detects calls into math/rand and math/rand/v2",
		"math/rand and math/rand/v2 produce predictable numbers. That is right for jitter, sampling, and shuffling, and wrong for anything that must be unguessable, and a call does not say which it serves. This restriction rule reports every call so that a codebase can require crypto/rand by default and review each math/rand use, as gosec does with G404. The suspicious rule math-rand-token reports the narrow case of characters picked for a token.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"Calls of math/rand and math/rand/v2 package functions and of methods declared in those packages, such as (*rand.Rand).IntN, are reported; a method value taken without a call is not.",
			"Retry jitter, load spreading, and sampling are reported and need a suppression with the reason.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Use crypto/rand",
			Incorrect: "n := rand.IntN(len(codes))",
			Correct: "n, err := rand.Int(rand.Reader, big.NewInt(int64(len(codes)))) // crypto/rand",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (mathRandUseRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"math-rand-use requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	function, _ := typeutil.Callee(ctx.Info(), call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return nil, nil
	}
	path := function.Pkg().Path()
	if path != "math/rand" && path != "math/rand/v2" {
		return nil, nil
	}
	range_, err := ctx.Range(call.Fun)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "math-rand-use",
			Message: path + " produces predictable numbers",
			Range: range_,
			Help: "use crypto/rand, or suppress with the reason the numbers may be predictable",
		},
	}, nil
}

type sqlStringBuildingRule struct{}

// NewSQLStringBuildingRule constructs the restriction rule for any
// non-constant text spliced into a query.
func NewSQLStringBuildingRule() Rule {
	return sqlStringBuildingRule{}
}

func (sqlStringBuildingRule) Metadata() Metadata {
	metadata := securityMetadata(
		"sql-string-building",
		"detects non-constant strings spliced into SQL text",
		"Building SQL with + or fmt.Sprintf from non-constant strings makes the statement depend on how those strings were checked. This restriction rule reports every such splice, identifiers included, so that a codebase can require constant SQL or a reviewed suppression for each dynamic table, schema, or column name, as gosec does with G201 and G202. The suspicious rule sql-value-interpolation reports the narrow case of a value spliced where a query parameter belongs.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"The same queries and builders as sql-value-interpolation are recognized: database/sql, pgx v5, pgxpool, pgx Batch.Queue, and any interface or concrete method shaped like their query methods, followed through +, fmt.Sprintf, and local variables. A query that is entirely a parameter, a field, or the result of a helper function is reported as one non-constant string, except when the whole query is the SQL parameter of a method that is itself shaped like a query method and never assigns that parameter, also as a range key or value, or takes its address; its callers are checked instead.",
			"Operands that are not strings, numeric verbs, strconv results, pgx Identifier.Sanitize results, lib/pq QuoteLiteral and QuoteIdentifier results, strings.Repeat of a constant, and strings.Join with a constant separator of a local slice of placeholder text are not reported.",
			"An operand that one query reaches twice, or that an earlier query in the same function already reaches, is reported once.",
			"A schema or table name validated when a store is built is reported and needs a suppression with the reason.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Keep the SQL constant",
			Incorrect: "rows, err := conn.Query(ctx, \"SELECT id FROM \"+table)",
			Correct: "rows, err := conn.Query(ctx, \"SELECT id FROM orders\")",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (sqlStringBuildingRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"sql-string-building requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	query := sqlQueryArgument(info, call)
	if query == nil {
		return nil, nil
	}
	body := enclosingFunctionBody(ctx.Syntax(), call)
	var holes []ast.Expr
	if body == nil {
		holes = sqlFragmentBuilder{
			info: info,
			call: call,
		}.buildingHoles(query, map[ast.Expr]bool{})
	} else {
		byCall := ctx.memoized(
			fmt.Sprintf("sql-string-building:%d", body.Pos()),
			func() any {
				return sqlBuildingHolesByCall(info, body)
			},
		).(map[*ast.CallExpr][]ast.Expr)
		holes = byCall[call]
	}
	if identifier, ok := ast.Unparen(query).(*ast.Ident); ok {
		if wrapperQuery := wrapperQueryParameter(info, ctx.Syntax(), call);
			wrapperQuery != nil && info.Uses[identifier] == wrapperQuery {
			return nil, nil
		}
	}
	findings := make([]Finding, 0)
	for _, hole := range holes {
		range_, err := ctx.Range(hole)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "sql-string-building",
				Message: "the SQL text includes a non-constant string",
				Range: range_,
				Help: "pass values as query parameters and keep the SQL constant, or suppress with how the string is checked",
			},
		)
	}
	return findings, nil
}

// sqlBuildingHolesByCall walks the query calls of one function body in
// source order, leaving function literals to their own pass, and returns,
// per call, its non-constant, unsafe operands, each reported only at the
// first call that reaches it.
func sqlBuildingHolesByCall(info *types.Info, body *ast.BlockStmt) map[*ast.CallExpr][]ast.Expr {
	byCall := map[*ast.CallExpr][]ast.Expr{}
	reported := map[ast.Expr]bool{}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, literal := node.(*ast.FuncLit); literal {
				return false
			}
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			query := sqlQueryArgument(info, call)
			if query == nil {
				return true
			}
			builder := sqlFragmentBuilder{info: info, body: body, call: call}
			byCall[call] = builder.buildingHoles(query, reported)
			return true
		},
	)
	return byCall
}

// buildingHoles returns the non-constant, unsafe operands of query that are
// not yet in reported, which they then join.
func (b sqlFragmentBuilder) buildingHoles(query ast.Expr, reported map[ast.Expr]bool) []ast.Expr {
	holes := make([]ast.Expr, 0)
	for _, fragment := range b.fragments(query, 0, nil) {
		if fragment.hole == nil || b.safeHole(fragment) || reported[fragment.hole] {
			continue
		}
		reported[fragment.hole] = true
		holes = append(holes, fragment.hole)
	}
	return holes
}

// wrapperQueryParameter returns the SQL parameter of the method declaration
// enclosing call when that method is itself shaped like a query method and
// never assigns the parameter or takes its address, so its callers are
// checked instead, or nil.
func wrapperQueryParameter(info *types.Info, file *ast.File, call *ast.CallExpr) types.Object {
	if file == nil {
		return nil
	}
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok ||
			function.Body == nil ||
			function.Recv == nil ||
			call.Pos() < function.Body.Pos() ||
			call.End() > function.Body.End() {
			continue
		}
		object, _ := info.Defs[function.Name].(*types.Func)
		if object == nil {
			return nil
		}
		index, ok := wrapperQueryIndex(object)
		if !ok {
			return nil
		}
		parameter := object.Signature().Params().At(index)
		if rewritten(info, function.Body, parameter) {
			return nil
		}
		return parameter
	}
	return nil
}

// rewritten reports whether body assigns variable, including as the key or
// value of a range statement, or takes its address.
func rewritten(info *types.Info, body *ast.BlockStmt, variable types.Object) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.AssignStmt:
				for _, target := range current.Lhs {
					if identifier, ok := ast.Unparen(target).(*ast.Ident);
						ok && info.ObjectOf(identifier) == variable {
						found = true
					}
				}
			case *ast.RangeStmt:
				if current.Tok == token.ASSIGN {
					for _, target := range
						[]ast.Expr{current.Key, current.Value} {
						if identifier, ok := target.(*ast.Ident);
							ok && info.Uses[identifier] == variable {
							found = true
						}
					}
				}
			case *ast.UnaryExpr:
				if identifier, ok := ast.Unparen(current.X).(*ast.Ident);
					ok &&
						current.Op == token.AND &&
						info.Uses[identifier] == variable {
					found = true
				}
			}
			return !found
		},
	)
	return found
}
