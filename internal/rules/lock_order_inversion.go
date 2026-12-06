package rules

import (
	"fmt"
	"path/filepath"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
)

type lockOrderInversionRule struct{}

// NewLockOrderInversionRule constructs the rule for two mutexes acquired in
// opposite orders by different functions of one package.
func NewLockOrderInversionRule() Rule {
	return lockOrderInversionRule{}
}

func (lockOrderInversionRule) Metadata() Metadata {
	return Metadata{
		ID: "lock-order-inversion",
		Summary: "detects two mutexes acquired in opposite orders within one package",
		Documentation: "When one function locks mutex A and then B while another locks B and then A, two goroutines running them at the same time can each hold one lock and wait forever for the other. The deadlock needs both orders to overlap, so it appears under load and rarely in tests. Pick one order for every pair of locks in the package and acquire them in that order everywhere. The rule identifies a mutex by its chain of struct fields from the value it is reached through, or by its variable, follows locks in source order within each function and through direct calls to functions of the same package one level deep, and reports every acquisition whose order is inverted elsewhere.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"A mutex is identified by its chain of struct fields from the value it is reached through, as in db.users.Mutex, not by the value itself, so two instances of one type are the same lock and locking a.mu and then b.mu of one type is not reported, while two fields of one type, such as db.users and db.orders, are different locks.",
			"Locks are followed in source order within one function: Lock or RLock marks a mutex held and a call to Unlock or RUnlock that is not deferred releases it. The held set is saved before each branch and restored after a branch that ends in return, panic, break, continue or goto; function literals are analyzed on their own, a function started by a go statement does not run under the caller's locks, and TryLock is not tracked because it cannot wait.",
			"Calls are followed one level deep, to functions and methods declared in the same package and called directly, and only the locks the callee takes itself count; locks taken through function values, interfaces, or other packages are not seen. A callee's locks count as taken while the caller's are held, except after the callee unlocks the caller's mutex in a statement of its own body or of a block whose later statements take the lock; a re-lock of that mutex later in the same block is not modeled.",
			"Only sync.Mutex and sync.RWMutex fields and package variables are tracked, not a sync.Locker; read locks count like write locks, because a waiting writer blocks new readers.",
		},
		Examples: []Example{
			{
				Title: "Acquire the two locks in one order everywhere",
				Incorrect: "func (s *store) move() {\n\ts.accounts.Lock()\n\ts.ledger.Lock()\n\t// ...\n}\n\nfunc (s *store) audit() {\n\ts.ledger.Lock()\n\ts.accounts.Lock()\n\t// ...\n}",
				Correct: "func (s *store) move() {\n\ts.accounts.Lock()\n\ts.ledger.Lock()\n\t// ...\n}\n\nfunc (s *store) audit() {\n\ts.accounts.Lock()\n\ts.ledger.Lock()\n\t// ...\n}",
			},
		},
	}
}

type lockOrderEdge struct {
	held string
	acquired string
}

type lockOrderSite struct {
	file PackageFile
	node ast.Node
	function string
}

type lockOrderAcquisition struct {
	lock heldLock
	releasedBefore map[string]bool
}

type lockOrderFunction struct {
	file PackageFile
	name string
	body *ast.BlockStmt
}

func (lockOrderInversionRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("lock-order-inversion requires package types")
	}
	info := ctx.Info()
	declarations := make(map[types.Object]*ast.FuncDecl)
	functions := make([]lockOrderFunction, 0)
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
							lockOrderFunction{
								file,
								value.Name.Name,
								value.Body,
							},
						)
					}
				case *ast.FuncLit:
					functions = append(
						functions,
						lockOrderFunction{
							file,
							"a function literal",
							value.Body,
						},
					)
				}
				return true
			},
		)
	}
	// The locks each declared function takes itself, for one level of calls,
	// with the caller's mutexes it releases before taking each one.
	direct := make(map[*ast.FuncDecl][]lockOrderAcquisition)
	for _, declaration := range declarations {
		acquired := make([]lockOrderAcquisition, 0)
		released := make(map[string][]sourceSpan)
		// An unlock releases the caller's mutex for the rest of its own
		// statement list, which it dominates; one in an abort branch
		// doesn't reach the statements after the branch.
		listEnd := make(map[*ast.CallExpr]token.Pos)
		if declaration.Body != nil {
			ast.Inspect(
				declaration.Body,
				func(node ast.Node) bool {
					var list []ast.Stmt
					switch value := node.(type) {
					case *ast.FuncLit:
						return false
					case *ast.BlockStmt:
						list = value.List
					case *ast.CaseClause:
						list = value.Body
					case *ast.CommClause:
						list = value.Body
					}
					for _, statement := range list {
						if expression, ok := statement.(*ast.ExprStmt); ok {
							if call, ok := ast.Unparen(
								expression.X,
							).(*ast.CallExpr);
								ok {
								listEnd[call] = node.End()
							}
						}
					}
					return true
				},
			)
		}
		lockWalker{
			info: info,
			acquire: func(lock heldLock, call *ast.CallExpr, _ []heldLock) {
				before := make(map[string]bool, len(released))
				for key, spans := range released {
					for _, span := range spans {
						if span.from <= call.Pos() && call.Pos() < span.to {
							before[key] = true
						}
					}
				}
				acquired = append(
					acquired,
					lockOrderAcquisition{lock: lock, releasedBefore: before},
				)
			},
			release: func(lock heldLock, call *ast.CallExpr, held []heldLock) {
				end, found := listEnd[call]
				if !found {
					return
				}
				for _, own := range held {
					if own.key == lock.key {
						return
					}
				}
				released[lock.key] = append(
					released[lock.key],
					sourceSpan{call.End(), end},
				)
			},
		}.walk(declaration.Body)
		direct[declaration] = acquired
	}
	names := make(map[string]string)
	edges := make(map[lockOrderEdge][]lockOrderSite)
	order := make([]lockOrderEdge, 0)
	record := func(outer, inner heldLock, site lockOrderSite) {
		if outer.key == inner.key {
			return
		}
		for _, lock := range []heldLock{outer, inner} {
			if _, named := names[lock.key]; !named {
				names[lock.key] = lock.name
			}
		}
		edge := lockOrderEdge{outer.key, inner.key}
		if _, seen := edges[edge]; !seen {
			order = append(order, edge)
		}
		edges[edge] = append(edges[edge], site)
	}
	for _, function := range functions {
		lockWalker{
			info: info,
			acquire: func(lock heldLock, call *ast.CallExpr, held []heldLock) {
				for _, outer := range held {
					record(
						outer,
						lock,
						lockOrderSite{function.file, call, function.name},
					)
				}
			},
			call: func(call *ast.CallExpr, held []heldLock) {
				if len(held) == 0 {
					return
				}
				callee := lockOrderCallee(info, declarations, call)
				if callee == nil {
					return
				}
				for _, inner := range direct[callee] {
					for _, outer := range held {
						// A callee that unlocks the caller's mutex first, as in
						// an unlock-and-notify helper, takes its own lock
						// without holding it.
						if inner.releasedBefore[outer.key] {
							continue
						}
						record(
							outer,
							inner.lock,
							lockOrderSite{
								function.file,
								call,
								function.name,
							},
						)
					}
				}
			},
		}.walk(function.body)
	}
	findings := make([]PackageFinding, 0)
	for _, edge := range order {
		reverse, inverted := edges[lockOrderEdge{edge.acquired, edge.held}]
		if !inverted {
			continue
		}
		other := reverse[0]
		for _, site := range edges[edge] {
			if !site.file.Target() || !ctx.OwnsTarget(site.file) {
				continue
			}
			// The opposite order is linked as related information in the
			// same file, and named by file and line in another.
			otherName := other.function
			if other.file.Syntax() != site.file.Syntax() {
				if position := ctx.FileSet().Position(other.node.Pos());
					position.IsValid() {
					otherName = fmt.Sprintf(
						"%s (%s:%d)",
						other.function,
						filepath.Base(position.Filename),
						position.Line,
					)
				}
			}
			range_, err := site.file.Range(site.node)
			if err != nil {
				return nil, err
			}
			finding := Finding{
				MessageKey: "lock-order-inversion",
				Message: fmt.Sprintf(
					"%s acquires %s while holding %s, but %s acquires %s while holding %s, so the two can deadlock",
					site.function,
					names[edge.acquired],
					names[edge.held],
					otherName,
					names[edge.held],
					names[edge.acquired],
				),
				Range: range_,
				Help: "acquire the two locks in the same order in every function of the package",
			}
			if other.file.Syntax() == site.file.Syntax() {
				related, err := other.file.Range(other.node)
				if err != nil {
					return nil, err
				}
				finding.Related = []Related{
					{
						Range: related,
						Message: "the opposite order is taken here",
					},
				}
			}
			findings = append(
				findings,
				PackageFinding{File: site.file, Finding: finding},
			)
		}
	}
	sort.SliceStable(
		findings,
		func(left, right int) bool {
			if findings[left].File.Source().Path() !=
				findings[right].File.Source().Path() {
				return findings[left].File.Source().Path() <
					findings[right].File.Source().Path()
			}
			return findings[left].Finding.Range.Start <
				findings[right].Finding.Range.Start
		},
	)
	return findings, nil
}

// lockOrderCallee returns the declaration of a function or method of the
// package that a call invokes directly.
func lockOrderCallee(
	info *types.Info,
	declarations map[types.Object]*ast.FuncDecl,
	call *ast.CallExpr,
) *ast.FuncDecl {
	var identifier *ast.Ident
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		identifier = fun
	case *ast.SelectorExpr:
		identifier = fun.Sel
	default:
		return nil
	}
	function, _ := info.Uses[identifier].(*types.Func)
	if function == nil {
		return nil
	}
	return declarations[function.Origin()]
}
