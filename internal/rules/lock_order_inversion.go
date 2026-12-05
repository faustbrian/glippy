package rules

import (
	"fmt"
	"go/ast"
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
		Documentation: "When one function locks mutex A and then B while another locks B and then A, two goroutines running them at the same time can each hold one lock and wait forever for the other. The deadlock needs both orders to overlap, so it appears under load and rarely in tests. Pick one order for every pair of locks in the package and acquire them in that order everywhere. The rule identifies a mutex by its struct field or package variable, follows locks in source order within each function and through direct calls to functions of the same package one level deep, and reports every acquisition whose order is inverted elsewhere.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"A mutex is identified by its struct field or package variable, not by the value that holds it, so two instances of one type are the same lock and locking a.mu and then b.mu of one type is not reported.",
			"Locks are followed in source order within one function: Lock or RLock marks a mutex held and a call to Unlock or RUnlock that is not deferred releases it, so branches and early unlocks are approximated, and function literals are analyzed on their own.",
			"Calls are followed one level deep, to functions and methods declared in the same package and called directly, and only the locks the callee takes itself count; locks taken through function values, interfaces, or other packages are not seen.",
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
	held types.Object
	acquired types.Object
}

type lockOrderSite struct {
	file PackageFile
	node ast.Node
	function string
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
	// The locks each declared function takes itself, for one level of calls.
	direct := make(map[*ast.FuncDecl][]types.Object)
	for _, declaration := range declarations {
		if declaration.Body != nil {
			direct[declaration] = lockOrderAcquired(info, declaration.Body)
		}
	}
	names := make(map[types.Object]string)
	edges := make(map[lockOrderEdge][]lockOrderSite)
	order := make([]lockOrderEdge, 0)
	record := func(edge lockOrderEdge, site lockOrderSite) {
		if edge.held == edge.acquired {
			return
		}
		if _, seen := edges[edge]; !seen {
			order = append(order, edge)
		}
		edges[edge] = append(edges[edge], site)
	}
	for _, function := range functions {
		held := make([]types.Object, 0)
		ast.Inspect(
			function.body,
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.FuncLit, *ast.DeferStmt:
					return false
				case *ast.CallExpr:
					if mutex, operation := lockOrderMutex(info, value);
						mutex != nil {
						if _, named := names[mutex]; !named {
							names[mutex] = lockOrderName(value)
						}
						if operation == "Lock" || operation == "RLock" {
							for _, outer := range held {
								record(
									lockOrderEdge{outer, mutex},
									lockOrderSite{
										function.file,
										value,
										function.name,
									},
								)
							}
							held = holdMutex(held, mutex)
						} else {
							held = releaseMutex(held, mutex)
						}
						return true
					}
					if len(held) == 0 {
						return true
					}
					callee := lockOrderCallee(info, declarations, value)
					if callee == nil {
						return true
					}
					for _, inner := range direct[callee] {
						for _, outer := range held {
							record(
								lockOrderEdge{outer, inner},
								lockOrderSite{
									function.file,
									value,
									function.name,
								},
							)
						}
					}
				}
				return true
			},
		)
	}
	findings := make([]PackageFinding, 0)
	for _, edge := range order {
		reverse, inverted := edges[lockOrderEdge{edge.acquired, edge.held}]
		if !inverted {
			continue
		}
		for _, site := range edges[edge] {
			if !site.file.Target() || !ctx.OwnsTarget(site.file) {
				continue
			}
			range_, err := site.file.Range(site.node)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				PackageFinding{
					File: site.file,
					Finding: Finding{
						MessageKey: "lock-order-inversion",
						Message: fmt.Sprintf(
							"%s acquires %s while holding %s, but %s acquires %s while holding %s, so the two can deadlock",
							site.function,
							lockOrderDisplay(names, edge.acquired),
							lockOrderDisplay(names, edge.held),
							reverse[0].function,
							lockOrderDisplay(names, edge.held),
							lockOrderDisplay(names, edge.acquired),
						),
						Range: range_,
						Help: "acquire the two locks in the same order in every function of the package",
					},
				},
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

// lockOrderName spells a mutex as the code that locks it, such as s.accounts.
func lockOrderName(call *ast.CallExpr) string {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return ""
	}
	return types.ExprString(selector.X)
}

func lockOrderDisplay(names map[types.Object]string, mutex types.Object) string {
	if name := names[mutex]; name != "" {
		return name
	}
	return mutex.Name()
}

// lockOrderAcquired returns the mutexes a function body locks itself, in
// source order, not counting function literals.
func lockOrderAcquired(info *types.Info, body *ast.BlockStmt) []types.Object {
	acquired := make([]types.Object, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit, *ast.DeferStmt:
				return false
			case *ast.CallExpr:
				mutex, operation := lockOrderMutex(info, value)
				if mutex != nil && (operation == "Lock" || operation == "RLock") {
					acquired = holdMutex(acquired, mutex)
				}
			}
			return true
		},
	)
	return acquired
}

// lockOrderMutex returns the mutex and method of a Lock, RLock, Unlock or
// RUnlock call on a sync.Mutex or sync.RWMutex struct field, named or
// embedded, or on a package variable.
func lockOrderMutex(info *types.Info, call *ast.CallExpr) (types.Object, string) {
	if _, mutex, operation := mutexCall(info, call); mutex != nil {
		return mutex, operation
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil, ""
	}
	switch selector.Sel.Name {
	case "Lock", "RLock", "Unlock", "RUnlock":
	default:
		return nil, ""
	}
	method, _ := info.Uses[selector.Sel].(*types.Func)
	if method == nil || !syncMutexMethod(method) {
		return nil, ""
	}
	identifier, _ := ast.Unparen(selector.X).(*ast.Ident)
	if identifier == nil {
		return nil, ""
	}
	variable, _ := info.Uses[identifier].(*types.Var)
	if variable == nil || variable.Pkg() == nil || variable.Parent() != variable.Pkg().Scope() {
		return nil, ""
	}
	return variable, selector.Sel.Name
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
