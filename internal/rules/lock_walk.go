package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"go/version"
	"strings"
)

// heldLock is one sync.Mutex or sync.RWMutex a function holds: its identity,
// the variable its chain starts from, and how the code spells it. A mutex
// reached through an index expression also has the identity of the element
// its last index selects.
type heldLock struct {
	key string
	root *types.Var
	name string
	field types.Object
	element string
}

// lockWalker follows the locks a function body holds in source order. Lock
// and RLock add a mutex and a call to Unlock or RUnlock that is not deferred
// releases it; deferred calls keep a mutex held to the end. The held set is
// saved before each branch and restored after a branch that ends in return,
// panic, break, continue or goto. Function literals are not entered, and a
// call started by a go statement is not treated as made under the lock.
type lockWalker struct {
	info *types.Info
	// acquire is called before a mutex is added to the held set.
	acquire func(lock heldLock, call *ast.CallExpr, held []heldLock)
	// call is called for every other call made while the walk runs.
	call func(call *ast.CallExpr, held []heldLock)
	// statement is called for each simple statement before its calls.
	statement func(statement ast.Stmt, held []heldLock)
	// release is called when a mutex is unlocked, held or not.
	release func(lock heldLock, call *ast.CallExpr, held []heldLock)
	// breaks holds the break targets the walk is inside, innermost last.
	breaks *[]lockBreakTarget
	// mustHold keeps after an if statement only the mutexes held on every
	// branch that falls out of it, instead of those of the branch taken.
	mustHold bool
	// loopBackEdges enters a loop body with only the mutexes that are also
	// held where the body loops back, at its end or at a continue, instead
	// of all those held before the loop, runs a for statement's post
	// statement with the mutexes held at every such point, and keeps a
	// mutex at a join only when every path holds it through the same
	// variable, not merely the same field of another value.
	loopBackEdges bool
	// indexes, when set, lets a mutex be reached through the index
	// expressions it accepts, and forgets such a mutex wherever the element
	// it is reached through may change: at a call other than a pure
	// builtin, at a write that may replace the element, the slice or the
	// variable it is reached from, and at an unlock of the same field or of
	// a mutex variable, which may be the same mutex reached another way.
	indexes *lockIndexes
}

// lockIndexes accepts an index expression on a slice or an array whose
// index is a constant or a local variable that the package never assigns
// after declaring it and never takes the address of, so it names one
// element wherever it is used. Constant indexes with the same value share
// one step.
type lockIndexes struct {
	variables map[*types.Var]bool
	constants map[string]types.Object
}

// newLockIndexes finds the local variables of the files that are only
// assigned where they are declared. Taking a variable's address or
// selecting from it, which may call a pointer method, counts as an
// assignment. Before Go 1.22, or when a file's version is unknown, a
// variable a range statement declares is one variable that every
// iteration assigns, so a goroutine started in the loop sees it change.
func newLockIndexes(info *types.Info, files []PackageFile) *lockIndexes {
	declared := make(map[*types.Var]bool)
	written := make(map[types.Object]bool)
	write := func(expression ast.Expr) {
		if identifier, ok := ast.Unparen(expression).(*ast.Ident); ok {
			written[info.Uses[identifier]] = true
		}
	}
	for _, file := range files {
		shared := version.Compare(info.FileVersions[file.Syntax()], "go1.22") < 0
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.Ident:
					variable, _ := info.Defs[value].(*types.Var)
					if variable != nil &&
						variable.Parent() != nil &&
						variable.Parent() != variable.Pkg().Scope() {
						declared[variable] = true
					}
				case *ast.AssignStmt:
					for _, left := range value.Lhs {
						write(left)
					}
				case *ast.IncDecStmt:
					write(value.X)
				case *ast.RangeStmt:
					for _, variable := range
						[]ast.Expr{value.Key, value.Value} {
						write(variable)
						if identifier, ok := variable.(*ast.Ident);
							ok && shared {
							written[info.Defs[identifier]] = true
						}
					}
				case *ast.UnaryExpr:
					if value.Op == token.AND {
						write(value.X)
					}
				case *ast.SelectorExpr:
					write(value.X)
				}
				return true
			},
		)
	}
	variables := make(map[*types.Var]bool, len(declared))
	for variable := range declared {
		variables[variable] = !written[variable]
	}
	return &lockIndexes{variables: variables, constants: make(map[string]types.Object)}
}

// step returns the chain step for an index expression the indexes accept:
// the index variable, or an object standing for the constant's value.
func (x *lockIndexes) step(info *types.Info, expression *ast.IndexExpr) types.Object {
	if x == nil {
		return nil
	}
	container := info.TypeOf(expression.X).Underlying()
	_, slice := container.(*types.Slice)
	_, array := container.(*types.Array)
	if !slice && !array {
		return nil
	}
	if value := info.Types[expression.Index].Value; value != nil {
		key := value.ExactString()
		if x.constants[key] == nil {
			x.constants[key] = types.NewConst(
				token.NoPos,
				nil,
				key,
				types.Typ[types.UntypedInt],
				value,
			)
		}
		return x.constants[key]
	}
	identifier, _ := ast.Unparen(expression.Index).(*ast.Ident)
	variable, _ := info.Uses[identifier].(*types.Var)
	if !x.variables[variable] {
		return nil
	}
	return variable
}

// forget drops the mutexes held through an index expression whose element
// a write to one of the targets may replace.
func (w lockWalker) forget(held []heldLock, targets ...ast.Expr) []heldLock {
	if w.indexes == nil {
		return held
	}
	return keepHeld(
		held,
		func(lock heldLock) bool {
			kept := true
			for _, target := range targets {
				kept = kept && (target == nil || w.keeps(lock, target))
			}
			return kept
		},
	)
}

// keeps reports whether a write to target leaves the element a mutex is
// held through in place: target is a variable other than the one the
// mutex is reached from, or a field of the element itself whose type
// holds no struct or array that could contain the element's slice.
func (w lockWalker) keeps(lock heldLock, target ast.Expr) bool {
	switch value := ast.Unparen(target).(type) {
	case *ast.Ident:
		return w.info.Uses[value] != types.Object(lock.root)
	case *ast.SelectorExpr:
		chain, root, _, ok := lockChain(w.info, value.X, w.indexes)
		return ok &&
			root == lock.root &&
			lockChainKey(chain) == lock.element &&
			!holdsValues(w.info.TypeOf(value))
	}
	return false
}

// holdsValues reports whether a value of the type may hold a struct or an
// array in place.
func holdsValues(type_ types.Type) bool {
	_, parameter := type_.(*types.TypeParam)
	_, structure := type_.Underlying().(*types.Struct)
	_, array := type_.Underlying().(*types.Array)
	return parameter || structure || array
}

// keepHeld returns the held mutexes that are not reached through an index
// expression or for which keep reports true.
func keepHeld(held []heldLock, keep func(heldLock) bool) []heldLock {
	result := make([]heldLock, 0, len(held))
	for _, lock := range held {
		if lock.element == "" || keep(lock) {
			result = append(result, lock)
		}
	}
	return result
}

// lockWalkPure reports whether a call is a builtin that writes nothing.
// append is not one: it writes into the backing array of its first
// argument, which may hold the locked element, as append(s[:i], v) does.
func lockWalkPure(info *types.Info, call *ast.CallExpr) bool {
	for _, name := range
		[]string{"cap", "complex", "imag", "len", "make", "max", "min", "new", "real"} {
		if builtinNamed(info, call.Fun, name) {
			return true
		}
	}
	return false
}

// lockBreakTarget is a for, range, switch, type switch or select statement a
// break can leave, with the held sets at each break that targets it and, for
// a loop, at each continue that targets it.
type lockBreakTarget struct {
	label string
	held [][]heldLock
	loop bool
	continued [][]heldLock
}

func (w lockWalker) walk(body *ast.BlockStmt) {
	if body != nil {
		w.breaks = &[]lockBreakTarget{}
		w.block(body.List, nil)
	}
}

// enter pushes a break target and returns a function that pops it and
// returns the held sets its breaks and continues recorded.
func (w lockWalker) enter(label string, loop bool) func() lockBreakTarget {
	*w.breaks = append(*w.breaks, lockBreakTarget{label: label, loop: loop})
	return func() lockBreakTarget {
		targets := *w.breaks
		top := targets[len(targets) - 1]
		*w.breaks = targets[:len(targets) - 1]
		return top
	}
}

// branch records the held set at a break or continue on the statement it
// targets: the innermost one with its label, or, without a label, the
// innermost one, which for a continue must be a loop.
func (w lockWalker) branch(statement *ast.BranchStmt, held []heldLock) {
	targets := *w.breaks
	for index := len(targets) - 1; index >= 0; index-- {
		target := &targets[index]
		if statement.Label != nil && target.label != statement.Label.Name ||
			statement.Tok == token.CONTINUE && !target.loop {
			continue
		}
		if statement.Tok == token.BREAK {
			target.held = append(target.held, cloneHeld(held))
		} else {
			target.continued = append(target.continued, cloneHeld(held))
		}
		return
	}
}

// loopEntry returns the mutexes held at the start of every iteration of a
// loop entered holding held: with loopBackEdges, those that the end of the
// body and each continue, followed by the post statement, still hold. A
// quiet walk without callbacks finds them; one pass reaches the fixed point
// because locks only add and unlocks only remove mutexes.
func (w lockWalker) loopEntry(
	held []heldLock,
	label string,
	body *ast.BlockStmt,
	post ast.Stmt,
) []heldLock {
	if !w.loopBackEdges || len(held) == 0 {
		return held
	}
	quiet := lockWalker{
		info: w.info,
		breaks: &[]lockBreakTarget{},
		mustHold: w.mustHold,
		loopBackEdges: true,
		indexes: w.indexes,
	}
	leave := quiet.enter(label, true)
	after, terminated := quiet.block(body.List, cloneHeld(held))
	sets := [][]heldLock{held}
	for _, state := range backEdges(leave(), after, terminated) {
		state, _ = quiet.stmt(post, state)
		sets = append(sets, state)
	}
	return quiet.intersect(sets)
}

// backEdges returns the held sets where a loop body loops back: at each
// continue that targets the loop and at the end of the body when it falls
// out.
func backEdges(target lockBreakTarget, after []heldLock, terminated bool) [][]heldLock {
	back := target.continued
	if !terminated {
		back = append(back, after)
	}
	return back
}

// intersect keeps the mutexes held in every one of the sets: those with
// the same identity or, with loopBackEdges, also reached through the same
// variable.
func (w lockWalker) intersect(sets [][]heldLock) []heldLock {
	if w.loopBackEdges {
		return intersectHeldBy(sets, true)
	}
	return intersectHeld(sets)
}

// intersectHeld keeps the mutexes held in every one of the sets.
func intersectHeld(sets [][]heldLock) []heldLock {
	return intersectHeldBy(sets, false)
}

// intersectHeldBy keeps the mutexes held in every one of the sets, matched
// by identity and, when sameRoot is set, by the variable they are reached
// through.
func intersectHeldBy(sets [][]heldLock, sameRoot bool) []heldLock {
	if len(sets) == 0 {
		return nil
	}
	result := make([]heldLock, 0, len(sets[0]))
	for _, lock := range sets[0] {
		everywhere := true
		for _, other := range sets[1:] {
			found := false
			for _, candidate := range other {
				found = found ||
					candidate.key == lock.key &&
						(!sameRoot || candidate.root == lock.root)
			}
			everywhere = everywhere && found
		}
		if everywhere {
			result = append(result, lock)
		}
	}
	return result
}

func (w lockWalker) block(statements []ast.Stmt, held []heldLock) ([]heldLock, bool) {
	for _, statement := range statements {
		var terminated bool
		held, terminated = w.stmt(statement, held)
		if terminated {
			return held, true
		}
	}
	return held, false
}

func (w lockWalker) stmt(statement ast.Stmt, held []heldLock) ([]heldLock, bool) {
	return w.labeled(statement, held, "")
}

func (w lockWalker) labeled(statement ast.Stmt, held []heldLock, label string) ([]heldLock, bool) {
	switch value := statement.(type) {
	case nil:
		return held, false
	case *ast.BlockStmt:
		return w.block(value.List, held)
	case *ast.LabeledStmt:
		return w.labeled(value.Stmt, held, value.Label.Name)
	case *ast.IfStmt:
		held, _ = w.stmt(value.Init, held)
		held = w.expressions(held, value.Cond)
		saved := cloneHeld(held)
		then, thenTerminated := w.block(value.Body.List, cloneHeld(saved))
		otherwise, elseTerminated := cloneHeld(saved), false
		if value.Else != nil {
			otherwise, elseTerminated = w.stmt(value.Else, cloneHeld(saved))
		}
		switch {
		case thenTerminated && elseTerminated:
			return saved, true
		case thenTerminated:
			return otherwise, false
		case elseTerminated:
			return then, false
		case w.mustHold:
			return w.intersect([][]heldLock{then, otherwise}), false
		case value.Else == nil:
			return then, false
		}
		return otherwise, false
	case *ast.SwitchStmt:
		held, _ = w.stmt(value.Init, held)
		held = w.expressions(held, value.Tag)
		return w.clauses(value.Body, held, label, true)
	case *ast.TypeSwitchStmt:
		held, _ = w.stmt(value.Init, held)
		held, _ = w.stmt(value.Assign, held)
		return w.clauses(value.Body, held, label, true)
	case *ast.SelectStmt:
		return w.clauses(value.Body, held, label, false)
	case *ast.ForStmt:
		held, _ = w.stmt(value.Init, held)
		held = w.expressions(held, value.Cond)
		saved := w.loopEntry(cloneHeld(held), label, value.Body, value.Post)
		leave := w.enter(label, true)
		after, terminated := w.block(value.Body.List, cloneHeld(saved))
		target := leave()
		if !w.loopBackEdges {
			w.stmt(value.Post, after)
		} else if back := backEdges(target, after, terminated); len(back) != 0 {
			w.stmt(value.Post, w.intersect(back))
		}
		exits := target.held
		if value.Cond != nil {
			exits = append(exits, saved)
		}
		if len(exits) == 0 {
			// An endless loop without a break never falls out.
			return saved, true
		}
		return w.intersect(exits), false
	case *ast.RangeStmt:
		held = w.forget(w.expressions(held, value.X), value.Key, value.Value)
		saved := w.loopEntry(cloneHeld(held), label, value.Body, nil)
		leave := w.enter(label, true)
		w.block(value.Body.List, cloneHeld(saved))
		return w.intersect(append(leave().held, saved)), false
	case *ast.DeferStmt:
		return held, false
	case *ast.GoStmt:
		// The started function runs on its own goroutine; only evaluating
		// its function value and arguments happens under the lock.
		return w.expressions(
			held,
			append([]ast.Expr{value.Call.Fun}, value.Call.Args...)...,
		), false
	case *ast.ReturnStmt:
		if w.statement != nil {
			w.statement(value, held)
		}
		return w.expressions(held, value.Results...), true
	case *ast.BranchStmt:
		if value.Tok == token.BREAK || value.Tok == token.CONTINUE {
			w.branch(value, held)
		}
		return held, value.Tok != token.FALLTHROUGH
	case *ast.ExprStmt:
		if w.statement != nil {
			w.statement(value, held)
		}
		held = w.expressions(held, value.X)
		return held, lockWalkPanics(w.info, value.X)
	case *ast.AssignStmt:
		if w.statement != nil {
			w.statement(value, held)
		}
		held = w.expressions(held, value.Rhs...)
		return w.forget(w.expressions(held, value.Lhs...), value.Lhs...), false
	case *ast.IncDecStmt:
		if w.statement != nil {
			w.statement(value, held)
		}
		return w.forget(w.expressions(held, value.X), value.X), false
	case *ast.SendStmt:
		return w.expressions(held, value.Chan, value.Value), false
	case *ast.DeclStmt:
		if declaration, ok := value.Decl.(*ast.GenDecl); ok {
			for _, specification := range declaration.Specs {
				if values, ok := specification.(*ast.ValueSpec); ok {
					held = w.expressions(held, values.Values...)
				}
			}
		}
		return held, false
	}
	return held, false
}

// clauses walks each case or communication clause from the held set before
// the statement. The statement is left with the mutexes held at the end of
// every clause that falls out of it, at every break that targets it, and,
// for a switch without a default, before it.
func (w lockWalker) clauses(
	body *ast.BlockStmt,
	held []heldLock,
	label string,
	isSwitch bool,
) ([]heldLock, bool) {
	saved := cloneHeld(held)
	leave := w.enter(label, false)
	exits := make([][]heldLock, 0)
	hasDefault := false
	for _, clause := range body.List {
		var statements []ast.Stmt
		clauseHeld := cloneHeld(saved)
		switch value := clause.(type) {
		case *ast.CaseClause:
			hasDefault = hasDefault || value.List == nil
			clauseHeld = w.expressions(clauseHeld, value.List...)
			statements = value.Body
		case *ast.CommClause:
			clauseHeld, _ = w.stmt(value.Comm, clauseHeld)
			statements = value.Body
		}
		after, terminated := w.block(statements, clauseHeld)
		if !terminated {
			exits = append(exits, after)
		}
	}
	exits = append(exits, leave().held...)
	if isSwitch && !hasDefault {
		exits = append(exits, saved)
	}
	if len(exits) == 0 {
		return saved, true
	}
	return w.intersect(exits), false
}

// expressions visits the calls in expressions in source order, without
// entering function literals, and returns the updated held set.
func (w lockWalker) expressions(held []heldLock, expressions ...ast.Expr) []heldLock {
	for _, expression := range expressions {
		if expression == nil {
			continue
		}
		ast.Inspect(
			expression,
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.FuncLit:
					return false
				case *ast.CallExpr:
					lock, operation, ok := lockIdentity(
						w.info,
						value,
						w.indexes,
					)
					if !ok {
						if w.call != nil {
							w.call(value, held)
						}
						if w.indexes != nil &&
							!lockWalkPure(w.info, value) {
							held = keepHeld(
								held,
								func(heldLock) bool {
									return false
								},
							)
						}
						return true
					}
					if operation == "Lock" || operation == "RLock" {
						if w.acquire != nil {
							w.acquire(lock, value, held)
						}
						held = holdLock(held, lock)
					} else {
						if w.release != nil {
							w.release(lock, value, held)
						}
						held = releaseLock(held, lock)
						if w.indexes != nil {
							field, _ := lock.field.(*types.Var)
							held = keepHeld(
								held,
								func(other heldLock) bool {
									return field != nil &&
										field.IsField() &&
										other.field !=
											lock.field
								},
							)
						}
					}
				}
				return true
			},
		)
	}
	return held
}

// lockIdentity returns the mutex a Lock, RLock, Unlock or RUnlock call on a
// sync.Mutex or sync.RWMutex uses. A mutex is identified by its chain of
// struct fields from the value the selector starts at, so two instances of
// one type share an identity, while two fields of that type do not; a
// package or local variable that is itself the mutex is its own identity.
// With indexes, the chain may run through the index expressions they
// accept.
func lockIdentity(
	info *types.Info,
	call *ast.CallExpr,
	indexes *lockIndexes,
) (heldLock, string, bool) {
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return heldLock{}, "", false
	}
	switch selector.Sel.Name {
	case "Lock", "RLock", "Unlock", "RUnlock":
	default:
		return heldLock{}, "", false
	}
	method, _ := info.Uses[selector.Sel].(*types.Func)
	if method == nil || !syncMutexMethod(method) {
		return heldLock{}, "", false
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return heldLock{}, "", false
	}
	chain, root, element, ok := lockChain(info, selector.X, indexes)
	if !ok {
		return heldLock{}, "", false
	}
	elementKey := lockChainKey(chain[:element])
	// A promoted Lock from an embedded mutex adds the embedded fields.
	current := selection.Recv()
	for _, index := range selection.Index()[:len(selection.Index()) - 1] {
		if pointer, ok := current.Underlying().(*types.Pointer); ok {
			current = pointer.Elem()
		}
		structure, ok := current.Underlying().(*types.Struct)
		if !ok || index >= structure.NumFields() {
			return heldLock{}, "", false
		}
		field := structure.Field(index)
		chain = append(chain, fieldOrigin(field))
		current = field.Type()
	}
	if len(chain) == 0 {
		// A variable that is itself the mutex, as in mu.Lock().
		if root == nil {
			return heldLock{}, "", false
		}
		chain = []types.Object{root}
	}
	return heldLock{
		key: lockChainKey(chain),
		root: root,
		name: types.ExprString(selector.X),
		field: chain[len(chain) - 1],
		element: elementKey,
	}, selector.Sel.Name, true
}

// lockChainKey joins the identities of a chain's steps.
func lockChainKey(chain []types.Object) string {
	parts := make([]string, len(chain))
	for index, object := range chain {
		parts[index] = fmt.Sprintf("%p", object)
	}
	return strings.Join(parts, ".")
}

// lockFieldChain returns the struct fields an expression selects from its
// root variable, or the variable itself when it is not a struct value with
// selected fields, along with the root variable.
func lockFieldChain(info *types.Info, expression ast.Expr) ([]types.Object, *types.Var, bool) {
	chain, root, _, ok := lockChain(info, expression, nil)
	return chain, root, ok
}

// lockChain is lockFieldChain that also follows the index expressions
// indexes accept, and returns the length of the chain through its last
// index step, or zero without one.
func lockChain(
	info *types.Info,
	expression ast.Expr,
	indexes *lockIndexes,
) ([]types.Object, *types.Var, int, bool) {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident:
		variable, _ := info.Uses[value].(*types.Var)
		if variable == nil {
			return nil, nil, 0, false
		}
		if _, isStruct := variable.Type().Underlying().(*types.Struct); isStruct {
			return nil, variable, 0, true
		}
		if pointer, isPointer := variable.Type().Underlying().(*types.Pointer); isPointer {
			if _, isStruct := pointer.Elem().Underlying().(*types.Struct); isStruct {
				return nil, variable, 0, true
			}
		}
		return []types.Object{variable}, variable, 0, true
	case *ast.StarExpr:
		return lockChain(info, value.X, indexes)
	case *ast.SelectorExpr:
		selection := info.Selections[value]
		if selection == nil || selection.Kind() != types.FieldVal {
			return nil, nil, 0, false
		}
		chain, root, element, ok := lockChain(info, value.X, indexes)
		if !ok {
			return nil, nil, 0, false
		}
		return append(chain, fieldOrigin(selection.Obj())), root, element, true
	case *ast.IndexExpr:
		step := indexes.step(info, value)
		chain, root, _, ok := lockChain(info, value.X, indexes)
		if step == nil || !ok {
			return nil, nil, 0, false
		}
		chain = append(chain, step)
		return chain, root, len(chain), true
	}
	return nil, nil, 0, false
}

func holdLock(held []heldLock, lock heldLock) []heldLock {
	for _, current := range held {
		if current.key == lock.key {
			return held
		}
	}
	return append(cloneHeld(held), lock)
}

func releaseLock(held []heldLock, lock heldLock) []heldLock {
	for index, current := range held {
		if current.key == lock.key {
			result := append(cloneHeld(held[:index]), held[index + 1:]...)
			return result
		}
	}
	return held
}

func cloneHeld(held []heldLock) []heldLock {
	return append([]heldLock(nil), held...)
}

func lockWalkPanics(info *types.Info, expression ast.Expr) bool {
	call, ok := ast.Unparen(expression).(*ast.CallExpr)
	if !ok {
		return false
	}
	identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok {
		return false
	}
	builtin, _ := info.Uses[identifier].(*types.Builtin)
	return builtin != nil && builtin.Name() == "panic"
}
