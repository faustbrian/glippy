package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/types/typeutil"
)

type pgxRowsNotClosedRule struct{}

type pgxConnNotReleasedRule struct{}

// pgxResourceSpec names one pgx v5 resource whose acquisition must be
// matched by a release call on every normally returning path.
type pgxResourceSpec struct {
	ruleID string
	acquired func(*ControlFlowContext, *ast.CallExpr, types.Type) bool
	released func(*types.Info, *ast.CallExpr, types.Object) bool
	// acceptedEffects are the helper parameter effects that end the
	// obligation.
	acceptedEffects ParameterEffectKind
	// drainsOnFalseNext marks pgx rows, which close themselves when Next
	// returns false and when Scan or Values fails.
	drainsOnFalseNext bool
	// opaqueHelpers treats every call the value is passed to as taking
	// ownership, for resources whose release no helper summary records.
	opaqueHelpers bool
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
		Documentation: "pgx v5 Rows hold their connection until they are closed. pgx closes rows itself when Next returns false and when Scan or Values fails; otherwise a pool connection returns only when Close runs. A path that returns while the rows are still open, for example a validation error inside the loop after a successful Scan, keeps the connection checked out and eventually exhausts the pool. This rule follows locally acquired pgx.Rows through the shared control-flow graph and reports when a normally returning path reaches neither Close, nor a point at which pgx has closed the rows, nor an ownership hand-off. A deferred Close covers every path, and passing the rows to pgx.CollectRows, pgx.ForEachRow or another helper outside the selected modules transfers ownership.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"A Close or Release on the right of && or || in an if or for condition, a plain expression, an assignment's right-hand side, a return or a call argument, as in return ok && done(rows), directly or through a helper or method whose own Close or Release sits there, runs only on some paths, so it does not release the value unless the left operand is the value's own nil guard, value == nil || or value != nil &&. A hand-off there, or a callee that may hand the value off, still ends the obligation.",
			"Candidates are identifier-backed local assignments or one-spec initialized local var declarations whose call result has the exact type pgx.Rows; rows received as parameters, stored in fields, or held in containers are not tracked.",
			"A false Next result, from a direct rows.Next() call or a variable declared from one and never reassigned, discharges the obligation, as does a non-nil error assigned from rows.Scan or rows.Values in the statement directly before the condition and a non-nil acquisition error that has not been reassigned since the query; conditions combined with &&, || and ! are followed. A stored Next result no longer counts once the rows variable is assigned again.",
			"Only err != nil and err == nil comparisons prove that the acquisition failed; guards such as errors.As(err, &target), errors.Is(err, target) or a switch on err are not recognized, so rows checked only through them before the nil check are reported. A returning guard before the err != nil check whose condition is err == nil or !(err != nil), alone or in a chain of && and || whose other operands do not use the error, must close the rows in its body, as in if err == nil || cached { return nil }, unless the condition uses the rows other than as a rows != nil operand of that chain, as in err == nil && !rows.Next().",
			"Passing the rows together with the unchanged acquisition error to one call hands them off when the callee's summary is unknown or closes or transfers the rows on some path; a known summary that never closes them leaves the obligation open.",
			"A break out of a Next loop leaves the rows open and reports here; unchecked-rows-error reports the same shape when an Err check precedes Close on rows of a RETURNING query.",
			"A statically resolved helper in a selected local-source module that calls Next on its pgx.Rows parameter takes ownership, because pgx closes the rows once Next returns false; one that provably borrows the rows without iterating them leaves the obligation open; helpers outside those modules, dynamic calls, and function literals that capture the rows transfer ownership conservatively.",
			"A helper that calls Next on its pgx.Rows parameter is treated as the owner even when it reads only some rows, for example one Next check followed by Scan and a return, or a return inside the Next loop; the leak is then in the helper and its caller is not reported.",
			"Passing the value to a fmt function, or as an any-typed argument of a log or log/slog function or method such as log.Printf, slog.Info or slog.Any, only lends it for formatting and leaves the obligation open; a writer or handler passed to log.New, slog.New or a handler constructor is kept and transfers ownership.",
			"Taking the rows' address, as in defer cleanup(&rows) or p := &rows, hands them off; a deferred function literal declared before the acquisition, in a block or case body that encloses it and is not inside a loop that the variable is declared outside of, counts as closing the rows on every return when it calls Close on them anywhere in its body, even conditionally, though overwriting the rows still reports; rows acquired in case bodies and if init statements are followed too.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Close rows before an early return",
				Incorrect: "rows, err := pool.Query(ctx, query)\nif err != nil { return err }\nfor rows.Next() {\n\tif err := rows.Scan(&id); err != nil { return err }\n\tif id < 0 { return errNegative }\n}\nreturn rows.Err()",
				Correct: "rows, err := pool.Query(ctx, query)\nif err != nil { return err }\ndefer rows.Close()\nfor rows.Next() {\n\tif err := rows.Scan(&id); err != nil { return err }\n\tif id < 0 { return errNegative }\n}\nreturn rows.Err()",
			},
		},
	}
}

func (pgxConnNotReleasedRule) Metadata() Metadata {
	return Metadata{
		ID: "pgx-conn-not-released",
		Summary: "detects acquired pgxpool connections left unreleased",
		Documentation: "pgxpool.Pool.Acquire checks a connection out of the pool exclusively for the caller. The connection returns to the pool only when Conn.Release runs, so a path that returns without releasing it shrinks the pool for the life of the process and eventually makes every Acquire wait. This rule follows the *pgxpool.Conn returned by a pgxpool Acquire method, including a promoted one, or by a same-package function that only passes such a result on, through the shared control-flow graph and reports when a normally returning path reaches neither Release nor Hijack nor an ownership hand-off. A deferred Release covers every path, and returning the connection or its Release method value hands it to the caller.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"A Close or Release on the right of && or || in an if or for condition, a plain expression, an assignment's right-hand side, a return or a call argument, as in return ok && done(rows), directly or through a helper or method whose own Close or Release sits there, runs only on some paths, so it does not release the value unless the left operand is the value's own nil guard, value == nil || or value != nil &&. A hand-off there, or a callee that may hand the value off, still ends the obligation.",
			"Candidates are identifier-backed local assignments or one-spec initialized local var declarations of a method named Acquire declared on pgxpool.Pool, including promoted methods, or of a same-package function whose every return passes on such a result or nil, that uses the acquired connection for nothing but returning it, and that returns no function; getters, wrappers in other packages, AcquireFunc and AcquireAllIdle are not candidates.",
			"Helper summaries record Release with the signature func() and Hijack with the signature func() *pgx.Conn as a release when the method is declared by pgxpool or on an interface; the effect is a separate kind that only this rule accepts. On a value whose type also has a Close callable without arguments, Release is recorded without ending the summary, so a later Close still counts, and a method value of the Release or Hijack that pgxpool declares borrows the value, while one declared on an interface borrows it only when its summary is known.",
			"A statically resolved helper in a selected local-source module that provably borrows the connection leaves the obligation open; helpers outside those modules, dynamic calls, and function literals that capture the connection transfer ownership conservatively.",
			"Passing the value to a fmt function, or as an any-typed argument of a log or log/slog function or method such as log.Printf, slog.Info or slog.Any, only lends it for formatting and leaves the obligation open; a writer or handler passed to log.New, slog.New or a handler constructor is kept and transfers ownership.",
			"Taking the connection's address, as in defer cleanup(&conn) or p := &conn, hands it off; a deferred function literal declared before Acquire, in a block or case body that encloses it and is not inside a loop that the variable is declared outside of, counts as releasing it on every return when it calls Release or Hijack on it anywhere in its body, even conditionally, though overwriting the connection still reports; connections acquired in case bodies and if init statements are followed too.",
			"A returning guard before the err != nil check whose condition is err == nil or !(err != nil), alone or in a chain of && and || whose other operands do not use the error, must release the connection in its body, as in if err == nil || cached { return nil }, unless the condition uses the connection other than as a conn != nil operand of that chain; any other earlier returning guard on the error is skipped.",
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
	acquired: func(_ *ControlFlowContext, _ *ast.CallExpr, result types.Type) bool {
		return namedReceiver(result, pgxPackagePath, "Rows")
	},
	released: func(info *types.Info, call *ast.CallExpr, object types.Object) bool {
		return pgxMethodCallOn(info, call, object, "Close")
	},
	acceptedEffects: ParameterEffectClose | ParameterEffectTransfer,
	drainsOnFalseNext: true,
	messageKey: "rows-not-closed",
	message: "rows %q are not closed on every normally returning path",
	help: "defer rows.Close() after the query error check, or collect the rows with pgx.CollectRows",
}

var pgxConnResource = pgxResourceSpec{
	ruleID: "pgx-conn-not-released",
	acquired: func(ctx *ControlFlowContext, call *ast.CallExpr, result types.Type) bool {
		return namedReceiver(result, pgxpoolPackagePath, "Conn") &&
			(pgxpoolAcquireCall(ctx.Info(), call) || acquireWrapperCall(ctx, call))
	},
	released: func(info *types.Info, call *ast.CallExpr, object types.Object) bool {
		return pgxMethodCallOn(info, call, object, "Release") ||
			pgxMethodCallOn(info, call, object, "Hijack")
	},
	acceptedEffects: ParameterEffectRelease | ParameterEffectTransfer,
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
	info := ctx.Info()
	parameterEffect := ctx.ParameterEffect
	if spec.opaqueHelpers {
		parameterEffect = func(*ast.CallExpr, int) ParameterEffectSummary {
			return ParameterEffectSummary{}
		}
	}
	findings := make([]Finding, 0)
	for _, candidate := range pgxResourceCandidates(ctx, spec) {
		returnsLeak := !releasedByEarlierDefer(info, ctx.Body(), candidate, spec)
		starts, found := localCloserObligationStarts(ctx.Graph(), info, candidate)
		errorObject := acquisitionErrorObject(info, candidate.acquisition)
		errorAssignments := objectAssignments(info, ctx.Body(), errorObject)
		nextResults := storedNextResults(info, ctx.Body(), candidate.object)
		rowsAssignments := objectAssignments(info, ctx.Body(), candidate.object)
		leaks := func(start obligationStart) bool {
			return obligationReachesLeak(
				start,
				func(node ast.Node) obligationEffect {
					if pgxOwnershipHandedOff(
						ctx,
						node,
						candidate,
						errorObject,
						errorAssignments,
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
						parameterEffect,
						spec.acceptedEffects,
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
						edgeProvesAcquisitionFailed(
							info,
							from,
							to,
							errorObject,
							candidate.acquisition,
							errorAssignments,
						) ||
						spec.drainsOnFalseNext &&
							(edgeFollowsFalseNext(
								info,
								from,
								to,
								candidate.object,
								nextResults,
								rowsAssignments,
							) ||
								edgeFollowsScanFailure(
									info,
									from,
									to,
									candidate.object,
								))
				},
				returnsLeak,
			)
		}
		if !found || !slices.ContainsFunc(starts, leaks) {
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

func pgxResourceCandidates(ctx *ControlFlowContext, spec pgxResourceSpec) []localCloserCandidate {
	info := ctx.Info()
	body := ctx.Body()
	returnsAlias := ctx.ReturnAliasesArgument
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
			// Statements come from blocks, case and comm clause bodies and
			// if init statements; only a block's statements may continue
			// past the end of an enclosing branch.
			var (
				statements []ast.Stmt
				block *ast.BlockStmt
			)
			switch value := node.(type) {
			case *ast.BlockStmt:
				statements, block = value.List, value
			case *ast.CaseClause:
				statements = value.Body
			case *ast.CommClause:
				statements = value.Body
			case *ast.IfStmt:
				if value.Init != nil {
					statements = []ast.Stmt{value.Init}
				}
			}
			for statementIndex, statement := range statements {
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
				following := statements[statementIndex + 1:]
				if block != nil {
					following = followingStatements(
						positions,
						parents,
						block,
						statementIndex,
					)
				}
				for index, identifier := range acquisition.identifiers {
					if identifier == nil ||
						identifier.Name == "_" ||
						!spec.acquired(
							ctx,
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
					guard, successGuards := followingAcquisitionErrorGuard(
						info,
						following,
						acquisition.node,
					)
					result = append(
						result,
						localCloserCandidate{
							identifier: identifier,
							object: object,
							acquisition: acquisition.node,
							acquisitionGuard: firstGuard(following),
							guard: guard,
							successGuards: successGuards,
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
// resource together with its still-unchanged acquisition error to one
// call that may close it, which hands the callee the whole acquisition
// including the decision whether a failed query needs closing. A callee
// whose summary is known and never closes the resource only borrows it.
func pgxOwnershipHandedOff(
	ctx *ControlFlowContext,
	node ast.Node,
	candidate localCloserCandidate,
	errorObject types.Object,
	errorAssignments []token.Pos,
) bool {
	info := ctx.Info()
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
						methodValueUsesObject(
							info,
							expression,
							candidate.object,
						)
				}
			case *ast.CallExpr:
				resource := -1
				acquisitionError := false
				for index, argument := range current.Args {
					if directObject(info, argument) == candidate.object {
						resource = index
					}
					acquisitionError = acquisitionError ||
						errorObject != nil &&
							directObject(info, argument) ==
								errorObject &&
							!positionAssignedBetween(
								errorAssignments,
								candidate.acquisition.End(),
								current.Pos(),
							)
				}
				if resource >= 0 &&
					acquisitionError &&
					!FormattingBorrow(info, current, resource) {
					summary := ctx.ParameterEffect(current, resource)
					handedOff = handedOff ||
						!summary.Known ||
						summary.Kinds &
							(ParameterEffectClose |
								ParameterEffectTransfer) !=
							0
				}
			}
			return !handedOff
		},
	)
	return handedOff
}

// objectAssignments returns the end positions of assignments to object in
// body other than its declaration. An assignment takes effect after its
// right-hand side, so a call inside it still sees the earlier value.
func objectAssignments(info *types.Info, body *ast.BlockStmt, object types.Object) []token.Pos {
	result := make([]token.Pos, 0)
	if object == nil {
		return result
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			assignment, _ := node.(*ast.AssignStmt)
			if assignment == nil {
				return true
			}
			for _, target := range assignment.Lhs {
				identifier, _ := target.(*ast.Ident)
				if identifier != nil && info.Uses[identifier] == object {
					result = append(result, assignment.End())
				}
			}
			return true
		},
	)
	return result
}

// positionAssignedBetween reports whether any assignment position lies after start
// and before end.
func positionAssignedBetween(assignments []token.Pos, start, end token.Pos) bool {
	for _, position := range assignments {
		if start < position && position < end {
			return true
		}
	}
	return false
}

// edgeProvesAcquisitionFailed reports whether the edge is taken only when
// the acquisition's error, unchanged since the acquisition, is non-nil, so
// pgx returned no resource to release. A guard of any shape counts,
// including one that continues, breaks or follows other statements.
func edgeProvesAcquisitionFailed(
	info *types.Info,
	from, to *cfg.Block,
	errorObject types.Object,
	acquisition ast.Node,
	assignments []token.Pos,
) bool {
	return errorObject != nil &&
		edgeConditionProves(
			from,
			to,
			func(atom ast.Expr, outcome bool) bool {
				return errorNonNilOutcome(info, atom, outcome) == errorObject &&
					!positionAssignedBetween(
						assignments,
						acquisition.End(),
						atom.Pos(),
					)
			},
		)
}

// errorNonNilOutcome returns the object of the identifier that atom
// compares with nil when outcome means that identifier is non-nil.
func errorNonNilOutcome(info *types.Info, atom ast.Expr, outcome bool) types.Object {
	binary, _ := atom.(*ast.BinaryExpr)
	if binary == nil ||
		!(binary.Op == token.NEQ && outcome || binary.Op == token.EQL && !outcome) {
		return nil
	}
	operand := binary.X
	if isNilIdentifierExpression(info, binary.X) {
		operand = binary.Y
	} else if !isNilIdentifierExpression(info, binary.Y) {
		return nil
	}
	identifier, _ := ast.Unparen(operand).(*ast.Ident)
	return info.Uses[identifier]
}

func isNilIdentifierExpression(info *types.Info, expression ast.Expr) bool {
	return directObject(info, expression) == types.Universe.Lookup("nil")
}

// edgeFollowsScanFailure reports whether the edge is taken only when an
// error just returned by Scan or Values on the rows is non-nil. pgx closes
// rows itself when Scan or Values fails.
func edgeFollowsScanFailure(info *types.Info, from, to *cfg.Block, rows types.Object) bool {
	if len(from.Nodes) < 2 {
		return false
	}
	assignment, _ := from.Nodes[len(from.Nodes) - 2].(*ast.AssignStmt)
	if assignment == nil || len(assignment.Rhs) != 1 {
		return false
	}
	call, _ := ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
	errorTarget, _ := assignment.Lhs[len(assignment.Lhs) - 1].(*ast.Ident)
	if call == nil ||
		errorTarget == nil ||
		!pgxMethodCallOnWithArguments(info, call, rows, "Scan") &&
			!pgxMethodCallOn(info, call, rows, "Values") {
		return false
	}
	scanError := info.ObjectOf(errorTarget)
	return edgeConditionProves(
		from,
		to,
		func(atom ast.Expr, outcome bool) bool {
			return errorNonNilOutcome(info, atom, outcome) == scanError
		},
	)
}

// storedNextResults returns the variables declared from a direct Next call
// on the rows and never assigned again, each with the position after which
// it holds that Next result.
func storedNextResults(
	info *types.Info,
	body *ast.BlockStmt,
	rows types.Object,
) map[types.Object]token.Pos {
	result := make(map[types.Object]token.Pos)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			assignment, _ := node.(*ast.AssignStmt)
			if assignment == nil ||
				assignment.Tok != token.DEFINE ||
				len(assignment.Lhs) != 1 ||
				len(assignment.Rhs) != 1 {
				return true
			}
			call, _ := ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
			identifier, _ := assignment.Lhs[0].(*ast.Ident)
			object := info.ObjectOf(identifier)
			if pgxMethodCallOn(info, call, rows, "Next") &&
				object != nil &&
				len(objectAssignments(info, body, object)) == 0 {
				result[object] = assignment.End()
			}
			return true
		},
	)
	return result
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

// pgxMethodCallOnWithArguments reports whether call invokes the named method,
// with any arguments, directly on object.
func pgxMethodCallOnWithArguments(
	info *types.Info,
	call *ast.CallExpr,
	object types.Object,
	name string,
) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil ||
		selector.Sel.Name != name ||
		directObject(info, selector.X) != object {
		return false
	}
	_, method := selectionObject(info.Selections[selector]).(*types.Func)
	return method
}

// edgeFollowsFalseNext reports whether the edge is taken only when a direct
// Next call on the rows, or a variable that stores one, is false. pgx closes
// rows itself when Next returns false.
func edgeFollowsFalseNext(
	info *types.Info,
	from, to *cfg.Block,
	object types.Object,
	nextResults map[types.Object]token.Pos,
	rowsAssignments []token.Pos,
) bool {
	return edgeConditionProves(
		from,
		to,
		func(atom ast.Expr, outcome bool) bool {
			call, _ := atom.(*ast.CallExpr)
			stored, _ := atom.(*ast.Ident)
			declared, isStored := nextResults[info.ObjectOf(stored)]
			return !outcome &&
				(pgxMethodCallOn(info, call, object, "Next") ||
					isStored &&
						!positionAssignedBetween(
							rowsAssignments,
							declared,
							atom.Pos(),
						))
		},
	)
}

// edgeConditionProves reports whether the edge leaves a conditional block
// along the outcome for which the condition guarantees that atom holds for
// some operand. Conjunctions, disjunctions and negations are followed.
func edgeConditionProves(from, to *cfg.Block, atom func(ast.Expr, bool) bool) bool {
	if from == nil || len(from.Nodes) == 0 || len(from.Succs) != 2 {
		return false
	}
	condition, _ := from.Nodes[len(from.Nodes) - 1].(ast.Expr)
	return condition != nil && conditionProves(condition, to == from.Succs[0], atom)
}

// conditionProves reports whether expression evaluating to outcome
// guarantees atom for some operand.
func conditionProves(expression ast.Expr, outcome bool, atom func(ast.Expr, bool) bool) bool {
	expression = ast.Unparen(expression)
	switch node := expression.(type) {
	case *ast.UnaryExpr:
		if node.Op == token.NOT {
			return conditionProves(node.X, !outcome, atom)
		}
	case *ast.BinaryExpr:
		switch {
		case node.Op == token.LAND && outcome, node.Op == token.LOR && !outcome:
			return conditionProves(node.X, outcome, atom) ||
				conditionProves(node.Y, outcome, atom)
		case node.Op == token.LAND, node.Op == token.LOR:
			return conditionProves(node.X, outcome, atom) &&
				conditionProves(node.Y, outcome, atom)
		}
	}
	return atom(expression, outcome)
}

// pgxpoolAcquireCall reports whether call is a method named Acquire declared
// on pgxpool.Pool, directly or promoted through embedding.
func pgxpoolAcquireCall(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	function, _ := selectionObject(info.Selections[selector]).(*types.Func)
	return function != nil &&
		function.Name() == "Acquire" &&
		namedReceiver(declaredReceiver(function), pgxpoolPackagePath, "Pool")
}

// acquireWrapperCall reports whether call invokes a function declared in the
// same package whose every return passes on a pgxpool Acquire result or
// nil, and at least one passes on an Acquire result, so the caller receives
// the acquired connection.
func acquireWrapperCall(ctx *ControlFlowContext, call *ast.CallExpr) bool {
	info := ctx.Info()
	callee := typeutil.StaticCallee(info, call)
	if callee == nil || callee.Pkg() != ctx.Package() {
		return false
	}
	syntax := ctx.PackageSyntax()
	var body *ast.BlockStmt
	for index := 0; index < syntax.Len(); index++ {
		for _, declaration := range syntax.At(index).Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function != nil && info.Defs[function.Name] == callee {
				body = function.Body
			}
		}
	}
	return body != nil &&
		!returnsFunction(callee.Signature()) &&
		returnsOnlyAcquireResults(info, body)
}

// returnsFunction reports whether any result of signature is a function,
// such as a release callback that leaves the caller nothing to release.
func returnsFunction(signature *types.Signature) bool {
	for index := 0; index < signature.Results().Len(); index++ {
		if _, function := signature.Results().At(index).Type().Underlying().(*types.Signature);
			function {
			return true
		}
	}
	return false
}

func returnsOnlyAcquireResults(info *types.Info, body *ast.BlockStmt) bool {
	acquired := make(map[types.Object]bool)
	acquiredReturns := 0
	only := true
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.AssignStmt:
				acquisition, found := localCallAcquisitionAtNode(node)
				if found &&
					pgxpoolAcquireCall(info, acquisition.call) &&
					acquisition.identifiers[0] != nil {
					acquired[info.ObjectOf(acquisition.identifiers[0])] = true
				}
			case *ast.ReturnStmt:
				first := ast.Expr(nil)
				if len(node.Results) != 0 {
					first = ast.Unparen(node.Results[0])
				}
				call, _ := first.(*ast.CallExpr)
				passesAcquired := first != nil &&
					(acquired[directObject(info, first)] ||
						call != nil && pgxpoolAcquireCall(info, call))
				if passesAcquired {
					acquiredReturns++
				}
				only = only &&
					(passesAcquired ||
						first != nil &&
							isNilIdentifierExpression(info, first))
			}
			return true
		},
	)
	return acquiredReturns != 0 && only && usedOnlyInReturns(info, body, acquired)
}

// usedOnlyInReturns reports whether every use of the acquired objects is a
// returned first result. A method value, a capture or a call argument
// means the wrapper arranges the release itself, for example through
// t.Cleanup(conn.Release).
func usedOnlyInReturns(info *types.Info, body *ast.BlockStmt, acquired map[types.Object]bool) bool {
	returned := make(map[*ast.Ident]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if statement, isReturn := node.(*ast.ReturnStmt);
				isReturn && len(statement.Results) != 0 {
				identifier, _ := ast.Unparen(statement.Results[0]).(*ast.Ident)
				returned[identifier] = true
			}
			return true
		},
	)
	only := true
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			identifier, _ := node.(*ast.Ident)
			only = only &&
				(identifier == nil ||
					!acquired[info.Uses[identifier]] ||
					returned[identifier])
			return only
		},
	)
	return only
}

// releasedByEarlierDefer reports whether a deferred function literal that
// releases the candidate anywhere in its body, even conditionally, is
// declared before its acquisition in a statement list that encloses the
// acquisition, so the deferred call runs on every return after it, as in
// var span trace.Span; defer func() { span.End() }(); _, span = tracer.Start(ctx, "x").
func releasedByEarlierDefer(
	info *types.Info,
	body *ast.BlockStmt,
	candidate localCloserCandidate,
	spec pgxResourceSpec,
) bool {
	acquisition := candidate.acquisition
	declared := candidate.object.Pos()
	released := false
	// Below a loop body that does not contain the declaration, a deferred
	// release runs once per iteration but only for the last value, so the
	// values of earlier iterations still leak. The walk follows only the
	// nodes enclosing the acquisition, so once set the flag holds for every
	// statement list it visits next.
	insideOuterLoop := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			// Only nodes that enclose the acquisition, outside function
			// literals, can hold a block whose defers run after it.
			if _, nested := node.(*ast.FuncLit);
				nested ||
					node == nil ||
					released ||
					acquisition.Pos() < node.Pos() ||
					node.End() < acquisition.End() {
				return false
			}
			var statements []ast.Stmt
			switch value := node.(type) {
			case *ast.ForStmt:
				insideOuterLoop = insideOuterLoop ||
					!containsPosition(value.Body, declared)
			case *ast.RangeStmt:
				insideOuterLoop = insideOuterLoop ||
					!containsPosition(value.Body, declared)
			case *ast.BlockStmt:
				statements = value.List
			case *ast.CaseClause:
				statements = value.Body
			case *ast.CommClause:
				statements = value.Body
			}
			if insideOuterLoop {
				return true
			}
			for _, statement := range statements {
				deferred, ok := statement.(*ast.DeferStmt)
				if !ok || deferred.Pos() > acquisition.Pos() {
					continue
				}
				literal, ok := ast.Unparen(deferred.Call.Fun).(*ast.FuncLit)
				if !ok {
					continue
				}
				ast.Inspect(
					literal.Body,
					func(inner ast.Node) bool {
						if call, ok := inner.(*ast.CallExpr);
							ok &&
								spec.released(
									info,
									call,
									candidate.object,
								) {
							released = true
						}
						return !released
					},
				)
			}
			return !released
		},
	)
	return released
}
