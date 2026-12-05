package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type leakedGuardedStateRule struct{}

// NewLeakedGuardedStateRule constructs the rule for methods that return a
// mutex-guarded slice or map field while holding the lock.
func NewLeakedGuardedStateRule() Rule {
	return leakedGuardedStateRule{}
}

func (leakedGuardedStateRule) Metadata() Metadata {
	return Metadata{
		ID: "leaked-guarded-state",
		Summary: "detects methods that return a mutex-guarded slice or map field without copying it",
		Documentation: "A method that locks its struct's mutex and then returns one of the struct's slice or map fields hands the caller the same backing array or map that the lock guards. The lock is released when the method returns, but the caller keeps reading or writing the data while other methods change it under the lock, which is a data race the lock was meant to prevent. Return a copy, such as slices.Clone or maps.Clone, or keep the data behind methods that hold the lock.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only methods are checked, and only a lock taken through a sync.Mutex or sync.RWMutex field of the receiver, named or embedded; a mutex held as a sync.Locker, a package-level mutex, or a lock taken by a helper is not followed.",
			"The lock is followed in source order: Lock or RLock marks it held and a call to Unlock or RUnlock that is not deferred releases it, so branches are approximated.",
			"A returned field must be guarded: some method in the same file writes it, by assignment, an indexed assignment, delete or clear, while holding a mutex of its receiver. A field written only in other files, or only at construction, is not reported.",
			"Pointers into the data, such as &r.items[0], and slices or maps reached through other fields are not reported.",
		},
		Examples: []Example{
			{
				Title: "Return a copy of guarded data",
				Incorrect: "func (c *cache) Keys() []string {\n\tc.mu.Lock()\n\tdefer c.mu.Unlock()\n\treturn c.keys\n}",
				Correct: "func (c *cache) Keys() []string {\n\tc.mu.Lock()\n\tdefer c.mu.Unlock()\n\treturn slices.Clone(c.keys)\n}",
			},
		},
	}
}

func (leakedGuardedStateRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("leaked-guarded-state requires a file and type information")
	}
	info := ctx.Info()
	methods := make([]*ast.FuncDecl, 0)
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if ok &&
			function.Recv != nil &&
			len(function.Recv.List) == 1 &&
			len(function.Recv.List[0].Names) == 1 &&
			function.Body != nil {
			methods = append(methods, function)
		}
	}
	// A field is guarded when some method of the file writes it while
	// holding a mutex of the same receiver.
	guarded := make(map[types.Object]bool)
	for _, method := range methods {
		leakedGuardedWalk(
			info,
			method,
			func(held []types.Object, receiver *types.Var, node ast.Node) {
				if len(held) == 0 {
					return
				}
				for _, target := range leakedGuardedWrites(node) {
					if field := leakedGuardedField(info, receiver, target);
						field != nil {
						guarded[fieldOrigin(field)] = true
					}
				}
			},
		)
	}
	findings := make([]Finding, 0)
	var walkErr error
	for _, method := range methods {
		leakedGuardedWalk(
			info,
			method,
			func(held []types.Object, receiver *types.Var, node ast.Node) {
				result, ok := node.(*ast.ReturnStmt)
				if !ok || len(held) == 0 || walkErr != nil {
					return
				}
				for _, value := range result.Results {
					field := leakedGuardedField(info, receiver, value)
					if field == nil || !guarded[fieldOrigin(field)] {
						continue
					}
					range_, err := ctx.Range(value)
					if err != nil {
						walkErr = err
						return
					}
					findings = append(
						findings,
						Finding{
							MessageKey: "leaked-guarded-state",
							Message: fmt.Sprintf(
								"%s is returned while %s is locked, so the caller keeps using the guarded %s after the lock is released",
								field.Name(),
								held[0].Name(),
								leakedGuardedKind(field.Type()),
							),
							Range: range_,
							Help: "return a copy, such as slices.Clone or maps.Clone, or keep the data behind locked methods",
						},
					)
				}
			},
		)
	}
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// leakedGuardedWalk visits a method body in source order with the receiver's
// mutexes that are held at each node.
func leakedGuardedWalk(
	info *types.Info,
	method *ast.FuncDecl,
	visit func(held []types.Object, receiver *types.Var, node ast.Node),
) {
	receiver, _ := info.Defs[method.Recv.List[0].Names[0]].(*types.Var)
	if receiver == nil {
		return
	}
	held := make([]types.Object, 0)
	ast.Inspect(
		method.Body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit, *ast.DeferStmt:
				return false
			case *ast.CallExpr:
				path, mutex, operation := mutexCall(info, value)
				if mutex != nil && path == receiver.Name() {
					if operation == "Lock" || operation == "RLock" {
						held = holdMutex(held, mutex)
					} else {
						held = releaseMutex(held, mutex)
					}
					return true
				}
			}
			if node != nil {
				visit(held, receiver, node)
			}
			return true
		},
	)
}

// leakedGuardedWrites returns the expressions a statement writes: assignment
// targets, the containers of indexed targets, and increment operands.
func leakedGuardedWrites(node ast.Node) []ast.Expr {
	targets := make([]ast.Expr, 0)
	add := func(target ast.Expr) {
		target = ast.Unparen(target)
		if index, ok := target.(*ast.IndexExpr); ok {
			target = ast.Unparen(index.X)
		}
		targets = append(targets, target)
	}
	switch value := node.(type) {
	case *ast.AssignStmt:
		for _, target := range value.Lhs {
			add(target)
		}
	case *ast.IncDecStmt:
		add(value.X)
	case *ast.CallExpr:
		// delete(r.items, key) and clear(r.items) change a guarded map.
		if identifier, ok := ast.Unparen(value.Fun).(*ast.Ident);
			ok &&
				(identifier.Name == "delete" || identifier.Name == "clear") &&
				len(value.Args) != 0 {
			add(value.Args[0])
		}
	}
	return targets
}

// leakedGuardedField returns the receiver's slice or map field that a result
// expression returns without copying, directly or as a slice expression.
func leakedGuardedField(info *types.Info, receiver *types.Var, result ast.Expr) *types.Var {
	expression := ast.Unparen(result)
	if slice, ok := expression.(*ast.SliceExpr); ok {
		expression = ast.Unparen(slice.X)
	}
	selector, ok := expression.(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	base, _ := ast.Unparen(selector.X).(*ast.Ident)
	if base == nil || info.Uses[base] != receiver {
		return nil
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.FieldVal {
		return nil
	}
	field, _ := selection.Obj().(*types.Var)
	if field == nil || leakedGuardedKind(field.Type()) == "" {
		return nil
	}
	return field
}

func leakedGuardedKind(type_ types.Type) string {
	switch type_.Underlying().(type) {
	case *types.Slice:
		return "slice"
	case *types.Map:
		return "map"
	}
	return ""
}
