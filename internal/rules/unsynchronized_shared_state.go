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
		Documentation: "Two goroutines that access the same variable or field, where at least one access is a write and nothing orders them, are a data race: the program may read a stale or torn value, lose an update such as counter++, and the race detector reports it only when a test happens to run both at once. The rule follows each function literal started by a go statement or passed to the Go method of sync.WaitGroup or errgroup.Group. It reports a captured variable, a package variable, or a field reached through one of them, such as s.count where s is a captured pointer, when that goroutine writes it with an assignment, an assignment operator, ++ or --, and either another such goroutine of the same function uses it, the same goroutine is started in a loop around which the variable is declared, or the starting function uses it in the simple statements right after the start, before any call or channel operation. A goroutine counts as synchronized, and is ignored, when it holds any channel operation, select, close, range over a channel, sync/atomic call, a call of a method named Lock, RLock, TryLock or TryRLock, or a Wait, Do, Acquire or TryAcquire method of a sync or golang.org/x/sync type. Two starts are ordered when the starting function makes such an operation between them, and a loop is when its body makes one. Taking an address, calling a method on a value and writing an element of a slice or map are not writes. A read by the starting function of a plain local variable is left to unsynchronized-goroutine-read and map changes are left to shared-unsafe-value-in-goroutines. Protect the value with a mutex held around every access, pass it over a channel, use a sync/atomic type, or wait for the goroutines before using it.",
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
			"Accesses are matched by root variable and field path; s.f and t.f are different even when s and t point to the same value, and a write of s does not conflict with a use of s.f.",
			"No fix is offered because the right synchronization is a design decision.",
		},
		Examples: []Example{
			{
				Title: "Guard a counter shared by goroutines",
				Incorrect: "for _, item := range items {\n\twait.Go(func() { processed++ })\n}",
				Correct: "for _, item := range items {\n\twait.Go(func() {\n\t\tmutex.Lock()\n\t\tdefer mutex.Unlock()\n\t\tprocessed++\n\t})\n}",
			},
		},
	}
}

// sharedStateKey names a variable or a field path below it.
type sharedStateKey struct {
	root *types.Var
	path string
}

type sharedStateAccess struct {
	key sharedStateKey
	node ast.Expr
	write bool
}

// sharedStateSite is one function literal that runs concurrently with the
// function that starts it.
type sharedStateSite struct {
	literal *ast.FuncLit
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
	sites := sharedStateSites(info, body)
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
	findings := make([]Finding, 0)
	reported := make(map[sharedStateKey]bool)
	for index, site := range sites {
		parent := sharedStateParentAccesses(info, site)
		for _, access := range site.accesses {
			if reported[access.key] {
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
	if access.write &&
		site.loop != nil &&
		!sharedStateWithin(access.key.root.Pos(), site.loop) &&
		!syncWithin(site.loop.Pos(), site.loop.End()) {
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
		for _, use := range candidate.accesses {
			if use.key == access.key && (use.write || access.write) {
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
func sharedStateSites(info *types.Info, body *ast.BlockStmt) []sharedStateSite {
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
							loop: loop,
							following: list[index + 1:],
							accesses: sharedStateAccesses(
								info,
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
				if _, ok := info.TypeOf(node.X).Underlying().(*types.Chan); ok {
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
	root ast.Node,
	tracked func(*types.Var) bool,
) []sharedStateAccess {
	accesses := make([]sharedStateAccess, 0)
	written := make(map[ast.Expr]bool)
	skipped := make(map[ast.Expr]bool)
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
					skipped[left] = node.Tok == token.DEFINE
				}
			case *ast.IncDecStmt:
				written[ast.Unparen(node.X)] = true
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
			key, ok := sharedStateKeyOf(info, expression)
			if !ok || !tracked(key.root) {
				return true
			}
			if !skipped[expression] {
				accesses = append(
					accesses,
					sharedStateAccess{
						key: key,
						node: expression,
						write: written[expression],
					},
				)
			}
			return false
		},
	)
	return accesses
}

// sharedStateKeyOf returns the key of a variable or of a chain of field
// selections rooted at a variable.
func sharedStateKeyOf(info *types.Info, expression ast.Expr) (sharedStateKey, bool) {
	switch expression := expression.(type) {
	case *ast.Ident:
		variable, ok := info.Uses[expression].(*types.Var)
		if !ok || variable.IsField() {
			return sharedStateKey{}, false
		}
		return sharedStateKey{root: variable}, true
	case *ast.SelectorExpr:
		selection := info.Selections[expression]
		if selection == nil {
			return sharedStateKeyOf(info, expression.Sel)
		}
		if selection.Kind() != types.FieldVal {
			return sharedStateKey{}, false
		}
		key, ok := sharedStateKeyOf(info, ast.Unparen(expression.X))
		key.path += "." + expression.Sel.Name
		return key, ok
	}
	return sharedStateKey{}, false
}

// sharedStateParentAccesses lists the accesses the starting function makes
// in the simple statements right after a start, before the first call
// other than a conversion or a quiet builtin, channel operation or other
// statement. Reads of plain local variables are left to
// unsynchronized-goroutine-read.
func sharedStateParentAccesses(info *types.Info, site sharedStateSite) []sharedStateAccess {
	keys := make(map[*types.Var]bool)
	for _, access := range site.accesses {
		keys[access.key.root] = true
	}
	accesses := make([]sharedStateAccess, 0)
	for _, statement := range site.following {
		switch statement.(type) {
		case *ast.AssignStmt,
			*ast.IncDecStmt,
			*ast.ExprStmt,
			*ast.DeclStmt,
			*ast.ReturnStmt:
		default:
			return accesses
		}
		if sharedStateOrders(info, statement) {
			return accesses
		}
		for _, access := range
			sharedStateAccesses(
				info,
				statement,
				func(variable *types.Var) bool {
					return keys[variable]
				},
			) {
			local := access.key.path == "" &&
				access.key.root.Parent() != access.key.root.Pkg().Scope()
			if access.write || !local {
				accesses = append(accesses, access)
			}
		}
		if _, ok := statement.(*ast.ReturnStmt); ok {
			return accesses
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
