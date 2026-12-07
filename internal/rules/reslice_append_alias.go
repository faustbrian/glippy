package rules

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

const resliceAppendAliasID = "reslice-append-alias"

type resliceAppendAliasRule struct{}

// NewResliceAppendAliasRule constructs the rule for appends to a reslice of
// one variable whose result goes to another while the first is still used.
func NewResliceAppendAliasRule() Rule {
	return resliceAppendAliasRule{}
}

func (resliceAppendAliasRule) Metadata() Metadata {
	return Metadata{
		ID: resliceAppendAliasID,
		Summary: "detects b := append(a[:i], v) when a is still used afterwards",
		Documentation: "a[:i] shares a's backing array, so append(a[:i], v) writes v into a[i] whenever a has room, and the new slice and a then share and overwrite each other's elements. Removing an element as b := append(a[:i], a[i+1:]...) shifts a's own elements too. When a is used again after the append, it sees values it never stored. The rule reports a declaration or assignment whose value is append on a two-index slice expression of a local variable or parameter, with a high bound other than len of that variable, at least one appended value, and a different variable as the target, when the base variable is used again on a path that follows the statement, before anything replaces it. len and cap of the variable are not uses. Copy first, for example with slices.Clone(a[:i]) or a full slice expression a[:i:i], to give the result its own array.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a base that is a local variable or parameter named directly is followed; a field, an index expression or a call result is not.",
			"The search follows statements after the append in its block, then after each enclosing if, switch, select, block or loop that falls through, to the end of the function or function literal; it stops at a return, a branch, or a call that ends the goroutine or the process (panic, os.Exit, runtime.Goexit, and the Fatal, Panic, FailNow and Skip families, matched by name), at a loop without a condition, and at an assignment that replaces the base. A replacement inside a compound statement before its first use also ends the search, even on another branch.",
			"A use reached only on a later iteration of a loop around the append is not reported, because it may read only indexes below the slice bound.",
			"The capacity of the base and the indexes of the later use are not checked, so a base with no room left past the bound, or a use of indexes below it, is reported too: the rule is preventive.",
			"len and cap of the base are not uses, because neither sees the shared elements; an element assignment such as a[j] = v is a use, because it overwrites the shared array.",
			"A slice without a high bound, or with len of the base as the high bound, appends past the base's length and is not reported; neither is a full slice expression a[lo:hi:max], whose capacity limit can force a copy.",
			"Plain assignments are also reported by append-result-to-other-slice, which does not follow later uses; declarations and array bases are reported only here.",
			"Function literals at package level are not checked.",
			"No fix is offered, because whether the result should share a's elements is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Copy before appending to a prefix",
				Incorrect: "prefix := append(items[:i], extra)\nuse(prefix, items)",
				Correct: "prefix := append(slices.Clone(items[:i]), extra)\nuse(prefix, items)",
			},
		},
	}
}

func (resliceAppendAliasRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	function, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			resliceAppendAliasID,
		)
	}
	if function.Body == nil {
		return nil, nil
	}
	info := ctx.Info()
	parents := map[ast.Node]ast.Node{}
	var stack []ast.Node
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack) - 1]
				return false
			}
			if len(stack) > 0 {
				parents[node] = stack[len(stack) - 1]
			}
			stack = append(stack, node)
			return true
		},
	)
	var findings []Finding
	var err error
	check := func(statement ast.Stmt, targets, values []ast.Expr) {
		for index, value := range values {
			call, base, object := resliceAppendBase(info, targets[index], value)
			if call == nil {
				continue
			}
			use := laterUse(info, parents, statement, object)
			if use == nil {
				continue
			}
			callRange, callErr := ctx.Range(call)
			useRange, useErr := ctx.Range(use)
			if callErr != nil || useErr != nil {
				err = errors.Join(callErr, useErr)
				return
			}
			findings = append(
				findings,
				Finding{
					MessageKey: resliceAppendAliasID,
					Message: fmt.Sprintf(
						"append writes into the backing array of %s, which is still used",
						base.Name,
					),
					Range: callRange,
					Label: "appends into " + base.Name + "'s array",
					Related: []Related{
						{
							Range: useRange,
							Message: "still used here",
							Label: "still used here",
						},
					},
					Help: "copy the prefix first, for example with slices.Clone or a full slice expression, so the result gets its own array",
				},
			)
		}
	}
	ast.Inspect(
		function.Body,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.AssignStmt:
				if typed.Tok == token.ASSIGN || typed.Tok == token.DEFINE {
					check(typed, typed.Lhs, typed.Rhs)
				}
			case *ast.DeclStmt:
				for _, spec := range typed.Decl.(*ast.GenDecl).Specs {
					value, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					targets := make([]ast.Expr, len(value.Names))
					for index, name := range value.Names {
						targets[index] = name
					}
					check(typed, targets, value.Values)
				}
			}
			return true
		},
	)
	return findings, err
}

// resliceAppendBase returns the append call, the base identifier and its
// object when value is append(a[lo:hi], v...) with a two-index slice of a
// local variable a, a high bound other than len(a), at least one value, and a
// target other than a or the blank identifier.
func resliceAppendBase(
	info *types.Info,
	target ast.Expr,
	value ast.Expr,
) (*ast.CallExpr, *ast.Ident, *types.Var) {
	call, _ := ast.Unparen(value).(*ast.CallExpr)
	if call == nil || len(call.Args) < 2 || !isBuiltinCall(info, call, "append") {
		return nil, nil, nil
	}
	slice, _ := ast.Unparen(call.Args[0]).(*ast.SliceExpr)
	if slice == nil || slice.Slice3 || slice.High == nil {
		return nil, nil, nil
	}
	base, _ := ast.Unparen(slice.X).(*ast.Ident)
	if base == nil {
		return nil, nil, nil
	}
	object, _ := info.Uses[base].(*types.Var)
	if object == nil || object.IsField() || object.Parent() == object.Pkg().Scope() {
		return nil, nil, nil
	}
	if length, ok := ast.Unparen(slice.High).(*ast.CallExpr);
		ok && isBuiltinCall(info, length, "len") && len(length.Args) == 1 {
		if argument, ok := ast.Unparen(length.Args[0]).(*ast.Ident);
			ok && info.Uses[argument] == object {
			return nil, nil, nil
		}
	}
	name, _ := ast.Unparen(target).(*ast.Ident)
	if name != nil && (name.Name == "_" || info.ObjectOf(name) == object) {
		return nil, nil, nil
	}
	return call, base, object
}

// laterUse returns the first use of object on a path that follows statement:
// the statements after it in its block, then, when the block falls through,
// the statements after the enclosing if, switch, select, block or loop,
// stopping at a return, branch or panic, at an assignment that replaces the
// variable, at the end of a function, and at a loop without a condition.
// Uses inside the same loop on a later iteration are not followed. len and cap
// of the variable are not uses, because the shared elements do not change them.
func laterUse(
	info *types.Info,
	parents map[ast.Node]ast.Node,
	statement ast.Stmt,
	object *types.Var,
) *ast.Ident {
	var current ast.Node = statement
	for {
		parent := parents[current]
		var list []ast.Stmt
		switch typed := parent.(type) {
		case *ast.LabeledStmt:
			current = typed
			continue
		case *ast.BlockStmt:
			list = typed.List
		case *ast.CaseClause:
			list = typed.Body
		case *ast.CommClause:
			list = typed.Body
		default:
			return nil
		}
		index := 0
		for list[index] != current {
			index++
		}
		for _, next := range list[index + 1:] {
			use, stop := statementUse(info, next, object)
			if use != nil {
				return use
			}
			if stop || terminatingStatement(info, next) {
				return nil
			}
		}
		next := enclosingStatement(parents, parent)
		if next == nil {
			return nil
		}
		for {
			outer, ok := parents[next].(*ast.IfStmt)
			if !ok {
				break
			}
			next = outer
		}
		current = next
	}
}

// enclosingStatement returns the statement whose successor runs when the
// statement list of parent falls through, or nil when control does not
// continue after it: the end of a function, or a loop without a condition.
func enclosingStatement(parents map[ast.Node]ast.Node, parent ast.Node) ast.Node {
	if _, block := parent.(*ast.BlockStmt); !block {
		// A case or select clause continues after its switch or select,
		// which owns the body block that holds the clause.
		return parents[parents[parent]]
	}
	switch typed := parents[parent].(type) {
	case *ast.IfStmt, *ast.RangeStmt:
		return typed
	case *ast.ForStmt:
		if typed.Cond == nil {
			return nil
		}
		return typed
	case *ast.BlockStmt, *ast.LabeledStmt, *ast.CaseClause, *ast.CommClause:
		return parent
	}
	return nil
}

// statementUse returns the first use of object in statement and whether the
// statement replaces the variable before any use, which ends the search.
func statementUse(info *types.Info, statement ast.Stmt, object *types.Var) (*ast.Ident, bool) {
	ignored := map[*ast.Ident]bool{}
	var replacements []token.Pos
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.CallExpr:
				if len(typed.Args) == 1 &&
					(isBuiltinCall(info, typed, "len") ||
						isBuiltinCall(info, typed, "cap")) {
					if name, ok := ast.Unparen(typed.Args[0]).(*ast.Ident); ok {
						ignored[name] = true
					}
				}
			case *ast.AssignStmt:
				for _, left := range typed.Lhs {
					if name, ok := ast.Unparen(left).(*ast.Ident);
						ok && info.ObjectOf(name) == object {
						ignored[name] = true
						// The right side is evaluated before the variable is
						// replaced, so a read there still counts.
						replacements = append(replacements, typed.End())
					}
				}
			}
			return true
		},
	)
	var use *ast.Ident
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			name, ok := node.(*ast.Ident)
			if use == nil && ok && !ignored[name] && info.Uses[name] == object {
				use = name
			}
			return use == nil
		},
	)
	for _, replaced := range replacements {
		if use == nil || replaced <= use.Pos() {
			return nil, true
		}
	}
	return use, false
}

// terminatingStatement reports whether control never continues to the next
// statement: a return, a branch, or a call that ends the goroutine or the
// process.
func terminatingStatement(info *types.Info, statement ast.Stmt) bool {
	switch typed := statement.(type) {
	case *ast.ReturnStmt, *ast.BranchStmt:
		return true
	case *ast.ExprStmt:
		call, ok := ast.Unparen(typed.X).(*ast.CallExpr)
		return ok && callEndsControl(info, call)
	}
	return false
}

// callEndsControl reports whether a call never returns to its caller:
// panic, and the Exit, Fatal, Panic, FailNow, Skip and Goexit families of
// os, log, testing and runtime, matched by method or function name.
func callEndsControl(info *types.Info, call *ast.CallExpr) bool {
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		return isBuiltinCall(info, call, "panic")
	case *ast.SelectorExpr:
		switch function.Sel.Name {
		case "Exit",
			"Fatal",
			"Fatalf",
			"Fatalln",
			"Panic",
			"Panicf",
			"Panicln",
			"FailNow",
			"SkipNow",
			"Skip",
			"Skipf",
			"Goexit":
			return true
		}
	}
	return false
}
