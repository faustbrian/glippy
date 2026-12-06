package rules

import (
	"fmt"
	"go/ast"
	"go/token"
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
		Documentation: "A method that locks its struct's mutex and then returns one of the struct's slice or map fields hands the caller the same backing array or map that the lock guards. The lock is released when the method returns, but the caller keeps reading or writing the data while other methods change it in place under the lock, which is a data race the lock was meant to prevent. Return a copy, such as slices.Clone or maps.Clone, or keep the data behind methods that hold the lock.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only methods are checked, and only a lock taken through a sync.Mutex or sync.RWMutex reached from the receiver, named or embedded; a mutex held as a sync.Locker, a package-level mutex, or a lock taken or released by a helper is not followed.",
			"The lock is followed in source order: Lock or RLock marks it held and a call to Unlock or RUnlock that is not deferred releases it. The held set is saved before each branch and restored after a branch that ends in return, panic, break, continue or goto.",
			"A returned field must be guarded: some method in the same file changes it in place while holding a mutex of its receiver, by an indexed assignment or increment, delete, clear, copy, an in-place slices, sort or maps call, or a truncation such as f = f[:k]. A field that is only replaced as a whole (copy-on-write), appended to, initialized lazily, or written in other files is not reported, because a caller holding the old slice or map does not race with those writes.",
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
	type method struct {
		declaration *ast.FuncDecl
		receiver *types.Var
	}
	methods := make([]method, 0)
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok ||
			function.Recv == nil ||
			len(function.Recv.List) != 1 ||
			len(function.Recv.List[0].Names) != 1 ||
			function.Body == nil {
			continue
		}
		receiver, _ := info.Defs[function.Recv.List[0].Names[0]].(*types.Var)
		if receiver != nil {
			methods = append(methods, method{function, receiver})
		}
	}
	receiverLocks := func(held []heldLock, receiver *types.Var) []heldLock {
		own := make([]heldLock, 0, len(held))
		for _, lock := range held {
			if lock.root == receiver {
				own = append(own, lock)
			}
		}
		return own
	}
	// A field is guarded when some method of the file changes it in place,
	// so that a caller holding the old slice or map sees the change, while
	// holding a mutex of the same receiver.
	guarded := make(map[types.Object]heldLock)
	for _, current := range methods {
		replaced := make(map[types.Object][]sourceSpan)
		// A replacement gives the field a new value only for the rest of
		// its own statement list, which it dominates; a lazy initialization
		// in a branch doesn't reach the statements after the branch.
		listEnd := make(map[ast.Stmt]token.Pos)
		ast.Inspect(
			current.declaration.Body,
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
					listEnd[statement] = node.End()
				}
				return true
			},
		)
		lockWalker{
			info: info,
			statement: func(statement ast.Stmt, held []heldLock) {
				own := receiverLocks(held, current.receiver)
				writes := leakedGuardedWrites(
					info,
					current.receiver,
					statement,
					replaced,
					listEnd[statement],
				)
				if len(own) == 0 {
					return
				}
				for _, field := range writes {
					if _, found := guarded[fieldOrigin(field)]; !found {
						guarded[fieldOrigin(field)] = own[len(own) - 1]
					}
				}
			},
		}.walk(current.declaration.Body)
	}
	findings := make([]Finding, 0)
	var walkErr error
	for _, current := range methods {
		lockWalker{
			info: info,
			statement: func(statement ast.Stmt, held []heldLock) {
				result, ok := statement.(*ast.ReturnStmt)
				own := receiverLocks(held, current.receiver)
				if !ok || len(own) == 0 || walkErr != nil {
					return
				}
				for _, value := range result.Results {
					field := leakedGuardedField(info, current.receiver, value)
					if field == nil {
						continue
					}
					guard, found := guarded[fieldOrigin(field)]
					if !found {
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
								leakedGuardedMutexName(own, guard),
								leakedGuardedKind(field.Type()),
							),
							Range: range_,
							Help: "return a copy, such as slices.Clone or maps.Clone, or keep the data behind locked methods",
						},
					)
				}
			},
		}.walk(current.declaration.Body)
	}
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// leakedGuardedMutexName names the mutex that guards a field when it is held,
// and otherwise the most recently locked mutex of the receiver.
func leakedGuardedMutexName(held []heldLock, guard heldLock) string {
	chosen := held[len(held) - 1]
	for _, lock := range held {
		if lock.key == guard.key {
			chosen = lock
		}
	}
	// An embedded mutex is locked through the value, so name the value.
	if field, ok := chosen.field.(*types.Var); ok && field.Anonymous() {
		return chosen.name
	}
	return chosen.field.Name()
}

// leakedGuardedInPlace lists functions that change a slice or map argument in
// place.
var leakedGuardedInPlace = map[string]bool{
	"slices.Sort": true,
	"slices.SortFunc": true,
	"slices.SortStableFunc": true,
	"slices.Reverse": true,
	"slices.Delete": true,
	"slices.DeleteFunc": true,
	"slices.Insert": true,
	"slices.Replace": true,
	"slices.Compact": true,
	"slices.CompactFunc": true,
	"sort.Strings": true,
	"sort.Ints": true,
	"sort.Float64s": true,
	"sort.Slice": true,
	"sort.SliceStable": true,
	"maps.Copy": true,
	"maps.DeleteFunc": true,
}

// leakedGuardedWrites returns the receiver's slice and map fields a statement
// changes in place: an indexed assignment or increment, delete, clear, copy,
// an in-place library call, or a truncation such as f = f[:k]. Replacing the
// whole field, appending, or initializing it lazily leaves an old slice or
// map a caller holds unchanged, so those are not in-place writes.
func leakedGuardedWrites(
	info *types.Info,
	receiver *types.Var,
	statement ast.Stmt,
	replaced map[types.Object][]sourceSpan,
	listEnd token.Pos,
) []*types.Var {
	fields := make([]*types.Var, 0)
	// A write to a field the method already gave a new value, as in
	// copy-on-write, changes the new array or map, not one a caller holds.
	add := func(field *types.Var, at token.Pos) {
		if field == nil {
			return
		}
		for _, span := range replaced[fieldOrigin(field)] {
			if span.from <= at && at < span.to {
				return
			}
		}
		fields = append(fields, field)
	}
	indexed := func(expression ast.Expr) {
		index, ok := ast.Unparen(expression).(*ast.IndexExpr)
		if !ok {
			return
		}
		add(leakedGuardedField(info, receiver, index.X), index.Pos())
	}
	mutatingCall := func(expression ast.Expr) {
		call, ok := ast.Unparen(expression).(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return
		}
		name := ""
		switch fun := ast.Unparen(call.Fun).(type) {
		case *ast.Ident:
			if _, builtin := info.Uses[fun].(*types.Builtin); builtin {
				name = fun.Name
			}
		case *ast.SelectorExpr:
			if function, ok := info.Uses[fun.Sel].(*types.Func);
				ok && function.Pkg() != nil {
				name = function.Pkg().Path() + "." + function.Name()
			}
		}
		if name != "delete" &&
			name != "clear" &&
			name != "copy" &&
			!leakedGuardedInPlace[name] {
			return
		}
		add(leakedGuardedField(info, receiver, call.Args[0]), call.Pos())
	}
	switch value := statement.(type) {
	case *ast.AssignStmt:
		for index, target := range value.Lhs {
			indexed(target)
			if len(value.Lhs) != len(value.Rhs) {
				continue
			}
			right := value.Rhs[index]
			mutatingCall(right)
			// f = f[:k] truncates in place: the old header still shows the
			// elements beyond k, which later appends overwrite. Any other
			// assignment gives the field a new value.
			selector, isField := ast.Unparen(target).(*ast.SelectorExpr)
			if !isField {
				continue
			}
			field := leakedGuardedField(info, receiver, selector)
			if field == nil {
				continue
			}
			appended := leakedGuardedAppended(info, receiver, field, right)
			switch {
			case leakedGuardedTruncation(info, receiver, field, right):
				add(field, value.Pos())
			case appended != nil &&
				leakedGuardedTruncation(info, receiver, field, appended):
				// f = append(f[:0], v...) overwrites the array a caller holds.
				add(field, value.Pos())
			case appended != nil && !leakedGuardedFreshBase(info, appended),
				leakedGuardedShares(info, right):
			// f = f[1:], f = append(f, v), f = append(g[:0], v...) or
			// f = slices.Clip(g) may keep an array a caller holds, so later
			// in-place writes still reach it. append(f[:0:0], v...) copies
			// into a new array.
			case listEnd.IsValid():
				replaced[fieldOrigin(field)] = append(
					replaced[fieldOrigin(field)],
					sourceSpan{value.End(), listEnd},
				)
			}
		}
	case *ast.IncDecStmt:
		indexed(value.X)
	case *ast.ExprStmt:
		mutatingCall(value.X)
	}
	return fields
}

// sourceSpan is a source range, such as where a field holds the new value
// a replacement gave it or where a callee has released a mutex.
type sourceSpan struct {
	from token.Pos
	to token.Pos
}

// leakedGuardedShares reports whether an assigned value may share an
// existing array: a slice expression, an append to an existing slice, or a
// slices function that returns its argument's array. A slice or append base
// with a zero capacity, as in append(f[:0:0], v...), starts a new array.
func leakedGuardedShares(info *types.Info, expression ast.Expr) bool {
	switch value := ast.Unparen(expression).(type) {
	case *ast.SliceExpr:
		return !leakedGuardedEmpty(info, value)
	case *ast.CallExpr:
		switch fun := ast.Unparen(value.Fun).(type) {
		case *ast.Ident:
			builtin, _ := info.Uses[fun].(*types.Builtin)
			if builtin == nil || builtin.Name() != "append" {
				return false
			}
			base, _ := ast.Unparen(value.Args[0]).(*ast.SliceExpr)
			if base != nil {
				return !leakedGuardedEmpty(info, base)
			}
			// append(f, v) of a field is handled by the caller; another
			// base is a value the method doesn't share.
			return false
		case *ast.SelectorExpr:
			function, ok := info.Uses[fun.Sel].(*types.Func)
			if !ok || function.Pkg() == nil || function.Pkg().Path() != "slices" {
				return false
			}
			name := "slices." + function.Name()
			return leakedGuardedInPlace[name] ||
				name == "slices.Clip" ||
				name == "slices.Grow"
		}
	}
	return false
}

// leakedGuardedFreshBase reports whether an append base is a slice
// expression with a zero capacity, so the append copies into a new array.
func leakedGuardedFreshBase(info *types.Info, base ast.Expr) bool {
	slice, ok := ast.Unparen(base).(*ast.SliceExpr)
	return ok && leakedGuardedEmpty(info, slice)
}

// leakedGuardedEmpty reports whether a slice expression has a constant zero
// capacity, as in f[:0:0], so appending to it allocates a new array.
func leakedGuardedEmpty(info *types.Info, slice *ast.SliceExpr) bool {
	if !slice.Slice3 || slice.Max == nil {
		return false
	}
	value := info.Types[slice.Max].Value
	return value != nil && value.String() == "0"
}

// leakedGuardedAppended returns the first argument of an append to the
// field, such as f or f[:0] in append(f[:0], v), or nil.
func leakedGuardedAppended(
	info *types.Info,
	receiver *types.Var,
	field *types.Var,
	expression ast.Expr,
) ast.Expr {
	call, ok := ast.Unparen(expression).(*ast.CallExpr)
	if !ok || len(call.Args) == 0 {
		return nil
	}
	identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok {
		return nil
	}
	builtin, _ := info.Uses[identifier].(*types.Builtin)
	if builtin == nil ||
		builtin.Name() != "append" ||
		leakedGuardedField(info, receiver, call.Args[0]) != field {
		return nil
	}
	return call.Args[0]
}

// leakedGuardedTruncation reports whether an expression is f[:k] or f[0:k] of
// the field: a high bound, no max, and no low bound or a zero one. Dropping
// leading elements, as a FIFO queue does, starts the slice at a new element
// the old header no longer shows changes to.
func leakedGuardedTruncation(
	info *types.Info,
	receiver *types.Var,
	field *types.Var,
	expression ast.Expr,
) bool {
	slice, ok := ast.Unparen(expression).(*ast.SliceExpr)
	if !ok || slice.High == nil || slice.Max != nil || slice.Slice3 {
		return false
	}
	if slice.Low != nil {
		value := info.Types[slice.Low].Value
		if value == nil || value.String() != "0" {
			return false
		}
	}
	return leakedGuardedField(info, receiver, slice.X) == field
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
