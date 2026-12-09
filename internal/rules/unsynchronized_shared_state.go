package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
)

const unsynchronizedSharedStateID = "unsynchronized-shared-state"

type unsynchronizedSharedStateRule struct{}

// NewUnsynchronizedSharedStateRule constructs the rule for variables and
// fields that a goroutine writes while another goroutine, or the function
// that started it, uses them with nothing ordering the two.
func NewUnsynchronizedSharedStateRule() Rule {
	return unsynchronizedSharedStateRule{}
}

func (unsynchronizedSharedStateRule) Metadata() Metadata {
	return Metadata{
		ID: unsynchronizedSharedStateID,
		Summary: "detects variables and fields that one goroutine writes and another uses with no lock, channel, atomic or join between them",
		Documentation: "Two goroutines that access the same variable or field, where at least one access is a write and nothing orders them, are a data race: the program may read a stale or torn value, lose an update such as counter++, and the race detector reports it only when a test happens to run both at once. The rule follows each function literal started by a go statement or passed to the Go method of sync.WaitGroup or errgroup.Group. It reports a captured variable, a package variable, or a field reached through one of them, such as s.count where s is a captured pointer, when that goroutine writes it with an assignment, an assignment operator, ++ or --, and either another such goroutine of the same function uses it, the same goroutine is started in a loop around which the variable is declared, or the starting function uses it in the simple statements right after the start, before any call or channel operation. A read by the goroutine is reported the same way when another goroutine or the starting function writes the value. A goroutine counts as synchronized, and is ignored, when it holds any channel operation, select, close, range over a channel, sync/atomic call, a call of a method named Lock, RLock, TryLock or TryRLock, or a Wait, Do, Acquire or TryAcquire method of a sync or golang.org/x/sync type. Two starts are ordered when the starting function makes such an operation between them, and a loop is when its body makes one; the loop header does not count. Taking an address, calling a method on a value and writing an element of a slice are not writes; an assignment, increment, delete or clear of a map element writes the map. Uses by the starting function of a plain local variable that unsynchronized-goroutine-read already reports are left to it, fields and package variables updated through sync/atomic elsewhere in the package are left to mixed-atomic-access, and changes to a map variable of the analyzed function by goroutines that go statements start, in a loop or against another go statement's goroutine, are left to shared-unsafe-value-in-goroutines. Protect the value with a mutex held around every access, pass it over a channel, use a sync/atomic type, or wait for the goroutines before using it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetNursery},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only function literals started in the analyzed function are followed; go f(x), goroutines started elsewhere and accesses in called functions are not.",
			"Any synchronizing operation anywhere in a goroutine marks it synchronized, even when it does not order the reported access.",
			"A wait hidden in another function call, or two starts in branches that cannot both run, is not seen, so such code is reported.",
			"A goroutine started in a loop counts as started on every iteration even when a return or break right after the go statement means it starts once.",
			"Accesses are matched by root variable and field path; s.f and t.f are different even when s and t point to the same value, and a write of s does not conflict with a use of s.f.",
			"No fix is offered because the right synchronization is a design decision.",
		},
		Examples: []Example{
			{
				Title: "Guard a counter shared by goroutines",
				Incorrect: "for range items {\n\twait.Go(func() { processed++ })\n}",
				Correct: "for range items {\n\twait.Go(func() {\n\t\tmutex.Lock()\n\t\tdefer mutex.Unlock()\n\t\tprocessed++\n\t})\n}",
			},
		},
	}
}

// sharedStateKey names a variable or a field path below it.
type sharedStateKey struct {
	root *types.Var
	path string
}

// sharedStateAccess is one use of a key; object is the variable or field
// it names, and localMap marks a write that only changes a local map's
// elements.
type sharedStateAccess struct {
	key sharedStateKey
	node ast.Expr
	object types.Object
	write bool
	localMap bool
}

// sharedStateSite is one function literal that runs concurrently with the
// function that starts it.
type sharedStateSite struct {
	literal *ast.FuncLit
	statement ast.Stmt
	loop ast.Node
	following []ast.Stmt
	accesses []sharedStateAccess
}

func (unsynchronizedSharedStateRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	body, err := goroutineFunctionBody(ctx, node, unsynchronizedSharedStateID)
	if body == nil {
		return nil, err
	}
	info := ctx.Info()
	sites := sharedStateSites(info, node, body)
	syncs := make([]token.Pos, 0)
	inspectSharedSync(
		info,
		body,
		false,
		func(current ast.Node) {
			syncs = append(syncs, current.Pos())
		},
	)
	syncWithin := func(from, to token.Pos) bool {
		for _, position := range syncs {
			if from <= position && position < to {
				return true
			}
		}
		return false
	}
	atomics := sharedStateAtomicObjects(ctx)
	findings := make([]Finding, 0)
	reported := make(map[sharedStateKey]bool)
	for index, site := range sites {
		left, err := sharedStateLeftToGoroutineRead(ctx, node, site)
		if err != nil {
			return nil, err
		}
		parent := sharedStateParentAccesses(info, site, left)
		for _, access := range site.accesses {
			if reported[access.key] ||
				atomics[access.object] && !unsharedCopy(info, access.node) {
				continue
			}
			other, label := sharedStateConflict(
				sites,
				index,
				access,
				parent,
				syncWithin,
			)
			if other == nil {
				continue
			}
			reported[access.key] = true
			ranges := make([]source.Range, 0, 2)
			for _, located := range []ast.Node{access.node, other} {
				range_, err := ctx.Range(located)
				if err != nil {
					return nil, err
				}
				ranges = append(ranges, range_)
			}
			findings = append(
				findings,
				Finding{
					MessageKey: unsynchronizedSharedStateID,
					Message: fmt.Sprintf(
						"%s is shared between goroutines without synchronization",
						access.key.root.Name() + access.key.path,
					),
					Range: ranges[0],
					Label: "accessed here by a goroutine",
					Related: []Related{
						{Range: ranges[1], Message: label, Label: label},
					},
					Help: "hold a mutex around every access, pass the value over a channel, use sync/atomic, or wait for the goroutines first",
				},
			)
		}
	}
	return findings, nil
}

// sharedStateConflict returns an access that may run at the same time as a
// goroutine's access, with at least one of them a write.
func sharedStateConflict(
	sites []sharedStateSite,
	index int,
	access sharedStateAccess,
	parent []sharedStateAccess,
	syncWithin func(token.Pos, token.Pos) bool,
) (ast.Node, string) {
	site := sites[index]
	var body *ast.BlockStmt
	switch loop := site.loop.(type) {
	case *ast.ForStmt:
		body = loop.Body
	case *ast.RangeStmt:
		body = loop.Body
	}
	_, started := site.statement.(*ast.GoStmt)
	if access.write &&
		!(access.localMap && started) &&
		body != nil &&
		!sharedStateWithin(access.key.root.Pos(), site.loop) &&
		!syncWithin(body.Pos(), body.End()) {
		return site.loop, "the goroutine is started on every iteration of this loop"
	}
	for other, candidate := range sites {
		if other == index ||
			syncWithin(
				min(site.literal.End(), candidate.literal.End()),
				max(site.literal.Pos(), candidate.literal.Pos()),
			) {
			continue
		}
		_, otherStarted := candidate.statement.(*ast.GoStmt)
		for _, use := range candidate.accesses {
			// shared-unsafe-value-in-goroutines reports a local map that
			// one go statement's goroutine changes and another one uses.
			covered := started && otherStarted && (access.localMap || use.localMap)
			if use.key == access.key && (use.write || access.write) && !covered {
				return use.node, "another goroutine accesses it here"
			}
		}
	}
	for _, use := range parent {
		if use.key == access.key && (use.write || access.write) {
			return use.node, "the starting function accesses it here"
		}
	}
	return nil, ""
}

func sharedStateWithin(position token.Pos, node ast.Node) bool {
	return node.Pos() <= position && position < node.End()
}

// sharedStateSites lists the unsynchronized function literals a function
// body starts, without entering nested function literals.
func sharedStateSites(info *types.Info, function ast.Node, body *ast.BlockStmt) []sharedStateSite {
	sites := make([]sharedStateSite, 0)
	var walk func(node ast.Node, loop ast.Node)
	walk = func(node ast.Node, loop ast.Node) {
		ast.Inspect(
			node,
			func(child ast.Node) bool {
				var list []ast.Stmt
				switch child := child.(type) {
				case *ast.FuncLit:
					return false
				case *ast.ForStmt, *ast.RangeStmt:
					if child != node {
						walk(child, child)
						return false
					}
				case *ast.BlockStmt:
					list = child.List
				case *ast.CaseClause:
					list = child.Body
				case *ast.CommClause:
					list = child.Body
				}
				for index, statement := range list {
					literal := concurrentLiteral(info, statement)
					if literal == nil ||
						sharedStateSynchronized(info, literal) {
						continue
					}
					sites = append(
						sites,
						sharedStateSite{
							literal: literal,
							statement: statement,
							loop: loop,
							following: list[index + 1:],
							accesses: sharedStateAccesses(
								info,
								function,
								literal.Body,
								func(variable *types.Var) bool {
									return !sharedStateWithin(
										variable.Pos(),
										literal,
									)
								},
							),
						},
					)
				}
				return true
			},
		)
	}
	walk(body, nil)
	return sites
}

// concurrentLiteral returns the function literal a statement starts as a
// goroutine: go func() {...}(), or a literal passed to the Go method of
// sync.WaitGroup or errgroup.Group.
func concurrentLiteral(info *types.Info, statement ast.Stmt) *ast.FuncLit {
	var call *ast.CallExpr
	switch statement := statement.(type) {
	case *ast.GoStmt:
		literal, _ := ast.Unparen(statement.Call.Fun).(*ast.FuncLit)
		return literal
	case *ast.ExprStmt:
		call, _ = ast.Unparen(statement.X).(*ast.CallExpr)
	}
	if call == nil || len(call.Args) != 1 {
		return nil
	}
	function := staticCalleeFunc(info, call)
	if function == nil ||
		function.Name() != "Go" ||
		!sharedStateReceiver(function, "sync", "WaitGroup") &&
			!sharedStateReceiver(function, "golang.org/x/sync/errgroup", "Group") {
		return nil
	}
	literal, _ := ast.Unparen(call.Args[0]).(*ast.FuncLit)
	return literal
}

func sharedStateReceiver(function *types.Func, path, name string) bool {
	receiver := function.Signature().Recv()
	if receiver == nil {
		return false
	}
	named, _ := types.Unalias(derefType(receiver.Type())).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == path &&
		named.Obj().Name() == name
}

func derefType(typ types.Type) types.Type {
	if pointer, ok := types.Unalias(typ).(*types.Pointer); ok {
		return pointer.Elem()
	}
	return typ
}

func sharedStateSynchronized(info *types.Info, literal *ast.FuncLit) bool {
	found := false
	inspectSharedSync(
		info,
		literal.Body,
		true,
		func(ast.Node) {
			found = true
		},
	)
	return found
}

// inspectSharedSync calls visit for every operation that may order memory
// accesses between goroutines: a channel operation, select, close, range
// over a channel, a sync/atomic call, a call of a method named Lock, RLock,
// TryLock or TryRLock, or a Wait, Do, Acquire or TryAcquire method of a
// sync or golang.org/x/sync type.
func inspectSharedSync(info *types.Info, root ast.Node, literals bool, visit func(ast.Node)) {
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return literals
			case *ast.SendStmt, *ast.SelectStmt:
				visit(node)
			case *ast.UnaryExpr:
				if node.Op == token.ARROW {
					visit(node)
				}
			case *ast.RangeStmt:
				if _, ok := unusedCoreType(info.TypeOf(node.X)).(*types.Chan); ok {
					visit(node)
				}
			case *ast.CallExpr:
				if sharedSyncCall(info, node) {
					visit(node)
				}
			}
			return true
		},
	)
}

func sharedSyncCall(info *types.Info, call *ast.CallExpr) bool {
	if builtinName(info, call) == "close" {
		return true
	}
	function := staticCalleeFunc(info, call)
	if function == nil {
		return false
	}
	if function.Pkg() != nil && function.Pkg().Path() == "sync/atomic" {
		return true
	}
	receiver := function.Signature().Recv()
	if receiver == nil {
		return false
	}
	switch function.Name() {
	case "Lock", "RLock", "TryLock", "TryRLock":
		return true
	case "Wait", "Do", "Acquire", "TryAcquire":
		named, _ := types.Unalias(derefType(receiver.Type())).(*types.Named)
		path := ""
		if named != nil && named.Obj().Pkg() != nil {
			path = named.Obj().Pkg().Path()
		}
		return path == "sync" || strings.HasPrefix(path, "golang.org/x/sync/")
	}
	return false
}

// sharedStateAccesses lists the reads and writes of tracked variables and
// of field paths below them, without entering nested function literals.
func sharedStateAccesses(
	info *types.Info,
	function ast.Node,
	root ast.Node,
	tracked func(*types.Var) bool,
) []sharedStateAccess {
	accesses := make([]sharedStateAccess, 0)
	written := make(map[ast.Expr]bool)
	skipped := make(map[ast.Expr]bool)
	// A change to an element of a map writes the map. For a local map it
	// is marked, because shared-unsafe-value-in-goroutines reports it
	// between go statements.
	localMaps := make(map[ast.Expr]bool)
	mapWrite := func(target ast.Expr) {
		index, ok := ast.Unparen(target).(*ast.IndexExpr)
		if !ok {
			return
		}
		if _, isMap := unusedCoreType(info.TypeOf(index.X)).(*types.Map); !isMap {
			return
		}
		key, _, ok := sharedStateKeyOf(info, ast.Unparen(index.X))
		if ok {
			written[ast.Unparen(index.X)] = true
			// shared-unsafe-value-in-goroutines tracks only variables of
			// the analyzed function whose underlying type is a map.
			_, mapType := key.root.Type().Underlying().(*types.Map)
			localMaps[ast.Unparen(index.X)] = key.path == "" &&
				mapType &&
				function != nil &&
				sharedStateWithin(key.root.Pos(), function)
		}
	}
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.AssignStmt:
				for _, left := range node.Lhs {
					left = ast.Unparen(left)
					written[left] = node.Tok != token.DEFINE
					mapWrite(left)
					skipped[left] = node.Tok == token.DEFINE
				}
			case *ast.IncDecStmt:
				written[ast.Unparen(node.X)] = true
				mapWrite(node.X)
			case *ast.CallExpr:
				if name := builtinName(info, node);
					(name == "delete" || name == "clear") &&
						len(node.Args) > 0 {
					argument := ast.Unparen(node.Args[0])
					mapWrite(&ast.IndexExpr{X: argument})
				}
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					skipped[ast.Unparen(node.X)] = true
				}
			case *ast.SelectorExpr:
				if selection := info.Selections[node];
					selection != nil && selection.Kind() != types.FieldVal {
					skipped[ast.Unparen(node.X)] = true
				}
			}
			expression, ok := node.(ast.Expr)
			if !ok {
				return true
			}
			key, object, ok := sharedStateKeyOf(info, expression)
			if !ok || !tracked(key.root) {
				return true
			}
			if !skipped[expression] {
				accesses = append(
					accesses,
					sharedStateAccess{
						key: key,
						node: expression,
						object: object,
						write: written[expression],
						localMap: localMaps[expression],
					},
				)
			}
			return false
		},
	)
	return accesses
}

// sharedStateKeyOf returns the key of a variable or of a chain of field
// selections rooted at a variable, and the variable or field it names.
func sharedStateKeyOf(info *types.Info, expression ast.Expr) (sharedStateKey, types.Object, bool) {
	switch expression := expression.(type) {
	case *ast.Ident:
		variable, ok := info.Uses[expression].(*types.Var)
		if !ok || variable.IsField() {
			return sharedStateKey{}, nil, false
		}
		return sharedStateKey{root: variable}, variable, true
	case *ast.SelectorExpr:
		selection := info.Selections[expression]
		if selection == nil {
			return sharedStateKeyOf(info, expression.Sel)
		}
		if selection.Kind() != types.FieldVal {
			return sharedStateKey{}, nil, false
		}
		key, _, ok := sharedStateKeyOf(info, ast.Unparen(expression.X))
		key.path += "." + expression.Sel.Name
		return key, selection.Obj(), ok
	}
	return sharedStateKey{}, nil, false
}

// sharedStateAtomicObjects returns the fields and package variables whose
// address the package passes to a sync/atomic function, which
// mixed-atomic-access reports.
func sharedStateAtomicObjects(ctx *TypesContext) map[types.Object]bool {
	build := func() any {
		info := ctx.Info()
		objects := make(map[types.Object]bool)
		files := []*ast.File{ctx.Syntax()}
		if syntax := ctx.PackageSyntax(); syntax != nil {
			files = files[:0]
			for index := range syntax.Len() {
				files = append(files, syntax.At(index))
			}
		}
		for _, file := range files {
			ast.Inspect(
				file,
				func(node ast.Node) bool {
					call, ok := node.(*ast.CallExpr)
					if !ok || !isSyncAtomicFunction(info, call) {
						return true
					}
					for _, argument := range call.Args {
						address, ok := ast.Unparen(
							argument,
						).(*ast.UnaryExpr)
						if ok && address.Op == token.AND {
							objects[atomicTrackedObject(
								info,
								ast.Unparen(address.X),
							)] = true
						}
					}
					return true
				},
			)
		}
		delete(objects, nil)
		return objects
	}
	const key = "unsynchronized-shared-state-atomics"
	if syntax := ctx.PackageSyntax(); syntax != nil {
		return syntax.memoized(key, build).(map[types.Object]bool)
	}
	return ctx.memoized(key, build).(map[types.Object]bool)
}

// sharedStateLeftToGoroutineRead returns the variables for which
// unsynchronized-goroutine-read reports the go statement of a site, found
// by running its own analysis, so this rule does not report the race
// between that goroutine and the starting function again.
func sharedStateLeftToGoroutineRead(
	ctx *TypesContext,
	function ast.Node,
	site sharedStateSite,
) (map[*types.Var]bool, error) {
	left := make(map[*types.Var]bool)
	if _, ok := site.statement.(*ast.GoStmt); !ok {
		return left, nil
	}
	writes := goroutineWrites(ctx.Info(), function, site.literal)
	findings, err := racingReads(ctx, writes, site.following)
	if err != nil {
		return nil, err
	}
	// A finding's primary range is the read, so the variable is the one
	// that identifier uses; writes in one statement share a range.
	reads := make(map[source.Range]*types.Var)
	for _, statement := range site.following {
		ast.Inspect(
			statement,
			func(node ast.Node) bool {
				identifier, ok := node.(*ast.Ident)
				if variable, written := ctx.Info().Uses[identifier].(*types.Var);
					ok && written && writes[variable] != nil {
					if readRange, err := ctx.Range(identifier); err == nil {
						reads[readRange] = variable
					}
				}
				return true
			},
		)
	}
	for _, finding := range findings {
		left[reads[finding.Range]] = true
	}
	delete(left, nil)
	return left, nil
}

// sharedStateParentAccesses lists the accesses the starting function makes
// in the simple statements right after a start, before the first call
// other than a conversion or a quiet builtin, channel operation or other
// statement, except uses of the variables left to
// unsynchronized-goroutine-read.
func sharedStateParentAccesses(
	info *types.Info,
	site sharedStateSite,
	left map[*types.Var]bool,
) []sharedStateAccess {
	keys := make(map[*types.Var]bool)
	for _, access := range site.accesses {
		keys[access.key.root] = true
	}
	accesses := make([]sharedStateAccess, 0)
scan:
	for _, statement := range site.following {
		switch statement.(type) {
		case *ast.AssignStmt,
			*ast.IncDecStmt,
			*ast.ExprStmt,
			*ast.DeclStmt,
			*ast.ReturnStmt:
		default:
			break scan
		}
		if sharedStateOrders(info, statement) {
			break
		}
		for _, access := range
			sharedStateAccesses(
				info,
				nil,
				statement,
				func(variable *types.Var) bool {
					return keys[variable]
				},
			) {
			if access.key.path != "" || !left[access.key.root] {
				accesses = append(accesses, access)
			}
		}
		if _, ok := statement.(*ast.ReturnStmt); ok {
			break
		}
	}
	return accesses
}

// sharedStateOrders reports whether a statement holds a call other than a
// conversion or a quiet builtin, or a channel operation.
func sharedStateOrders(info *types.Info, statement ast.Stmt) bool {
	found := false
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				found = found ||
					!info.Types[node.Fun].IsType() &&
						!quietBuiltinCall(info, node)
			case *ast.UnaryExpr:
				found = found || node.Op == token.ARROW
			}
			return !found
		},
	)
	return found
}
