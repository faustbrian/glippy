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
		Documentation: "a[:i] shares a's backing array, so append(a[:i], v) writes v into a[i] whenever a has room, and the new slice and a then share and overwrite each other's elements. Removing an element as b := append(a[:i], a[i+1:]...) shifts a's own elements too. When a is used again after the append, it sees values it never stored. The rule reports a declaration or assignment whose value is append on a two-index slice expression of a local variable or parameter, with a high bound other than len of that variable, at least one appended value, and a different variable as the target, when the base variable is used again, other than in len or cap or by an assignment that replaces it, after the statement or anywhere in a loop around it. Copy first, for example with slices.Clone(a[:i]) or a full slice expression a[:i:i], to give the result its own array.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a base that is a local variable or parameter named directly is followed; a field, an index expression or a call result is not.",
			"A use counts by its position: any use after the statement in the same function, including in function literals, or anywhere in a for or range loop around it. A use on a path the append cannot reach is still reported, and the capacity of the base is not checked, so a base with no room left is reported too.",
			"An assignment that replaces the base variable, and len or cap of it, are not uses, because neither sees the shared elements; an element assignment such as a[j] = v is a use, because it overwrites the shared array.",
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
	var findings []Finding
	var loops []ast.Node
	var walk func(ast.Node) bool
	var err error
	check := func(statement ast.Node, targets, values []ast.Expr) {
		for index, value := range values {
			call, base, object := resliceAppendBase(info, targets[index], value)
			if call == nil {
				continue
			}
			use := laterUse(info, function.Body, statement, loops, object)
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
	walk = func(current ast.Node) bool {
		switch typed := current.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			loops = append(loops, typed)
			body, _ := loopBody(typed)
			ast.Inspect(
				body,
				func(inner ast.Node) bool {
					if inner == nil {
						return false
					}
					return walk(inner)
				},
			)
			loops = loops[:len(loops) - 1]
			return false
		case *ast.FuncLit:
			saved := loops
			loops = nil
			ast.Inspect(
				typed.Body,
				func(inner ast.Node) bool {
					if inner == nil {
						return false
					}
					return walk(inner)
				},
			)
			loops = saved
			return false
		case *ast.AssignStmt:
			if typed.Tok == token.ASSIGN || typed.Tok == token.DEFINE {
				check(typed, typed.Lhs, typed.Rhs)
			}
		case *ast.ValueSpec:
			targets := make([]ast.Expr, len(typed.Names))
			for index, name := range typed.Names {
				targets[index] = name
			}
			check(typed, targets, typed.Values)
		}
		return true
	}
	ast.Inspect(
		function.Body,
		func(current ast.Node) bool {
			if current == nil {
				return false
			}
			return walk(current)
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

// laterUse returns the first use of object after statement in body, or,
// when there is none, the first use inside the innermost loop around the
// statement, skipping the statement itself, assignments that replace the
// variable, and len or cap calls, which the shared elements do not change.
func laterUse(
	info *types.Info,
	body *ast.BlockStmt,
	statement ast.Node,
	loops []ast.Node,
	object *types.Var,
) *ast.Ident {
	replaced := map[*ast.Ident]bool{}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr);
				ok &&
					len(call.Args) == 1 &&
					(isBuiltinCall(info, call, "len") ||
						isBuiltinCall(info, call, "cap")) {
				if name, ok := ast.Unparen(call.Args[0]).(*ast.Ident); ok {
					replaced[name] = true
				}
			}
			if assignment, ok := node.(*ast.AssignStmt);
				ok && assignment.Tok == token.ASSIGN {
				for _, left := range assignment.Lhs {
					if name, ok := ast.Unparen(left).(*ast.Ident); ok {
						replaced[name] = true
					}
				}
			}
			return true
		},
	)
	find := func(scope ast.Node, after token.Pos) *ast.Ident {
		var found *ast.Ident
		ast.Inspect(
			scope,
			func(node ast.Node) bool {
				name, ok := node.(*ast.Ident)
				if found != nil || !ok {
					return found == nil
				}
				if name.Pos() >= after &&
					(name.Pos() < statement.Pos() ||
						name.Pos() >= statement.End()) &&
					!replaced[name] &&
					info.Uses[name] == object {
					found = name
				}
				return true
			},
		)
		return found
	}
	if use := find(body, statement.End()); use != nil {
		return use
	}
	if len(loops) == 0 {
		return nil
	}
	return find(loops[len(loops) - 1], token.NoPos)
}
