package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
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
		Documentation: "errgroup.WithContext returns a group and a derived context that is canceled as soon as one of the group's functions returns an error. A function passed to the group's Go or TryGo that keeps using the parent context instead of the derived one is never told that a sibling failed, so it keeps working until it finishes on its own and the group's cancellation does nothing. Use the context WithContext returned inside the group's functions, and context.WithoutCancel of it for cleanup that must outlive the cancellation.",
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
			"Cleanup that has to outlive the group's cancellation is exempt: the rest of a select case that receives from the Done channel of the group's context or a context derived from it, the statements after such a receive in the same block, deferred calls, and a parent passed straight to context.WithoutCancel. Each nested function literal is checked on its own. Any other use of the parent inside the closure is reported.",
			"The parent is the variable passed to WithContext; a parent reassigned after the call, or another variable holding the same context, is not tracked, and the var g, groupCtx = errgroup.WithContext(ctx) declaration form is not recognized.",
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
	derived := errgroupDerivedContexts(info, file, groups)
	findings := make([]Finding, 0)
	reported := make(map[*ast.Ident]bool)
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
			errgroupCheck{
				info: info,
				binding: binding,
				derived: derived,
				report: func(identifier *ast.Ident) {
					if walkErr != nil || reported[identifier] {
						return
					}
					reported[identifier] = true
					range_, err := ctx.Range(identifier)
					if err != nil {
						walkErr = err
						return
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
								"use %s, the context errgroup.WithContext returned; for cleanup that must outlive the group's cancellation, use context.WithoutCancel(%s)",
								binding.derived.Name(),
								binding.derived.Name(),
							),
						},
					)
				},
			}.block(literal.Body.List)
			return true
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// errgroupCheck reports uses of a group's parent context inside one of the
// group's function literals. Cleanup that has to outlive the group's
// cancellation is exempt: the rest of a select case that receives from a
// group-derived context's Done channel, the statements after such a receive
// in the same block, deferred calls, and a parent passed straight to
// context.WithoutCancel. Each nested function literal starts afresh.
type errgroupCheck struct {
	info *types.Info
	binding errgroupBinding
	derived map[*types.Var]bool
	report func(*ast.Ident)
}

func (c errgroupCheck) block(statements []ast.Stmt) {
	for _, statement := range statements {
		if c.doneReceiveStatement(statement) {
			return
		}
		c.statement(statement)
	}
}

func (c errgroupCheck) statement(statement ast.Stmt) {
	switch value := statement.(type) {
	case nil:
	case *ast.DeferStmt:
	case *ast.BlockStmt:
		c.block(value.List)
	case *ast.LabeledStmt:
		c.statement(value.Stmt)
	case *ast.IfStmt:
		c.statement(value.Init)
		c.expression(value.Cond)
		c.block(value.Body.List)
		c.statement(value.Else)
	case *ast.ForStmt:
		c.statement(value.Init)
		c.expression(value.Cond)
		c.statement(value.Post)
		c.block(value.Body.List)
	case *ast.RangeStmt:
		c.expression(value.X)
		c.block(value.Body.List)
	case *ast.SwitchStmt:
		c.statement(value.Init)
		c.expression(value.Tag)
		for _, clause := range value.Body.List {
			for _, expression := range clause.(*ast.CaseClause).List {
				c.expression(expression)
			}
			c.block(clause.(*ast.CaseClause).Body)
		}
	case *ast.TypeSwitchStmt:
		c.statement(value.Init)
		c.statement(value.Assign)
		for _, clause := range value.Body.List {
			c.block(clause.(*ast.CaseClause).Body)
		}
	case *ast.SelectStmt:
		for _, clause := range value.Body.List {
			communication := clause.(*ast.CommClause)
			if c.doneReceiveStatement(communication.Comm) {
				continue
			}
			c.statement(communication.Comm)
			c.block(communication.Body)
		}
	default:
		c.expression(statement)
	}
}

// expression reports parent uses in a statement or expression without
// entering function literals, which are checked on their own.
func (c errgroupCheck) expression(node ast.Node) {
	if node == nil {
		return
	}
	ast.Inspect(
		node,
		func(inner ast.Node) bool {
			switch value := inner.(type) {
			case *ast.FuncLit:
				c.block(value.Body.List)
				return false
			case *ast.CallExpr:
				if errgroupWithoutCancel(c.info, value) {
					for _, argument := range value.Args {
						if identifier, ok := ast.Unparen(
							argument,
						).(*ast.Ident);
							ok &&
								c.info.Uses[identifier] ==
									c.binding.parent {
							continue
						}
						c.expression(argument)
					}
					return false
				}
			case *ast.Ident:
				if c.info.Uses[value] == c.binding.parent {
					c.report(value)
				}
			}
			return true
		},
	)
}

// doneReceiveStatement reports whether a statement receives from the Done
// channel of the group's context or a context derived from it, as in
// <-groupCtx.Done() or v, ok := <-innerCtx.Done().
func (c errgroupCheck) doneReceiveStatement(statement ast.Stmt) bool {
	var expression ast.Expr
	switch value := statement.(type) {
	case *ast.ExprStmt:
		expression = value.X
	case *ast.AssignStmt:
		if len(value.Rhs) == 1 {
			expression = value.Rhs[0]
		}
	default:
		return false
	}
	receive, ok := ast.Unparen(expression).(*ast.UnaryExpr)
	if !ok || receive.Op != token.ARROW {
		return false
	}
	call, ok := ast.Unparen(receive.X).(*ast.CallExpr)
	if !ok {
		return false
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Done" {
		return false
	}
	base, _ := ast.Unparen(selector.X).(*ast.Ident)
	if base == nil {
		return false
	}
	variable, _ := c.info.Uses[base].(*types.Var)
	return variable != nil && c.derived[variable]
}

// errgroupDerivedContexts returns the groups' derived contexts and every
// context the file derives from one of them, through errgroup.WithContext or
// a context.With function.
func errgroupDerivedContexts(
	info *types.Info,
	file *ast.File,
	groups map[*types.Var]errgroupBinding,
) map[*types.Var]bool {
	derived := make(map[*types.Var]bool)
	for _, binding := range groups {
		derived[binding.derived] = true
	}
	for changed := true; changed; {
		changed = false
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				assign, ok := node.(*ast.AssignStmt)
				if !ok || len(assign.Rhs) != 1 {
					return true
				}
				call, ok := ast.Unparen(assign.Rhs[0]).(*ast.CallExpr)
				if !ok ||
					len(call.Args) == 0 ||
					!errgroupContextConstructor(info, call) {
					return true
				}
				source, _ := ast.Unparen(call.Args[0]).(*ast.Ident)
				if source == nil {
					return true
				}
				if variable, _ := info.Uses[source].(*types.Var);
					variable == nil || !derived[variable] {
					return true
				}
				for _, target := range assign.Lhs {
					variable := errgroupAssignedVar(info, target)
					if variable != nil &&
						errgroupContextType(variable.Type()) &&
						!derived[variable] {
						derived[variable] = true
						changed = true
					}
				}
				return true
			},
		)
	}
	return derived
}

// errgroupContextConstructor reports whether a call is errgroup.WithContext
// or a context package function that derives a cancellable context.
func errgroupContextConstructor(info *types.Info, call *ast.CallExpr) bool {
	if errgroupWithContext(info, call) {
		return true
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	function, _ := info.Uses[selector.Sel].(*types.Func)
	return function != nil &&
		function.Pkg() != nil &&
		function.Pkg().Path() == "context" &&
		strings.HasPrefix(function.Name(), "With") &&
		function.Name() != "WithoutCancel" &&
		function.Name() != "WithValue"
}

// errgroupWithoutCancel reports whether a call is context.WithoutCancel.
func errgroupWithoutCancel(info *types.Info, call *ast.CallExpr) bool {
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	function, _ := info.Uses[selector.Sel].(*types.Func)
	return function != nil &&
		function.Pkg() != nil &&
		function.Pkg().Path() == "context" &&
		function.Name() == "WithoutCancel"
}

func errgroupContextType(type_ types.Type) bool {
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "context" &&
		named.Obj().Name() == "Context"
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
