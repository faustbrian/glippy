package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
)

type mutexAsQueueRule struct{}

// NewMutexAsQueueRule constructs the nursery rule for slices and maps that
// one goroutine fills and another drains under the same mutex.
func NewMutexAsQueueRule() Rule {
	return mutexAsQueueRule{}
}

func (mutexAsQueueRule) Metadata() Metadata {
	return Metadata{
		ID: "mutex-as-queue",
		Summary: "detects slices and maps used as queues between goroutines under a mutex",
		Documentation: "A struct field that one function appends to and another, running on a different goroutine, takes items out of, both while holding the same mutex, is a queue built from a lock. The consumer has to poll or pair the mutex with a condition variable to learn that items arrived, the producer cannot be slowed down when the consumer falls behind, and every access must remember to lock. A channel is that queue: a send hands an item to the consumer, a receive blocks until one arrives, a buffer bounds the backlog, and close tells the consumer the producer is done. Keep the mutex for guarding state that goroutines share, and pass data between them over a channel.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetNursery},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryMaintainability, CategorySuspicious},
		KnownLimitations: []string{
			"Only struct fields locked through a sync.Mutex or sync.RWMutex field, named or embedded, of the same struct value path are tracked, not mutexes held as a sync.Locker or reached through a call. The path may index a slice or array with a constant or with a local variable that is never reassigned and whose address is never taken, and the same index must reach the mutex and the field; map indexes and other indexes are not followed. A mutex reached through an index is forgotten at any call other than a builtin that writes nothing, which excludes append, at a write that may replace its element, the slice or the variable it is reached from, and at an unlock of the same field or of a mutex variable. Calls inside the filling or draining statement itself, as in field = make([]T, 0, f()), are taken as made while the mutex is held, even when they may move the element. A range variable counts as a stable index only in files whose Go version is 1.22 or later. A field is filled by field = append(field, ...) on a slice or field[key] = value on a map, and drained by assigning it nil, an empty literal, make, or a slice of itself, or, for a map, by clear, in a function that also reads it, as in batch := field or field[0]. The lock is followed through the branches of one function: a mutex counts as held only when every path to the operation holds it, so an unlock in a branch that returns or continues keeps it held after the branch, while a lock taken in only one branch, or released by a loop before it loops back, does not. Every path must hold the mutex through the same variable, so a branch that locks the same field of another value does not count. A function that uses goto or fallthrough is skipped. When two values of one type are locked at once, only the one locked first counts as held, and when several mutexes of the same path are held, the first one locked is the queue's mutex. A variable reassigned while it holds the mutex, as in q = q.next under q.mu, still counts as holding it through that variable, so a drain after the reassignment can be reported for a value whose mutex is not held.",
			"The filling and draining functions must differ, and at least one must be started by a go statement in the package, as a function literal or a function or method declared in the package, or be called directly from such a function. The drain must repeat: it sits inside a for or range loop, or its function is called inside a loop of a started goroutine, so a list emptied once, as at shutdown, is not reported. Goroutines started in other packages, through function values, or more than one call deep are not followed, so queues drained by an exported method that callers run on their own goroutines are not reported.",
			"No fix is offered because replacing the field with a channel changes the type's API and its blocking behavior.",
		},
		Examples: []Example{
			{
				Title: "Pass items over a channel instead of a locked slice",
				Incorrect: "func (b *batcher) Add(item Item) {\n\tb.mu.Lock()\n\tb.pending = append(b.pending, item)\n\tb.mu.Unlock()\n}\n\nfunc (b *batcher) run() {\n\tfor range time.Tick(time.Second) {\n\t\tb.mu.Lock()\n\t\tbatch := b.pending\n\t\tb.pending = nil\n\t\tb.mu.Unlock()\n\t\tb.send(batch)\n\t}\n}\n\nfunc (b *batcher) Start() { go b.run() }",
				Correct: "func (b *batcher) Add(item Item) {\n\tb.items <- item\n}\n\nfunc (b *batcher) run() {\n\tfor item := range b.items {\n\t\tb.send([]Item{item})\n\t}\n}",
			},
		},
	}
}

type queueKey struct {
	mutex types.Object
	field types.Object
}

type queueSite struct {
	file PackageFile
	node ast.Node
	function ast.Node
	inLoop bool
}

func (mutexAsQueueRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("mutex-as-queue requires package types")
	}
	info := ctx.Info()
	declarations := make(map[types.Object]*ast.FuncDecl)
	var functions []struct {
		file PackageFile
		node ast.Node
		body *ast.BlockStmt
	}
	for _, file := range ctx.Files() {
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.FuncDecl:
					if object := info.Defs[value.Name]; object != nil {
						declarations[object] = value
					}
					if value.Body != nil {
						functions = append(
							functions,
							struct {
								file PackageFile
								node ast.Node
								body *ast.BlockStmt
							}{file, value, value.Body},
						)
					}
				case *ast.FuncLit:
					functions = append(
						functions,
						struct {
							file PackageFile
							node ast.Node
							body *ast.BlockStmt
						}{file, value, value.Body},
					)
				}
				return true
			},
		)
	}
	started, repeated := goroutineFunctions(info, ctx.Files(), declarations)
	indexes := newLockIndexes(info, ctx.Files())
	fills := make(map[queueKey][]queueSite)
	drains := make(map[queueKey][]queueSite)
	for _, function := range functions {
		filled, drained := queueOperations(info, indexes, function.body)
		for _, operation := range filled {
			fills[operation.key] = append(
				fills[operation.key],
				queueSite{function.file, operation.node, function.node, false},
			)
		}
		for _, operation := range drained {
			drains[operation.key] = append(
				drains[operation.key],
				queueSite{
					function.file,
					operation.node,
					function.node,
					operation.inLoop,
				},
			)
		}
	}
	findings := make([]PackageFinding, 0)
	for key, drainSites := range drains {
		for _, drain := range drainSites {
			if !drain.file.Target() || !ctx.OwnsTarget(drain.file) {
				continue
			}
			fill, found := pairedFill(fills[key], drain, started, repeated)
			if !found {
				continue
			}
			range_, err := drain.file.Range(drain.node)
			if err != nil {
				return nil, err
			}
			finding := Finding{
				MessageKey: "mutex-as-queue",
				Message: fmt.Sprintf(
					"%s is a queue built from a lock: %s appends to it under %s and this drains it",
					key.field.Name(),
					queueFunctionName(fill.function),
					key.mutex.Name(),
				),
				Range: range_,
				Help: "pass the items to the consuming goroutine over a channel and keep the mutex for shared state",
			}
			if fill.file.Syntax() == drain.file.Syntax() {
				related, err := fill.file.Range(fill.node)
				if err != nil {
					return nil, err
				}
				finding.Related = []Related{
					{Range: related, Message: "items are added here"},
				}
			}
			findings = append(
				findings,
				PackageFinding{File: drain.file, Finding: finding},
			)
		}
	}
	sort.SliceStable(
		findings,
		func(left, right int) bool {
			return findings[left].Finding.Range.Start <
				findings[right].Finding.Range.Start
		},
	)
	return findings, nil
}

// pairedFill returns a fill of the same queue in another function, where
// the fill or the drain runs on a goroutine the package starts and the
// drain repeats: it sits inside a loop, or its function is called inside a
// loop of a started goroutine.
func pairedFill(
	fills []queueSite,
	drain queueSite,
	started map[ast.Node]bool,
	repeated map[ast.Node]bool,
) (queueSite, bool) {
	if !drain.inLoop && !repeated[drain.function] {
		return queueSite{}, false
	}
	var match queueSite
	found := false
	for _, fill := range fills {
		if fill.function != drain.function &&
			(started[fill.function] || started[drain.function]) {
			if fill.file.Syntax() == drain.file.Syntax() {
				return fill, true
			}
			if !found {
				match, found = fill, true
			}
		}
	}
	return match, found
}

func queueFunctionName(function ast.Node) string {
	if declaration, ok := function.(*ast.FuncDecl); ok {
		return declaration.Name.Name
	}
	return "a function literal"
}

// goroutineFunctions returns the function literals and declarations that a
// go statement in the package starts, and the package functions they call
// directly; and, of those callees, the ones called inside a loop, which run
// repeatedly.
func goroutineFunctions(
	info *types.Info,
	files []PackageFile,
	declarations map[types.Object]*ast.FuncDecl,
) (map[ast.Node]bool, map[ast.Node]bool) {
	repeated := make(map[ast.Node]bool)
	started := make(map[ast.Node]bool)
	for _, file := range files {
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				statement, ok := node.(*ast.GoStmt)
				if !ok {
					return true
				}
				if literal, ok := ast.Unparen(statement.Call.Fun).(*ast.FuncLit);
					ok {
					started[literal] = true
				} else if function := staticGoroutineCallee(
					info,
					statement.Call.Fun,
				);
					function != nil {
					if declaration := declarations[function.Origin()];
						declaration != nil {
						started[declaration] = true
					}
				}
				return true
			},
		)
	}
	direct := make([]ast.Node, 0, len(started))
	for function := range started {
		direct = append(direct, function)
	}
	for _, function := range direct {
		loops := loopSpans(function)
		ast.Inspect(
			function,
			func(node ast.Node) bool {
				if literal, ok := node.(*ast.FuncLit); ok && literal != function {
					return false
				}
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				if callee := staticGoroutineCallee(info, call.Fun); callee != nil {
					if declaration := declarations[callee.Origin()];
						declaration != nil {
						started[declaration] = true
						if loops.contain(call.Pos()) {
							repeated[declaration] = true
						}
					}
				}
				return true
			},
		)
	}
	return started, repeated
}

type queueOperation struct {
	key queueKey
	node ast.Node
	inLoop bool
}

// queueOperations returns the fills and drains of struct fields that the
// body makes while every path to them holds a mutex of the same struct
// value path, outside nested function literals. The path may run through
// the index expressions indexes accept. A body that uses goto or
// fallthrough is skipped, because the lock walker does not follow them.
func queueOperations(
	info *types.Info,
	indexes *lockIndexes,
	body *ast.BlockStmt,
) ([]queueOperation, []queueOperation) {
	if jumpsBetweenBlocks(body) {
		return nil, nil
	}
	consumed := make(map[ast.Expr]bool)
	var fills []queueOperation
	var candidates []queueOperation
	lockWalker{
		info: info,
		mustHold: true,
		loopBackEdges: true,
		indexes: indexes,
		statement: func(statement ast.Stmt, held []heldLock) {
			switch value := statement.(type) {
			case *ast.ExprStmt:
				call, ok := ast.Unparen(value.X).(*ast.CallExpr)
				if !ok ||
					!builtinNamed(info, call.Fun, "clear") ||
					len(call.Args) != 1 ||
					!isMap(info.TypeOf(call.Args[0])) {
					return
				}
				if key, ok := heldQueueField(info, indexes, held, call.Args[0]);
					ok {
					candidates = append(
						candidates,
						queueOperation{key: key, node: call},
					)
				}
			case *ast.AssignStmt:
				if value.Tok != token.ASSIGN ||
					len(value.Lhs) != 1 ||
					len(value.Rhs) != 1 {
					return
				}
				left := ast.Unparen(value.Lhs[0])
				right := ast.Unparen(value.Rhs[0])
				if index, ok := left.(*ast.IndexExpr); ok {
					if key, ok := heldQueueField(info, indexes, held, index.X);
						ok && isMap(info.TypeOf(index.X)) {
						consumed[ast.Unparen(index.X)] = true
						fills = append(
							fills,
							queueOperation{key: key, node: value},
						)
					}
					return
				}
				key, ok := heldQueueField(info, indexes, held, left)
				if !ok {
					return
				}
				consumed[left] = true
				if call, ok := right.(*ast.CallExpr);
					ok &&
						builtinNamed(info, call.Fun, "append") &&
						len(call.Args) > 0 &&
						sameField(info, call.Args[0], key.field) {
					consumed[ast.Unparen(call.Args[0])] = true
					fills = append(fills, queueOperation{key: key, node: value})
					return
				}
				if resetsQueue(info, right, key.field, consumed) {
					candidates = append(
						candidates,
						queueOperation{key: key, node: value},
					)
				}
			}
		},
	}.walk(body)
	reads := make(map[types.Object]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit, *ast.DeferStmt:
				return false
			case *ast.CallExpr:
				if builtinNamed(info, value.Fun, "clear") &&
					len(value.Args) == 1 &&
					isMap(info.TypeOf(value.Args[0])) ||
					builtinNamed(info, value.Fun, "len") ||
					builtinNamed(info, value.Fun, "cap") {
					for _, argument := range value.Args {
						consumed[ast.Unparen(argument)] = true
					}
				}
			case *ast.SelectorExpr:
				if consumed[value] {
					return true
				}
				if selection := info.Selections[value];
					selection != nil && selection.Kind() == types.FieldVal {
					reads[fieldOrigin(selection.Obj())] = true
				}
			}
			return true
		},
	)
	loops := loopSpans(body)
	drains := make([]queueOperation, 0, len(candidates))
	for _, candidate := range candidates {
		if reads[candidate.key.field] {
			candidate.inLoop = loops.contain(candidate.node.Pos())
			drains = append(drains, candidate)
		}
	}
	return fills, drains
}

// jumpsBetweenBlocks reports whether a body, outside nested function
// literals, uses goto or fallthrough.
func jumpsBetweenBlocks(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.BranchStmt:
				found = found ||
					value.Tok == token.GOTO ||
					value.Tok == token.FALLTHROUGH
			}
			return !found
		},
	)
	return found
}

type spans [][2]token.Pos

func (s spans) contain(position token.Pos) bool {
	for _, span := range s {
		if position >= span[0] && position < span[1] {
			return true
		}
	}
	return false
}

// loopSpans returns the source spans of the for and range loops in a
// function body, outside nested function literals.
func loopSpans(body ast.Node) spans {
	var result spans
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return value == body
			case *ast.ForStmt, *ast.RangeStmt:
				result = append(result, [2]token.Pos{value.Pos(), value.End()})
			}
			return true
		},
	)
	return result
}

// resetsQueue reports whether the value empties the queue field: nil, an
// empty composite literal, make, or a slice of the field itself.
func resetsQueue(
	info *types.Info,
	value ast.Expr,
	field types.Object,
	consumed map[ast.Expr]bool,
) bool {
	switch expression := value.(type) {
	case *ast.Ident:
		_, isNil := info.Uses[expression].(*types.Nil)
		return isNil
	case *ast.CompositeLit:
		return len(expression.Elts) == 0
	case *ast.CallExpr:
		return builtinNamed(info, expression.Fun, "make")
	case *ast.SliceExpr:
		if sameField(info, expression.X, field) {
			consumed[ast.Unparen(expression.X)] = true
			return true
		}
	}
	return false
}

// heldQueueField returns the queue key for a slice or map field selector
// whose struct value path, the variable and fields it is selected through,
// also holds a mutex field the walk holds. The first such mutex locked
// guards the field; a second one locked inside it guards something
// narrower.
func heldQueueField(
	info *types.Info,
	indexes *lockIndexes,
	held []heldLock,
	expression ast.Expr,
) (queueKey, bool) {
	selector, ok := ast.Unparen(expression).(*ast.SelectorExpr)
	if !ok {
		return queueKey{}, false
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.FieldVal {
		return queueKey{}, false
	}
	switch selection.Obj().Type().Underlying().(type) {
	case *types.Slice, *types.Map:
	default:
		return queueKey{}, false
	}
	chain, root, _, ok := lockChain(info, selector.X, indexes)
	if !ok {
		return queueKey{}, false
	}
	for _, lock := range held {
		if lock.root == root &&
			lock.key ==
				lockChainKey(append(chain[:len(chain):len(chain)], lock.field)) {
			return queueKey{
				mutex: lock.field,
				field: fieldOrigin(selection.Obj()),
			}, true
		}
	}
	return queueKey{}, false
}

func sameField(info *types.Info, expression ast.Expr, field types.Object) bool {
	selector, ok := ast.Unparen(expression).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	selection := info.Selections[selector]
	return selection != nil &&
		selection.Kind() == types.FieldVal &&
		fieldOrigin(selection.Obj()) == field
}

// fieldOrigin returns the generic field a field of an instantiated type
// comes from, so methods of a generic type, each with its own receiver
// instance, agree on the field.
func fieldOrigin(object types.Object) types.Object {
	if variable, ok := object.(*types.Var); ok {
		return variable.Origin()
	}
	return object
}

// syncMutexMethod reports whether the method belongs to sync.Mutex or
// sync.RWMutex, not to an interface such as sync.Locker.
func syncMutexMethod(method *types.Func) bool {
	if method.Pkg() == nil || method.Pkg().Path() != "sync" {
		return false
	}
	signature, _ := method.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return false
	}
	receiver := signature.Recv().Type()
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = pointer.Elem()
	}
	named, _ := receiver.(*types.Named)
	return named != nil && (named.Obj().Name() == "Mutex" || named.Obj().Name() == "RWMutex")
}

func builtinNamed(info *types.Info, expression ast.Expr, name string) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	if !ok {
		return false
	}
	builtin, _ := info.Uses[identifier].(*types.Builtin)
	return builtin != nil && builtin.Name() == name
}

func isMap(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	_, ok := type_.Underlying().(*types.Map)
	return ok
}
