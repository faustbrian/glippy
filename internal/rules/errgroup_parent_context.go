package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type errgroupParentContextRule struct{}

// NewErrgroupParentContextRule constructs the rule for errgroup closures that
// use the parent context instead of the group's.
func NewErrgroupParentContextRule() Rule {
	return errgroupParentContextRule{}
}

func (errgroupParentContextRule) Metadata() Metadata {
	return Metadata{
		ID: "errgroup-parent-context",
		Summary: "detects errgroup.WithContext closures that use the parent context",
		Documentation: "errgroup.WithContext returns a group and a derived context that is canceled as soon as one of the group's functions returns an error. A function passed to the group's Go or TryGo that keeps using the parent context instead of the derived one is never told that a sibling failed, so it keeps working until it finishes on its own and the group's cancellation does nothing. Use the context WithContext returned inside the group's functions.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a group and context defined together by golang.org/x/sync/errgroup.WithContext in one assignment, with a parent context held in a variable, are followed; a group stored in a field or passed to another function is not.",
			"Only function literals passed directly to the group's Go or TryGo are inspected; a named function or a function value is not.",
			"A group whose derived context is discarded with the blank identifier is not reported, because no group context is in scope to use instead.",
			"Every use of the parent context variable inside the closure is reported, including one wrapped on purpose, such as context.WithoutCancel(ctx), which needs a reasoned suppression.",
		},
		Examples: []Example{
			{
				Title: "Use the group's context in its functions",
				Incorrect: "group, groupCtx := errgroup.WithContext(ctx)\ngroup.Go(func() error {\n\treturn fetch(ctx, id)\n})\n_ = groupCtx",
				Correct: "group, groupCtx := errgroup.WithContext(ctx)\ngroup.Go(func() error {\n\treturn fetch(groupCtx, id)\n})",
			},
		},
	}
}

type errgroupBinding struct {
	parent *types.Var
	derived *types.Var
}

func (errgroupParentContextRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"errgroup-parent-context requires a file and type information",
		)
	}
	info := ctx.Info()
	groups := make(map[*types.Var]errgroupBinding)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			assign, ok := node.(*ast.AssignStmt)
			if !ok || len(assign.Lhs) != 2 || len(assign.Rhs) != 1 {
				return true
			}
			call, ok := ast.Unparen(assign.Rhs[0]).(*ast.CallExpr)
			if !ok || len(call.Args) != 1 || !errgroupWithContext(info, call) {
				return true
			}
			group := errgroupAssignedVar(info, assign.Lhs[0])
			derived := errgroupAssignedVar(info, assign.Lhs[1])
			parentIdent, _ := ast.Unparen(call.Args[0]).(*ast.Ident)
			if group == nil || derived == nil || parentIdent == nil {
				return true
			}
			parent, _ := info.Uses[parentIdent].(*types.Var)
			if parent == nil || parent == derived {
				return true
			}
			groups[group] = errgroupBinding{parent: parent, derived: derived}
			return true
		},
	)
	if len(groups) == 0 {
		return nil, nil
	}
	findings := make([]Finding, 0)
	var walkErr error
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if walkErr != nil {
				return false
			}
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if !ok || (selector.Sel.Name != "Go" && selector.Sel.Name != "TryGo") {
				return true
			}
			receiver, _ := ast.Unparen(selector.X).(*ast.Ident)
			if receiver == nil {
				return true
			}
			group, _ := info.Uses[receiver].(*types.Var)
			binding, found := groups[group]
			if !found || !errgroupMethod(info, selector) {
				return true
			}
			literal, ok := ast.Unparen(call.Args[0]).(*ast.FuncLit)
			if !ok {
				return true
			}
			ast.Inspect(
				literal.Body,
				func(inner ast.Node) bool {
					if walkErr != nil {
						return false
					}
					identifier, ok := inner.(*ast.Ident)
					if !ok || info.Uses[identifier] != binding.parent {
						return true
					}
					range_, err := ctx.Range(identifier)
					if err != nil {
						walkErr = err
						return false
					}
					findings = append(
						findings,
						Finding{
							MessageKey: "errgroup-parent-context",
							Message: fmt.Sprintf(
								"%s is the parent of the group's context, so this function is not canceled when another of the group's functions fails",
								binding.parent.Name(),
							),
							Range: range_,
							Help: fmt.Sprintf(
								"use %s, the context errgroup.WithContext returned",
								binding.derived.Name(),
							),
						},
					)
					return true
				},
			)
			return true
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// errgroupWithContext reports whether a call is errgroup.WithContext from
// golang.org/x/sync/errgroup.
func errgroupWithContext(info *types.Info, call *ast.CallExpr) bool {
	var identifier *ast.Ident
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		identifier = fun
	case *ast.SelectorExpr:
		identifier = fun.Sel
	default:
		return false
	}
	function, _ := info.Uses[identifier].(*types.Func)
	return function != nil &&
		function.Pkg() != nil &&
		function.Pkg().Path() == "golang.org/x/sync/errgroup" &&
		function.Name() == "WithContext"
}

// errgroupMethod reports whether a selector names a method of errgroup.Group.
func errgroupMethod(info *types.Info, selector *ast.SelectorExpr) bool {
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return false
	}
	method := selection.Obj()
	return method.Pkg() != nil && method.Pkg().Path() == "golang.org/x/sync/errgroup"
}

// errgroupAssignedVar returns the variable a non-blank assignment target
// defines or assigns.
func errgroupAssignedVar(info *types.Info, target ast.Expr) *types.Var {
	identifier, _ := ast.Unparen(target).(*ast.Ident)
	if identifier == nil || identifier.Name == "_" {
		return nil
	}
	if variable, ok := info.Defs[identifier].(*types.Var); ok {
		return variable
	}
	variable, _ := info.Uses[identifier].(*types.Var)
	return variable
}
