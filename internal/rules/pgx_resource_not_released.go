package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/cfg"
)

type pgxRowsNotClosedRule struct{}

type pgxConnNotReleasedRule struct{}

// pgxResourceSpec names one pgx v5 resource whose acquisition must be
// matched by a release call on every normally returning path.
type pgxResourceSpec struct {
	ruleID string
	acquired func(*types.Info, *ast.CallExpr, types.Type) bool
	released func(*types.Info, *ast.CallExpr, types.Object) bool
	drainsOnFalseNext bool
	messageKey string
	message string
	help string
}

// NewPGXRowsNotClosedRule constructs the pgx v5 rows lifecycle rule for
// product registry composition.
func NewPGXRowsNotClosedRule() Rule {
	return pgxRowsNotClosedRule{}
}

// NewPGXConnNotReleasedRule constructs the pgxpool acquired-connection
// lifecycle rule for product registry composition.
func NewPGXConnNotReleasedRule() Rule {
	return pgxConnNotReleasedRule{}
}

func (pgxRowsNotClosedRule) Metadata() Metadata {
	return Metadata{
		ID: "pgx-rows-not-closed",
		Summary: "detects pgx rows left open on a returning path",
		Documentation: "pgx v5 Rows hold their connection until they are closed. Rows from a pool return the connection only when Close runs or Next returns false, so a path that returns early, for example on a Scan error inside the loop, keeps the connection checked out and eventually exhausts the pool. This rule follows locally acquired pgx.Rows through the shared control-flow graph and reports when a normally returning path reaches neither Close nor a false result from Next. A deferred Close covers every path, and passing the rows to pgx.CollectRows, pgx.ForEachRow or another helper outside the selected modules transfers ownership.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"Candidates are identifier-backed local assignments or one-spec initialized local var declarations whose call result has the exact type pgx.Rows; rows received as parameters, stored in fields, or held in containers are not tracked.",
			"A false result from a direct rows.Next() or !rows.Next() condition on the same identifier discharges the obligation; a Next result stored in a variable first does not.",
			"A statically resolved helper in a selected local-source module that provably borrows the rows leaves the obligation open; helpers outside those modules, dynamic calls, and function literals that capture the rows transfer ownership conservatively.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Close rows before an early return",
				Incorrect: "rows, err := pool.Query(ctx, query)\nif err != nil { return err }\nfor rows.Next() {\n\tif err := rows.Scan(&id); err != nil { return err }\n}\nreturn rows.Err()",
				Correct: "rows, err := pool.Query(ctx, query)\nif err != nil { return err }\ndefer rows.Close()\nfor rows.Next() {\n\tif err := rows.Scan(&id); err != nil { return err }\n}\nreturn rows.Err()",
			},
		},
	}
}

func (pgxConnNotReleasedRule) Metadata() Metadata {
	return Metadata{
		ID: "pgx-conn-not-released",
		Summary: "detects acquired pgxpool connections left unreleased",
		Documentation: "pgxpool.Pool.Acquire checks a connection out of the pool exclusively for the caller. The connection returns to the pool only when Conn.Release runs, so a path that returns without releasing it shrinks the pool for the life of the process and eventually makes every Acquire wait. This rule follows locally acquired *pgxpool.Conn values through the shared control-flow graph and reports when a normally returning path reaches neither Release nor Hijack. A deferred Release covers every path, and returning the connection or passing it to a helper outside the selected modules transfers ownership.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"Candidates are identifier-backed local assignments or one-spec initialized local var declarations of a direct pgxpool.Pool.Acquire call; AcquireFunc and AcquireAllIdle manage or return connections differently and are not candidates.",
			"A statically resolved helper in a selected local-source module that provably borrows the connection leaves the obligation open; helpers outside those modules, dynamic calls, and function literals that capture the connection transfer ownership conservatively.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Release an acquired connection",
				Incorrect: "conn, err := pool.Acquire(ctx)\nif err != nil { return err }\n_, err = conn.Exec(ctx, query)\nreturn err",
				Correct: "conn, err := pool.Acquire(ctx)\nif err != nil { return err }\ndefer conn.Release()\n_, err = conn.Exec(ctx, query)\nreturn err",
			},
		},
	}
}

var pgxRowsResource = pgxResourceSpec{
	ruleID: "pgx-rows-not-closed",
	acquired: func(_ *types.Info, _ *ast.CallExpr, result types.Type) bool {
		return namedReceiver(result, pgxPackagePath, "Rows")
	},
	released: func(info *types.Info, call *ast.CallExpr, object types.Object) bool {
		return pgxMethodCallOn(info, call, object, "Close")
	},
	drainsOnFalseNext: true,
	messageKey: "rows-not-closed",
	message: "rows %q are not closed on every normally returning path",
	help: "defer rows.Close() after the query error check, or collect the rows with pgx.CollectRows",
}

var pgxConnResource = pgxResourceSpec{
	ruleID: "pgx-conn-not-released",
	acquired: func(info *types.Info, call *ast.CallExpr, result types.Type) bool {
		selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if selector == nil {
			return false
		}
		selection := info.Selections[selector]
		function, _ := selectionObject(selection).(*types.Func)
		return function != nil &&
			function.Name() == "Acquire" &&
			namedReceiver(selection.Recv(), pgxpoolPackagePath, "Pool") &&
			namedReceiver(result, pgxpoolPackagePath, "Conn")
	},
	released: func(info *types.Info, call *ast.CallExpr, object types.Object) bool {
		return pgxMethodCallOn(info, call, object, "Release") ||
			pgxMethodCallOn(info, call, object, "Hijack")
	},
	messageKey: "connection-not-released",
	message: "connection %q is not released on every normally returning path",
	help: "defer conn.Release() after the acquire error check",
}

func (pgxRowsNotClosedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	return runPGXResourceNotReleased(ctx, pgxRowsResource)
}

func (pgxConnNotReleasedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	return runPGXResourceNotReleased(ctx, pgxConnResource)
}

func runPGXResourceNotReleased(ctx *ControlFlowContext, spec pgxResourceSpec) ([]Finding, error) {
	if ctx == nil ||
		ctx.Body() == nil ||
		ctx.Graph() == nil ||
		ctx.Info() == nil ||
		ctx.Package() == nil {
		return nil, fmt.Errorf("%s requires a complete control-flow context", spec.ruleID)
	}
	if !packageImports(ctx.Package(), pgxPackagePath) &&
		!packageImports(ctx.Package(), pgxpoolPackagePath) {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, candidate := range
		pgxResourceCandidates(info, ctx.Body(), spec, ctx.ReturnAliasesArgument) {
		start, found := localCloserObligationStart(ctx.Graph(), info, candidate)
		errorObject := acquisitionErrorObject(info, candidate.acquisition)
		if !found ||
			!obligationReachesOpenReturnWithEdgeDischarge(
				start,
				func(node ast.Node) obligationEffect {
					if pgxOwnershipHandedOff(
						info,
						node,
						candidate.object,
						errorObject,
					) {
						return obligationTransferred
					}
					return objectObligationEffect(
						info,
						node,
						candidate.object,
						func(call *ast.CallExpr) bool {
							return spec.released(
								info,
								call,
								candidate.object,
							)
						},
						ctx.ReceiverEffect,
						ctx.ParameterEffect,
						ParameterEffectClose | ParameterEffectTransfer,
						ctx.ReturnAliasesArgument,
					)
				},
				func(from, to *cfg.Block) bool {
					return edgeProvesResourceNil(
						info,
						from,
						to,
						candidate.object,
					) ||
						spec.drainsOnFalseNext &&
							edgeFollowsFalseNext(
								info,
								from,
								to,
								candidate.object,
							)
				},
			) {
			continue
		}
		range_, err := ctx.Range(candidate.identifier)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: spec.messageKey,
				Message: fmt.Sprintf(spec.message, candidate.identifier.Name),
				Range: range_,
				Help: spec.help,
			},
		)
	}
	return findings, nil
}

type statementPosition struct {
	block *ast.BlockStmt
	index int
}

func pgxResourceCandidates(
	info *types.Info,
	body *ast.BlockStmt,
	spec pgxResourceSpec,
	returnsAlias func(*ast.CallExpr, int, int) bool,
) []localCloserCandidate {
	positions := make(map[ast.Node]statementPosition)
	parents := make(map[ast.Node]*ast.IfStmt)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.BlockStmt:
				for index, statement := range node.List {
					positions[statement] = statementPosition{
						block: node,
						index: index,
					}
				}
			case *ast.IfStmt:
				parents[node.Body] = node
				if node.Else != nil {
					parents[node.Else] = node
				}
			}
			return true
		},
	)
	result := make([]localCloserCandidate, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			block, ok := node.(*ast.BlockStmt)
			if !ok {
				return true
			}
			for statementIndex, statement := range block.List {
				acquisition, found := localCallAcquisitionAtStatement(statement)
				if !found {
					continue
				}
				signature, _ := types.Unalias(
					info.TypeOf(acquisition.call.Fun),
				).(*types.Signature)
				if signature == nil ||
					signature.Results().Len() != len(acquisition.identifiers) {
					continue
				}
				following := followingStatements(
					positions,
					parents,
					block,
					statementIndex,
				)
				for index, identifier := range acquisition.identifiers {
					if identifier == nil ||
						identifier.Name == "_" ||
						!spec.acquired(
							info,
							acquisition.call,
							signature.Results().At(index).Type(),
						) ||
						callResultAliasesArgument(
							acquisition.call,
							index,
							returnsAlias,
						) ||
						info.ObjectOf(identifier) == nil {
						continue
					}
					object := info.ObjectOf(identifier)
					result = append(
						result,
						localCloserCandidate{
							identifier: identifier,
							object: object,
							acquisition: acquisition.node,
							acquisitionGuard: firstGuard(following),
							guard: followingAcquisitionErrorGuard(
								info,
								following,
								acquisition.node,
							),
						},
					)
				}
			}
			return true
		},
	)
	return result
}

func firstGuard(statements []ast.Stmt) *ast.IfStmt {
	if len(statements) == 0 {
		return nil
	}
	guard, _ := statements[0].(*ast.IfStmt)
	return guard
}

// followingStatements returns the statements that run next after the
// statement at index in block. When the statement ends an if or else
// branch, the statements after the enclosing if statement follow it, so an
// acquisition made in each branch shares the error guard after the branches.
func followingStatements(
	positions map[ast.Node]statementPosition,
	parents map[ast.Node]*ast.IfStmt,
	block *ast.BlockStmt,
	index int,
) []ast.Stmt {
	for index + 1 >= len(block.List) {
		enclosing := parents[block]
		position, found := positions[enclosing]
		for enclosing != nil && !found {
			enclosing = parents[enclosing]
			position, found = positions[enclosing]
		}
		if !found {
			return nil
		}
		block, index = position.block, position.index
	}
	return block.List[index + 1:]
}

// pgxOwnershipHandedOff reports the two hand-offs the shared obligation
// effect does not model: returning a method value such as conn.Release,
// which makes the caller responsible for running it, and passing the
// resource together with its acquisition error to one call, which hands the
// callee the whole acquisition including the decision whether a failed
// query needs closing.
func pgxOwnershipHandedOff(
	info *types.Info,
	node ast.Node,
	object types.Object,
	errorObject types.Object,
) bool {
	handedOff := false
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			switch current := current.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				for _, expression := range current.Results {
					handedOff = handedOff ||
						methodValueUsesObject(info, expression, object)
				}
			case *ast.CallExpr:
				resource, acquisitionError := false, false
				for _, argument := range current.Args {
					resource = resource ||
						directObject(info, argument) == object
					acquisitionError = acquisitionError ||
						errorObject != nil &&
							directObject(info, argument) == errorObject
				}
				handedOff = handedOff || resource && acquisitionError
			}
			return !handedOff
		},
	)
	return handedOff
}

// pgxMethodCallOn reports whether call invokes the named zero-argument
// method directly on object. The object holds the acquired pgx value, so a
// variable declared with a narrower local interface still dispatches to pgx.
func pgxMethodCallOn(info *types.Info, call *ast.CallExpr, object types.Object, name string) bool {
	if call == nil || len(call.Args) != 0 {
		return false
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil ||
		selector.Sel.Name != name ||
		directObject(info, selector.X) != object {
		return false
	}
	_, method := selectionObject(info.Selections[selector]).(*types.Func)
	return method
}

// edgeFollowsFalseNext reports whether the edge leaves a block whose
// condition is a direct Next call on the rows object along the branch on
// which Next returned false. pgx closes rows itself when Next returns false.
func edgeFollowsFalseNext(info *types.Info, from, to *cfg.Block, object types.Object) bool {
	if from == nil || len(from.Nodes) == 0 || len(from.Succs) != 2 {
		return false
	}
	condition, _ := from.Nodes[len(from.Nodes) - 1].(ast.Expr)
	falseSuccessor := from.Succs[1]
	if unary, negated := ast.Unparen(condition).(*ast.UnaryExpr);
		negated && unary.Op == token.NOT {
		condition = unary.X
		falseSuccessor = from.Succs[0]
	}
	call, _ := ast.Unparen(condition).(*ast.CallExpr)
	return to == falseSuccessor && pgxMethodCallOn(info, call, object, "Next")
}
