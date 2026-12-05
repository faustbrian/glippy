package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

type lostMapValueUpdateRule struct{}

// NewLostMapValueUpdateRule constructs the rule for field writes to a local
// copy of a map value that never reaches the map.
func NewLostMapValueUpdateRule() Rule {
	return lostMapValueUpdateRule{}
}

func (lostMapValueUpdateRule) Metadata() Metadata {
	return Metadata{
		ID: "lost-map-value-update",
		Summary: "detects field writes to a copy of a struct or array map value that is never stored back",
		Documentation: "Indexing a map whose values are structs or arrays returns a copy. After v := m[k], v.Status = \"sent\" changes only that copy, so the update is lost unless m[k] = v follows. ineffective-assignment follows plain variables, not their fields. The rule reports the first field or element write to a local variable initialized from such a map index when the variable is not read after that write: not stored back, returned, passed on, or read in any other way.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a local variable declared by := or var directly from a map index, including the comma-ok form, is followed, within one top-level function, in source order; a variable whose address is taken, directly or through a field or element such as &value.Stats, including by a pointer-receiver method call, or that a function literal declared outside the variable's scope captures is not reported; a copy declared and changed inside one function literal is followed there.",
			"Any read of the variable after the statement of the first write counts as a use, so a copy that is only logged after the write is not reported, while value.Count = value.Count + 1 still is.",
			"When a loop body holds the write but not the variable's declaration, a read anywhere in that body, its condition or its post statement counts as a later read, because the next iteration runs it after the write.",
			"Test files are not checked, because tests change copies on purpose to show that a value is isolated.",
			"No fix is offered, because storing the value back and switching the map to pointer values are different program decisions.",
		},
		Examples: []Example{
			{
				Title: "Store the updated value back",
				Incorrect: "order := orders[id]\norder.Status = \"sent\"",
				Correct: "order := orders[id]\norder.Status = \"sent\"\norders[id] = order",
			},
		},
	}
}

func (lostMapValueUpdateRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("lost-map-value-update requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("lost-map-value-update requires a file")
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Body == nil {
			continue
		}
		copies := make(map[types.Object]bool)
		// writeRoots holds the identifiers that are the root of a field or
		// element write, which are not reads of the copy.
		writeRoots := make(map[*ast.Ident]ast.Expr)
		// writeEnds holds the end of the statement each write root is in, so
		// a read on the right-hand side of the same statement does not count.
		writeEnds := make(map[*ast.Ident]token.Pos)
		var writes []*ast.Ident
		reads := make(map[types.Object][]token.Pos)
		// escaped holds variables whose address is taken or that a function
		// literal captures, whose later reads the rule cannot order.
		escaped := make(map[types.Object]bool)
		var loops []ast.Node
		markCopy := func(name *ast.Ident, value ast.Expr) {
			index, _ := ast.Unparen(value).(*ast.IndexExpr)
			if index == nil || name.Name == "_" {
				return
			}
			mapType, _ := info.TypeOf(index.X).Underlying().(*types.Map)
			if mapType == nil {
				return
			}
			switch mapType.Elem().Underlying().(type) {
			case *types.Struct, *types.Array:
				if object := info.Defs[name]; object != nil {
					copies[object] = true
				}
			}
		}
		ast.Inspect(
			function.Body,
			func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.AssignStmt:
					if node.Tok == token.DEFINE &&
						len(node.Rhs) == 1 &&
						len(node.Lhs) <= 2 {
						if name, _ := node.Lhs[0].(*ast.Ident);
							name != nil {
							markCopy(name, node.Rhs[0])
						}
					}
					for _, target := range node.Lhs {
						if root := writeRoot(info, target); root != nil {
							writeRoots[root] = target
							writeEnds[root] = node.End()
							writes = append(writes, root)
						}
					}
				case *ast.IncDecStmt:
					if root := writeRoot(info, node.X); root != nil {
						writeRoots[root] = node.X
						writeEnds[root] = node.End()
						writes = append(writes, root)
					}
				case *ast.ValueSpec:
					if len(node.Values) == 1 && len(node.Names) <= 2 {
						markCopy(node.Names[0], node.Values[0])
					}
				case *ast.UnaryExpr:
					if identifier := addressRoot(info, node.X);
						node.Op == token.AND && identifier != nil {
						if object := info.Uses[identifier]; object != nil {
							escaped[object] = true
						}
					}
				case *ast.SelectorExpr:
					if object := pointerReceiverVariable(info, node);
						object != nil {
						escaped[object] = true
					}
				case *ast.ForStmt, *ast.RangeStmt:
					loops = append(loops, node)
				case *ast.FuncLit:
					ast.Inspect(
						node.Body,
						func(inner ast.Node) bool {
							if identifier, _ := inner.(*ast.Ident);
								identifier != nil {
								if object := info.Uses[identifier];
									object != nil &&
										(object.Pos() <
											node.Pos() ||
											object.Pos() >=
												node.End()) {
									escaped[object] = true
								}
							}
							return true
						},
					)
				case *ast.Ident:
					if object := info.Uses[node]; object != nil {
						if _, isWriteRoot := writeRoots[node];
							!isWriteRoot {
							reads[object] = append(
								reads[object],
								node.Pos(),
							)
						}
					}
				}
				return true
			},
		)
		reported := make(map[types.Object]bool)
		for _, root := range writes {
			object := info.Uses[root]
			if object == nil || !copies[object] || escaped[object] || reported[object] {
				continue
			}
			reported[object] = true
			if anyPosition(reads[object], writeEnds[root], function.Body.End()) ||
				readInEnclosingLoop(loops, object, reads[object], writeEnds[root]) {
				continue
			}
			target := writeRoots[root]
			range_, err := ctx.Range(target)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "lost-map-value-update",
					Message: fmt.Sprintf(
						"%s changes a copy of a map value that is never stored back, so the map keeps the old value",
						types.ExprString(target),
					),
					Range: range_,
					Help: "store the value back into the map, or keep pointers in the map",
				},
			)
		}
	}
	return findings, nil
}

// readInEnclosingLoop reports whether a loop whose body holds the write
// ending at writeEnd, but not the declaration of object, reads object in
// its body, condition or post statement, which the next iteration runs
// after the write.
func readInEnclosingLoop(
	loops []ast.Node,
	object types.Object,
	reads []token.Pos,
	writeEnd token.Pos,
) bool {
	within := func(node ast.Node, position token.Pos) bool {
		return node != nil && node.Pos() <= position && position <= node.End()
	}
	for _, loop := range loops {
		var parts []ast.Node
		switch loop := loop.(type) {
		case *ast.ForStmt:
			parts = append(parts, loop.Body)
			if loop.Cond != nil {
				parts = append(parts, loop.Cond)
			}
			if loop.Post != nil {
				parts = append(parts, loop.Post)
			}
		case *ast.RangeStmt:
			parts = append(parts, loop.Body)
		}
		if !within(parts[0], writeEnd) || within(loop, object.Pos()) {
			continue
		}
		for _, read := range reads {
			for _, part := range parts {
				if within(part, read) {
					return true
				}
			}
		}
	}
	return false
}

// writeRoot returns the variable at the root of a field or element write
// that stays inside the variable's own value, such as v in v.Status or
// v.Totals[0] for an array field, or nil for a plain variable write or one
// that goes through a pointer, slice or map and so reaches shared memory.
func writeRoot(info *types.Info, target ast.Expr) *ast.Ident {
	target = ast.Unparen(target)
	switch target.(type) {
	case *ast.SelectorExpr, *ast.IndexExpr:
	default:
		return nil
	}
	for {
		switch expression := target.(type) {
		case *ast.SelectorExpr:
			if _, direct := info.TypeOf(expression.X).Underlying().(*types.Struct);
				!direct {
				return nil
			}
			if selection := info.Selections[expression];
				selection != nil && selection.Indirect() {
				return nil
			}
			target = ast.Unparen(expression.X)
		case *ast.IndexExpr:
			if _, direct := info.TypeOf(expression.X).Underlying().(*types.Array);
				!direct {
				return nil
			}
			target = ast.Unparen(expression.X)
		case *ast.Ident:
			return expression
		default:
			return nil
		}
	}
}
