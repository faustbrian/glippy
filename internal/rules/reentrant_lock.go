package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
	"strings"
)

const reentrantLockID = "reentrant-lock"

type reentrantLockRule struct{}

// NewReentrantLockRule constructs the rule for a mutex locked again, directly
// or through a call, while the same goroutine already holds it.
func NewReentrantLockRule() Rule {
	return reentrantLockRule{}
}

func (reentrantLockRule) Metadata() Metadata {
	return Metadata{
		ID: reentrantLockID,
		Summary: "detects a mutex locked again, directly or through a call, while it is already held",
		Documentation: "sync.Mutex and sync.RWMutex are not re-entrant: a goroutine that locks a mutex it already holds waits for itself forever. The usual shape is an exported method that takes the lock and calls another exported method that takes it too, which works until someone calls them in that order. Read locks deadlock as well: the sync documentation prohibits recursive read locking, because a writer waiting between the two RLock calls blocks the second one. The rule follows which mutexes a function holds, as lock-order-inversion does: Lock and RLock hold a mutex, a call to Unlock or RUnlock that is not deferred releases it, and branches that return or break restore the set held before them, and after an if statement only mutexes held on every branch stay held. While a mutex is held it reports a second Lock or RLock of the same mutex on the same value, and a direct call of a function or method of the package that locks it, itself or through further calls of the package, on the same receiver or, for a package variable, anywhere. Split each locking method into a public wrapper and an unexported method that expects the lock held.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"A mutex is identified by its chain of struct fields from the variable it is reached through, so the same mutex reached through two variables, such as a receiver and a copy of the pointer, is not seen as one, and a variable reassigned while the lock is held, as in c.mu.Lock(); c = other; c.Len(), is still treated as the value that was locked.",
			"Calls are followed only when they are direct calls of functions and methods declared in the package; calls through function values, interfaces, or other packages, deferred calls, and calls started by a go statement are not followed.",
			"A callee that unlocks the caller's mutex in a statement of its own before taking it again, as in an unlock-and-relock helper, is not reported, nor is a lock taken only in a function literal of the callee.",
			"The lock is reported even when the callee takes it only on some paths, because each such path deadlocks.",
			"A mutex counts as held after an if statement only when every branch that falls out of it holds it, so a lock taken in one branch, often with a deferred unlock, and again in a later branch is not reported; such branches are usually exclusive.",
			"TryLock and sync.Locker values are not tracked.",
		},
		Examples: []Example{
			{
				Title: "Call an unexported method that expects the lock held",
				Incorrect: "func (c *cache) Sum(keys []string) (total int) {\n\tc.mu.Lock()\n\tdefer c.mu.Unlock()\n\tfor _, key := range keys {\n\t\ttotal += c.Get(key)\n\t}\n\treturn total\n}",
				Correct: "func (c *cache) Sum(keys []string) (total int) {\n\tc.mu.Lock()\n\tdefer c.mu.Unlock()\n\tfor _, key := range keys {\n\t\ttotal += c.get(key)\n\t}\n\treturn total\n}",
			},
		},
	}
}

// reentrantLockRef names a mutex in the terms of one function: by its field
// chain key relative to the function's receiver, or, for a package
// variable, by the variable and its full key.
type reentrantLockRef struct {
	global *types.Var
	key string
}

// reentrantAcquisition is a mutex a function locks, itself or through calls
// of the package, with the mutexes its caller would hold that it releases
// first, and the Lock or RLock call that takes it.
type reentrantAcquisition struct {
	lock reentrantLockRef
	read bool
	releasedBefore []reentrantLockRef
	call *ast.CallExpr
	file PackageFile
}

type reentrantFunction struct {
	file PackageFile
	name string
	receiver *types.Var
	body *ast.BlockStmt
	declaration *ast.FuncDecl
}

func (reentrantLockRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires package types", reentrantLockID)
	}
	info := ctx.Info()
	declarations := make(map[types.Object]*ast.FuncDecl)
	functions := make([]reentrantFunction, 0)
	for _, file := range ctx.Files() {
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.FuncDecl:
					declarations[info.Defs[value.Name]] = value
					if value.Body == nil {
						// An assembly or linked function locks nothing
						// that this rule can see.
						return true
					}
					var receiver *types.Var
					if value.Recv != nil && len(value.Recv.List[0].Names) == 1 {
						receiver, _ = info.Defs[value.
							Recv.
							List[0].
							Names[0]].(*types.Var)
					}
					functions = append(
						functions,
						reentrantFunction{
							file,
							value.Name.Name,
							receiver,
							value.Body,
							value,
						},
					)
				case *ast.FuncLit:
					functions = append(
						functions,
						reentrantFunction{
							file,
							"a function literal",
							nil,
							value.Body,
							nil,
						},
					)
				}
				return true
			},
		)
	}
	summaries, err := reentrantSummaries(ctx, info, declarations, functions)
	if err != nil {
		return nil, err
	}
	findings := make([]PackageFinding, 0)
	for _, function := range functions {
		if !function.file.Target() || !ctx.OwnsTarget(function.file) {
			continue
		}
		acquired := make(map[string]reentrantHeldSite)
		var failure error
		report := func(finding Finding, node ast.Node, held heldLock) {
			range_, err := function.file.Range(node)
			if err != nil {
				failure = err
				return
			}
			site := acquired[reentrantHeldKey(held)]
			related, err := function.file.Range(site.call)
			if err != nil {
				failure = err
				return
			}
			finding.Range = range_
			finding.Related = append(
				[]Related{
					{
						Range: related,
						Message: held.name + " is locked here",
						Label: held.name + " locked here",
					},
				},
				finding.Related...,
			)
			findings = append(
				findings,
				PackageFinding{File: function.file, Finding: finding},
			)
		}
		lockWalker{
			info: info,
			mustHold: true,
			acquire: func(lock heldLock, call *ast.CallExpr, held []heldLock) {
				read := reentrantReadLock(call)
				for _, outer := range held {
					if outer.key != lock.key || outer.root != lock.root {
						continue
					}
					outerRead := acquired[reentrantHeldKey(outer)].read
					message := fmt.Sprintf(
						"%s locks %s again while holding it, so it deadlocks",
						function.name,
						lock.name,
					)
					if read && outerRead {
						message = fmt.Sprintf(
							"%s read-locks %s again while holding it; a waiting writer makes a recursive read lock deadlock",
							function.name,
							lock.name,
						)
					}
					report(
						Finding{
							MessageKey: reentrantLockID,
							Message: message,
							Help: "remove the second lock, or release the mutex before taking it again",
						},
						call,
						outer,
					)
					return
				}
				acquired[reentrantHeldKey(lock)] = reentrantHeldSite{call, read}
			},
			call: func(call *ast.CallExpr, held []heldLock) {
				if len(held) == 0 {
					return
				}
				callee := lockOrderCallee(info, declarations, call)
				if callee == nil {
					return
				}
				prefix, root, receiverCall := reentrantCallReceiver(info, call)
				for _, entry := range summaries[callee] {
					for _, outer := range held {
						if !reentrantMatches(
							entry.lock,
							prefix,
							root,
							receiverCall,
							outer,
						) ||
							reentrantReleased(
								entry.releasedBefore,
								prefix,
								root,
								receiverCall,
								outer,
							) {
							continue
						}
						outerRead := acquired[reentrantHeldKey(outer)].read
						calleeName := types.ExprString(call.Fun)
						message := fmt.Sprintf(
							"%s locks %s, which %s already holds, so the call deadlocks",
							calleeName,
							outer.name,
							function.name,
						)
						if entry.read && outerRead {
							message = fmt.Sprintf(
								"%s read-locks %s, which %s already holds; a waiting writer makes a recursive read lock deadlock",
								calleeName,
								outer.name,
								function.name,
							)
						}
						finding := Finding{
							MessageKey: reentrantLockID,
							Message: message,
							Help: "call a variant that expects the lock held, or release the mutex before the call",
						}
						if entry.file.Syntax() == function.file.Syntax() {
							again, err := entry.file.Range(entry.call)
							if err != nil {
								failure = err
								return
							}
							finding.Related = []Related{
								{
									Range: again,
									Message: "the callee locks it again here",
									Label: "and locked again here",
								},
							}
						}
						report(finding, call, outer)
						return
					}
				}
			},
		}.walk(function.body)
		if failure != nil {
			return nil, failure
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

type reentrantHeldSite struct {
	call *ast.CallExpr
	read bool
}

func reentrantHeldKey(lock heldLock) string {
	return fmt.Sprintf("%p/%s", lock.root, lock.key)
}

func reentrantReadLock(call *ast.CallExpr) bool {
	selector := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	return selector.Sel.Name == "RLock" || selector.Sel.Name == "RUnlock"
}

// reentrantSummaries computes, for each declared function, the mutexes it
// locks itself or through direct calls of the package, to a fixed point.
func reentrantSummaries(
	ctx *PackageContext,
	info *types.Info,
	declarations map[types.Object]*ast.FuncDecl,
	functions []reentrantFunction,
) (map[*ast.FuncDecl][]reentrantAcquisition, error) {
	type callSite struct {
		call *ast.CallExpr
		callee *ast.FuncDecl
		released []reentrantLockRef
	}
	direct := make(map[*ast.FuncDecl][]reentrantAcquisition)
	calls := make(map[*ast.FuncDecl][]callSite)
	order := make([]reentrantFunction, 0)
	// A lifted receiver lock can only matter where a call's receiver prefix
	// joined to it equals a lock held at that call, so it must be a whole
	// trailing field chain of some held key. Without this bound a method
	// that calls itself through a field of its own type, such as
	// n.next.Walk() in Walk, lifts ever longer keys and never settles.
	suffixes := make(map[string]bool)
	hold := func(held []heldLock) {
		for _, lock := range held {
			for index := range len(lock.key) {
				if index == 0 || lock.key[index - 1] == '.' {
					suffixes[lock.key[index:]] = true
				}
			}
		}
	}
	for _, function := range functions {
		if function.declaration == nil {
			lockWalker{
				info: info,
				mustHold: true,
				acquire: func(heldLock, *ast.CallExpr, []heldLock) {},
				call: func(_ *ast.CallExpr, held []heldLock) {
					hold(held)
				},
			}.walk(function.body)
			continue
		}
		order = append(order, function)
		releasedAt := reentrantReleaseSpans(info, function)
		lockWalker{
			info: info,
			mustHold: true,
			acquire: func(lock heldLock, call *ast.CallExpr, _ []heldLock) {
				ref, ok := reentrantRef(function.receiver, lock)
				if !ok {
					return
				}
				direct[function.declaration] = append(
					direct[function.declaration],
					reentrantAcquisition{
						lock: ref,
						read: reentrantReadLock(call),
						releasedBefore: releasedAt(call.Pos()),
						call: call,
						file: function.file,
					},
				)
			},
			call: func(call *ast.CallExpr, held []heldLock) {
				hold(held)
				callee := lockOrderCallee(info, declarations, call)
				if callee == nil {
					return
				}
				calls[function.declaration] = append(
					calls[function.declaration],
					callSite{call, callee, releasedAt(call.Pos())},
				)
			},
		}.walk(function.body)
	}
	summaries := make(map[*ast.FuncDecl][]reentrantAcquisition)
	for declaration, acquisitions := range direct {
		summaries[declaration] = acquisitions
	}
	useful := func(ref reentrantLockRef) bool {
		return ref.global != nil || suffixes[ref.key]
	}
	for changed := true; changed; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		changed = false
		for _, function := range order {
			declaration := function.declaration
			for _, site := range calls[declaration] {
				prefix, root, receiverCall := reentrantCallReceiver(info, site.call)
				for _, entry := range summaries[site.callee] {
					lifted, ok := reentrantLift(
						entry.lock,
						prefix,
						root,
						receiverCall,
						function.receiver,
					)
					if !ok || !useful(lifted) {
						continue
					}
					released := append(
						[]reentrantLockRef(nil),
						site.released...,
					)
					for _, ref := range entry.releasedBefore {
						if liftedRef, ok := reentrantLift(
							ref,
							prefix,
							root,
							receiverCall,
							function.receiver,
						);
							ok && useful(liftedRef) {
							released = append(released, liftedRef)
						}
					}
					known := false
					for _, existing := range summaries[declaration] {
						known = known ||
							existing.lock == lifted &&
								existing.read == entry.read
					}
					if known {
						continue
					}
					summaries[declaration] = append(
						summaries[declaration],
						reentrantAcquisition{
							lock: lifted,
							read: entry.read,
							releasedBefore: released,
							call: entry.call,
							file: entry.file,
						},
					)
					changed = true
				}
			}
		}
	}
	return summaries, nil
}

// reentrantReleaseSpans returns, for a position in the function, the mutexes
// it does not hold itself that an earlier statement of an enclosing list
// unlocked, as lock-order-inversion counts a callee's release of its
// caller's mutex.
func reentrantReleaseSpans(
	info *types.Info,
	function reentrantFunction,
) func(token.Pos) []reentrantLockRef {
	listEnd := make(map[*ast.CallExpr]token.Pos)
	ast.Inspect(
		function.body,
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
					if call, ok := ast.Unparen(expression.X).(*ast.CallExpr);
						ok {
						listEnd[call] = node.End()
					}
				}
			}
			return true
		},
	)
	type span struct {
		ref reentrantLockRef
		from token.Pos
		to token.Pos
	}
	spans := make([]span, 0)
	lockWalker{
		info: info,
		release: func(lock heldLock, call *ast.CallExpr, held []heldLock) {
			end, found := listEnd[call]
			if !found {
				return
			}
			for _, own := range held {
				if own.key == lock.key && own.root == lock.root {
					return
				}
			}
			if ref, ok := reentrantRef(function.receiver, lock); ok {
				spans = append(spans, span{ref, call.End(), end})
			}
		},
	}.walk(function.body)
	return func(position token.Pos) []reentrantLockRef {
		refs := make([]reentrantLockRef, 0)
		for _, current := range spans {
			if current.from <= position && position < current.to {
				refs = append(refs, current.ref)
			}
		}
		return refs
	}
}

// reentrantRef names a mutex the function locks relative to its receiver, or
// as a package variable; a mutex reached through any other variable cannot
// be matched in a caller and has no name.
func reentrantRef(receiver *types.Var, lock heldLock) (reentrantLockRef, bool) {
	if reentrantPackageVariable(lock.root) {
		return reentrantLockRef{global: lock.root, key: lock.key}, true
	}
	if receiver != nil && lock.root == receiver && lock.field != types.Object(receiver) {
		return reentrantLockRef{key: lock.key}, true
	}
	return reentrantLockRef{}, false
}

func reentrantPackageVariable(variable *types.Var) bool {
	return variable.Pkg() != nil && variable.Parent() == variable.Pkg().Scope()
}

// reentrantCallReceiver returns the field chain key prefix and root variable
// of a method call's receiver, including fields an embedded method is
// promoted through; receiverCall is false for other calls.
func reentrantCallReceiver(info *types.Info, call *ast.CallExpr) (string, *types.Var, bool) {
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return "", nil, false
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return "", nil, false
	}
	chain, root, ok := lockFieldChain(info, selector.X)
	if !ok {
		return "", nil, false
	}
	if len(chain) == 1 && chain[0] == types.Object(root) {
		// The receiver is a variable of a non-struct type.
		return "", nil, false
	}
	current := selection.Recv()
	for _, index := range selection.Index()[:len(selection.Index()) - 1] {
		if pointer, ok := current.Underlying().(*types.Pointer); ok {
			current = pointer.Elem()
		}
		// A promoted method's selection path runs through embedded fields.
		field := current.Underlying().(*types.Struct).Field(index)
		chain = append(chain, fieldOrigin(field))
		current = field.Type()
	}
	parts := make([]string, len(chain))
	for index, object := range chain {
		parts[index] = fmt.Sprintf("%p", object) + "."
	}
	return strings.Join(parts, ""), root, true
}

// reentrantMatches reports whether a callee's lock, seen through the call's
// receiver, is the mutex the caller holds.
func reentrantMatches(
	ref reentrantLockRef,
	prefix string,
	root *types.Var,
	receiverCall bool,
	held heldLock,
) bool {
	if ref.global != nil {
		return ref.global == held.root && ref.key == held.key
	}
	return receiverCall && root == held.root && prefix + ref.key == held.key
}

func reentrantReleased(
	released []reentrantLockRef,
	prefix string,
	root *types.Var,
	receiverCall bool,
	held heldLock,
) bool {
	for _, ref := range released {
		if reentrantMatches(ref, prefix, root, receiverCall, held) {
			return true
		}
	}
	return false
}

// reentrantLift restates a callee's lock in the caller's terms, which is
// possible for a package variable and for a lock on a receiver reached from
// the caller's own receiver.
func reentrantLift(
	ref reentrantLockRef,
	prefix string,
	root *types.Var,
	receiverCall bool,
	receiver *types.Var,
) (reentrantLockRef, bool) {
	if ref.global != nil {
		return ref, true
	}
	if !receiverCall || receiver == nil || root != receiver {
		return reentrantLockRef{}, false
	}
	return reentrantLockRef{key: prefix + ref.key}, true
}
