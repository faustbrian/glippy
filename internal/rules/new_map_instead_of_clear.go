package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

const (
	newMapInsteadOfClearID = "new-map-instead-of-clear"
	useClearFix = "use-clear"
)

type newMapInsteadOfClearRule struct{}

// NewNewMapInsteadOfClearRule constructs the rule for local maps replaced by
// a new empty map where clear would empty them in place.
func NewNewMapInsteadOfClearRule() Rule {
	return newMapInsteadOfClearRule{}
}

func (newMapInsteadOfClearRule) Metadata() Metadata {
	return Metadata{
		ID: newMapInsteadOfClearID,
		Summary: "detects local maps replaced with a new empty map where clear would empty them in place",
		Documentation: "m = make(map[K]V) allocates a new map and leaves the old one, with all its buckets, to the garbage collector. When nothing else can see the old map, clear(m), available since Go 1.21, empties it in place and keeps the buckets for the next round, which is what a map reused across loop iterations wants. Clippy reports the same choice for Rust collections as new_instead_of_clear. In Go the two differ whenever the old map is shared, so the rule reports only a local variable whose map provably stays in the variable: it is declared in the function with a new map, every assignment gives it a new map, no function literal refers to it, its address is never taken, and every other use indexes it, ranges over it, passes it to len, delete, or clear, or compares it with nil. It must also not run inside a range over the same map, where clear would end the iteration early. Under those conditions the fix replaces the assignment with clear(m).",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPerformance},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeAssignStmt},
		Categories: []Category{CategoryPerformance},
		Fixes: []FixMetadata{
			{
				Name: useClearFix,
				Description: "empty the map in place with clear",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Struct fields, package variables, and parameters are not reported, because other code may hold the same map and expect it to keep its contents.",
			"A map passed to any function other than len, delete, and clear, returned, stored, sent, or used as a method receiver counts as shared, even when the callee only reads it.",
			"A map that a large burst filled keeps its buckets after clear; reallocating to release that memory is a reason to keep the new map and suppress the finding.",
			"Only make calls and empty composite literals count as a new empty map; a literal with elements is not reported.",
			"The fix is withheld when the name clear does not refer to the builtin at the assignment, or when the assignment contains a comment.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Empty the map in place",
				Incorrect: "seen := make(map[string]bool)\nfor _, line := range lines {\n\tseen = make(map[string]bool)\n\tcount(line, seen)\n}",
				Correct: "seen := make(map[string]bool)\nfor _, line := range lines {\n\tclear(seen)\n\tcount(line, seen)\n}",
			},
		},
	}
}

func (newMapInsteadOfClearRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	assignment, ok := node.(*ast.AssignStmt)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires an assignment and type information",
			newMapInsteadOfClearID,
		)
	}
	if assignment.Tok != token.ASSIGN || len(assignment.Lhs) != 1 || len(assignment.Rhs) != 1 {
		return nil, nil
	}
	info := ctx.Info()
	target, ok := assignment.Lhs[0].(*ast.Ident)
	if !ok {
		return nil, nil
	}
	variable, ok := info.Uses[target].(*types.Var)
	if !ok || !emptyMapConstruction(info, assignment.Rhs[0], variable.Type()) {
		return nil, nil
	}
	function := enclosingFunction(ctx.Syntax(), assignment)
	body, _ := functionBody(function)
	if !unsharedLocalMap(info, body, variable) ||
		variableEscapes(info, function, variable) ||
		assignmentInsideRangeOver(ctx.Syntax(), info, assignment, variable) {
		return nil, nil
	}
	whole, err := ctx.Range(assignment)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: newMapInsteadOfClearID,
		Message: "this replaces a map that nothing else shares with a new empty one",
		Range: whole,
		Help: "empty it in place with clear(" +
			target.Name +
			"), which keeps its buckets for reuse",
	}
	_, clear := ctx.Package().Scope().Innermost(assignment.Pos()).LookupParent(
		"clear",
		assignment.Pos(),
	)
	_, builtin := clear.(*types.Builtin)
	if builtin && !rangeContainsComment(ctx.File().Comments(), whole) {
		finding.Fixes = []Fix{
			{
				Name: useClearFix,
				Safety: FixSafe,
				Edits: []Edit{
					{Range: whole, NewText: "clear(" + target.Name + ")"},
				},
			},
		}
	}
	return []Finding{finding}, nil
}

// emptyMapConstruction reports whether an expression builds a new empty map
// of the given type: a make call or a composite literal without elements.
func emptyMapConstruction(info *types.Info, expression ast.Expr, want types.Type) bool {
	if _, ok := want.Underlying().(*types.Map);
		!ok || !types.Identical(info.TypeOf(expression), want) {
		return false
	}
	switch value := ast.Unparen(expression).(type) {
	case *ast.CallExpr:
		return builtinCall(info, value, "make")
	case *ast.CompositeLit:
		return len(value.Elts) == 0
	}
	return false
}

// newMapConstruction is emptyMapConstruction with elements allowed: a value
// that is a map no other variable holds.
func newMapConstruction(info *types.Info, expression ast.Expr, want types.Type) bool {
	if literal, ok := ast.Unparen(expression).(*ast.CompositeLit); ok {
		return types.Identical(info.TypeOf(literal), want)
	}
	return emptyMapConstruction(info, expression, want)
}

// unsharedLocalMap reports whether the variable is declared in the body with
// a new map, only ever assigned new maps, and otherwise only indexed, ranged
// over, passed to len, delete, or clear, or compared with nil.
func unsharedLocalMap(info *types.Info, body *ast.BlockStmt, variable *types.Var) bool {
	if variable.Pos() < body.Pos() || variable.Pos() >= body.End() {
		return false
	}
	unshared := true
	var visit func(node, parent ast.Node)
	visit = func(node, parent ast.Node) {
		if !unshared || node == nil {
			return
		}
		switch current := node.(type) {
		case *ast.AssignStmt:
			for index, target := range current.Lhs {
				identifier, ok := target.(*ast.Ident)
				if !ok || info.ObjectOf(identifier) != variable {
					continue
				}
				unshared = len(current.Rhs) == len(current.Lhs) &&
					newMapConstruction(
						info,
						current.Rhs[index],
						variable.Type(),
					)
			}
		case *ast.ValueSpec:
			for index, name := range current.Names {
				if info.Defs[name] == variable {
					unshared = index < len(current.Values) &&
						newMapConstruction(
							info,
							current.Values[index],
							variable.Type(),
						)
				}
			}
		case *ast.Ident:
			if info.Uses[current] == variable {
				unshared = allowedMapUse(info, current, parent)
			}
			return
		}
		ast.Inspect(
			node,
			func(child ast.Node) bool {
				if child == node || child == nil {
					return true
				}
				visit(child, node)
				return false
			},
		)
	}
	visit(body, nil)
	return unshared
}

// allowedMapUse reports whether a use of the map keeps it in the variable.
func allowedMapUse(info *types.Info, use *ast.Ident, parent ast.Node) bool {
	switch current := parent.(type) {
	case *ast.AssignStmt:
		for _, target := range current.Lhs {
			if target == use {
				return true
			}
		}
	case *ast.IndexExpr:
		return current.X == use
	case *ast.RangeStmt:
		return current.X == use
	case *ast.CallExpr:
		return len(current.Args) > 0 &&
			current.Args[0] == use &&
			(builtinCall(info, current, "len") ||
				builtinCall(info, current, "delete") ||
				builtinCall(info, current, "clear"))
	case *ast.BinaryExpr:
		other := current.X
		if other == use {
			other = current.Y
		}
		return (current.Op == token.EQL || current.Op == token.NEQ) &&
			info.Types[other].IsNil()
	}
	return false
}

// assignmentInsideRangeOver reports whether the statement runs inside a range over the
// variable's map, which clear would end early.
func assignmentInsideRangeOver(
	file *ast.File,
	info *types.Info,
	statement ast.Node,
	variable *types.Var,
) bool {
	inside := false
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if node == nil ||
				inside ||
				node.Pos() > statement.Pos() ||
				node.End() < statement.End() {
				return false
			}
			if loop, ok := node.(*ast.RangeStmt); ok {
				identifier, ok := ast.Unparen(loop.X).(*ast.Ident)
				inside = ok && info.Uses[identifier] == variable
			}
			return !inside
		},
	)
	return inside
}
