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
			"When a loop body holds the write but not the variable's declaration, a read in that body, its condition or its post statement counts as a later read, because the next iteration runs it after the write, when it can observe the written path: a bare use of the variable, or a field or element path that is a prefix or extension of the written one, with any index matching any other. A read inside the write's own statement does not count.",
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
		writeStarts := make(map[*ast.Ident]token.Pos)
		// readPaths holds, for each identifier, the field and element path
		// of the outermost selector or index expression it is the root of.
		readPaths := make(map[token.Pos][]string)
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
							writeStarts[root] = node.Pos()
							writes = append(writes, root)
						}
					}
				case *ast.IncDecStmt:
					if root := writeRoot(info, node.X); root != nil {
						writeRoots[root] = node.X
						writeEnds[root] = node.End()
						writeStarts[root] = node.Pos()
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
					recordValuePath(info, node, readPaths)
				case *ast.IndexExpr:
					recordValuePath(info, node, readPaths)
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
				readInEnclosingLoop(
					loops,
					object,
					reads[object],
					readPaths,
					writeStarts[root],
					writeEnds[root],
					valuePathOf(info, writeRoots[root]),
				) {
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
// spanning writeStart to writeEnd, but not the declaration of object, reads
// object in its body, condition or post statement, which the next iteration
// runs after the write. Only a read that can observe the written path
// counts: a bare use of object, or a path that is a prefix or an extension
// of the written one. Reads inside the write's own statement do not count.
func readInEnclosingLoop(
	loops []ast.Node,
	object types.Object,
	reads []token.Pos,
	readPaths map[token.Pos][]string,
	writeStart token.Pos,
	writeEnd token.Pos,
	written []string,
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
			if read >= writeStart && read < writeEnd {
				continue
			}
			if !overlappingPaths(readPaths[read], written) {
				continue
			}
			for _, part := range parts {
				if within(part, read) {
					return true
				}
			}
		}
	}
	return false
}

// recordValuePath records the field and element path of expression for its
// root identifier, unless an enclosing expression, which ast.Inspect visits
// first, already recorded a longer one.
func recordValuePath(info *types.Info, expression ast.Expr, paths map[token.Pos][]string) {
	root, path := copyValuePath(info, expression)
	if root == nil {
		return
	}
	if _, recorded := paths[root.Pos()]; !recorded {
		paths[root.Pos()] = path
	}
}

// valuePathOf returns the path of a write target, such as [Totals, []] for
// v.Totals[0].
func valuePathOf(info *types.Info, target ast.Expr) []string {
	_, path := copyValuePath(info, target)
	return path
}

// copyValuePath returns the root identifier of a chain of field selections and
// index expressions and the chain's path from the root outward, with "[]"
// for any element. A promoted field contributes the embedded fields it is
// reached through, so v.Count and v.base.Count share a path. A method
// selection may read any field of its receiver, so the path stops at the
// receiver.
func copyValuePath(info *types.Info, expression ast.Expr) (*ast.Ident, []string) {
	var path []string
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.SelectorExpr:
			selection := info.Selections[current]
			switch {
			case selection == nil:
				path = append([]string{current.Sel.Name}, path...)
			case selection.Kind() == types.FieldVal:
				path = append(selectionFieldPath(selection), path...)
			default:
				path = selectionFieldPath(selection)
				path = path[:len(path) - 1]
			}
			expression = current.X
		case *ast.IndexExpr:
			path = append([]string{"[]"}, path...)
			expression = current.X
		case *ast.Ident:
			return current, path
		default:
			return nil, nil
		}
	}
}

// selectionFieldPath returns the names a selection walks from its receiver:
// each embedded field it is promoted through, then the selected field or
// method.
func selectionFieldPath(selection *types.Selection) []string {
	return lostUpdateFieldPath(selection.Recv(), selection.Index(), selection.Obj().Name())
}

// lostUpdateFieldPath follows index from receiver through embedded fields and ends
// with name. When a step's type is not a struct, which valid Go does not
// produce, only name is returned.
func lostUpdateFieldPath(receiver types.Type, index []int, name string) []string {
	path := make([]string, 0, len(index))
	current := receiver
	for _, position := range index[:len(index) - 1] {
		structure := structOf(current)
		if structure == nil {
			return []string{name}
		}
		field := structure.Field(position)
		path = append(path, field.Name())
		current = field.Type()
	}
	return append(path, name)
}

// structOf returns the struct a receiver or embedded field type denotes,
// through one pointer, which may itself be a defined pointer type, or nil.
func structOf(value types.Type) *types.Struct {
	value = value.Underlying()
	if pointer, ok := value.(*types.Pointer); ok {
		value = pointer.Elem().Underlying()
	}
	structure, _ := value.(*types.Struct)
	return structure
}

// overlappingPaths reports whether a read of path read can observe a write
// of path written: one is a prefix of the other, counting "[]" as any
// element. A bare read has the empty path and observes every write.
func overlappingPaths(read, written []string) bool {
	for index := 0; index < len(read) && index < len(written); index++ {
		if read[index] != written[index] && read[index] != "[]" && written[index] != "[]" {
			return false
		}
	}
	return true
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
