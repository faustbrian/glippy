package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type pooledValueEscapeRule struct{}

// NewPooledValueEscapeRule constructs the rule for values that are used or
// returned after they go back to a sync.Pool.
func NewPooledValueEscapeRule() Rule {
	return pooledValueEscapeRule{}
}

func (pooledValueEscapeRule) Metadata() Metadata {
	return Metadata{
		ID: "pooled-value-escape",
		Summary: "detects values used or returned after they are put back into a sync.Pool",
		Documentation: "A value passed to (*sync.Pool).Put belongs to the pool: any goroutine may take it with Get, reset it, and overwrite it. Returning the pooled value, a slice of it, or the bytes of a pooled bytes.Buffer from a function that defers the Put hands the caller memory the pool already owns, and so does using the value after an immediate Put. The caller then reads data that a concurrent user of the pool can change at any moment, which is a use-after-free in all but name. Copy the data before the Put, for example with bytes.Clone or buf.String(), or return the value to the pool only after its last use.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness, PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a local variable passed directly to (*sync.Pool).Put is tracked, either in a defer statement, in a top-level statement of a deferred function literal that no earlier statement can skip, or in a statement of its own; parameters, named results, and variables a nested function literal assigns or takes the address of are not tracked.",
			"An alias is the pooled variable itself when it has a pointer, slice, or map type, a slice expression or dereference of an alias, the result of Bytes or AvailableBuffer on a pooled *bytes.Buffer, or a local variable that is only ever assigned aliases of the same pooled variable after that variable's own assignments; other derived values, such as fields or method results of other types, are not followed.",
			"After a deferred Put, only return statements in the same block as the defer, or nested inside it, are checked, and bare returns of named results are not; values stored elsewhere before the function returns are not reported.",
			"After an immediate Put, only the following statements of the same block are checked, up to the first assignment of the pooled variable, a return, or a labeled statement; len and cap calls are not uses.",
			"No fix is offered because whether to copy the data or move the Put is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Copy the bytes before the deferred Put runs",
				Incorrect: "buf := pool.Get().(*bytes.Buffer)\ndefer pool.Put(buf)\nbuf.Reset()\nbuf.WriteString(value)\nreturn buf.Bytes()",
				Correct: "buf := pool.Get().(*bytes.Buffer)\ndefer pool.Put(buf)\nbuf.Reset()\nbuf.WriteString(value)\nreturn bytes.Clone(buf.Bytes())",
			},
		},
	}
}

// pooledPut is one Put of a local variable into a sync.Pool.

// pooledPut is one Put of a local variable into a sync.Pool.
type pooledPut struct {
	object types.Object
	// put is the Put call or statement, reported as the related range.
	put ast.Node
	// statement is the defer or expression statement holding the Put.
	statement ast.Stmt
	// scopeStart and scopeEnd bound the statements that run after the Put:
	// the rest of the enclosing block.
	scopeStart token.Pos
	scopeEnd token.Pos
}

func (pooledValueEscapeRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("pooled-value-escape requires type information")
	}
	var body *ast.BlockStmt
	var signature *ast.FuncType
	switch function := node.(type) {
	case *ast.FuncDecl:
		body, signature = function.Body, function.Type
	case *ast.FuncLit:
		body, signature = function.Body, function.Type
	default:
		return nil, fmt.Errorf(
			"pooled-value-escape requires a function declaration or literal",
		)
	}
	if body == nil {
		return nil, nil
	}
	analysis := pooledValueAnalysis{info: ctx.Info()}
	analysis.collect(signature, body)
	if len(analysis.deferred) == 0 && len(analysis.immediate) == 0 {
		return nil, nil
	}
	analysis.resolveAliases()
	findings := make([]Finding, 0)
	reported := make(map[ast.Node]bool)
	report := func(expression ast.Node, put ast.Node, message, help string) error {
		if reported[expression] {
			return nil
		}
		reported[expression] = true
		range_, err := ctx.Range(expression)
		if err != nil {
			return err
		}
		putRange, err := ctx.Range(put)
		if err != nil {
			return err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "pooled-value-escape",
				Message: message,
				Range: range_,
				Label: "used after it went back to the pool",
				Related: []Related{
					{
						Range: putRange,
						Message: "value returned to the pool here",
						Label: "returned to the pool here",
					},
				},
				Help: help,
			},
		)
		return nil
	}
	for _, put := range analysis.deferred {
		if analysis.unknownState[put.object] {
			continue
		}
		for _, statement := range analysis.returns {
			if statement.Pos() < put.scopeStart || statement.End() > put.scopeEnd {
				continue
			}
			if analysis.assignedBetween(put.object, put.scopeStart, statement.Pos()) {
				continue
			}
			for _, result := range statement.Results {
				if analysis.aliasRoot(result) != put.object {
					continue
				}
				if err := report(
					result,
					put.put,
					fmt.Sprintf(
						"returned value aliases %s, which a deferred sync.Pool.Put gives back to the pool before the caller can use it",
						put.object.Name(),
					),
					"copy the data before returning, for example with bytes.Clone or String, or keep the value out of the pool",
				);
					err != nil {
					return nil, err
				}
			}
		}
	}
	for _, put := range analysis.immediate {
		if analysis.unknownState[put.object] || !sharesMemory(put.object.Type()) {
			continue
		}
		use, used := analysis.firstUseAfter(put)
		if use == nil {
			continue
		}
		subject := put.object.Name()
		if used != put.object {
			subject = fmt.Sprintf("%s, an alias of %s,", used.Name(), put.object.Name())
		}
		if err := report(
			use,
			put.put,
			fmt.Sprintf("%s is used after it was put back into a sync.Pool", subject),
			"move the Put after the last use of the value",
		);
			err != nil {
			return nil, err
		}
	}
	return findings, nil
}

type pooledValueAnalysis struct {
	info *types.Info
	deferred []pooledPut
	immediate []pooledPut
	// following holds the statements after each immediate Put in its block.
	following map[ast.Stmt][]ast.Stmt
	returns []*ast.ReturnStmt
	assignments []pooledAssignment
	// unknownState holds parameters, named results, and variables assigned
	// inside nested function literals, whose values source order cannot
	// track.
	unknownState map[types.Object]bool
	// aliases maps a local variable to the pooled variable it views.
	aliases map[types.Object]types.Object
}

type pooledAssignment struct {
	object types.Object
	position token.Pos
	value ast.Expr
}

// collect records Puts, returns, and assignments of the function body. It
// does not enter nested function literals, which run in their own frames,
// except to record the variables they assign.
func (a *pooledValueAnalysis) collect(signature *ast.FuncType, body *ast.BlockStmt) {
	a.following = make(map[ast.Stmt][]ast.Stmt)
	a.unknownState = make(map[types.Object]bool)
	if signature != nil {
		for _, list := range []*ast.FieldList{signature.Params, signature.Results} {
			if list == nil {
				continue
			}
			for _, field := range list.List {
				for _, name := range field.Names {
					if object := a.info.Defs[name]; object != nil {
						a.unknownState[object] = true
					}
				}
			}
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				a.collectClosureAssignments(value)
				return false
			case *ast.BlockStmt:
				a.collectBlock(value.List, value.End())
			case *ast.CaseClause:
				a.collectBlock(value.Body, value.End())
			case *ast.CommClause:
				a.collectBlock(value.Body, value.End())
			case *ast.ReturnStmt:
				a.returns = append(a.returns, value)
			case *ast.AssignStmt:
				a.collectAssignment(value)
			case *ast.ValueSpec:
				for index, name := range value.Names {
					object := a.info.Defs[name]
					if object == nil {
						continue
					}
					var initial ast.Expr
					if len(value.Values) == len(value.Names) {
						initial = value.Values[index]
					}
					a.assignments = append(
						a.assignments,
						pooledAssignment{
							object: object,
							position: name.Pos(),
							value: initial,
						},
					)
				}
			case *ast.RangeStmt:
				for _, expression := range []ast.Expr{value.Key, value.Value} {
					if object := a.localObject(expression); object != nil {
						a.assignments = append(
							a.assignments,
							pooledAssignment{
								object: object,
								position: expression.Pos(),
							},
						)
					}
				}
			}
			return true
		},
	)
}

// collectClosureAssignments marks outer variables that a nested function
// literal assigns, because the literal may run at any point.
func (a *pooledValueAnalysis) collectClosureAssignments(literal *ast.FuncLit) {
	ast.Inspect(
		literal,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.AssignStmt:
				for _, left := range value.Lhs {
					if object := a.localObject(left); object != nil {
						a.unknownState[object] = true
					}
				}
			case *ast.UnaryExpr:
				if value.Op == token.AND {
					if object := a.localObject(value.X); object != nil {
						a.unknownState[object] = true
					}
				}
			}
			return true
		},
	)
}

func (a *pooledValueAnalysis) collectAssignment(assignment *ast.AssignStmt) {
	for index, left := range assignment.Lhs {
		object := a.localObject(left)
		if object == nil {
			continue
		}
		var value ast.Expr
		if len(assignment.Rhs) == len(assignment.Lhs) &&
			(assignment.Tok == token.ASSIGN || assignment.Tok == token.DEFINE) {
			value = assignment.Rhs[index]
		}
		a.assignments = append(
			a.assignments,
			pooledAssignment{object: object, position: left.Pos(), value: value},
		)
	}
}

func (a *pooledValueAnalysis) collectBlock(statements []ast.Stmt, end token.Pos) {
	for index, statement := range statements {
		switch value := statement.(type) {
		case *ast.DeferStmt:
			for _, put := range a.deferredPuts(value.Call) {
				put.statement = value
				put.scopeStart = value.End()
				put.scopeEnd = end
				a.deferred = append(a.deferred, put)
			}
		case *ast.ExprStmt:
			call, _ := ast.Unparen(value.X).(*ast.CallExpr)
			if object := a.putObject(call); object != nil {
				a.immediate = append(
					a.immediate,
					pooledPut{
						object: object,
						put: call,
						statement: value,
						scopeStart: value.End(),
						scopeEnd: end,
					},
				)
				a.following[value] = statements[index + 1:]
			}
		}
	}
}

// deferredPuts returns the Puts a deferred call always makes: a deferred Put
// itself, or Put statements at the top level of a deferred function literal
// that no earlier statement of the literal can skip by returning or jumping.
func (a *pooledValueAnalysis) deferredPuts(call *ast.CallExpr) []pooledPut {
	if object := a.putObject(call); object != nil {
		return []pooledPut{{object: object, put: call}}
	}
	literal, _ := ast.Unparen(call.Fun).(*ast.FuncLit)
	if literal == nil || literal.Body == nil {
		return nil
	}
	var puts []pooledPut
	for _, statement := range literal.Body.List {
		if expression, ok := statement.(*ast.ExprStmt); ok {
			inner, _ := ast.Unparen(expression.X).(*ast.CallExpr)
			if object := a.putObject(inner); object != nil {
				puts = append(puts, pooledPut{object: object, put: inner})
				continue
			}
		}
		if mayLeaveEarly(statement) {
			break
		}
	}
	return puts
}

// mayLeaveEarly reports whether the statement contains a return, goto, or
// labeled branch outside nested function literals, so statements after it
// might not run.
func mayLeaveEarly(statement ast.Stmt) bool {
	leaves := false
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				leaves = true
			case *ast.BranchStmt:
				if value.Tok == token.GOTO || value.Label != nil {
					leaves = true
				}
			case *ast.ExprStmt:
				if call, ok := value.X.(*ast.CallExpr); ok {
					if identifier, ok := call.Fun.(*ast.Ident);
						ok && identifier.Name == "panic" {
						leaves = true
					}
				}
			}
			return !leaves
		},
	)
	return leaves
}

// putObject returns the local variable passed to a direct
// (*sync.Pool).Put call.
func (a *pooledValueAnalysis) putObject(call *ast.CallExpr) types.Object {
	if call == nil || len(call.Args) != 1 || !isSyncPoolPut(a.info, call) {
		return nil
	}
	return a.localObject(call.Args[0])
}

func (a *pooledValueAnalysis) localObject(expression ast.Expr) types.Object {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if identifier == nil {
		return nil
	}
	variable, _ := a.info.ObjectOf(identifier).(*types.Var)
	if variable == nil ||
		variable.IsField() ||
		variable.Pkg() == nil ||
		variable.Parent() == variable.Pkg().Scope() {
		return nil
	}
	return variable
}

// resolveAliases records local variables whose every assignment is an alias
// of the same pooled variable, made after that variable's own assignments.
// It iterates so that aliases of aliases resolve; an assignment from the
// variable itself, such as view = view[:n], keeps the alias.
func (a *pooledValueAnalysis) resolveAliases() {
	pooled := make(map[types.Object]bool)
	for _, put := range a.deferred {
		pooled[put.object] = true
	}
	for _, put := range a.immediate {
		pooled[put.object] = true
	}
	a.aliases = make(map[types.Object]types.Object)
	for {
		next := make(map[types.Object]types.Object)
		rejected := make(map[types.Object]bool)
		for _, assignment := range a.assignments {
			object := assignment.object
			if pooled[object] || a.unknownState[object] || rejected[object] {
				continue
			}
			root := a.aliasRoot(assignment.value)
			if root == object && a.directAliasRoot(assignment.value) == object {
				continue
			}
			if root == nil ||
				!pooled[root] ||
				a.assignedBetween(root, assignment.position, token.Pos(1 << 62)) {
				rejected[object] = true
				delete(next, object)
				continue
			}
			if previous, found := next[object]; found && previous != root {
				rejected[object] = true
				delete(next, object)
				continue
			}
			next[object] = root
		}
		if len(next) == len(a.aliases) {
			a.aliases = next
			return
		}
		a.aliases = next
	}
}

// aliasRoot returns the pooled variable the expression views, following
// local alias variables.
func (a *pooledValueAnalysis) aliasRoot(expression ast.Expr) types.Object {
	root := a.directAliasRoot(expression)
	if alias, found := a.aliases[root]; found {
		return alias
	}
	return root
}

// directAliasRoot returns the variable whose memory the expression shares:
// the variable itself when it has a reference type, a slice expression or
// dereference of such a view, or the Bytes or AvailableBuffer result of a
// *bytes.Buffer.
func (a *pooledValueAnalysis) directAliasRoot(expression ast.Expr) types.Object {
	if expression == nil {
		return nil
	}
	expression = ast.Unparen(expression)
	switch value := expression.(type) {
	case *ast.Ident:
		object := a.localObject(value)
		if object == nil || !sharesMemory(object.Type()) {
			return nil
		}
		return object
	case *ast.SliceExpr:
		if isStringLike(a.info.TypeOf(value.X)) {
			return nil
		}
		return a.viewRoot(value.X)
	case *ast.StarExpr:
		if !sharesMemory(a.info.TypeOf(value)) {
			return nil
		}
		return a.viewRoot(value.X)
	case *ast.CallExpr:
		selector, _ := ast.Unparen(value.Fun).(*ast.SelectorExpr)
		if selector == nil || len(value.Args) != 0 {
			return nil
		}
		if !isBytesBufferMethod(a.info, selector, "Bytes") &&
			!isBytesBufferMethod(a.info, selector, "AvailableBuffer") {
			return nil
		}
		return a.viewRoot(selector.X)
	default:
		return nil
	}
}

// viewRoot resolves the operand of a slice, dereference, or method call to
// the pooled variable it reads, through local aliases.
func (a *pooledValueAnalysis) viewRoot(expression ast.Expr) types.Object {
	expression = ast.Unparen(expression)
	if identifier, ok := expression.(*ast.Ident); ok {
		object := a.localObject(identifier)
		if alias, found := a.aliases[object]; found {
			return alias
		}
		return object
	}
	return a.directAliasRoot(expression)
}

// sharesMemory reports whether copying a value of the type still shares the
// memory it refers to.
func sharesMemory(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	switch types.Unalias(type_).Underlying().(type) {
	case *types.Pointer, *types.Slice, *types.Map:
		return true
	default:
		return false
	}
}

func (a *pooledValueAnalysis) assignedBetween(object types.Object, start, end token.Pos) bool {
	for _, assignment := range a.assignments {
		if assignment.object == object &&
			start < assignment.position &&
			assignment.position < end {
			return true
		}
	}
	return false
}

// firstUseAfter returns the first read of the pooled variable or one of its
// aliases after an immediate Put, and the variable read. It scans the
// following statements of the block and stops at the first assignment of the
// pooled variable, a return, or a label that a jump could reach.
func (a *pooledValueAnalysis) firstUseAfter(put pooledPut) (ast.Node, types.Object) {
	for _, statement := range a.following[put.statement] {
		if _, labeled := statement.(*ast.LabeledStmt); labeled {
			return nil, nil
		}
		limit := statement.End()
		if position, found := a.firstAssignmentIn(put.object, statement); found {
			limit = position
		}
		var use *ast.Ident
		var used types.Object
		ast.Inspect(
			statement,
			func(node ast.Node) bool {
				if use != nil || node == nil || node.Pos() >= limit {
					return false
				}
				switch value := node.(type) {
				case *ast.AssignStmt:
					for _, right := range value.Rhs {
						ast.Inspect(
							right,
							a.useFinder(put.object, limit, &use, &used),
						)
					}
					for _, left := range value.Lhs {
						if _, plain := ast.Unparen(left).(*ast.Ident);
							!plain {
							ast.Inspect(
								left,
								a.useFinder(
									put.object,
									limit,
									&use,
									&used,
								),
							)
						}
					}
					return false
				case *ast.CallExpr:
					if a.isLengthCall(value) {
						return false
					}
				}
				return a.useFinder(put.object, limit, &use, &used)(node)
			},
		)
		if use != nil {
			return use, used
		}
		if limit != statement.End() {
			return nil, nil
		}
		if _, returns := statement.(*ast.ReturnStmt); returns {
			return nil, nil
		}
	}
	return nil, nil
}

// firstAssignmentIn returns the position of the first assignment of the
// object inside the statement.
func (a *pooledValueAnalysis) firstAssignmentIn(
	object types.Object,
	statement ast.Stmt,
) (token.Pos, bool) {
	for _, assignment := range a.assignments {
		if assignment.object == object &&
			statement.Pos() <= assignment.position &&
			assignment.position < statement.End() {
			return assignment.position, true
		}
	}
	return token.NoPos, false
}

// isLengthCall reports whether the call is the builtin len or cap, which
// read only the header of a slice, map, or channel.
func (a *pooledValueAnalysis) isLengthCall(call *ast.CallExpr) bool {
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if identifier == nil {
		return false
	}
	builtin, _ := a.info.Uses[identifier].(*types.Builtin)
	return builtin != nil && (builtin.Name() == "len" || builtin.Name() == "cap")
}

func (a *pooledValueAnalysis) useFinder(
	object types.Object,
	limit token.Pos,
	use **ast.Ident,
	used *types.Object,
) func(ast.Node) bool {
	return func(node ast.Node) bool {
		if *use != nil || node == nil || node.Pos() >= limit {
			return false
		}
		if call, ok := node.(*ast.CallExpr); ok && a.isLengthCall(call) {
			return false
		}
		identifier, ok := node.(*ast.Ident)
		if !ok {
			return true
		}
		reference := a.info.Uses[identifier]
		if reference == nil {
			return true
		}
		if reference == object || a.aliases[reference] == object {
			*use = identifier
			*used = reference
			return false
		}
		return true
	}
}
